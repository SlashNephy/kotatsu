package streamshare

import (
	"context"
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
	queue  [][]byte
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
	_ tunerserver.StreamPrioritizer   = new(subscriber)
)

// SetPriority は、この受け手の優先度を、開き直さずに priority に変える (#2753)。上流をより高い優先度にする必要があり、チューナーサーバーが
// 開いているストリームの優先度を変えられなければ、tunerserver.ErrPriorityChangeUnsupported を返す。
func (r *subscriber) SetPriority(ctx context.Context, priority int) error {
	return r.streams.setPriority(ctx, r, priority)
}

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
				notify(r.sh.wake)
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
	r.mu.Unlock()
	r.streams.leave(r.sh, r)

	return nil
}

// push は、chunk をバッファする。閉じたか終わった受け手なら、false を返す。
func (r *subscriber) push(chunk []byte) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.err != nil {
		return false
	}
	r.queue = append(r.queue, chunk)
	r.queued += len(chunk)
	notify(r.signal)

	return true
}

// queuedBytes は、バッファしているバイト数を返す。
func (r *subscriber) queuedBytes() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.queued
}

// cut は、バッファした分を破棄して、ErrSubscriberTooSlow で終わらせる。
func (r *subscriber) cut() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queue, r.head, r.queued, r.err = nil, nil, 0, ErrSubscriberTooSlow
	notify(r.signal)
}

// end は、バッファした分を読み終えた後に err を返すようにする。
func (r *subscriber) end(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err == nil {
		r.err = err
	}
	notify(r.signal)
}

func notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
