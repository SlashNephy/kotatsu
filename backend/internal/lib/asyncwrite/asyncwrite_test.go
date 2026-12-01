package asyncwrite_test

import (
	"bytes"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/asyncwrite"
)

// gatedWriter は、open が閉じるまで Write を止める。Write に入ったら entered に送り、書いた内容を控える。
type gatedWriter struct {
	open    chan struct{}
	entered chan struct{}
	err     error

	mu  sync.Mutex
	buf bytes.Buffer
}

func newGatedWriter(opened bool, err error) *gatedWriter {
	w := &gatedWriter{open: make(chan struct{}), entered: make(chan struct{}, 1), err: err, mu: sync.Mutex{}, buf: bytes.Buffer{}}
	if opened {
		close(w.open)
	}

	return w
}

func (w *gatedWriter) Write(p []byte) (int, error) {
	select {
	case w.entered <- struct{}{}:
	default:
	}
	<-w.open
	if w.err != nil {
		return 0, w.err
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.buf.Write(p)
}

func (w *gatedWriter) written() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()

	return bytes.Clone(w.buf.Bytes())
}

// returnsWithin は、f が d のうちに返るかを返す。返らなければ、返るまで待つゴルーチンを残す。
func returnsWithin(f func(), d time.Duration) (<-chan struct{}, bool) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
		return done, true
	case <-time.After(d):
		return done, false
	}
}

func TestWriterWritesAllInOrder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		pieces []int
	}{
		{name: "チャンクより小さい書き込み", pieces: []int{1, 3, 2}},
		{name: "チャンクをまたぐ書き込み", pieces: []int{5, 7, 1, 30, 2}},
		{name: "チャンクちょうどの書き込み", pieces: []int{4, 4, 4}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dst := newGatedWriter(true, nil)
			w := asyncwrite.New(dst, 4, 16)
			want := []byte{}
			next := byte(0)
			for _, size := range tt.pieces {
				p := make([]byte, size)
				for i := range p {
					p[i] = next
					next++
				}
				n, err := w.Write(p)
				require.NoError(t, err)
				assert.Equal(t, size, n)
				want = append(want, p...)
			}
			require.NoError(t, w.Close())
			assert.Equal(t, want, dst.written())
		})
	}
}

// TestWriterDoesNotWaitForSlowDestination は、書き込み先が止まっていても、バッファに空きがある間は Write が待たず、
// 空きがなくなったら、書き込み先への書き込みが進むまで待つことを確認する。
func TestWriterDoesNotWaitForSlowDestination(t *testing.T) {
	t.Parallel()

	dst := newGatedWriter(false, nil)
	// チャンクは 4 バイト、バッファできるのは 16 バイト (まとめている途中、待つ 2 つ、書き込んでいる最中)。
	w := asyncwrite.New(dst, 4, 16)

	_, returned := returnsWithin(func() { _, _ = w.Write(make([]byte, 15)) }, time.Second)
	require.True(t, returned, "Write waited although the backlog had room")

	blocked, returned := returnsWithin(func() { _, _ = w.Write(make([]byte, 1)) }, 50*time.Millisecond)
	assert.False(t, returned, "Write returned although the backlog was full")

	close(dst.open)
	<-blocked
	require.NoError(t, w.Close())
	assert.Len(t, dst.written(), 16)
}

// TestWriterFlushesDoNotTakeUpBacklog は、書き込み先が止まっている間に何度フラッシュしても、
// バッファできる量がフラッシュした回数ではなく、バイト数で決まることを確認する。
// 録画は 1 秒ごとにフラッシュするので、回数で数えると、ディスクが詰まったときに早く待たされる。
func TestWriterFlushesDoNotTakeUpBacklog(t *testing.T) {
	t.Parallel()

	dst := newGatedWriter(false, nil)
	w := asyncwrite.New(dst, 4, 16)

	_, returned := returnsWithin(func() {
		for range 12 {
			_, _ = w.Write([]byte{1})
			_ = w.Flush()
		}
	}, time.Second)
	require.True(t, returned, "Write or Flush waited although the backlog had room")

	close(dst.open)
	require.NoError(t, w.Close())
	assert.Len(t, dst.written(), 12)
}

// TestWriterFlushDoesNotWait は、Flush が、まとめている途中の分を書き込むキューに入れ、書き込み終わるのを待たないことを確認する。
func TestWriterFlushDoesNotWait(t *testing.T) {
	t.Parallel()

	dst := newGatedWriter(false, nil)
	w := asyncwrite.New(dst, 4, 16)
	_, err := w.Write([]byte{1, 2})
	require.NoError(t, err)
	assert.Equal(t, 2, w.Buffered())

	_, returned := returnsWithin(func() { require.NoError(t, w.Flush()) }, time.Second)
	require.True(t, returned, "Flush waited for the destination")
	assert.Zero(t, w.Buffered())

	close(dst.open)
	require.NoError(t, w.Close())
	assert.Equal(t, []byte{1, 2}, dst.written())
}

func TestWriterReportsWriteError(t *testing.T) {
	t.Parallel()

	errDisk := errors.New("disk full")
	dst := newGatedWriter(true, errDisk)
	w := asyncwrite.New(dst, 4, 16)
	_, err := w.Write(make([]byte, 6))
	require.NoError(t, err)

	require.ErrorIs(t, w.Close(), errDisk)
	_, err = w.Write([]byte{1})
	require.ErrorIs(t, err, asyncwrite.ErrClosed)
}

// TestWriterRejectsWritesAfterError は、書き込み先への書き込みに失敗したら、閉じる前でも、その後の Write と Flush がエラーを返すことを確認する。
func TestWriterRejectsWritesAfterError(t *testing.T) {
	t.Parallel()

	errDisk := errors.New("disk full")
	dst := newGatedWriter(true, errDisk)
	w := asyncwrite.New(dst, 4, 16)
	_, err := w.Write(make([]byte, 4))
	require.NoError(t, err)
	require.Eventually(t, func() bool { return w.Err() != nil }, time.Second, time.Millisecond)

	_, err = w.Write([]byte{1})
	require.ErrorIs(t, err, errDisk)
	require.ErrorIs(t, w.Flush(), errDisk)
	require.ErrorIs(t, w.Close(), errDisk)
}

// TestWriterAbortDiscards は、Abort が、書き込みを待つ分を書かずに破棄することを確認する。
func TestWriterAbortDiscards(t *testing.T) {
	t.Parallel()

	dst := newGatedWriter(false, nil)
	w := asyncwrite.New(dst, 4, 16)
	_, err := w.Write([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9})
	require.NoError(t, err)
	// 最初のチャンクを書き込み始めるまで待つ。書き込み始める前に破棄すると、どこまで書くかが決まらない。
	<-dst.entered

	aborted, returned := returnsWithin(w.Abort, 50*time.Millisecond)
	assert.False(t, returned, "Abort returned while a chunk was being written")
	close(dst.open)
	<-aborted

	assert.Equal(t, []byte{1, 2, 3, 4}, dst.written())
	_, err = w.Write([]byte{1})
	require.ErrorIs(t, err, asyncwrite.ErrClosed)
}

// TestWriterAbortWhileWriteWaits は、Write がバッファの空きを待っている間に Abort したら、Write が ErrClosed を返して戻ることを確認する。
func TestWriterAbortWhileWriteWaits(t *testing.T) {
	t.Parallel()

	dst := newGatedWriter(false, nil)
	w := asyncwrite.New(dst, 4, 16)
	_, err := w.Write(make([]byte, 15))
	require.NoError(t, err)

	var writeErr error
	blocked, returned := returnsWithin(func() { _, writeErr = w.Write(make([]byte, 5)) }, 50*time.Millisecond)
	require.False(t, returned, "Write returned although the backlog was full")

	aborted, _ := returnsWithin(w.Abort, 0)
	<-blocked
	require.ErrorIs(t, writeErr, asyncwrite.ErrClosed)
	close(dst.open)
	<-aborted
	assert.Equal(t, make([]byte, 4), dst.written())
}

// TestWriterCloseAndAbortTwice は、Close と Abort を、どの順でも何度呼んでも、止まらずに戻ることを確認する。
func TestWriterCloseAndAbortTwice(t *testing.T) {
	t.Parallel()

	closeWriter := func(w *asyncwrite.Writer) { _ = w.Close() }
	abortWriter := func(w *asyncwrite.Writer) { w.Abort() }
	tests := []struct {
		name  string
		calls []func(*asyncwrite.Writer)
	}{
		{name: "Close を 2 回", calls: []func(*asyncwrite.Writer){closeWriter, closeWriter}},
		{name: "Abort を 2 回", calls: []func(*asyncwrite.Writer){abortWriter, abortWriter}},
		{name: "Close の後に Abort", calls: []func(*asyncwrite.Writer){closeWriter, abortWriter}},
		{name: "Abort の後に Close", calls: []func(*asyncwrite.Writer){abortWriter, closeWriter}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			w := asyncwrite.New(newGatedWriter(true, nil), 4, 16)
			_, err := w.Write([]byte{1})
			require.NoError(t, err)
			_, returned := returnsWithin(func() {
				for _, call := range tt.calls {
					call(w)
				}
			}, time.Second)
			assert.True(t, returned)
		})
	}
}
