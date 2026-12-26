package google_test

import (
	"context"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/medialib"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/google"
)

const (
	// waitLimit は、すぐ終わるはずの操作を待つ時間の上限。
	waitLimit = 10 * time.Second
	// neverTimeout は、テストの間に来ない、トークンの API の時間切れ。
	neverTimeout = time.Hour
)

// heldRequest は、gate が止めているリクエスト。release を閉じると応答を返す。
type heldRequest struct {
	release chan struct{}
	once    sync.Once
}

func (h *heldRequest) finish() {
	h.once.Do(func() { close(h.release) })
}

// gate は、モックの Google の前に置き、選んだリクエストを、Google が処理した後、応答を返す前で止める。
type gate struct {
	mu    sync.Mutex
	match func(r *http.Request) bool
	// held は、止めたリクエストを、止めた順に渡す。
	held chan *heldRequest
	all  []*heldRequest
}

func (g *gate) hold(match func(r *http.Request) bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.match = match
}

func (g *gate) next(t *testing.T) *heldRequest {
	t.Helper()
	select {
	case held := <-g.held:
		return held
	case <-time.After(waitLimit):
		require.FailNow(t, "no request reached Google")

		return nil
	}
}

func (g *gate) finishAll() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, held := range g.all {
		held.finish()
	}
}

func (g *gate) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		g.mu.Lock()
		var held *heldRequest
		if g.match != nil && g.match(r) {
			held = &heldRequest{release: make(chan struct{}), once: sync.Once{}}
			g.all = append(g.all, held)
		}
		g.mu.Unlock()
		if held == nil {
			next.ServeHTTP(w, r)

			return
		}
		recorder := httptest.NewRecorder()
		next.ServeHTTP(recorder, r)
		g.held <- held
		<-held.release
		maps.Copy(w.Header(), recorder.Header())
		w.WriteHeader(recorder.Code)
		_, _ = w.Write(recorder.Body.Bytes())
	})
}

func isRefresh(r *http.Request) bool {
	return r.URL.Path == "/token" && r.PostForm.Get("grant_type") == "refresh_token"
}

func isExchange(r *http.Request) bool {
	return r.URL.Path == "/token" && r.PostForm.Get("grant_type") == "authorization_code"
}

func isRevoke(r *http.Request) bool {
	return r.URL.Path == "/revoke"
}

// newGatedFixture は、Google の応答を止められる fixture を返す。Google Drive は接続しておき、トークンの API は時間切れにしない。
func newGatedFixture(t *testing.T) (*fixture, *gate) {
	t.Helper()
	f := newFixture(t)
	g := &gate{mu: sync.Mutex{}, match: nil, held: make(chan *heldRequest, 64), all: []*heldRequest{}}
	server := httptest.NewServer(g.wrap(f.fake.Handler()))
	t.Cleanup(server.Close)
	t.Cleanup(g.finishAll)
	service, err := google.NewService(&google.Options{
		Clock: f.clock, Recorder: audit.NewRecorder(f.clock), AppSecret: strings.Repeat("k", 32), HTTPClient: server.Client(),
		Logger: slog.New(slog.DiscardHandler), URL: server.URL, ReservedLibraryNames: []string{reservedPool},
	})
	require.NoError(t, err)
	service.SetTokenTimeout(neverTimeout)
	f.service, f.transport = service, server.Client().Transport
	f.registerApp(t)
	_, err = f.complete(t, f.admin, f.authorize(t))
	require.NoError(t, err)

	return f, g
}

type tokenResult struct {
	token string
	err   error
}

// startToken は、別の goroutine で Token を呼び、結果を渡すチャンネルを返す。
func startToken(ctx context.Context, tokens *google.DriveTokens) <-chan tokenResult {
	result := make(chan tokenResult, 1)
	go func() {
		token, err := tokens.Token(ctx)
		result <- tokenResult{token: token, err: err}
	}()

	return result
}

func receive[T any](t *testing.T, ch <-chan T, message string) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(waitLimit):
		require.FailNow(t, message)

		return *new(T)
	}
}

// TestTokenEndpointHangDoesNotBlockLibraries は、トークンの API が応答しない間も、トークンを使わない操作を待たせず、
// トークンを待つ呼び出しは自分の ctx で抜けられることを確認する。
func TestTokenEndpointHangDoesNotBlockLibraries(t *testing.T) {
	t.Parallel()
	f, g := newGatedFixture(t)
	tokens := f.service.DriveTokens(f.pool)
	libraries := medialib.NewSet(map[string]string{reservedPool: t.TempDir()}, []string{reservedPool}, map[string]string{}).
		WithProvider(medialib.NewDrive(f.service.DriveClient(tokens), tokens, f.clock.Now))
	g.hold(isRefresh)
	first := startToken(t.Context(), tokens)
	held := g.next(t)

	waiting, cancel := context.WithCancel(t.Context())
	second := startToken(waiting, tokens)
	cancel()
	require.ErrorIs(t, receive(t, second, "a waiting caller must stop with its own context").err, context.Canceled)

	for _, operation := range []struct {
		name string
		call func() error
	}{
		{name: "ライブラリの一覧", call: func() error {
			available, err := libraries.Available(t.Context())
			assert.Len(t, available, 1)

			return err
		}},
		{name: "名前でのライブラリの取得", call: func() error {
			_, ok := libraries.Get("gdrive")
			assert.False(t, ok)

			return nil
		}},
		{name: "手元のトークンの破棄", call: func() error {
			tokens.Invalidate()

			return nil
		}},
		{name: "接続を外す", call: func() error {
			return f.service.DisconnectDrive(t.Context(), f.pool, audit.User(f.admin.UserID))
		}},
	} {
		done := make(chan error, 1)
		go func() { done <- operation.call() }()
		require.NoError(t, receive(t, done, operation.name+" is blocked by the token endpoint"), operation.name)
	}

	// 作り直しの途中で接続を外したので、後から届いたトークンは使わない。
	held.finish()
	require.ErrorIs(t, receive(t, first, "the refresh has finished").err, google.ErrNotConnected)
	_, err := tokens.Token(t.Context())
	require.ErrorIs(t, err, google.ErrNotConnected)
}

// TestTokenEndpointTimeout は、トークンの API の作り直し、認可コードの引き換え、取り消しを、時間の上限で打ち切ることを確認する。
func TestTokenEndpointTimeout(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		match func(r *http.Request) bool
		call  func(t *testing.T, f *fixture) error
		// wantErr は、打ち切ったことを呼び出し元に返すかどうか。取り消しは、できなくても成功とする。
		wantErr bool
	}{
		{name: "作り直し", match: isRefresh, wantErr: true, call: func(t *testing.T, f *fixture) error {
			t.Helper()
			_, err := f.service.DriveTokens(f.pool).Token(t.Context())

			return err
		}},
		{name: "認可コードの引き換え", match: isExchange, wantErr: true, call: func(t *testing.T, f *fixture) error {
			t.Helper()
			_, err := f.complete(t, f.admin, f.authorize(t))

			return err
		}},
		{name: "取り消し", match: isRevoke, wantErr: false, call: func(t *testing.T, f *fixture) error {
			t.Helper()

			return f.service.DisconnectDrive(t.Context(), f.pool, audit.User(f.admin.UserID))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, g := newGatedFixture(t)
			f.service.SetTokenTimeout(time.Second)
			g.hold(tt.match)
			done := make(chan error, 1)
			go func() { done <- tt.call(t, f) }()
			g.next(t)
			err := receive(t, done, "the request to the token endpoint must time out")
			if tt.wantErr {
				require.ErrorIs(t, err, context.DeadlineExceeded)
			} else {
				require.NoError(t, err)
			}
			// 打ち切った後は、次の問い合わせができる。
			g.hold(nil)
			f.service.SetTokenTimeout(neverTimeout)
			_, err = f.complete(t, f.admin, f.authorize(t))
			require.NoError(t, err)
			_, err = f.service.DriveTokens(f.pool).Token(t.Context())
			require.NoError(t, err)
		})
	}
}

// TestTokenTimeoutDoesNotCutDownloads は、トークンの API の時間の上限を過ぎても、ファイルの内容を読み続けられることを確認する。
func TestTokenTimeoutDoesNotCutDownloads(t *testing.T) {
	t.Parallel()
	const timeout = time.Second
	f, g := newGatedFixture(t)
	tokens := f.service.DriveTokens(f.pool)
	f.service.SetTokenTimeout(timeout)
	g.hold(func(r *http.Request) bool { return r.URL.Query().Get("alt") == "media" })
	type download struct {
		content []byte
		err     error
	}
	done := make(chan download, 1)
	go func() {
		body, err := f.service.DriveClient(tokens).Download(t.Context(), "a", 0)
		if err != nil {
			done <- download{content: nil, err: err}

			return
		}
		defer body.Close()
		content, err := io.ReadAll(body)
		done <- download{content: content, err: err}
	}()
	held := g.next(t)
	time.Sleep(timeout + timeout/2)
	held.finish()
	result := receive(t, done, "the download must finish")
	require.NoError(t, result.err)
	assert.Equal(t, "a", string(result.content))
}

// TestTokenIsRefreshedOnce は、同時に頼まれた作り直しを 1 回にまとめ、始めた呼び出しが取りやめても、ほかの呼び出しに結果を返すことを確認する。
func TestTokenIsRefreshedOnce(t *testing.T) {
	t.Parallel()
	f, g := newGatedFixture(t)
	tokens := f.service.DriveTokens(f.pool)
	g.hold(isRefresh)
	firstCtx, cancel := context.WithCancel(t.Context())
	first := startToken(firstCtx, tokens)
	held := g.next(t)
	waiters := make([]<-chan tokenResult, 0, 50)
	for range cap(waiters) {
		waiters = append(waiters, startToken(t.Context(), tokens))
	}
	cancel()
	require.ErrorIs(t, receive(t, first, "the first caller must stop").err, context.Canceled)
	held.finish()
	seen := map[string]bool{}
	for _, waiter := range waiters {
		result := receive(t, waiter, "the waiting callers must get the token")
		require.NoError(t, result.err)
		seen[result.token] = true
	}
	assert.Len(t, seen, 1)
	assert.Equal(t, 1, f.fake.Refreshes())
}

// TestReconnectDuringRefresh は、作り直しの途中で別のアカウントに接続し直したら、前の接続の結果 (トークンと、拒まれたこと) を
// 新しい接続に使わないことを確認する。
func TestReconnectDuringRefresh(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		// rejected は、前の接続の作り直しを、Google が拒んだかどうか。
		rejected bool
	}{
		{name: "前の接続のトークンが後から届く", rejected: false},
		{name: "前の接続が拒まれたことが後から届く", rejected: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, g := newGatedFixture(t)
			tokens := f.service.DriveTokens(f.pool)
			if tt.rejected {
				f.fake.RevokeAll()
			}
			g.hold(isRefresh)
			before := startToken(t.Context(), tokens)
			held := g.next(t)
			g.hold(nil)

			f.fake.Account = "other@example.com"
			_, err := f.complete(t, f.admin, f.authorize(t))
			require.NoError(t, err)
			// 前の接続の作り直しを待たずに、新しい接続で作る。
			after := receive(t, startToken(t.Context(), tokens), "the new connection must not wait for the old refresh")
			require.NoError(t, after.err)

			held.finish()
			// 前から待っていた呼び出しも、新しい接続のトークンを受け取る。
			waited := receive(t, before, "the old refresh has finished")
			require.NoError(t, waited.err)
			assert.Equal(t, after.token, waited.token)
			token, err := tokens.Token(t.Context())
			require.NoError(t, err)
			assert.Equal(t, after.token, token, "the old token must not be written back")
			account, err := f.service.DriveClient(tokens).About(t.Context())
			require.NoError(t, err)
			assert.Equal(t, "other@example.com", account)
			drive, err := f.service.Drive(t.Context(), f.pool)
			require.NoError(t, err)
			assert.Nil(t, drive.RevokedAt, "the new connection must not be marked as revoked")
		})
	}
}

// TestRejectedRefreshIsShared は、作り直しを拒まれたら、待っていた呼び出しのすべてに接続が切れたことを返し、接続にマークを付けることを確認する。
// 始めた呼び出しが取りやめていても、マークは付ける。
func TestRejectedRefreshIsShared(t *testing.T) {
	t.Parallel()
	f, g := newGatedFixture(t)
	tokens := f.service.DriveTokens(f.pool)
	f.fake.RevokeAll()
	g.hold(isRefresh)
	firstCtx, cancel := context.WithCancel(t.Context())
	first := startToken(firstCtx, tokens)
	held := g.next(t)
	waiters := make([]<-chan tokenResult, 0, 10)
	for range cap(waiters) {
		waiters = append(waiters, startToken(t.Context(), tokens))
	}
	cancel()
	require.ErrorIs(t, receive(t, first, "the first caller must stop").err, context.Canceled)
	held.finish()
	for _, waiter := range waiters {
		require.ErrorIs(t, receive(t, waiter, "the waiting callers must get the result").err, google.ErrNotConnected)
	}
	assert.Empty(t, g.held, "Google is asked only once")
	connected, err := tokens.Connected(t.Context())
	require.NoError(t, err)
	assert.False(t, connected)
	drive, err := f.service.Drive(t.Context(), f.pool)
	require.NoError(t, err)
	assert.NotNil(t, drive.RevokedAt)
}

// TestTokenOverlapsConnectionChanges は、トークンの取得、破棄、接続の変更が重なっても、最後の接続のトークンを返すことを確認する。
func TestTokenOverlapsConnectionChanges(t *testing.T) {
	t.Parallel()
	f, _ := newGatedFixture(t)
	tokens := f.service.DriveTokens(f.pool)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for ctx.Err() == nil {
				// 接続を外している間は ErrNotConnected、終わり際は ctx のエラーになる。
				_, _ = tokens.Token(ctx)
				_, _ = tokens.Connected(ctx)
				tokens.Invalidate()
			}
		})
	}
	for range 10 {
		require.NoError(t, f.service.DisconnectDrive(t.Context(), f.pool, audit.User(f.admin.UserID)))
		_, err := f.complete(t, f.admin, f.authorize(t))
		require.NoError(t, err)
	}
	cancel()
	wg.Wait()
	token, err := tokens.Token(t.Context())
	require.NoError(t, err)
	assert.NotEmpty(t, token)
	account, err := f.service.DriveClient(tokens).About(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "admin@example.com", account)
}
