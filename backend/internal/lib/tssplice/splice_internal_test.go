package tssplice

import (
	"encoding/binary"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// timelinePacket は、放送の i 番目のパケットを返す。10 個に 1 つは PAT で、continuity_counter は patCC にする。
// チューナーサーバーは、ストリームごとに PAT を作り直すので、ストリームによって continuity_counter だけが違う。
// ほかは、どのストリームでも同じ内容にする。
func timelinePacket(i uint32, patCC byte) []byte {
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

// timelineStream は、放送の from 番目から to 番目の手前までのパケットを返すストリームを作る。
// PAT の continuity_counter は、放送の初めに patBase だったものとして数える。
func timelineStream(from, to uint32, patBase byte) []byte {
	data := []byte{}
	for i := from; i < to; i++ {
		data = append(data, timelinePacket(i, patBase+byte(i/10&0x0f))...)
	}

	return data
}

// pipeStream は、テストが書いた分だけ読めるストリーム。
type pipeStream struct {
	*io.PipeReader

	w      *io.PipeWriter
	closed atomic.Bool
}

func newPipeStream() *pipeStream {
	r, w := io.Pipe()

	return &pipeStream{PipeReader: r, w: w, closed: atomic.Bool{}}
}

func (p *pipeStream) Close() error {
	p.closed.Store(true)

	return p.PipeReader.Close()
}

// readPacketsFrom は、Splicer から n 個のパケットを読む。
func readPacketsFrom(t *testing.T, s *Splicer, n uint32) []byte {
	t.Helper()

	got := make([]byte, int(n)*ts.PacketSize)
	_, err := io.ReadFull(s, got)
	require.NoError(t, err)

	return got
}

// assertTimeline は、data が、放送の from 番目からの途切れも重なりもない並びで、PAT の continuity_counter が続いていることを確認する。
func assertTimeline(t *testing.T, data []byte, from uint32) {
	t.Helper()

	require.Zero(t, len(data)%ts.PacketSize)
	var lastPAT byte
	seenPAT := false
	i := from
	for offset := 0; offset < len(data); offset += ts.PacketSize {
		packet := data[offset : offset+ts.PacketSize]
		require.Equal(t, normalizePacket(timelinePacket(i, 0)), normalizePacket(packet), "packet %d", i)
		if packetPID(packet) == patPID {
			cc := packet[3] & 0x0f
			if seenPAT {
				require.Equal(t, (lastPAT+1)&0x0f, cc, "the continuity_counter of the PAT at packet %d", i)
			}
			lastPAT, seenPAT = cc, true
		}
		i++
	}
}

// waitBuffered は、つなぎ目を探しているストリームが、n バイトをバッファに読み込むまで待つ。
func waitBuffered(t *testing.T, s *Splicer, n int) {
	t.Helper()

	require.Eventually(t, func() bool {
		s.mu.Lock()
		next := s.next
		s.mu.Unlock()
		next.mu.Lock()
		defer next.mu.Unlock()

		return len(next.data) >= n
	}, time.Second, time.Millisecond)
}

// TestSplicerSplicesWithoutGap は、優先度を変えて開いたストリームへ、途切れも重なりもなくつなぎ替え、前のストリームを閉じることを確認する (#2664)。
// 新しいストリームが流し始めた位置まで、前のストリームがまだ書いていないときと、もう書き終えているときの両方がある。
func TestSplicerSplicesWithoutGap(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// written は、新しいストリームを開くまでに、前のストリームが書いた放送のパケットの数。
		written uint32
		// nextFrom は、新しいストリームが流し始める放送のパケットの番号。
		nextFrom uint32
	}{
		{name: "前のストリームが、新しいストリームの流し始めより手前にいる", written: 100, nextFrom: 150},
		{name: "前のストリームが、新しいストリームの流し始めより先にいる", written: 100, nextFrom: 40},
		{name: "前のストリームが、新しいストリームの流し始めにいる", written: 100, nextFrom: 100},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			const end = 400
			previous, next := newPipeStream(), newPipeStream()
			s := New(previous, nil)
			t.Cleanup(func() { _ = s.Close() })
			go func() {
				_, _ = previous.w.Write(timelineStream(0, tt.written, 3))
			}()
			got := readPacketsFrom(t, s, tt.written)

			s.Offer(next)
			go func() {
				_, _ = next.w.Write(timelineStream(tt.nextFrom, end, 11))
			}()
			// 新しいストリームをバッファに読み込み終えてから、前のストリームの続きを流す。
			waitBuffered(t, s, int(end-tt.nextFrom)*ts.PacketSize)
			go func() {
				// 前のストリームは、閉じられるまで続きを流す。
				_, _ = previous.w.Write(timelineStream(tt.written, end, 3))
			}()
			got = append(got, readPacketsFrom(t, s, end-tt.written)...)

			assertTimeline(t, got, 0)
			assert.False(t, s.Pending())
			_, err := previous.w.Write([]byte{0})
			require.ErrorIs(t, err, io.ErrClosedPipe, "the previous stream was not closed")
		})
	}
}

// TestSplicerFallsBack は、つなぎ目を見つけられないときの扱いを確認する (#2664)。
// 新しいストリームが切れたら、ErrFailed を返し、録る側に開き直させる。
// 前のストリームが先に切れたら、新しいストリームの初めから読み続ける。
func TestSplicerFallsBack(t *testing.T) {
	t.Parallel()

	t.Run("新しいストリームが切れる", func(t *testing.T) {
		t.Parallel()

		previous, next := newPipeStream(), newPipeStream()
		s := New(previous, nil)
		t.Cleanup(func() { _ = s.Close() })
		go func() {
			_, _ = previous.w.Write(timelineStream(0, 100, 0))
		}()
		readPacketsFrom(t, s, 100)
		s.Offer(next)
		require.NoError(t, next.w.CloseWithError(errors.New("cut")))
		require.Eventually(t, func() bool { return s.next.failed() != nil }, time.Second, time.Millisecond)
		go func() {
			_, _ = previous.w.Write(timelineStream(100, 200, 0))
		}()
		buf := make([]byte, 400*ts.PacketSize)
		var err error
		for err == nil {
			_, err = s.Read(buf)
		}
		require.ErrorIs(t, err, ErrFailed)
	})

	t.Run("前のストリームが先に切れる", func(t *testing.T) {
		t.Parallel()

		previous, next := newPipeStream(), newPipeStream()
		s := New(previous, nil)
		t.Cleanup(func() { _ = s.Close() })
		go func() {
			_, _ = previous.w.Write(timelineStream(0, 50, 0))
		}()
		readPacketsFrom(t, s, 50)
		s.Offer(next)
		require.NoError(t, previous.w.CloseWithError(io.EOF))
		go func() {
			_, _ = next.w.Write(timelineStream(60, 100, 7))
		}()
		got := readPacketsFrom(t, s, 40)
		assertTimeline(t, got, 60)
		assert.False(t, s.Pending())
	})
}

// TestSplicerDoesNotSpliceAfterClose は、つなぎ目を探している間に閉じたら、新しいストリームへ移らず、
// バッファに読み込んだ分を返さないことを確認する (#2664)。見張りは、タイムアウト、担当の行の削除、停止のときに閉じる。
// 移ると、つなぎ目を探していた間のバッファが、閉じるチャンクの末尾に書かれる。
func TestSplicerDoesNotSpliceAfterClose(t *testing.T) {
	t.Parallel()

	for range 200 {
		previous, next := newPipeStream(), newPipeStream()
		s := New(previous, nil)
		go func() {
			_, _ = previous.w.Write(timelineStream(0, 100, 0))
		}()
		readPacketsFrom(t, s, 100)
		s.Offer(next)
		go func() {
			_, _ = next.w.Write(timelineStream(200, 400, 0))
		}()
		waitBuffered(t, s, 200*ts.PacketSize)

		// 見張りと同じく、読み込みのループが前のストリームを待っている間に、別の goroutine から閉じる。
		go func() { _ = s.Close() }()

		buf := make([]byte, 400*ts.PacketSize)
		total := 0
		var err error
		for err == nil {
			var n int
			n, err = s.Read(buf)
			total += n
		}
		require.Zero(t, total, "returned the buffer of the stream reopened with the new priority after closing")
	}
}

// TestSplicerKeepsCurrentOnFailure は、OnFailure を渡したとき、新しいストリームがつなぎ目の前に切れたら、前のストリームを読み続け、
// OnFailure に理由を渡すことを確認する (#2664)。分け合うストリームは、受け手を切らずに、後で開き直す。
func TestSplicerKeepsCurrentOnFailure(t *testing.T) {
	t.Parallel()

	previous, next := newPipeStream(), newPipeStream()
	failed := make(chan error, 1)
	s := New(previous, &Options{OnFailure: func(err error) { failed <- err }})
	t.Cleanup(func() { _ = s.Close() })
	go func() {
		_, _ = previous.w.Write(timelineStream(0, 100, 0))
	}()
	got := readPacketsFrom(t, s, 100)
	s.Offer(next)
	cut := errors.New("cut")
	require.NoError(t, next.w.CloseWithError(cut))
	require.Eventually(t, func() bool { return s.next.failed() != nil }, time.Second, time.Millisecond)
	go func() {
		_, _ = previous.w.Write(timelineStream(100, 300, 0))
	}()
	got = append(got, readPacketsFrom(t, s, 200)...)

	assertTimeline(t, got, 0)
	require.ErrorIs(t, <-failed, cut)
	assert.False(t, s.Pending())
}

// TestSplicerAbandon は、Abandon でつなぎ目を探すのをやめたら、前のストリームを閉じ、新しいストリームのうち、その後に届いた分から
// 読むことを確認する (#2664)。つなぎ目を探していた間のバッファは、前のストリームが書いた分と重なりうるので書かない。
func TestSplicerAbandon(t *testing.T) {
	t.Parallel()

	previous, next := newPipeStream(), newPipeStream()
	s := New(previous, nil)
	t.Cleanup(func() { _ = s.Close() })
	go func() {
		_, _ = previous.w.Write(timelineStream(0, 50, 0))
	}()
	readPacketsFrom(t, s, 50)
	s.Offer(next)
	go func() {
		// つなぎ目のない、離れた放送の位置から流す。
		_, _ = next.w.Write(timelineStream(500, 600, 4))
	}()
	waitBuffered(t, s, 100*ts.PacketSize)
	s.Abandon()
	// 前のストリームが切れたのを読み込みのループが見て移るまでに届いた分は破棄するので、移った後も流し続ける。
	done := make(chan []byte, 1)
	go func() {
		buf := make([]byte, 100*ts.PacketSize)
		if _, err := io.ReadFull(s, buf); err != nil {
			buf = nil
		}
		done <- buf
	}()
	var got []byte
	for i := uint32(600); ; i += 10 {
		_, _ = next.w.Write(timelineStream(i, i+10, 4))
		select {
		case got = <-done:
		default:
			continue
		}

		break
	}
	require.NotNil(t, got, "failed to read after abandoning")

	// 最初の PAT でないパケットの番号から、最初のパケットの番号を求める。PAT には放送の番号の 10 分の 1 を入れている。
	var first uint32
	for k := range len(got) / ts.PacketSize {
		packet := got[k*ts.PacketSize : (k+1)*ts.PacketSize]
		if packetPID(packet) != patPID {
			first = binary.BigEndian.Uint32(packet[4:8]) - uint32(k)

			break
		}
	}
	assert.GreaterOrEqual(t, first, uint32(600), "returned the buffer read before abandoning")
	assertTimeline(t, got, first)
	assert.False(t, s.Pending())
	_, err := previous.w.Write([]byte{0})
	require.ErrorIs(t, err, io.ErrClosedPipe, "the previous stream was not closed")
}

// awaitedStream は、読み込みのループが Read を呼んだことを通知する pipeStream。Read を呼んだ後に Offer が来る順序を作るのに使う。
type awaitedStream struct {
	*pipeStream

	reading chan struct{}
}

func newAwaitedStream() *awaitedStream {
	return &awaitedStream{pipeStream: newPipeStream(), reading: make(chan struct{}, 1)}
}

func (a *awaitedStream) Read(p []byte) (int, error) {
	select {
	case a.reading <- struct{}{}:
	default:
	}

	return a.pipeStream.Read(p)
}

// lastReadStream は、data をエラーと一緒に 1 回で返すストリーム。io.Reader は、最後のデータと一緒にエラーを返してよい。
type lastReadStream struct {
	data []byte
	err  error
}

func (l *lastReadStream) Read(p []byte) (int, error) {
	n := copy(p, l.data)
	l.data = l.data[n:]

	return n, l.err
}

func (l *lastReadStream) Close() error { return nil }

// readResult は、別の goroutine で読んだ結果。
type readResult struct {
	data []byte
	err  error
}

// readAsync は、別の goroutine で n 個のパケットを読む。
func readAsync(s *Splicer, n uint32) <-chan readResult {
	done := make(chan readResult, 1)
	go func() {
		buf := make([]byte, int(n)*ts.PacketSize)
		read, err := io.ReadFull(s, buf)
		done <- readResult{data: buf[:read], err: err}
	}()

	return done
}

// waitResult は、readAsync の結果を待つ。
func waitResult(t *testing.T, done <-chan readResult) readResult {
	t.Helper()

	select {
	case result := <-done:
		return result
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the read did not return")

		return readResult{data: nil, err: nil}
	}
}

// requireClosed は、ストリームが閉じられるまで待つ。
func requireClosed(t *testing.T, stream *pipeStream, name string) {
	t.Helper()

	require.Eventually(t, stream.closed.Load, time.Second, time.Millisecond, "%s was not closed", name)
}

// TestSplicerTakesOverStreamOfferedWhileReading は、前のストリームを読んで待っている間に渡されたストリームへ、前のストリームが次のデータを
// 届けずに切れても移ることを確認する (#3282)。
func TestSplicerTakesOverStreamOfferedWhileReading(t *testing.T) {
	t.Parallel()

	t.Run("前のストリームが切れる", func(t *testing.T) {
		t.Parallel()

		previous, next := newAwaitedStream(), newPipeStream()
		s := New(previous, nil)
		t.Cleanup(func() { _ = s.Close() })
		go func() { _, _ = previous.w.Write(timelineStream(0, 50, 3)) }()
		got := readPacketsFrom(t, s, 50)
		<-previous.reading
		done := readAsync(s, 50)
		<-previous.reading

		s.Offer(next)
		require.NoError(t, previous.w.CloseWithError(errors.New("cut")))
		go func() { _, _ = next.w.Write(timelineStream(50, 100, 11)) }()

		result := waitResult(t, done)
		require.NoError(t, result.err)
		assertTimeline(t, append(got, result.data...), 0)
		assert.False(t, s.Pending())
		requireClosed(t, previous.pipeStream, "the previous stream")
	})

	t.Run("つなぎ目を探すのをやめる", func(t *testing.T) {
		t.Parallel()

		previous, next := newAwaitedStream(), newPipeStream()
		s := New(previous, nil)
		t.Cleanup(func() { _ = s.Close() })
		done := readAsync(s, 10)
		<-previous.reading

		s.Offer(next)
		go func() { _, _ = next.w.Write(timelineStream(0, 50, 0)) }()
		waitBuffered(t, s, 50*ts.PacketSize)
		s.Abandon()
		require.Eventually(t, func() bool { return !s.Pending() }, time.Second, time.Millisecond)
		go func() { _, _ = next.w.Write(timelineStream(50, 60, 0)) }()

		result := waitResult(t, done)
		require.NoError(t, result.err)
		// やめるまでに受け取った分は、前のストリームが書いた分と重なりうるので書かない。
		assertTimeline(t, result.data, 50)
		requireClosed(t, previous.pipeStream, "the previous stream")
	})

	t.Run("前のストリームが、最後のデータと一緒にエラーを返す", func(t *testing.T) {
		t.Parallel()

		next := newPipeStream()
		s := New(&lastReadStream{data: timelineStream(0, 50, 3), err: errors.New("cut")}, nil)
		t.Cleanup(func() { _ = s.Close() })
		got := readPacketsFrom(t, s, 50)

		s.Offer(next)
		go func() { _, _ = next.w.Write(timelineStream(50, 100, 11)) }()

		assertTimeline(t, append(got, readPacketsFrom(t, s, 50)...), 0)
		assert.False(t, s.Pending())
	})
}

// TestSplicerEndsWhenOfferedStreamIsUnusable は、前のストリームを読んで待っている間に渡されたストリームへ移れないときは、エラーを返して
// 終わり、渡されたストリームを閉じることを確認する (#3282)。
func TestSplicerEndsWhenOfferedStreamIsUnusable(t *testing.T) {
	t.Parallel()

	cut, nextCut := errors.New("cut"), errors.New("next cut")

	t.Run("どちらのストリームも切れる", func(t *testing.T) {
		t.Parallel()

		previous, next := newAwaitedStream(), newPipeStream()
		failed := make(chan error, 2)
		s := New(previous, &Options{OnFailure: func(err error) { failed <- err }})
		t.Cleanup(func() { _ = s.Close() })
		done := readAsync(s, 1)
		<-previous.reading
		s.Offer(next)
		require.NoError(t, next.w.CloseWithError(nextCut))
		require.Eventually(t, func() bool { return s.next.failed() != nil }, time.Second, time.Millisecond)
		require.NoError(t, previous.w.CloseWithError(cut))

		result := waitResult(t, done)
		require.ErrorIs(t, result.err, cut)
		assert.Empty(t, result.data)
		require.Len(t, failed, 1, "OnFailure must be called once")
		require.ErrorIs(t, <-failed, nextCut)
		assert.False(t, s.Pending())
		requireClosed(t, next, "the offered stream")
	})

	t.Run("OnFailure がなく、どちらのストリームも切れる", func(t *testing.T) {
		t.Parallel()

		previous, next := newAwaitedStream(), newPipeStream()
		s := New(previous, nil)
		done := readAsync(s, 1)
		<-previous.reading
		s.Offer(next)
		require.NoError(t, next.w.CloseWithError(nextCut))
		require.Eventually(t, func() bool { return s.next.failed() != nil }, time.Second, time.Millisecond)
		require.NoError(t, previous.w.CloseWithError(cut))

		// 録る側が、つなぎ替えの失敗とみなして、間隔を空けずに開き直さないよう、前のストリームのエラーだけを返す。
		err := waitResult(t, done).err
		require.ErrorIs(t, err, cut)
		require.NotErrorIs(t, err, ErrFailed)
		require.NoError(t, s.Close())
		requireClosed(t, next, "the offered stream")
	})

	t.Run("見張りが閉じる", func(t *testing.T) {
		t.Parallel()

		for range 200 {
			previous, next := newAwaitedStream(), newPipeStream()
			s := New(previous, nil)
			done := readAsync(s, 1)
			<-previous.reading
			s.Offer(next)
			go func() { _, _ = next.w.Write(timelineStream(0, 50, 0)) }()
			waitBuffered(t, s, 50*ts.PacketSize)
			require.NoError(t, s.Close())

			result := waitResult(t, done)
			require.Error(t, result.err)
			require.Empty(t, result.data, "returned the buffer of the offered stream after closing")
			requireClosed(t, previous.pipeStream, "the previous stream")
			requireClosed(t, next, "the offered stream")
		}
	})
}

// TestSplicerSurvivesRepeatedCuts は、渡したストリームへ移るたびに、また次のストリームを渡して前のストリームを切っても、同じパケットを
// 2 度返さず、欠かさず、渡したストリームをすべて閉じることを確認する (#3282)。Offer と切断は、読み込みのループの進み具合と揃えない。
func TestSplicerSurvivesRepeatedCuts(t *testing.T) {
	t.Parallel()

	const (
		cuts    = 200
		packets = 40
	)
	streams := make([]*pipeStream, 0, cuts+1)
	streams = append(streams, newPipeStream())
	s := New(streams[0], nil)
	done := readAsync(s, (cuts+1)*packets)
	for i := range uint32(cuts + 1) {
		current := streams[i]
		written := make(chan error, 1)
		go func() {
			_, err := current.w.Write(timelineStream(i*packets, (i+1)*packets, byte(i&0x0f)))
			written <- err
		}()
		select {
		case err := <-written:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			require.FailNow(t, "the stream was not read", "stream %d", i)
		}
		if i == cuts {
			break
		}
		// 前の切断でつなぎ替え終えるまでは、次のストリームを渡せない。
		require.Eventually(t, func() bool { return !s.Pending() }, time.Second, 10*time.Microsecond)
		next := newPipeStream()
		streams = append(streams, next)
		s.Offer(next)
		require.NoError(t, current.w.CloseWithError(errors.New("cut")))
	}

	result := waitResult(t, done)
	require.NoError(t, result.err)
	assertTimeline(t, result.data, 0)
	require.NoError(t, s.Close())
	for _, stream := range streams {
		requireClosed(t, stream, "a stream")
	}
}
