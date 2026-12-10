package streamshare

import (
	"io"
	"sync"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
)

// subscriber は、分け合うストリームの 1 つの受け手。受け取った TS をバッファして、Read で返す。
type subscriber struct {
	streams *Streams
	sh      *shared
	limit   int
	// userID は、受け手を加えたときの上流のチューナーの利用者の ID。
	userID string

	mu sync.Mutex
	// signal は、データが届いたか、終わったことを、待っている Read に通知する。
	signal chan struct{}
	// drained は、Read がバッファを上限の下まで読み進めたか、終わったことを、待っている配信に通知する。
	drained chan struct{}
	queue   [][]byte
	// head は、読みかけのチャンクの残り。
	head   []byte
	queued int
	// err は、バッファした分を読み終えた後に返すエラー。
	err    error
	closed bool
	// closeErr は、閉じた後の Read が返すエラー。
	closeErr error
	// stopWatch は、ctx が終わったら閉じるのをやめる。
	stopWatch func() bool
}

var (
	_ io.ReadCloser                   = new(subscriber)
	_ tunerserver.TunerUserIdentifier = new(subscriber)
)

// TunerUserID は、受け手を加えたときの上流のチューナーの利用者の ID を返す (#1467)。
func (r *subscriber) TunerUserID() string {
	return r.userID
}

// Read は、バッファした TS を読む。バッファした分がなければ、届くか終わるまで待つ。
func (r *subscriber) Read(p []byte) (int, error) {
	for {
		r.mu.Lock()
		if r.closed {
			err := r.closeErr
			r.mu.Unlock()

			return 0, err
		}
		if len(r.head) == 0 && len(r.queue) > 0 {
			r.head = r.queue[0]
			r.queue[0] = nil
			r.queue = r.queue[1:]
		}
		if len(r.head) > 0 {
			n := copy(p, r.head)
			r.head = r.head[n:]
			r.queued -= n
			if r.queued <= r.limit {
				notify(r.drained)
			}
			r.mu.Unlock()

			return n, nil
		}
		if r.err != nil {
			err := r.err
			r.mu.Unlock()

			return 0, err
		}
		r.mu.Unlock()
		<-r.signal
	}
}

// Close は、受け手から外れる。最後の受け手なら、上流を閉じる。何度呼んでもよい。
func (r *subscriber) Close() error {
	r.mu.Lock()
	stop := r.stopWatch
	r.mu.Unlock()
	stop()

	return r.closeWith(errSubscriberClosed)
}

// closeWith は、受け手から外れ、その後の Read に err を返させる。
func (r *subscriber) closeWith(err error) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()

		return nil
	}
	r.closed, r.closeErr = true, err
	r.queue, r.head, r.queued = nil, nil, 0
	notify(r.signal)
	notify(r.drained)
	r.mu.Unlock()
	r.streams.leave(r.sh, r)

	return nil
}

// push は、chunk をバッファする。cut が真で、上限を超えるなら、バッファした分を破棄して ErrSubscriberTooSlow で終わらせ、false を返す。
// cut が偽なら、上限を超えてもバッファする。配信する側が、読み進めるまで待つ (waitDrained)。
func (r *subscriber) push(chunk []byte, cut bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.err != nil {
		return false
	}
	if cut && r.queued+len(chunk) > r.limit {
		r.queue, r.head, r.queued, r.err = nil, nil, 0, ErrSubscriberTooSlow
		notify(r.signal)
		notify(r.drained)

		return false
	}
	r.queue = append(r.queue, chunk)
	r.queued += len(chunk)
	notify(r.signal)

	return true
}

// waitDrained は、バッファが上限を超えていれば、読み進めて上限の下になるか、終わるまで待つ。
func (r *subscriber) waitDrained() {
	for {
		r.mu.Lock()
		if r.closed || r.err != nil || r.queued <= r.limit {
			r.mu.Unlock()

			return
		}
		r.mu.Unlock()
		<-r.drained
	}
}

// end は、バッファした分を読み終えた後に err を返すようにする。
func (r *subscriber) end(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err == nil {
		r.err = err
	}
	notify(r.signal)
	notify(r.drained)
}

func notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
