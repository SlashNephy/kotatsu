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

var _ io.Writer = new(Writer)

// Writer は、書き込みを chunkSize ごとのチャンクにまとめ、別のゴルーチンで w に書く。
// メモリにバッファするのは、まとめている途中のチャンクと、書き込みを待つチャンクと、書き込んでいる最中のチャンクで、
// 合わせて backlog を超えそうになると、Write は w への書き込みが進むまで待つ。
// w への書き込みが失敗したら、それより後の Write、Flush、Close はそのエラーを返し、残りのチャンクは書かない。
// Write と Flush と Buffered は、複数のゴルーチンから呼んでよい。
type Writer struct {
	mu      sync.Mutex
	current []byte
	closed  bool

	chunkSize int
	chunks    chan []byte
	// free は、書き込み終えて使い回すチャンク。使うチャンクの数は決まっているので、作り直す回数を減らせる。
	free chan []byte
	done chan struct{}

	errMu   sync.Mutex
	err     error
	discard bool
}

// New は、w に書く Writer を返し、w に書くゴルーチンを始める。使い終えたら Close か Abort を呼ぶ。
// backlog は chunkSize の 3 倍以上にする。小さければ 3 倍にする。
func New(w io.Writer, chunkSize, backlog int) *Writer {
	// まとめている途中と、書き込んでいる最中の 2 つを除いた分を、待つチャンクの数にする。
	queued := max(backlog/chunkSize-2, 1)
	writer := &Writer{
		mu: sync.Mutex{}, current: nil, closed: false,
		chunkSize: chunkSize, chunks: make(chan []byte, queued), free: make(chan []byte, queued+2),
		done: make(chan struct{}), errMu: sync.Mutex{}, err: nil, discard: false,
	}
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
	if err := w.Err(); err != nil {
		return 0, err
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
			w.handOff()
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
	if len(w.current) > 0 {
		w.handOff()
	}

	return w.Err()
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
	if w.closed {
		w.mu.Unlock()
		<-w.done

		return w.Err()
	}
	if len(w.current) > 0 {
		w.handOff()
	}
	w.closed = true
	close(w.chunks)
	w.mu.Unlock()
	<-w.done

	return w.Err()
}

// Abort は、バッファした分を w に書かずに破棄し、w に書くゴルーチンを止める。書き込んでいる最中のチャンクは、書き終わるまで待つ。
func (w *Writer) Abort() {
	w.errMu.Lock()
	w.discard = true
	w.errMu.Unlock()
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		w.current = nil
		close(w.chunks)
	}
	w.mu.Unlock()
	<-w.done
}

// Err は、w への書き込みで起きた最初のエラーを返す。
func (w *Writer) Err() error {
	w.errMu.Lock()
	defer w.errMu.Unlock()

	return w.err
}

// drain は、待っているチャンクを順に w に書く。chunks が閉じたら終わる。
func (w *Writer) drain(dst io.Writer) {
	defer close(w.done)
	for chunk := range w.chunks {
		if w.writable() {
			if _, err := dst.Write(chunk); err != nil {
				w.fail(err)
			}
		}
		w.release(chunk)
	}
}

// handOff は、まとめている途中のチャンクを、w に書くキューに入れる。w.mu を持って呼ぶ。
func (w *Writer) handOff() {
	w.chunks <- w.current
	w.current = nil
}

func (w *Writer) writable() bool {
	w.errMu.Lock()
	defer w.errMu.Unlock()

	return w.err == nil && !w.discard
}

func (w *Writer) fail(err error) {
	w.errMu.Lock()
	defer w.errMu.Unlock()
	if w.err == nil {
		w.err = err
	}
}

// acquire は、使い回せるチャンクがあればそれを、なければ新しいチャンクを返す。
func (w *Writer) acquire() []byte {
	select {
	case chunk := <-w.free:
		return chunk[:0]
	default:
		return make([]byte, 0, w.chunkSize)
	}
}

// release は、書き込み終えたチャンクを使い回しに回す。使い回すチャンクのキューが一杯なら、そのチャンクは使わない。
func (w *Writer) release(chunk []byte) {
	select {
	case w.free <- chunk:
	default:
	}
}
