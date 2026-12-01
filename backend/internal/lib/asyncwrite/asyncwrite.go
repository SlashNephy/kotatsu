// Package asyncwrite は、書き込みをメモリにバッファし、別のゴルーチンで書き込み先に書く (設計書 5.2)。
// ディスクが一時的に詰まっても、バッファに空きがある間は Write が待たないので、書く側はデータを読み続けられる。
package asyncwrite

import (
	"errors"
	"io"
	"sync"
)

// ErrClosed は、閉じた Writer に書いたこと。
var ErrClosed = errors.New("the writer is already closed")

var _ io.WriteCloser = new(Writer)

// Writer は、書き込みを chunkSize ごとのチャンクにまとめ、別のゴルーチンで w に書く。
// メモリにバッファするのは、まとめている途中のチャンクと、w に書くキューのチャンク (書き込んでいる最中のものを含む) で、
// 合わせて backlog を超えそうになると、Write は w への書き込みが進むまで待つ。
// w への書き込みが失敗したら、それより後の Write、Flush、Close はそのエラーを返し、残りのチャンクは書かない。
// Write と Flush と Buffered は、複数のゴルーチンから呼んでよい。
type Writer struct {
	mu   sync.Mutex
	cond *sync.Cond
	// current は、まとめている途中のチャンク。
	current []byte
	// queue は、w に書くのを待つチャンク。queued は、queue と書き込んでいる最中のチャンクのバイト数の合計。
	queue  [][]byte
	queued int
	closed bool
	// discard は、Abort で、キューのチャンクを書かずに破棄すること。
	discard bool
	err     error
	// free は、書き込み終えて使い回すチャンク。
	free [][]byte

	chunkSize int
	// limit は、キューのバイト数の上限。まとめている途中のチャンクの分を backlog から除いた量。
	limit int
	done  chan struct{}
}

// New は、w に書く Writer を返し、w に書くゴルーチンを始める。使い終えたら Close か Abort を呼ぶ。
// chunkSize は 1 以上にする。backlog は chunkSize の 2 倍以上にする。小さければ 2 倍にする。
func New(w io.Writer, chunkSize, backlog int) *Writer {
	if chunkSize < 1 {
		panic("asyncwrite: chunkSize must be positive")
	}
	writer := &Writer{
		mu: sync.Mutex{}, cond: nil, current: nil, queue: [][]byte{}, queued: 0, closed: false, discard: false, err: nil, free: [][]byte{},
		chunkSize: chunkSize, limit: max(backlog, 2*chunkSize) - chunkSize, done: make(chan struct{}),
	}
	writer.cond = sync.NewCond(&writer.mu)
	go writer.drain(w)

	return writer
}

// Write は、p をバッファする。バッファした量が backlog を超えそうなときだけ、w への書き込みが進むまで待つ。
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, ErrClosed
	}
	if w.err != nil {
		return 0, w.err
	}
	written := 0
	for len(p) > 0 {
		if w.current == nil {
			w.current = w.acquire()
		}
		n := min(len(p), w.chunkSize-len(w.current))
		w.current = append(w.current, p[:n]...)
		p = p[n:]
		written += n
		if len(w.current) == w.chunkSize {
			chunk := w.current
			w.current = nil
			w.enqueue(chunk)
			// 待っている間に Abort されたら、残りはバッファしない。
			if w.discard {
				return written, ErrClosed
			}
		}
	}

	return written, nil
}

// Flush は、まとめている途中のチャンクを、w に書くキューに入れる。w に書き終わるのは待たない。
// キューが一杯なら、空くまで待つ。それまでに w への書き込みが失敗していれば、そのエラーを返す。
func (w *Writer) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return ErrClosed
	}
	w.flushLocked()

	return w.err
}

// Buffered は、まとめている途中で、まだキューに入れていないバイト数を返す。
func (w *Writer) Buffered() int {
	w.mu.Lock()
	defer w.mu.Unlock()

	return len(w.current)
}

// Close は、バッファした分をすべて w に書き、w に書くゴルーチンを止める。w への書き込みが失敗していれば、そのエラーを返す。
func (w *Writer) Close() error {
	w.mu.Lock()
	if !w.closed {
		w.flushLocked()
		w.closed = true
		w.cond.Broadcast()
	}
	w.mu.Unlock()
	<-w.done

	return w.Err()
}

// Abort は、バッファした分を w に書かずに破棄し、w に書くゴルーチンを止める。書き込んでいる最中のチャンクは、書き終わるまで待つ。
func (w *Writer) Abort() {
	w.mu.Lock()
	w.closed = true
	w.discard = true
	w.current = nil
	for _, chunk := range w.queue {
		w.queued -= len(chunk)
	}
	w.queue = nil
	w.cond.Broadcast()
	w.mu.Unlock()
	<-w.done
}

// Err は、w への書き込みで起きた最初のエラーを返す。
func (w *Writer) Err() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.err
}

// drain は、キューのチャンクを順に w に書く。閉じてキューが空になったら終わる。
func (w *Writer) drain(dst io.Writer) {
	defer close(w.done)
	for {
		w.mu.Lock()
		for len(w.queue) == 0 && !w.closed {
			w.cond.Wait()
		}
		if len(w.queue) == 0 {
			w.mu.Unlock()

			return
		}
		chunk := w.queue[0]
		w.queue = w.queue[1:]
		skip := w.err != nil || w.discard
		w.mu.Unlock()

		var err error
		if !skip {
			_, err = dst.Write(chunk)
		}

		w.mu.Lock()
		if err != nil && w.err == nil {
			w.err = err
		}
		w.queued -= len(chunk)
		w.release(chunk)
		w.cond.Broadcast()
		w.mu.Unlock()
	}
}

// flushLocked は、まとめている途中のチャンクをキューに入れる。w.mu を持って呼ぶ。
// まとめている途中のチャンクは使い続け、入れたバイト数だけのコピーをキューに入れる。
// 1 秒ごとのフラッシュで、ほとんど空のチャンクがメモリを占めないようにするためである。
func (w *Writer) flushLocked() {
	if len(w.current) == 0 {
		return
	}
	partial := append(make([]byte, 0, len(w.current)), w.current...)
	w.current = w.current[:0]
	w.enqueue(partial)
}

// enqueue は、chunk をキューに入れる。キューのバイト数が上限を超えるなら、w への書き込みが進むまで待つ。w.mu を持って呼ぶ。
// キューが空なら、上限を超えていても入れる。
func (w *Writer) enqueue(chunk []byte) {
	for w.queued > 0 && w.queued+len(chunk) > w.limit && !w.discard {
		w.cond.Wait()
	}
	if w.discard {
		return
	}
	w.queue = append(w.queue, chunk)
	w.queued += len(chunk)
	w.cond.Broadcast()
}

// acquire は、使い回せるチャンクがあればそれを、なければ新しいチャンクを返す。w.mu を持って呼ぶ。
func (w *Writer) acquire() []byte {
	if n := len(w.free); n > 0 {
		chunk := w.free[n-1]
		w.free = w.free[:n-1]

		return chunk[:0]
	}

	return make([]byte, 0, w.chunkSize)
}

// release は、書き込み終えたチャンクを使い回しに回す。w.mu を持って呼ぶ。
// フラッシュで作った小さいチャンクは使い回さない。使い回すのは 2 つまでにし、ディスクが詰まった後に溜まった分は手放す。
func (w *Writer) release(chunk []byte) {
	if cap(chunk) == w.chunkSize && len(w.free) < 2 {
		w.free = append(w.free, chunk)
	}
}
