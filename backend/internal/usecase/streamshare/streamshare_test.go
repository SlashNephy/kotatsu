package streamshare_test

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/streamshare"
)

// broadcastPacket は、放送の i 番目のパケットを返す。10 個に 1 つは PAT で、continuity_counter は patCC にする。
// チューナーサーバーは、ストリームごとに PAT を作り直すので、ストリームによって continuity_counter だけが違う。
func broadcastPacket(i uint32, patCC byte) []byte {
	packet := make([]byte, ts.PacketSize)
	packet[0] = 0x47
	if i%10 == 0 {
		packet[1], packet[2], packet[3] = 0x40, 0x00, 0x10|patCC&0x0f
		binary.BigEndian.PutUint32(packet[4:], i/10)

		return packet
	}
	packet[1], packet[2], packet[3] = 0x01, 0x00, 0x10|byte(i&0x0f)
	binary.BigEndian.PutUint32(packet[4:], i)

	return packet
}

// fakeStream は、書いた分だけ読める上流のストリーム。書くのは待たない。
type fakeStream struct {
	priority int
	userID   string

	mu     sync.Mutex
	cond   *sync.Cond
	data   []byte
	err    error
	closed bool
	// waiting は、読み込みのループが、データが届くのを待っているかどうか。
	waiting bool
	// stalled なら、切らずに、データだけを流さない。
	stalled bool
	// patBase は、このストリームの PAT の continuity_counter の初め。
	patBase byte
	// tag は、開いた順番に 1 から振る番号。unaligned のとき、パケットの内容に入れる。
	tag byte
}

func (f *fakeStream) Read(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for len(f.data) == 0 && f.err == nil && !f.closed {
		f.waiting = true
		f.cond.Wait()
	}
	f.waiting = false
	if f.closed {
		return 0, io.ErrClosedPipe
	}
	if len(f.data) == 0 {
		return 0, f.err
	}
	n := copy(p, f.data)
	f.data = f.data[n:]

	return n, nil
}

func (f *fakeStream) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	f.cond.Broadcast()

	return nil
}

func (f *fakeStream) TunerUserID() string {
	return f.userID
}

func (f *fakeStream) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.closed
}

// cut は、届いた分を読み終えた後の Read に、err を返させる。
func (f *fakeStream) cut(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
	f.cond.Broadcast()
}

// stall は、切らずに、データだけを流さないようにする。
func (f *fakeStream) stall() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stalled = true
}

func (f *fakeStream) isWaiting() bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.waiting && len(f.data) == 0
}

// fakeTuner は、開いているすべてのストリームに、同じ放送のパケットを流すチューナーサーバー。
type fakeTuner struct {
	tunerserver.Client

	mu     sync.Mutex
	next   uint32
	opened []*fakeStream
	// fail は、次に開くときに返すエラー。
	fail error
	// unaligned なら、ストリームごとにパケットの内容を変え、つなぎ目が見つからないようにする。
	unaligned bool
	// count は、開いたストリームの数。
	count byte
}

// OpenServiceStream は、Mirakurun のクライアントと同じく、ctx が終わったらストリームを閉じる。
func (f *fakeTuner) OpenServiceStream(ctx context.Context, _ int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		err := f.fail
		f.fail = nil

		return nil, err
	}
	stream := &fakeStream{
		priority: opts.Priority, userID: fmt.Sprintf("user-%d", len(f.opened)), mu: sync.Mutex{}, cond: nil, data: []byte{},
		err: nil, closed: false, waiting: false, stalled: false, patBase: f.count * 5, tag: f.count + 1,
	}
	stream.cond = sync.NewCond(&stream.mu)
	f.count++
	f.opened = append(f.opened, stream)
	context.AfterFunc(ctx, func() { _ = stream.Close() })

	return stream, nil
}

// emit は、放送を n パケット進め、開いているストリームに流す。
func (f *fakeTuner) emit(n uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for range n {
		i := f.next
		f.next++
		for _, stream := range f.opened {
			stream.mu.Lock()
			if !stream.closed && !stream.stalled && stream.err == nil {
				packet := broadcastPacket(i, stream.patBase+byte((i/10)&0xff))
				if f.unaligned {
					packet[100] = stream.tag
				}
				stream.data = append(stream.data, packet...)
				stream.cond.Broadcast()
			}
			stream.mu.Unlock()
		}
	}
}

// drained は、開いているストリームに流した分を、すべて読み終えたかどうかを返す。
func (f *fakeTuner) drained() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, stream := range f.opened {
		stream.mu.Lock()
		pending := !stream.closed && stream.err == nil && len(stream.data) > 0
		stream.mu.Unlock()
		if pending {
			return false
		}
	}

	return true
}

// openedPriorities は、開いたストリームの優先度を、開いた順に返す。
func (f *fakeTuner) openedPriorities() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	priorities := make([]int, 0, len(f.opened))
	for _, stream := range f.opened {
		priorities = append(priorities, stream.priority)
	}

	return priorities
}

func (f *fakeTuner) stream(i int) *fakeStream {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.opened[i]
}

func (f *fakeTuner) position() uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.next
}

func newStreams(t *testing.T, opts *streamshare.Options) (*fakeTuner, *streamshare.Streams) {
	t.Helper()

	tuner := &fakeTuner{Client: nil, mu: sync.Mutex{}, next: 0, opened: []*fakeStream{}, fail: nil, unaligned: false, count: 0}
	o := streamshare.Options{SubscriberBufferSize: 0, SpliceTimeout: time.Minute, Tick: 5 * time.Millisecond, RetryInterval: 5 * time.Millisecond}
	if opts != nil {
		o = *opts
	}

	return tuner, streamshare.New(tuner, clock.Real{}, slog.New(slog.DiscardHandler), &o)
}

func open(t *testing.T, s *streamshare.Streams, priority int) io.ReadCloser {
	t.Helper()

	stream, err := s.OpenServiceStream(t.Context(), 1, &tunerserver.StreamOptions{Decode: true, Priority: priority})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stream.Close() })

	return stream
}

func readPackets(t *testing.T, r io.Reader, n uint32) []byte {
	t.Helper()

	got := make([]byte, int(n)*ts.PacketSize)
	_, err := io.ReadFull(r, got)
	require.NoError(t, err)

	return got
}

// readWhile は、r から n 個のパケットを読む。読み終えるまで、feed を呼んで流し続ける。
func readWhile(t *testing.T, r io.Reader, n int, feed func()) []byte {
	t.Helper()

	done := make(chan []byte, 1)
	go func() {
		buf := make([]byte, n*ts.PacketSize)
		_, err := io.ReadFull(r, buf)
		assert.NoError(t, err)
		done <- buf
	}()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case got := <-done:
			return got
		case <-deadline:
			require.FailNow(t, "could not read the packets")
		case <-time.After(time.Millisecond):
			feed()
		}
	}
}

// assertBroadcast は、data が、放送の from 番目からの途切れも重なりもない並びで、PAT の continuity_counter が続いていることを確認する。
func assertBroadcast(t *testing.T, data []byte, from uint32) {
	t.Helper()

	require.Zero(t, len(data)%ts.PacketSize)
	var lastPAT byte
	seenPAT := false
	for offset, i := 0, from; offset < len(data); offset, i = offset+ts.PacketSize, i+1 {
		packet := data[offset : offset+ts.PacketSize]
		want := broadcastPacket(i, 0)
		got := append([]byte{}, packet...)
		if i%10 == 0 {
			cc := got[3] & 0x0f
			if seenPAT {
				require.Equal(t, (lastPAT+1)&0x0f, cc, "the continuity_counter of the PAT at packet %d", i)
			}
			lastPAT, seenPAT = cc, true
			got[3] &= 0xf0
			want[3] &= 0xf0
		}
		require.Equal(t, want, got, "packet %d", i)
	}
}

// TestStreamsShareSameService は、同じサービスを同じ優先度で開いたら、上流を 1 本だけ開き、どの受け手にも同じ放送を届けることを確認する。
func TestStreamsShareSameService(t *testing.T) {
	t.Parallel()

	tuner, s := newStreams(t, nil)
	first := open(t, s, -1)
	second := open(t, s, -1)
	tuner.emit(100)

	assertBroadcast(t, readPackets(t, first, 100), 0)
	assertBroadcast(t, readPackets(t, second, 100), 0)
	assert.Equal(t, []int{-1}, tuner.openedPriorities())
	identified, ok := second.(tunerserver.TunerUserIdentifier)
	require.True(t, ok)
	assert.Equal(t, "user-0", identified.TunerUserID())
}

// TestStreamsSplicesWhenPriorityChanges は、高い優先度の受け手が来たらその優先度で、去ったら残りの受け手の優先度で上流を開き直し、
// 残っている受け手に途切れも重なりもなく届けることを確認する。前の上流は閉じる。
func TestStreamsSplicesWhenPriorityChanges(t *testing.T) {
	t.Parallel()

	tuner, s := newStreams(t, nil)
	timeshift := open(t, s, -1)
	tuner.emit(50)
	got := readPackets(t, timeshift, 50)

	recording := open(t, s, 2)
	assert.Equal(t, []int{-1, 2}, tuner.openedPriorities())
	identified, ok := recording.(tunerserver.TunerUserIdentifier)
	require.True(t, ok)
	assert.Equal(t, "user-1", identified.TunerUserID(), "the recording should find the tuner of its own priority")
	var recorded []byte
	for !tuner.stream(0).isClosed() {
		tuner.emit(10)
		got = append(got, readPackets(t, timeshift, 10)...)
		recorded = append(recorded, readPackets(t, recording, 10)...)
	}
	assertBroadcast(t, recorded, 50)

	require.NoError(t, recording.Close())
	for !tuner.stream(1).isClosed() {
		tuner.emit(10)
		got = append(got, readPackets(t, timeshift, 10)...)
	}
	assert.Equal(t, []int{-1, 2, -1}, tuner.openedPriorities())
	tuner.emit(100)
	got = append(got, readPackets(t, timeshift, 100)...)

	assertBroadcast(t, got, 0)
}

// TestStreamsReturnsOpenError は、高い優先度の上流を開けなければ、その受け手にエラーを返し、ほかの受け手には届け続けることを確認する。
// 分け合わないときと同じく、チューナーを確保できない録画は、低い優先度のストリームに乗らずに終わる。
func TestStreamsReturnsOpenError(t *testing.T) {
	t.Parallel()

	tuner, s := newStreams(t, nil)
	timeshift := open(t, s, -1)
	tuner.mu.Lock()
	tuner.fail = tunerserver.ErrTunerUnavailable
	tuner.mu.Unlock()

	_, err := s.OpenServiceStream(t.Context(), 1, &tunerserver.StreamOptions{Decode: true, Priority: 2})
	require.ErrorIs(t, err, tunerserver.ErrTunerUnavailable)
	tuner.emit(100)
	assertBroadcast(t, readPackets(t, timeshift, 100), 0)
	assert.Equal(t, []int{-1}, tuner.openedPriorities())
}

// TestStreamsSlowSubscriber は、読むのが遅い受け手の扱いを確認する。上限の下の受け手がいれば、上限を超えた受け手を切る。
// 全員が上限を超えていれば、切らずに、読み進めるまで待つ。受け手が 1 つだけで待っている間に受け手が加わったら、待つのをやめる。
func TestStreamsSlowSubscriber(t *testing.T) {
	t.Parallel()

	const limit = 50 * ts.PacketSize
	opts := &streamshare.Options{SubscriberBufferSize: limit, SpliceTimeout: time.Minute, Tick: time.Hour, RetryInterval: time.Hour}

	t.Run("ほかの受け手が読み進めている", func(t *testing.T) {
		t.Parallel()

		tuner, s := newStreams(t, opts)
		slow := open(t, s, -1)
		fast := open(t, s, -1)
		got := make([]byte, 0, 500*ts.PacketSize)
		for range 50 {
			tuner.emit(10)
			got = append(got, readPackets(t, fast, 10)...)
		}
		assertBroadcast(t, got, 0)

		_, err := io.ReadAll(slow)
		require.ErrorIs(t, err, streamshare.ErrSubscriberTooSlow)
	})

	t.Run("全員が遅い", func(t *testing.T) {
		t.Parallel()

		// 流す量の 2 倍を上限の 2 倍が超えるようにし、受け手が読み進める順番によらず、切らないことだけを見る。
		tuner, s := newStreams(t, &streamshare.Options{SubscriberBufferSize: 16000 * ts.PacketSize, SpliceTimeout: time.Minute, Tick: time.Hour, RetryInterval: time.Hour})
		first := open(t, s, -1)
		second := open(t, s, -1)
		tuner.emit(20000)
		// 配信が受け手を待つ間に、上流のデータがたまるのを待つ。
		time.Sleep(20 * time.Millisecond)
		var wg sync.WaitGroup
		got := [2][]byte{}
		for i, sub := range []io.Reader{first, second} {
			wg.Go(func() {
				buf := make([]byte, 20000*ts.PacketSize)
				_, err := io.ReadFull(sub, buf)
				assert.NoError(t, err)
				got[i] = buf
			})
		}
		wg.Wait()
		assertBroadcast(t, got[0], 0)
		assertBroadcast(t, got[1], 0)
	})

	t.Run("待っている間に受け手が加わる", func(t *testing.T) {
		t.Parallel()

		tuner, s := newStreams(t, opts)
		slow := open(t, s, -1)
		tuner.emit(500)
		time.Sleep(20 * time.Millisecond)
		joined := open(t, s, -1)
		from := tuner.position()
		got := make([]byte, 0, 600*ts.PacketSize)
		// 加わった受け手が上流の最初の配信より先に加わっても、上限の下まで読み進めるだけ読む。
		for range 60 {
			tuner.emit(10)
			got = append(got, readPackets(t, joined, 10)...)
		}
		// 加わった受け手には、待っていた間に上流にたまった分から届く。
		require.NotEmpty(t, got)
		first := binary.BigEndian.Uint32(got[4:8])
		assert.LessOrEqual(t, first, from)
		_, err := io.ReadAll(slow)
		require.ErrorIs(t, err, streamshare.ErrSubscriberTooSlow)
	})
}

// TestStreamsKeepsUpstreamWhenOpenerLeaves は、上流を開かせた受け手が先に去っても、上流を開いたまま、残りの受け手に届け続けることを
// 確認する。上流は、受け手の context ではなく、分け合う上流の context で開く。録画を終えて録画の context が終わっても、
// タイムシフトのストリームを切らないためである。
func TestStreamsKeepsUpstreamWhenOpenerLeaves(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// first と second は、先に開く受け手と、後から開く受け手の優先度。先に去るのは、上流を開かせた受け手。
		first, second int
		// leaver は、先に去る受け手が first か (0) second か (1)。
		leaver int
	}{
		{name: "最初の受け手が去る", first: -1, second: -1, leaver: 0},
		{name: "優先度を上げた受け手が去る", first: -1, second: 2, leaver: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tuner, s := newStreams(t, nil)
			cancels := [2]context.CancelFunc{}
			subs := [2]io.ReadCloser{}
			for i, priority := range []int{tt.first, tt.second} {
				ctx, cancel := context.WithCancel(t.Context())
				t.Cleanup(cancel)
				cancels[i] = cancel
				sub, err := s.OpenServiceStream(ctx, 1, &tunerserver.StreamOptions{Decode: true, Priority: priority})
				require.NoError(t, err)
				t.Cleanup(func() { _ = sub.Close() })
				subs[i] = sub
			}
			stayer := subs[1-tt.leaver]
			got := make([]byte, 0, 600*ts.PacketSize)
			for range 10 {
				tuner.emit(10)
				got = append(got, readPackets(t, stayer, 10)...)
			}
			cancels[tt.leaver]()
			for range 50 {
				tuner.emit(10)
				got = append(got, readPackets(t, stayer, 10)...)
			}

			assertBroadcast(t, got, 0)
		})
	}
}

// TestStreamsAbandonsUnalignedSplice は、つなぎ目が SpliceTimeout のうちに見つからなければ、新しい上流へ移り、受け手に同じ放送の
// パケットを 2 度届けないことを確認する。穴はできうる。移る時点で、新しい上流から読み込んでいた分は破棄する。まだ読み込んでいない分
// (通信の途中の分) は見分けられないので、流した分を上流から読み込み終えてから次を流す。
func TestStreamsAbandonsUnalignedSplice(t *testing.T) {
	t.Parallel()

	tuner, s := newStreams(t, &streamshare.Options{SubscriberBufferSize: 0, SpliceTimeout: 30 * time.Millisecond, Tick: 5 * time.Millisecond, RetryInterval: time.Hour})
	tuner.mu.Lock()
	tuner.unaligned = true
	tuner.mu.Unlock()
	timeshift := open(t, s, -1)
	tuner.emit(50)
	got := readPackets(t, timeshift, 50)
	open(t, s, 2)
	for !tuner.stream(0).isClosed() {
		tuner.emit(10)
		require.Eventually(t, tuner.drained, time.Second, time.Millisecond)
	}
	// 移る時点までに新しい上流から読み込んだ分は破棄するので、読めるまで流し続ける。
	got = append(got, readWhile(t, timeshift, 100, func() { tuner.emit(10) })...)

	last := int64(-1)
	for offset := 0; offset < len(got); offset += ts.PacketSize {
		packet := got[offset : offset+ts.PacketSize]
		if packet[1] == 0x40 {
			continue
		}
		i := int64(binary.BigEndian.Uint32(packet[4:8]))
		require.Greater(t, i, last, "the packet %d was delivered twice", i)
		last = i
	}
}

// TestStreamsEndsWithUpstream は、上流が切れたら、すべての受け手に、受け取った分を読み終えた後で同じエラーを返し、
// 次に開くときは上流を開き直すことを確認する。
func TestStreamsEndsWithUpstream(t *testing.T) {
	t.Parallel()

	tuner, s := newStreams(t, nil)
	first := open(t, s, -1)
	second := open(t, s, -1)
	tuner.emit(30)
	cut := errors.New("cut")
	tuner.stream(0).cut(cut)

	for _, sub := range []io.Reader{first, second} {
		got, err := io.ReadAll(sub)
		require.ErrorIs(t, err, cut)
		assertBroadcast(t, got, 0)
	}

	open(t, s, -1)
	assert.Equal(t, []int{-1, -1}, tuner.openedPriorities())
}

// TestStreamsSurvivesPreviousEndingWhileSplicing は、前の上流が次のデータを届けるのを待っている間に新しい上流を開いたとき、前の上流が
// どう終わっても、受け手を切らずに新しい上流から届けることを確認する (#3282)。録画が開き直す間の穴を作らないためである。
func TestStreamsSurvivesPreviousEndingWhileSplicing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// spliceTimeout は、つなぎ目を探す長さ。
		spliceTimeout time.Duration
		// end は、新しい上流を開いた後の、前の上流の動き。
		end func(tuner *fakeTuner, previous *fakeStream)
	}{
		{name: "データを届けずに切れる", spliceTimeout: time.Minute, end: func(_ *fakeTuner, previous *fakeStream) {
			previous.cut(errors.New("cut"))
		}},
		{name: "データを届けないまま、つなぎ目を探す時間の上限を過ぎる", spliceTimeout: 20 * time.Millisecond, end: func(_ *fakeTuner, previous *fakeStream) {
			previous.stall()
		}},
		{name: "データを届けてから切れる", spliceTimeout: time.Minute, end: func(tuner *fakeTuner, previous *fakeStream) {
			tuner.emit(10)
			previous.cut(errors.New("cut"))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tuner, s := newStreams(t, &streamshare.Options{SubscriberBufferSize: 0, SpliceTimeout: tt.spliceTimeout, Tick: 5 * time.Millisecond, RetryInterval: time.Hour})
			timeshift := open(t, s, -1)
			tuner.emit(50)
			assertBroadcast(t, readPackets(t, timeshift, 50), 0)
			require.Eventually(t, tuner.stream(0).isWaiting, time.Second, time.Millisecond)

			recording := open(t, s, 2)
			tt.end(tuner, tuner.stream(0))
			require.Eventually(t, tuner.stream(0).isClosed, time.Second, time.Millisecond)

			for _, sub := range []io.Reader{timeshift, recording} {
				readWhile(t, sub, 100, func() { tuner.emit(10) })
			}
			assert.Equal(t, []int{-1, 2}, tuner.openedPriorities(), "the upstream was reopened")
			assert.False(t, tuner.stream(1).isClosed())
		})
	}
}

// TestStreamsOpensWhilePreviousEnds は、前の上流が切れるのと、より高い優先度の受け手が加わるのが、どの順に重なっても、加わった受け手が
// 途切れも重なりもなく読めることと、受け手が去れば上流をすべて閉じることを確認する (#3282)。
func TestStreamsOpensWhilePreviousEnds(t *testing.T) {
	t.Parallel()

	for range 300 {
		tuner, s := newStreams(t, nil)
		timeshift := open(t, s, -1)
		tuner.emit(10)
		readPackets(t, timeshift, 10)

		go tuner.stream(0).cut(errors.New("cut"))
		recording := open(t, s, 2)
		require.Eventually(t, tuner.stream(0).isClosed, time.Second, 10*time.Microsecond)
		tuner.emit(50)
		assertBroadcast(t, readPackets(t, recording, 50), 10)

		require.NoError(t, recording.Close())
		require.NoError(t, timeshift.Close())
		for i := range tuner.openedPriorities() {
			require.Eventually(t, tuner.stream(i).isClosed, time.Second, 10*time.Microsecond, "the stream %d was left open", i)
		}
	}
}

// TestStreamsClosesWhenLastLeaves は、最後の受け手が去ったら上流を閉じ、次に開くときは上流を開き直すことを確認する。
func TestStreamsClosesWhenLastLeaves(t *testing.T) {
	t.Parallel()

	tuner, s := newStreams(t, nil)
	first := open(t, s, 0)
	second := open(t, s, -1)
	require.NoError(t, first.Close())
	assert.False(t, tuner.stream(0).isClosed())
	require.NoError(t, second.Close())
	require.Eventually(t, tuner.stream(0).isClosed, time.Second, time.Millisecond)

	third := open(t, s, -1)
	tuner.emit(10)
	assertBroadcast(t, readPackets(t, third, 10), tuner.position()-10)
	assert.Equal(t, -1, tuner.openedPriorities()[len(tuner.openedPriorities())-1])
}

// TestStreamsClosesOnContextDone は、受け手の context が終わったら、その受け手を閉じることを確認する。
func TestStreamsClosesOnContextDone(t *testing.T) {
	t.Parallel()

	tuner, s := newStreams(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	stream, err := s.OpenServiceStream(ctx, 1, &tunerserver.StreamOptions{Decode: true, Priority: -1})
	require.NoError(t, err)
	cancel()
	_, err = stream.Read(make([]byte, ts.PacketSize))
	require.ErrorIs(t, err, context.Canceled)
	require.Eventually(t, tuner.stream(0).isClosed, time.Second, time.Millisecond)
}

// TestStreamsJoinsWhileSplicing は、つなぎ替えている途中でも、つなぎ替える先の優先度で足りる受け手は、待たずに加わることを確認する。
// 受け手が全員詰まって上流を読むのを待っている間は、つなぎ替えが進まないので、待たせると開けない。
func TestStreamsJoinsWhileSplicing(t *testing.T) {
	t.Parallel()

	tuner, s := newStreams(t, &streamshare.Options{
		SubscriberBufferSize: 50 * ts.PacketSize, SpliceTimeout: time.Hour, Tick: 5 * time.Millisecond, RetryInterval: time.Hour,
	})
	open(t, s, -1)
	tuner.emit(500)
	// 配信が受け手を待つまで待つ。
	time.Sleep(20 * time.Millisecond)
	open(t, s, 2)

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	sub, err := s.OpenServiceStream(ctx, 1, &tunerserver.StreamOptions{Decode: true, Priority: 2})
	require.NoError(t, err)
	t.Cleanup(func() { _ = sub.Close() })
	assert.Equal(t, []int{-1, 2}, tuner.openedPriorities())
}

// TestStreamsKeepsPreviousWhenSpliceFails は、新しい上流がつなぎ目の前に切れたら、前の上流を読み続け、優先度とチューナーの利用者の ID を
// 前の上流のものに戻すことを確認する。後から加わる受け手が、閉じた上流の ID を受け取らないためである。
func TestStreamsKeepsPreviousWhenSpliceFails(t *testing.T) {
	t.Parallel()

	tuner, s := newStreams(t, &streamshare.Options{
		SubscriberBufferSize: 0, SpliceTimeout: time.Hour, Tick: 5 * time.Millisecond, RetryInterval: time.Hour,
	})
	timeshift := open(t, s, -1)
	tuner.emit(50)
	got := readPackets(t, timeshift, 50)
	recording := open(t, s, 2)
	tuner.stream(1).cut(errors.New("cut"))
	// 録画の受け手は、新しい上流が切れても、前の上流から受け取り続ける。
	for range 20 {
		tuner.emit(10)
		got = append(got, readPackets(t, timeshift, 10)...)
		readPackets(t, recording, 10)
	}
	assertBroadcast(t, got, 0)

	// 放送は流れ続けるので、流しながら待つ。流れが止まると、読み込みのループが新しい上流の失敗に気づけない。
	require.Eventually(t, func() bool {
		tuner.emit(10)
		readPackets(t, timeshift, 10)
		readPackets(t, recording, 10)
		sub, err := s.OpenServiceStream(t.Context(), 1, &tunerserver.StreamOptions{Decode: true, Priority: -1})
		require.NoError(t, err)
		defer func() { _ = sub.Close() }()
		identified, ok := sub.(tunerserver.TunerUserIdentifier)

		return ok && identified.TunerUserID() == "user-0"
	}, time.Second, 5*time.Millisecond, "a new subscriber got the tuner user ID of the closed upstream")
	assert.False(t, tuner.stream(0).isClosed())
}

// priorityChange は、inPlaceTuner が受けた、開いているストリームの優先度の変更。
type priorityChange struct {
	userID   string
	priority int
}

// firstUser は、fakeTuner が最初に開いたストリームのチューナーの利用者の ID。
const firstUser = "user-0"

// inPlaceTuner は、開いているストリームの優先度を、開き直さずに変えられるチューナーサーバー (Mahiron、#2753)。
// fail を返すあいだは変えない。
type inPlaceTuner struct {
	*fakeTuner

	changeMu sync.Mutex
	changes  []priorityChange
	fail     error
	// applied は、優先度を変えた後、応答を返す前に呼ぶ。要求の ctx が終わっていれば、変えたのにエラーを返す。
	applied func()
	// stalled があれば、優先度を変えずに stalled を閉じ、要求が取りやめられるまで応答を返さない。
	stalled chan struct{}
}

var _ tunerserver.PriorityChanger = new(inPlaceTuner)

func (f *inPlaceTuner) ChangeStreamPriority(ctx context.Context, tunerUserID string, priority int) error {
	if f.stalled != nil {
		close(f.stalled)
		<-ctx.Done()

		return ctx.Err()
	}
	f.changeMu.Lock()
	defer f.changeMu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.changes = append(f.changes, priorityChange{userID: tunerUserID, priority: priority})
	if applied := f.applied; applied != nil {
		f.applied = nil
		applied()
	}

	return ctx.Err()
}

func (f *inPlaceTuner) changed() []priorityChange {
	f.changeMu.Lock()
	defer f.changeMu.Unlock()

	return append([]priorityChange{}, f.changes...)
}

func newInPlaceStreams(t *testing.T, fail error) (*inPlaceTuner, *streamshare.Streams) {
	t.Helper()

	tuner := &inPlaceTuner{
		fakeTuner: &fakeTuner{Client: nil, mu: sync.Mutex{}, next: 0, opened: []*fakeStream{}, fail: nil, unaligned: false, count: 0},
		changeMu:  sync.Mutex{}, changes: []priorityChange{}, fail: fail, applied: nil, stalled: nil,
	}
	o := streamshare.Options{SubscriberBufferSize: 0, SpliceTimeout: time.Minute, Tick: 5 * time.Millisecond, RetryInterval: 5 * time.Millisecond}

	return tuner, streamshare.New(tuner, clock.Real{}, slog.New(slog.DiscardHandler), &o)
}

// TestStreamsChangesPriorityInPlace は、チューナーサーバーが開いているストリームの優先度を変えられれば、高い優先度の受け手が来たときも、
// 去ったときも、上流を開き直さずに優先度を変え、受け手に途切れも重なりもなく届けることを確認する (#2753)。
func TestStreamsChangesPriorityInPlace(t *testing.T) {
	t.Parallel()

	tuner, s := newInPlaceStreams(t, nil)
	timeshift := open(t, s, -1)
	tuner.emit(50)
	got := readPackets(t, timeshift, 50)

	recording := open(t, s, 2)
	assert.Equal(t, []priorityChange{{userID: firstUser, priority: 2}}, tuner.changed())
	tuner.emit(50)
	got = append(got, readPackets(t, timeshift, 50)...)
	assertBroadcast(t, readPackets(t, recording, 50), 50)

	require.NoError(t, recording.Close())
	require.Eventually(t, func() bool { return len(tuner.changed()) == 2 }, 5*time.Second, time.Millisecond)
	assert.Equal(t, []priorityChange{{userID: firstUser, priority: 2}, {userID: firstUser, priority: -1}}, tuner.changed())
	tuner.emit(100)
	got = append(got, readPackets(t, timeshift, 100)...)

	assertBroadcast(t, got, 0)
	assert.Equal(t, []int{-1}, tuner.openedPriorities(), "reopened the upstream")
	assert.False(t, tuner.stream(0).isClosed())
}

// TestStreamsRestoresPriorityAfterReceiverLeaves は、上流の優先度を上げている途中で、上げさせた受け手が去っても、見張りが優先度を
// 残った受け手の優先度に戻すことを確認する。戻さないと、タイムシフトなどが、録画の優先度でチューナーを使い続ける。
func TestStreamsRestoresPriorityAfterReceiverLeaves(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// raise は、受け手を加えるか変えるかして、優先度を 2 に上げる。上げている途中で、受け手が去るか、要求が取りやめられる。
		raise func(t *testing.T, tuner *inPlaceTuner, s *streamshare.Streams)
	}{
		{
			name: "a receiver leaves while it joins",
			raise: func(t *testing.T, tuner *inPlaceTuner, s *streamshare.Streams) {
				t.Helper()
				ctx, cancel := context.WithCancel(t.Context())
				tuner.applied = cancel
				_, err := s.OpenServiceStream(ctx, 1, &tunerserver.StreamOptions{Decode: true, Priority: 2})
				require.ErrorIs(t, err, context.Canceled)
			},
		},
		{
			name: "a receiver leaves while it raises its priority",
			raise: func(t *testing.T, tuner *inPlaceTuner, s *streamshare.Streams) {
				t.Helper()
				stream := open(t, s, -1)
				prioritizer, ok := stream.(tunerserver.StreamPrioritizer)
				require.True(t, ok)
				tuner.applied = func() { _ = stream.Close() }
				require.Error(t, prioritizer.SetPriority(t.Context(), 2))
			},
		},
		{
			name: "the request to raise the priority is cancelled",
			raise: func(t *testing.T, tuner *inPlaceTuner, s *streamshare.Streams) {
				t.Helper()
				stream := open(t, s, -1)
				prioritizer, ok := stream.(tunerserver.StreamPrioritizer)
				require.True(t, ok)
				ctx, cancel := context.WithCancel(t.Context())
				tuner.applied = cancel
				require.NoError(t, prioritizer.SetPriority(ctx, 2))
				require.NoError(t, stream.Close())
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tuner, s := newInPlaceStreams(t, nil)
			timeshift := open(t, s, -1)

			tt.raise(t, tuner, s)
			require.EventuallyWithT(t, func(c *assert.CollectT) {
				assert.Equal(c, []priorityChange{{userID: firstUser, priority: 2}, {userID: firstUser, priority: -1}}, tuner.changed())
			}, 2*time.Second, time.Millisecond)
			tuner.emit(50)
			assertBroadcast(t, readPackets(t, timeshift, 50), 0)
			assert.Equal(t, []int{-1}, tuner.openedPriorities(), "reopened the upstream")
		})
	}
}

// TestStreamsSkipsPriorityChangeForCancelledReceiver は、既に去った受け手のためには、上流の優先度を上げないことを確認する。
func TestStreamsSkipsPriorityChangeForCancelledReceiver(t *testing.T) {
	t.Parallel()

	tuner, s := newInPlaceStreams(t, nil)
	stream := open(t, s, -1)
	prioritizer, ok := stream.(tunerserver.StreamPrioritizer)
	require.True(t, ok)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	require.Error(t, prioritizer.SetPriority(ctx, 2))
	assert.Empty(t, tuner.changed())
}

// TestStreamsCancelsPriorityChangeOnShutdown は、優先度を変える要求の応答がないまま受け手が全員去ったら、要求を取りやめることを
// 確認する。取りやめないと、要求が時間切れになるまで、同じサービスのストリームを開けない。
func TestStreamsCancelsPriorityChangeOnShutdown(t *testing.T) {
	t.Parallel()

	tuner, s := newInPlaceStreams(t, nil)
	stream := open(t, s, -1)
	prioritizer, ok := stream.(tunerserver.StreamPrioritizer)
	require.True(t, ok)
	requested := make(chan struct{})
	tuner.stalled = requested

	raised := make(chan error, 1)
	go func() { raised <- prioritizer.SetPriority(t.Context(), 2) }()
	<-requested
	require.NoError(t, stream.Close())

	select {
	case err := <-raised:
		require.Error(t, err)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the request to change the priority was not cancelled")
	}
	open(t, s, 0)
	assert.Equal(t, []int{-1, 0}, tuner.openedPriorities())
}

// TestStreamsFallsBackWhenPriorityChangeFails は、上流の優先度を開き直さずに変えられなければ、今までどおり、新しい優先度で上流を
// もう 1 本開いてつなぎ替えることを確認する (#2753)。
func TestStreamsFallsBackWhenPriorityChangeFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		fail error
	}{
		{name: "API を持たない", fail: tunerserver.ErrPriorityChangeUnsupported},
		{name: "チューナーサーバーが失敗する", fail: errors.New("500")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tuner, s := newInPlaceStreams(t, tt.fail)
			timeshift := open(t, s, -1)
			tuner.emit(50)
			got := readPackets(t, timeshift, 50)

			recording := open(t, s, 2)
			assert.Equal(t, []int{-1, 2}, tuner.openedPriorities())
			for !tuner.stream(0).isClosed() {
				tuner.emit(10)
				got = append(got, readPackets(t, timeshift, 10)...)
				readPackets(t, recording, 10)
			}
			tuner.emit(50)
			got = append(got, readPackets(t, timeshift, 50)...)

			assertBroadcast(t, got, 0)
			assert.Empty(t, tuner.changed())
		})
	}
}

// TestSubscriberSetPriority は、受け手の優先度を、開き直さずに変えられることを確認する (#2753)。上げるときは上流の優先度も変え、
// 下げるときは、ほかに高い受け手がいなければ、見張りが上流の優先度を下げる。チューナーサーバーが変えられなければ、上げられない。
func TestSubscriberSetPriority(t *testing.T) {
	t.Parallel()

	t.Run("開き直さずに上げ下げする", func(t *testing.T) {
		t.Parallel()

		tuner, s := newInPlaceStreams(t, nil)
		stream := open(t, s, -1)
		prioritizer, ok := stream.(tunerserver.StreamPrioritizer)
		require.True(t, ok)

		require.NoError(t, prioritizer.SetPriority(t.Context(), 0))
		assert.Equal(t, []priorityChange{{userID: firstUser, priority: 0}}, tuner.changed())

		require.NoError(t, prioritizer.SetPriority(t.Context(), -1))
		require.Eventually(t, func() bool { return len(tuner.changed()) == 2 }, 5*time.Second, time.Millisecond)
		assert.Equal(t, priorityChange{userID: firstUser, priority: -1}, tuner.changed()[1])
		tuner.emit(100)
		assertBroadcast(t, readPackets(t, stream, 100), 0)
		assert.Equal(t, []int{-1}, tuner.openedPriorities())
	})

	t.Run("ほかの受け手の優先度で足りれば、上流は変えない", func(t *testing.T) {
		t.Parallel()

		tuner, s := newInPlaceStreams(t, nil)
		stream := open(t, s, -1)
		open(t, s, 0)
		require.Eventually(t, func() bool { return len(tuner.changed()) == 1 }, 5*time.Second, time.Millisecond)
		prioritizer, ok := stream.(tunerserver.StreamPrioritizer)
		require.True(t, ok)

		require.NoError(t, prioritizer.SetPriority(t.Context(), 0))
		time.Sleep(50 * time.Millisecond)
		assert.Equal(t, []priorityChange{{userID: firstUser, priority: 0}}, tuner.changed())
	})

	t.Run("チューナーサーバーが変えられなければ上げない", func(t *testing.T) {
		t.Parallel()

		tuner, s := newInPlaceStreams(t, tunerserver.ErrPriorityChangeUnsupported)
		stream := open(t, s, -1)
		prioritizer, ok := stream.(tunerserver.StreamPrioritizer)
		require.True(t, ok)

		require.ErrorIs(t, prioritizer.SetPriority(t.Context(), 0), tunerserver.ErrPriorityChangeUnsupported)
		time.Sleep(50 * time.Millisecond)
		assert.Equal(t, []int{-1}, tuner.openedPriorities(), "the upstream was reopened for a priority that was not taken")
	})

	t.Run("閉じた受け手は変えられない", func(t *testing.T) {
		t.Parallel()

		_, s := newInPlaceStreams(t, nil)
		stream := open(t, s, -1)
		require.NoError(t, stream.Close())
		prioritizer, ok := stream.(tunerserver.StreamPrioritizer)
		require.True(t, ok)

		require.ErrorIs(t, prioritizer.SetPriority(t.Context(), 0), tunerserver.ErrPriorityChangeUnsupported)
	})
}
