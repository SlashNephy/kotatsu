// Package httpserver は、各ロールのプロセスが持つ HTTP サーバーを扱う。
package httpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// ShutdownTimeout は、終了のシグナルを受けてから、処理中のリクエストを待つ時間の上限。
	// Kubernetes の terminationGracePeriodSeconds の既定 (30 秒) より短くする。
	ShutdownTimeout = 20 * time.Second
	// readHeaderTimeout は、リクエストのヘッダーを読み終えるまでの上限。遅いクライアントに接続を占有させない。
	// 本文の読み書きには上限を設けない。録画やライブの TS は何時間も流し続けるからである。
	readHeaderTimeout = 10 * time.Second
	// stopWriteGrace は、停止を始めてから、StopOnShutdown で包んだハンドラーが返るのを待つ時間の上限。
	stopWriteGrace = time.Second
	// idleTimeout は、keep-alive の接続を、次のリクエストを待って開けておく時間の上限。
	idleTimeout = 2 * time.Minute
)

// shutdownKey は、停止を始めたら閉じるチャネルを、リクエストの context に入れるキー。
type shutdownKey struct{}

// expiredDeadline は、必ず過ぎている期限を返す。書き込みの期限にすると、止まっている書き込みがすぐに失敗する。
func expiredDeadline() time.Time {
	return time.Unix(1, 0)
}

// StopOnShutdown は、サーバーが停止を始めたら、リクエストの context を取りやめ、書き込みも打ち切るミドルウェアを返す。
// ライブ視聴や録画の配信のような、終わらないストリームを包む。包まないリクエストは、停止の間も終わるまで待つ。
//
// 取りやめたら、まずハンドラーが返るのを待ち、応答をきれいに終える (chunked の終わりを書く)。プレイヤーは、切れたのではなく
// 流し終えたと分かるので、受け取った分を再生し続けながら、つなぎ直せる (#1083)。stopWriteGrace のうちに返らなければ
// (クライアントが読まずに書き込みが止まっているなど)、書き込みを打ち切って抜けさせる。
func StopOnShutdown(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		shutdown, ok := r.Context().Value(shutdownKey{}).(<-chan struct{})
		if !ok {
			next.ServeHTTP(w, r)

			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		controller := http.NewResponseController(w)
		returned := make(chan struct{})
		watched := make(chan struct{})
		// 応答を触るのは、この関数が返るまでにする。見張りが終わるのを待ってから返す。
		defer func() {
			close(returned)
			cancel()
			<-watched
		}()
		go func() {
			defer close(watched)
			select {
			case <-ctx.Done():
				return
			case <-shutdown:
				cancel()
			}
			timer := time.NewTimer(stopWriteGrace)
			defer timer.Stop()
			select {
			case <-returned:
			case <-timer.C:
				_ = controller.SetWriteDeadline(expiredDeadline())
			}
		}()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// StopEventStreamsOnShutdown は、SSE (Accept: text/event-stream) のリクエストだけを StopOnShutdown で包む。
// GraphQL のように、同じエンドポイントで、すぐ終わるリクエストと終わらない購読を受けるときに使う。
func StopEventStreamsOnShutdown(next http.Handler) http.Handler {
	stoppable := StopOnShutdown(next)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream") {
			stoppable.ServeHTTP(w, r)

			return
		}
		next.ServeHTTP(w, r)
	})
}

// Server は、停止の間も処理中のリクエストを待つ HTTP サーバー。NewServer で作り、Serve を 1 度だけ呼ぶ。
type Server struct {
	http   *http.Server
	logger *slog.Logger
	// startShutdown は、停止を始めたことを、StopOnShutdown で包んだハンドラーに伝える。
	startShutdown func()
	shutdown      <-chan struct{}
}

// NewServer は、handler を公開する Server を返す。
func NewServer(logger *slog.Logger, handler http.Handler) *Server {
	shutdown := make(chan struct{})
	startShutdown := sync.OnceFunc(func() { close(shutdown) })
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	server.RegisterOnShutdown(startShutdown)

	return &Server{http: server, logger: logger, startShutdown: startShutdown, shutdown: shutdown}
}

// DisableKeepAlives は、次のリクエストを待っている接続を閉じ、これから返す応答でも接続を使い回させない。
// 流している応答は切らず、新しい接続も受け付ける。止める前に視聴者につなぎ直してもらうときに呼ぶ。呼ばないと、ブラウザが
// 開けたままの接続を使い回し、つなぎ直しても、止まるサーバーにまたつながる。
func (s *Server) DisableKeepAlives() {
	s.http.SetKeepAlivesEnabled(false)
}

// Serve は ln で handler を公開し、ctx が終わったら処理中のリクエストを待ってから止まる。
// ctx が終わって正常に止まったときは nil を返す。
// 終わらないストリームは、StopOnShutdown で包んでおけば、停止を始めたときに打ち切り、待たない。
func Serve(ctx context.Context, logger *slog.Logger, ln net.Listener, handler http.Handler) error {
	return NewServer(logger, handler).Serve(ctx, ln)
}

// Serve は、関数の Serve と同じく、ln で公開し、ctx が終わったら処理中のリクエストを待ってから止まる。
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	defer s.startShutdown()
	server, logger := s.http, s.logger
	server.BaseContext = func(net.Listener) context.Context {
		// リクエストの context をシグナルで打ち切らず、Shutdown が処理中のリクエストを待てるようにする。
		return context.WithValue(context.WithoutCancel(ctx), shutdownKey{}, s.shutdown)
	}

	logger.InfoContext(ctx, "http server started", slog.String("addr", ln.Addr().String()))

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(ln)
	}()

	select {
	case err := <-serveErr:
		return fmt.Errorf("http server on %s stopped: %w", ln.Addr(), err)
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ShutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		// 待ちきれなかった接続を残さないよう、強制的に閉じる。
		_ = server.Close()

		return fmt.Errorf("failed to shut down the http server on %s gracefully: %w", ln.Addr(), err)
	}
	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("http server on %s stopped: %w", ln.Addr(), err)
	}

	logger.InfoContext(ctx, "http server stopped", slog.String("addr", ln.Addr().String()))

	return nil
}

// Listen は addr で TCP の待ち受けを始める。
// ロールを起動する前に待ち受けを始めておき、ポートが使えなければ起動を止められるようにする。
func Listen(ctx context.Context, addr string) (net.Listener, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("failed to listen on %s: %w", addr, err)
	}

	return ln, nil
}

// RevocationInterval は、StopWhenRevoked が、配信を続けてよいかを確認し直す間隔。
const RevocationInterval = 30 * time.Second

// StopWhenRevoked は、next で配信している間、interval ごとに allowed を呼び、false を返したら、
// リクエストの context を取りやめ、書き込みも打ち切って配信を終わらせる (#1755)。
// 外部プレイヤーや IPTV のクライアントに渡した URL は、開くときにだけ確認すると、管理者が無効にしたり取り消したりした後も、
// 開いたままの配信が流れ続けるので、それを止めるのに使う。
// allowed は、確認できないとき (DB に届かないなど) は true を返し、配信を続けさせる。
// interval が 0 以下なら、RevocationInterval を使う。
func StopWhenRevoked(w http.ResponseWriter, r *http.Request, next http.Handler, interval time.Duration, allowed func(ctx context.Context) bool) {
	if interval <= 0 {
		interval = RevocationInterval
	}
	ctx, cancel := context.WithCancel(r.Context())
	controller := http.NewResponseController(w)
	returned := make(chan struct{})
	watched := make(chan struct{})
	// 応答を触るのは、この関数が返るまでにする。見張りが終わるのを待ってから返す。
	defer func() {
		close(returned)
		cancel()
		<-watched
	}()
	go func() {
		defer close(watched)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if allowed(ctx) {
				continue
			}
			cancel()
			timer := time.NewTimer(stopWriteGrace)
			defer timer.Stop()
			select {
			case <-returned:
			case <-timer.C:
				_ = controller.SetWriteDeadline(expiredDeadline())
			}

			return
		}
	}()
	next.ServeHTTP(w, r.WithContext(ctx))
}
