package timeshift_test

import (
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
	"github.com/SlashNephy/kotatsu/internal/usecase/streamshare"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
)

const packetSize = 188

// livePacket は、放送の i 番目のパケットを返す。10 個に 1 つは PAT で、continuity_counter は patCC にする。
// diverged なら、内容を変える。つなぎ目が見つからないストリームを作るのに使う。
func livePacket(i uint32, patCC byte, diverged bool) []byte {
	packet := make([]byte, packetSize)
	packet[0] = 0x47
	if i%10 == 0 {
		// 区切りの始まりにしないので、録る側は PAT として読まない。
		packet[1], packet[2], packet[3] = 0x00, 0x00, 0x10|patCC&0x0f
	} else {
		packet[1], packet[2], packet[3] = 0x01, 0x00, 0x10|byte(i&0x0f)
	}
	binary.BigEndian.PutUint32(packet[4:], i)
	if diverged {
		packet[8] = 0xff
	}

	return packet
}

// liveTuner は、同じチャンネルのストリームに、同じ放送を流すモックのチューナーサーバー。
// 本物と同じく、PAT はストリームごとに作り直すので、continuity_counter だけがストリームによって違う。
// diverge なら、2 本目からのストリームの内容を変える。
type liveTuner struct {
	diverge bool

	mu      sync.Mutex
	streams []*liveStream
	opts    []tunerserver.StreamOptions
}

var _ recording.StreamOpener = new(liveTuner)

type liveStream struct {
	r        *io.PipeReader
	w        *io.PipeWriter
	pat      byte
	diverged bool
	closed   atomic.Bool
}

func (s *liveStream) Read(p []byte) (int, error) { return s.r.Read(p) }

func (s *liveStream) Close() error {
	s.closed.Store(true)

	return s.r.Close()
}

func (l *liveTuner) OpenServiceStream(ctx context.Context, _ int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	r, w := io.Pipe()
	l.mu.Lock()
	defer l.mu.Unlock()
	stream := &liveStream{r: r, w: w, pat: byte(len(l.streams)&0x0f) * 5, diverged: l.diverge && len(l.streams) > 0, closed: atomic.Bool{}}
	l.streams = append(l.streams, stream)
	l.opts = append(l.opts, *opts)
	go func() {
		<-ctx.Done()
		_ = r.CloseWithError(ctx.Err())
	}()

	return stream, nil
}

func (l *liveTuner) openOptions() []tunerserver.StreamOptions {
	l.mu.Lock()
	defer l.mu.Unlock()

	return append([]tunerserver.StreamOptions{}, l.opts...)
}

func (l *liveTuner) stream(i int) *liveStream {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.streams[i]
}

// broadcast は、放送の from 番目から to 番目の手前までのパケットを、開いているストリームのすべてに流し、読まれるか閉じられるまで待つ。
func (l *liveTuner) broadcast(from, to uint32) {
	l.mu.Lock()
	streams := append([]*liveStream{}, l.streams...)
	l.mu.Unlock()
	var wg sync.WaitGroup
	for _, stream := range streams {
		if stream.closed.Load() {
			continue
		}
		data := []byte{}
		for i := from; i < to; i++ {
			data = append(data, livePacket(i, stream.pat, stream.diverged)...)
			if i%10 == 0 {
				stream.pat++
			}
		}
		wg.Go(func() {
			_, _ = stream.w.Write(data)
		})
	}
	wg.Wait()
}

// assertLiveTimeline は、data が、放送の初めからの途切れも重なりもない並びで、PAT の continuity_counter が続いていることを確認する。
func assertLiveTimeline(t *testing.T, data []byte) {
	t.Helper()

	require.Zero(t, len(data)%packetSize)
	var lastPAT byte
	var i uint32
	for offset := 0; offset < len(data); offset, i = offset+packetSize, i+1 {
		packet := data[offset : offset+packetSize]
		want := livePacket(i, packet[3]&0x0f, false)
		require.Equal(t, want, packet, "packet %d", i)
		if i%10 != 0 {
			continue
		}
		cc := packet[3] & 0x0f
		if i > 0 {
			require.Equal(t, (lastPAT+1)&0x0f, cc, "the continuity_counter of the PAT at packet %d", i)
		}
		lastPAT = cc
	}
}

// TestTimeshiftRecorderSplicesWhenPriorityChanges は、neko が割り振りの優先度を変えたら、新しい優先度でストリームをもう 1 つ開き、
// バッファに穴を開けずにつなぎ替えることを確認する (設計書 5.7、#2664)。チャンクを閉じず、前のストリームは閉じる。
func TestTimeshiftRecorderSplicesWhenPriorityChanges(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		from int32
		to   int32
	}{
		{name: "配信を流し終えるか、管理者がサービスを選ぶと、優先度を下げる", from: timeshift.WatchPriority, to: timeshift.Priority},
		{name: "配信をまた流し始めるか、管理者が外したサービスの視聴が続いていると、優先度を上げる", from: timeshift.Priority, to: timeshift.WatchPriority},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newRecorderEnv(t)
			tuner := &liveTuner{diverge: false, mu: sync.Mutex{}, streams: []*liveStream{}, opts: []tunerserver.StreamOptions{}}
			_, done := session(t, e.newRecorder(tuner), e.assignWithPriority(t, false, tt.from))
			require.Eventually(t, func() bool { return len(tuner.openOptions()) == 1 }, waitTimeout, time.Millisecond)
			tuner.broadcast(0, 100)

			e.setPriority(t, tt.to)

			require.Eventually(t, func() bool { return len(tuner.openOptions()) == 2 }, waitTimeout, time.Millisecond)
			assert.Equal(t, []tunerserver.StreamOptions{
				{Decode: true, Priority: int(tt.from)}, {Decode: true, Priority: int(tt.to)},
			}, tuner.openOptions())
			// 放送は流れ続けるので、前のストリームを閉じるまで流す。
			sent := uint32(100)
			require.Eventually(t, func() bool {
				tuner.broadcast(sent, sent+20)
				sent += 20

				return tuner.stream(0).closed.Load()
			}, waitTimeout, time.Millisecond, "the previous stream was not closed")
			tuner.broadcast(sent, sent+100)
			sent += 100

			got := chunks(t, e)
			require.Len(t, got, 1, "the chunk was closed")
			assert.Nil(t, got[0].endedAt)
			path := filepath.Join(e.dir, got[0].path)
			require.Eventually(t, func() bool {
				info, err := os.Stat(path)

				return err == nil && info.Size() == int64(sent)*packetSize
			}, waitTimeout, time.Millisecond)
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assertLiveTimeline(t, data)
			assert.Len(t, tuner.openOptions(), 2, "reopened the stream")
			select {
			case err := <-done:
				require.FailNow(t, "the session returned while streaming", "%v", err)
			default:
			}
		})
	}
}

// TestTimeshiftRecorderReopensWhenSpliceFails は、優先度を変えて開いたストリームへのつなぎ目が SpliceTimeout のうちに見つからなければ、
// チャンクを閉じ、新しい優先度で開き直すことを確認する (設計書 5.7、#2664)。
func TestTimeshiftRecorderReopensWhenSpliceFails(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	tuner := &liveTuner{diverge: true, mu: sync.Mutex{}, streams: []*liveStream{}, opts: []tunerserver.StreamOptions{}}
	session(t, e.newRecorder(tuner), e.assignWithPriority(t, false, timeshift.WatchPriority))
	require.Eventually(t, func() bool { return len(tuner.openOptions()) == 1 }, waitTimeout, time.Millisecond)
	tuner.broadcast(0, 100)
	e.setPriority(t, timeshift.Priority)
	require.Eventually(t, func() bool { return len(tuner.openOptions()) == 2 }, waitTimeout, time.Millisecond)
	tuner.broadcast(100, 200)
	time.Sleep(20 * testTick)
	require.Len(t, chunks(t, e), 1, "gave up splicing before the timeout")

	e.clk.Advance(timeshift.DefaultSpliceTimeout)

	require.Eventually(t, func() bool { return len(tuner.openOptions()) == 3 }, waitTimeout, time.Millisecond)
	assert.Equal(t, int(timeshift.Priority), tuner.openOptions()[2].Priority)
	assert.True(t, tuner.stream(0).closed.Load())
	assert.True(t, tuner.stream(1).closed.Load())
	tuner.broadcast(200, 250)
	require.Eventually(t, func() bool { return len(chunks(t, e)) == 2 }, waitTimeout, time.Millisecond)
	assert.NotNil(t, chunks(t, e)[0].endedAt)
}

// priorityObserver は、ストリームの優先度を開き直さずに変えたら、変えた後の優先度を applied に残す StreamOpener。
type priorityObserver struct {
	recording.StreamOpener

	applied atomic.Pointer[int]
}

var _ recording.StreamOpener = new(priorityObserver)

func (o *priorityObserver) OpenServiceStream(ctx context.Context, serviceID int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	stream, err := o.StreamOpener.OpenServiceStream(ctx, serviceID, opts)
	if err != nil {
		return nil, err
	}

	return &observedStream{ReadCloser: stream, observer: o}, nil
}

type observedStream struct {
	io.ReadCloser

	observer *priorityObserver
}

var _ tunerserver.StreamPrioritizer = new(observedStream)

func (s *observedStream) SetPriority(ctx context.Context, priority int) error {
	prioritizer, ok := s.ReadCloser.(tunerserver.StreamPrioritizer)
	if !ok {
		return tunerserver.ErrPriorityChangeUnsupported
	}
	if err := prioritizer.SetPriority(ctx, priority); err != nil {
		return err
	}
	s.observer.applied.Store(&priority)

	return nil
}

// TestTimeshiftRecorderSharesStreamWithRecording は、mikan と同じく、ストリームを分け合う仕組み (streamshare) を通して録るとき、
// 同じサービスの録画が加わって去り、その間にタイムシフトの優先度が変わっても、チャンクに途切れも重なりもなく録れることを確認する
// (設計書 5.7、#2664)。上流は、録画が加われば録画の優先度で、録画が去れば、そのときのタイムシフトの優先度で開き直す。
// 録画と分け合っている間にタイムシフトの優先度が変わっても、録画の優先度のほうが高いので、上流は開き直さない。
func TestTimeshiftRecorderSharesStreamWithRecording(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	tuner := &liveTuner{diverge: false, mu: sync.Mutex{}, streams: []*liveStream{}, opts: []tunerserver.StreamOptions{}}
	shared := e.shared(tuner)
	observer := &priorityObserver{StreamOpener: shared, applied: atomic.Pointer[int]{}}
	_, done := session(t, e.newRecorder(observer), e.assignWithPriority(t, false, timeshift.Priority))
	require.Eventually(t, func() bool { return len(tuner.openOptions()) == 1 }, waitTimeout, time.Millisecond)
	sent := uint32(0)
	// 放送は流れ続けるので、cond が満たされるまで流す。
	broadcastUntil := func(cond func() bool, msg string) {
		require.Eventually(t, func() bool {
			tuner.broadcast(sent, sent+20)
			sent += 20

			return cond()
		}, waitTimeout, time.Millisecond, msg)
	}
	broadcastUntil(func() bool { return sent >= 100 }, "")
	broadcastUntil(func() bool { return len(chunks(t, e)) == 1 }, "the chunk was not recorded")

	recordingCtx, stopRecording := context.WithCancel(t.Context())
	t.Cleanup(stopRecording)
	recordingStream, err := shared.OpenServiceStream(recordingCtx, grService(0), &tunerserver.StreamOptions{Decode: true, Priority: 2})
	require.NoError(t, err)
	var recorded []byte
	recordingDone := make(chan struct{})
	go func() {
		defer close(recordingDone)
		recorded, _ = io.ReadAll(recordingStream)
	}()
	broadcastUntil(func() bool { return tuner.stream(0).closed.Load() }, "the stream with the timeshift priority was not closed")

	e.setPriority(t, timeshift.WatchPriority)
	// 優先度の変更は、割り振りを DB から読み直してから伝わる。伝わる前に録画が去ると、上流は前の優先度で開き直す。
	broadcastUntil(func() bool {
		applied := observer.applied.Load()

		return applied != nil && *applied == int(timeshift.WatchPriority)
	}, "the timeshift did not apply the new priority")
	broadcastUntil(func() bool { return sent >= 2000 }, "")
	assert.Equal(t, []tunerserver.StreamOptions{{Decode: true, Priority: int(timeshift.Priority)}, {Decode: true, Priority: 2}},
		tuner.openOptions(), "reopened the shared stream while the recording had the higher priority")

	stopRecording()
	<-recordingDone
	broadcastUntil(func() bool { return len(tuner.openOptions()) == 3 && tuner.stream(1).closed.Load() },
		"the stream with the recording priority was not closed")
	assert.Equal(t, int(timeshift.WatchPriority), tuner.openOptions()[2].Priority)
	tuner.broadcast(sent, sent+100)
	sent += 100

	got := chunks(t, e)
	require.Len(t, got, 1, "the chunk was closed")
	path := filepath.Join(e.dir, got[0].path)
	require.Eventually(t, func() bool {
		info, err := os.Stat(path)

		return err == nil && info.Size() == int64(sent)*packetSize
	}, waitTimeout, time.Millisecond)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assertLiveTimeline(t, data)
	// 録画にも、加わった位置から途切れも重なりもなく届く。
	require.NotEmpty(t, recorded)
	first := binary.BigEndian.Uint32(recorded[4:8])
	for offset, i := 0, first; offset < len(recorded); offset, i = offset+packetSize, i+1 {
		require.Equal(t, i, binary.BigEndian.Uint32(recorded[offset+4:offset+8]), "the recording packet at %d", offset/packetSize)
	}
	select {
	case err := <-done:
		require.FailNow(t, "the session returned while streaming", "%v", err)
	default:
	}
}

// inPlaceClient は、開いているストリームの優先度を、開き直さずに変えられるチューナーサーバー (Mahiron、#2753)。
// ストリームには、開いた順に user-0、user-1 と、チューナーの利用者の ID を付ける。
type inPlaceClient struct {
	openerClient

	mu      sync.Mutex
	opened  int
	changes []string
}

var _ tunerserver.PriorityChanger = new(inPlaceClient)

// identifiedStream は、チューナーの利用者の ID を返すストリーム。
type identifiedStream struct {
	io.ReadCloser

	userID string
}

func (s *identifiedStream) TunerUserID() string { return s.userID }

func (c *inPlaceClient) OpenServiceStream(ctx context.Context, serviceID int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	stream, err := c.opener.OpenServiceStream(ctx, serviceID, opts)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	userID := "user-" + strconv.Itoa(c.opened)
	c.opened++

	return &identifiedStream{ReadCloser: stream, userID: userID}, nil
}

func (c *inPlaceClient) ChangeStreamPriority(_ context.Context, tunerUserID string, priority int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.changes = append(c.changes, tunerUserID+"="+strconv.Itoa(priority))

	return nil
}

func (c *inPlaceClient) changed() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return append([]string{}, c.changes...)
}

// TestTimeshiftRecorderChangesPriorityInPlace は、チューナーサーバーが開いているストリームの優先度を変えられれば、neko が割り振りの
// 優先度を変えたときに、ストリームを開き直さずに、その優先度を変えることを確認する (設計書 5.7、#2753)。チャンクを閉じず、録った TS は
// 途切れも重なりもない。
func TestTimeshiftRecorderChangesPriorityInPlace(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	tuner := &liveTuner{diverge: false, mu: sync.Mutex{}, streams: []*liveStream{}, opts: []tunerserver.StreamOptions{}}
	client := &inPlaceClient{Client: nil, opener: tuner, mu: sync.Mutex{}, opened: 0, changes: []string{}}
	shared := streamshare.New(client, e.clk, slog.New(slog.DiscardHandler), &streamshare.Options{
		SubscriberBufferSize: 0, SpliceTimeout: 0, Tick: testTick, RetryInterval: 0,
	})
	_, done := session(t, e.newRecorder(shared), e.assignWithPriority(t, false, timeshift.Priority))
	require.Eventually(t, func() bool { return len(tuner.openOptions()) == 1 }, waitTimeout, time.Millisecond)
	sent := uint32(0)
	tuner.broadcast(sent, sent+100)
	sent += 100

	e.setPriority(t, timeshift.WatchPriority)
	require.Eventually(t, func() bool { return len(client.changed()) == 1 }, waitTimeout, time.Millisecond)
	tuner.broadcast(sent, sent+100)
	sent += 100
	e.setPriority(t, timeshift.Priority)
	require.Eventually(t, func() bool { return len(client.changed()) == 2 }, waitTimeout, time.Millisecond)
	tuner.broadcast(sent, sent+100)
	sent += 100

	assert.Equal(t, []string{"user-0=" + strconv.Itoa(int(timeshift.WatchPriority)), "user-0=" + strconv.Itoa(int(timeshift.Priority))}, client.changed())
	assert.Equal(t, []tunerserver.StreamOptions{{Decode: true, Priority: int(timeshift.Priority)}}, tuner.openOptions(), "reopened the stream")
	// streamshare が上流を読んで受け手に渡すので、録る側がチャンクを作るのは、流し終えた後になりうる。
	require.Eventually(t, func() bool { return len(chunks(t, e)) > 0 }, waitTimeout, time.Millisecond)
	got := chunks(t, e)
	require.Len(t, got, 1, "the chunk was closed")
	assert.Nil(t, got[0].endedAt)
	path := filepath.Join(e.dir, got[0].path)
	require.Eventually(t, func() bool {
		info, err := os.Stat(path)

		return err == nil && info.Size() == int64(sent)*packetSize
	}, waitTimeout, time.Millisecond)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assertLiveTimeline(t, data)
	select {
	case err := <-done:
		require.FailNow(t, "the session returned while streaming", "%v", err)
	default:
	}
}
