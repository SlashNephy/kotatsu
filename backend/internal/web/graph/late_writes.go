package graph

import (
	"net/http"
	"sync"
)

// dropLateWrites は、next が返った後の応答への書き込みを破棄する。
// gqlgen は、subscription の接続を保つコメントを別の goroutine から書くので、応答を終えるのと同時に書くことがある。
// net/http は、終えた応答の書き込みのバッファを次の応答に使い回すので、破棄しないと、別の応答に混ざることがある。
func dropLateWrites(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		guarded := &lateWriteDropper{ResponseWriter: w, mu: sync.Mutex{}, finished: false}
		defer guarded.finish()
		next.ServeHTTP(guarded, r)
	})
}

// lateWriteDropper は、finish の後の書き込みを破棄する http.ResponseWriter。
type lateWriteDropper struct {
	http.ResponseWriter

	mu       sync.Mutex
	finished bool
}

var (
	_ http.ResponseWriter = new(lateWriteDropper)
	_ http.Flusher        = new(lateWriteDropper)
)

func (d *lateWriteDropper) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.finished {
		return 0, http.ErrHandlerTimeout
	}

	return d.ResponseWriter.Write(p)
}

func (d *lateWriteDropper) Flush() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.finished {
		return
	}
	// 流せない応答なら、書いたものは応答を終えるときに届く。
	_ = http.NewResponseController(d.ResponseWriter).Flush()
}

func (d *lateWriteDropper) finish() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.finished = true
}
