package mirakurun

import (
	"io"
	"sync/atomic"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
)

// DefaultStreamIdleTimeout は、放送のストリームのデータが届かないまま待つ時間の上限 (#537)。
// 放送のストリームには、PAT などが 1 秒に何度も入るので、これだけ届かなければ止まったとみなす。
const DefaultStreamIdleTimeout = 10 * time.Second

// DefaultStreamOpenTimeout は、ストリームを開くときに、応答の先頭を待つ時間の上限 (#412)。
// チューナーサーバーは、チューナーの空きを待つ間、応答を返さないことがある。待ち続けると、予定の終わりを過ぎても録画を抜けない。
const DefaultStreamOpenTimeout = 30 * time.Second

// idleReader は、Read で待つ間にデータが timeout の間届かなければ、ストリームを閉じる。
// 読む側が書き込み先で詰まって Read を呼ばない間は見張らない。届いたデータを待っているとはみなさないため (#2720)。
// 閉じると、止まっている Read も抜け、tunerserver.ErrStreamStalled を返す。録画は、ほかの切断と同じく開き直す (設計書 5.2)。
type idleReader struct {
	body    io.ReadCloser
	timeout time.Duration
	timer   *time.Timer
	stalled atomic.Bool
	// release は、閉じたときに、ストリームの要求の context を手放す。
	release func()
}

var _ io.ReadCloser = new(idleReader)

func newIdleReader(body io.ReadCloser, timeout time.Duration, release func()) *idleReader {
	r := &idleReader{body: body, timeout: timeout, timer: nil, stalled: atomic.Bool{}, release: release}
	r.timer = time.AfterFunc(timeout, func() {
		r.stalled.Store(true)
		_ = body.Close()
	})
	r.timer.Stop()

	return r
}

func (r *idleReader) Read(p []byte) (int, error) {
	if !r.stalled.Load() {
		r.timer.Reset(r.timeout)
	}
	n, err := r.body.Read(p)
	// 読めたか、読み終えたか、ほかの理由で切れたら、次に Read を呼ぶまで見張るのをやめる。閉じるのが遅れても、止まったことにしない。
	r.timer.Stop()
	if err != nil && r.stalled.Load() {
		return n, tunerserver.ErrStreamStalled
	}

	return n, err
}

func (r *idleReader) Close() error {
	r.timer.Stop()
	defer r.release()

	return r.body.Close()
}
