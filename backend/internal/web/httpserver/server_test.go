package httpserver_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/web/httpserver"
)

type fakePinger struct {
	err error
}

var _ httpserver.Pinger = new(fakePinger)

func (p *fakePinger) Ping(context.Context) error {
	return p.err
}

func TestHealthEndpoints(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		path       string
		pingErr    error
		wantStatus int
	}{
		{name: "healthz", path: healthzPath, wantStatus: http.StatusOK},
		{name: "healthz ignores the database", path: healthzPath, pingErr: errors.New("down"), wantStatus: http.StatusOK},
		{name: "readyz", path: "/readyz", wantStatus: http.StatusOK},
		{name: "readyz without the database", path: "/readyz", pingErr: errors.New("down"), wantStatus: http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mux := httpserver.NewAPIRouter(slog.New(slog.DiscardHandler), httpserver.HealthHandlers(slog.New(slog.DiscardHandler), new(clock.Real), &fakePinger{err: tt.pingErr}, time.Minute), nil, nil)

			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.path, nil))
			assert.Equal(t, tt.wantStatus, rec.Code)
			// 認証なしで公開するので、成否のほかは返さない。
			assert.Equal(t, http.StatusText(tt.wantStatus)+"\n", rec.Body.String())
		})
	}
}

func TestReadyzWithRealDatabase(t *testing.T) {
	t.Parallel()

	pool, err := database.Open(t.Context(), databasetest.New(t))
	require.NoError(t, err)

	mux := httpserver.NewAPIRouter(slog.New(slog.DiscardHandler), httpserver.HealthHandlers(slog.New(slog.DiscardHandler), new(clock.Real), pool, 0), nil, nil)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", nil))
	assert.Equal(t, http.StatusOK, rec.Code)

	pool.Close()
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", nil))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

// TestReadyzStaysReadyWithinGrace は、DB に一度接続できた後は、接続できなくなっても、grace の間は成功を返すことを確認する (#1084)。
func TestReadyzStaysReadyWithinGrace(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		grace      time.Duration
		elapsed    time.Duration
		wantStatus int
	}{
		{name: "within the grace period", grace: time.Hour, elapsed: time.Hour - time.Second, wantStatus: http.StatusOK},
		{name: "after the grace period", grace: time.Hour, elapsed: time.Hour, wantStatus: http.StatusServiceUnavailable},
		{name: "without a grace period", grace: 0, elapsed: 0, wantStatus: http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			clk := clocktest.NewFake(time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC))
			pinger := &fakePinger{err: nil}
			mux := httpserver.NewAPIRouter(slog.New(slog.DiscardHandler), httpserver.HealthHandlers(slog.New(slog.DiscardHandler), clk, pinger, tt.grace), nil, nil)
			readyz := func() int {
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", nil))

				return rec.Code
			}
			require.Equal(t, http.StatusOK, readyz())

			pinger.err = errors.New("down")
			clk.Advance(tt.elapsed)
			assert.Equal(t, tt.wantStatus, readyz())
		})
	}
}

func TestServeWaitsForInFlightRequests(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{})
	release := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		_, _ = io.WriteString(w, "done")
	})

	ln, err := httpserver.Listen(t.Context(), "127.0.0.1:0")
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() {
		served <- httpserver.Serve(ctx, slog.New(slog.DiscardHandler), ln, handler)
	}()

	type response struct {
		body string
		err  error
	}
	responded := make(chan response, 1)
	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String()+"/", nil)
		if err != nil {
			responded <- response{err: err}

			return
		}
		res, err := httpclienttest.New(t).Do(req)
		if err != nil {
			responded <- response{err: err}

			return
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		responded <- response{body: string(body), err: err}
	}()

	<-entered
	// 終了のシグナルを受けた状態にする。
	cancel()

	select {
	case err := <-served:
		t.Fatalf("server stopped before the in-flight request finished: %v", err)
	case <-time.After(200 * time.Millisecond):
	}

	close(release)
	res := <-responded
	require.NoError(t, res.err)
	assert.Equal(t, "done", res.body)
	require.NoError(t, <-served)
}

// TestServeStopsStreamsOnShutdown は、停止を始めたら、StopOnShutdown で包んだ終わらないストリームを打ち切り、
// ShutdownTimeout まで待たずに止まることを確認する。
func TestServeStopsStreamsOnShutdown(t *testing.T) {
	t.Parallel()

	streaming := make(chan struct{})
	handler := httpserver.StopOnShutdown(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		once := false
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
			}
			if _, err := io.WriteString(w, "chunk"); err != nil {
				return
			}
			flusher.Flush()
			if !once {
				once = true
				close(streaming)
			}
		}
	}))

	ln, err := httpserver.Listen(t.Context(), "127.0.0.1:0")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() {
		served <- httpserver.Serve(ctx, slog.New(slog.DiscardHandler), ln, handler)
	}()

	read := make(chan error, 1)
	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String()+"/", nil)
		if err != nil {
			read <- err

			return
		}
		res, err := httpclienttest.New(t).Do(req)
		if err != nil {
			read <- err

			return
		}
		defer res.Body.Close()
		_, err = io.Copy(io.Discard, res.Body)
		read <- err
	}()

	<-streaming
	cancel()
	select {
	case err := <-served:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the server kept waiting for the stream")
	}
	// ハンドラーが返ったので、応答はきれいに終わる。クライアントには、切れたのではなく、流し終えたように見える (#1083)。
	require.NoError(t, <-read)
}

// TestServeCutsStuckStreamsOnShutdown は、停止を始めても、クライアントが読まずに書き込みが止まっているストリームは、
// 少し待ってから書き込みを打ち切り、ShutdownTimeout まで待たずに止まることを確認する。
func TestServeCutsStuckStreamsOnShutdown(t *testing.T) {
	t.Parallel()

	writing := make(chan struct{})
	handler := httpserver.StopOnShutdown(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// 取りやめを見ずに書き続ける。クライアントが読まないので、いずれ書き込みが止まる。
		chunk := make([]byte, 64*1024)
		once := false
		for {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			if !once {
				once = true
				close(writing)
			}
		}
	}))

	ln, err := httpserver.Listen(t.Context(), "127.0.0.1:0")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() {
		served <- httpserver.Serve(ctx, slog.New(slog.DiscardHandler), ln, handler)
	}()

	conn, err := new(net.Dialer).DialContext(t.Context(), "tcp", ln.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	_, err = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: example.com\r\n\r\n")
	require.NoError(t, err)

	<-writing
	cancel()
	select {
	case err := <-served:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the server kept waiting for the stuck stream")
	}
}

func TestListenFailsWhenAddressIsInUse(t *testing.T) {
	t.Parallel()

	ln, err := httpserver.Listen(t.Context(), "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	_, err = httpserver.Listen(t.Context(), ln.Addr().String())
	require.ErrorContains(t, err, "failed to listen on "+ln.Addr().String())
}
