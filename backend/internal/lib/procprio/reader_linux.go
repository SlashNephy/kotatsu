package procprio

import (
	"io"
	"runtime"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// idleReaderLinger は、読む OS スレッドを、次の Read を待って残す時間。過ぎたらスレッドを終える。
const idleReaderLinger = time.Minute

// readRequest は、読む OS スレッドに頼む Read。
type readRequest struct {
	p    []byte
	done chan<- readResult
}

type readResult struct {
	n   int
	err error
}

// idleReader は、r の Read を、I/O の優先度を idle のクラスにした専用の OS スレッドで行う。
// ページキャッシュにない分をディスクから読む I/O は、読んだスレッドの優先度で並ぶので、録画の書き込みが先にディスクを使える。
type idleReader struct {
	r  io.Reader
	mu sync.Mutex
	// requests は、読む OS スレッドへの頼み。スレッドが終わっていれば nil。
	requests chan readRequest
	results  chan readResult
}

// lowerReader は、r の Read を、I/O の優先度を idle のクラスにした OS スレッドで行う io.Reader を返す。
func lowerReader(r io.Reader) io.Reader {
	return &idleReader{r: r, mu: sync.Mutex{}, requests: nil, results: make(chan readResult, 1)}
}

func (ir *idleReader) Read(p []byte) (int, error) {
	ir.mu.Lock()
	defer ir.mu.Unlock()
	if ir.requests == nil {
		ir.requests = make(chan readRequest)
		go ir.serve(ir.requests)
	}
	ir.requests <- readRequest{p: p, done: ir.results}
	result := <-ir.results
	// 読み終えたか、読めなくなったら、スレッドを待たせずに終える。続けて Read されたら、また始める。
	if result.err != nil {
		close(ir.requests)
		ir.requests = nil
	}

	return result.n, result.err
}

// serve は、OS スレッドを固定して I/O の優先度を idle のクラスにし、requests の Read を行う。
// requests が閉じるか、頼みが idleReaderLinger のあいだ来なければ終わる。スレッドを固定したまま終わるので、Go のランタイムはそのスレッドをほかのゴルーチンに使わず、
// 下げた優先度がほかのゴルーチンに移ることはない。優先度を下げられなくても、読むのはやめない。
func (ir *idleReader) serve(requests chan readRequest) {
	runtime.LockOSThread()
	// 下げられなくても、普段の優先度で読む。
	_ = setIdleIOPriority(unix.Gettid())
	timer := time.NewTimer(idleReaderLinger)
	defer timer.Stop()
	for {
		select {
		case req, ok := <-requests:
			if !ok {
				return
			}
			n, err := ir.r.Read(req.p)
			req.done <- readResult{n: n, err: err}
			timer.Reset(idleReaderLinger)
		case <-timer.C:
			// Read の途中 (mu を持って頼みを送ろうとしている) なら、その頼みを受けてから考え直す。
			if !ir.mu.TryLock() {
				timer.Reset(idleReaderLinger)

				continue
			}
			if ir.requests == requests {
				ir.requests = nil
			}
			ir.mu.Unlock()

			return
		}
	}
}
