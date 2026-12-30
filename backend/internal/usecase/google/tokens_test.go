package google_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/medialib"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/google"
)

const (
	// waitLimit は、すぐ終わるはずの操作を待つ時間の上限。
	waitLimit = 10 * time.Second
	// neverTimeout は、テストの間に来ない、トークンの API の時間切れ。
	neverTimeout = time.Hour
	// otherAccount は、接続し直すアカウント。
	otherAccount = "other@example.com"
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
	// before は、Google が処理する前に止めるかどうか。
	before bool
	// failures は、次から何回の作り直しに 503 を返すか。refreshes は、届いた作り直しの数。
	failures  int
	refreshes int
	// held は、止めたリクエストを、止めた順に渡す。
	held chan *heldRequest
	all  []*heldRequest
	// logs は、部品が出したログ。
	logs *logBuffer
}

// logBuffer は、別の goroutine が書いている間も読めるログの出力先。
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

func (g *gate) hold(match func(r *http.Request) bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.match, g.before = match, false
}

// holdBefore は、選んだリクエストを、Google が処理する前で止める。
func (g *gate) holdBefore(match func(r *http.Request) bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.match, g.before = match, true
}

// failRefreshes は、次から n 回の作り直しに 503 を返す。
func (g *gate) failRefreshes(n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.failures = n
}

func (g *gate) refreshCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	return g.refreshes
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
		before, handler := g.before, next
		if isRefresh(r) {
			g.refreshes++
			if g.failures > 0 {
				g.failures--
				handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
			}
		}
		if g.match != nil && g.match(r) {
			held = &heldRequest{release: make(chan struct{}), once: sync.Once{}}
			g.all = append(g.all, held)
		}
		g.mu.Unlock()
		if held == nil {
			handler.ServeHTTP(w, r)

			return
		}
		if before {
			g.held <- held
			<-held.release
			handler.ServeHTTP(w, r)

			return
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, r)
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
	g := &gate{mu: sync.Mutex{}, match: nil, before: false, failures: 0, refreshes: 0, logs: new(logBuffer), held: make(chan *heldRequest, 64), all: []*heldRequest{}}
	server := httptest.NewServer(g.wrap(f.fake.Handler()))
	t.Cleanup(server.Close)
	t.Cleanup(g.finishAll)
	service, err := google.NewService(&google.Options{
		Clock: f.clock, Recorder: audit.NewRecorder(f.clock), AppSecret: strings.Repeat("k", 32), HTTPClient: server.Client(),
		Logger: slog.New(slog.NewTextHandler(g.logs, nil)), URL: server.URL, ReservedLibraryNames: []string{reservedPool},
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

			f.fake.Account = otherAccount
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
			assert.Equal(t, otherAccount, account)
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

// joinedContext は、Token が作り直しを待ち始めたことを joined で伝える context。待つときに Done を呼ぶことを使う。取りやめない。
type joinedContext struct {
	once   sync.Once
	joined chan struct{}
}

func (c *joinedContext) Deadline() (time.Time, bool) { return time.Time{}, false }

func (c *joinedContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.joined) })

	return nil
}

func (c *joinedContext) Err() error { return nil }

func (c *joinedContext) Value(any) any { return nil }

// joinToken は、別の goroutine で Token を呼び、作り直しを待ち始めるまで待つ。接続を DB から読み直す時刻では使えない
// (DB を読むときにも Done を呼ぶため)。
func joinToken(t *testing.T, tokens *google.DriveTokens) <-chan tokenResult {
	t.Helper()
	ctx := &joinedContext{once: sync.Once{}, joined: make(chan struct{})}
	result := startToken(ctx, tokens)
	receive(t, ctx.joined, "the caller must wait for the refresh")

	return result
}

// TestFailedRefreshIsRetriedOnce は、ほかの呼び出しが始めた作り直しが失敗したら、待っていた呼び出しが 1 回だけ、まとめて作り直すことを確認する。
// 失敗が続いても、待つ呼び出しの数だけ問い合わせが増えない。
func TestFailedRefreshIsRetriedOnce(t *testing.T) {
	t.Parallel()
	const waiting = 20

	tests := []struct {
		name     string
		failures int
		// timeout は、トークンの API の時間の上限。
		timeout time.Duration
		// wantFailed は、失敗する呼び出しの数。作り直しを始めた呼び出しも数える。
		wantFailed   int
		wantRequests int
	}{
		{name: "最初の 1 回だけ失敗する", failures: 1, timeout: neverTimeout, wantFailed: 1, wantRequests: 2},
		{name: "失敗が続く", failures: 1000, timeout: neverTimeout, wantFailed: waiting + 1, wantRequests: 2},
		{name: "時間切れなら作り直さない", failures: 0, timeout: 2 * time.Second, wantFailed: waiting + 1, wantRequests: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, g := newGatedFixture(t)
			tokens := f.service.DriveTokens(f.pool)
			f.service.SetTokenTimeout(tt.timeout)
			g.failRefreshes(tt.failures)
			g.hold(isRefresh)
			results := make([]<-chan tokenResult, 0, waiting+1)
			results = append(results, startToken(t.Context(), tokens))
			held := g.next(t)
			g.hold(nil)
			for range waiting {
				results = append(results, joinToken(t, tokens))
			}
			if tt.timeout == neverTimeout {
				held.finish()
			}
			failed := 0
			for _, result := range results {
				if receive(t, result, "every caller must finish").err != nil {
					failed++
				}
			}
			assert.Equal(t, tt.wantFailed, failed)
			assert.Equal(t, tt.wantRequests, g.refreshCount())
		})
	}
}

// TestInvalidateDuringRefresh は、作り直しの途中で Invalidate した呼び出しが、その作り直しの結果を使わず、
// 多数の呼び出しが同時に Invalidate しても、次の作り直しが 1 回で済むことを確認する。
func TestInvalidateDuringRefresh(t *testing.T) {
	t.Parallel()
	f, g := newGatedFixture(t)
	tokens := f.service.DriveTokens(f.pool)
	g.hold(isRefresh)
	first := startToken(t.Context(), tokens)
	held := g.next(t)
	g.hold(nil)
	// 発行した直後に使えなくなる。
	f.fake.ExpireAccessTokens()
	waiters := make([]<-chan tokenResult, 0, 20)
	for range cap(waiters) {
		tokens.Invalidate()
		waiters = append(waiters, joinToken(t, tokens))
	}
	held.finish()
	before := receive(t, first, "the first caller must finish")
	require.NoError(t, before.err)
	seen := map[string]bool{}
	for _, waiter := range waiters {
		result := receive(t, waiter, "the callers that invalidated the token must finish")
		require.NoError(t, result.err)
		assert.NotEqual(t, before.token, result.token, "the refresh started before Invalidate")
		seen[result.token] = true
	}
	assert.Len(t, seen, 1)
	assert.Equal(t, 2, g.refreshCount())
	// 使えなくなったトークンは手元に残らない。
	_, err := f.service.DriveClient(tokens).About(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, g.refreshCount())
}

var errDatabaseDown = errors.New("the database is down")

// flakyDB は、down の間、すべての操作に失敗する DB。
type flakyDB struct {
	sqlc.DBTX

	down atomic.Bool
}

func (d *flakyDB) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if d.down.Load() {
		return pgconn.CommandTag{}, errDatabaseDown
	}

	return d.DBTX.Exec(ctx, sql, args...)
}

func (d *flakyDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if d.down.Load() {
		return nil, errDatabaseDown
	}

	return d.DBTX.Query(ctx, sql, args...)
}

func (d *flakyDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if d.down.Load() {
		return failedRow{}
	}

	return d.DBTX.QueryRow(ctx, sql, args...)
}

type failedRow struct{}

func (failedRow) Scan(...any) error { return errDatabaseDown }

// TestTokenWhileDatabaseIsDown は、作り直しの途中で接続のキャッシュが切れ、DB も読めないときに、最後に読めた接続で判断することを確認する。
// 接続を外したことをこのプロセスが知っていれば、作ったトークンを使わない。
func TestTokenWhileDatabaseIsDown(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name       string
		disconnect bool
		wantErr    error
	}{
		{name: "接続は変わっていない", disconnect: false, wantErr: nil},
		{name: "このプロセスで接続を外した", disconnect: true, wantErr: errDatabaseDown},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, g := newGatedFixture(t)
			db := &flakyDB{DBTX: f.pool, down: atomic.Bool{}}
			tokens := f.service.DriveTokens(db)
			g.hold(isRefresh)
			result := startToken(t.Context(), tokens)
			held := g.next(t)
			if tt.disconnect {
				require.NoError(t, f.service.DisconnectDrive(t.Context(), f.pool, audit.User(f.admin.UserID)))
			}
			f.clock.Advance(time.Minute)
			db.down.Store(true)
			held.finish()
			got := receive(t, result, "the refresh has finished")
			require.ErrorIs(t, got.err, tt.wantErr)
			assert.Equal(t, tt.wantErr == nil, got.token != "")
		})
	}
}

// TestRejectedRefreshWarning は、作り直しを拒まれたときに、今の接続のトークンなら接続し直すよう警告し、
// 外したか接続し直した後の、前の接続のトークンなら警告しないことを確認する。
func TestRejectedRefreshWarning(t *testing.T) {
	t.Parallel()
	const warning = "reconnect Google Drive"

	for _, tt := range []struct {
		name string
		// during は、作り直しが Google に届く前にすること。
		during   func(t *testing.T, f *fixture)
		wantWarn bool
		wantErr  error
	}{
		{name: "利用者が Google で取り消した", wantWarn: true, wantErr: google.ErrNotConnected, during: func(_ *testing.T, f *fixture) {
			f.fake.RevokeAll()
		}},
		{name: "ほかのロールが先に気づいてマークを付けた", wantWarn: true, wantErr: google.ErrNotConnected, during: func(t *testing.T, f *fixture) {
			t.Helper()
			f.fake.RevokeAll()
			_, err := f.pool.Exec(t.Context(), "UPDATE google_drive_connections SET revoked_at = $1", f.clock.Now())
			require.NoError(t, err)
		}},
		{name: "接続を外した", wantWarn: false, wantErr: google.ErrNotConnected, during: func(t *testing.T, f *fixture) {
			t.Helper()
			require.NoError(t, f.service.DisconnectDrive(t.Context(), f.pool, audit.User(f.admin.UserID)))
		}},
		{name: "別のアカウントで接続し直した", wantWarn: false, wantErr: nil, during: func(t *testing.T, f *fixture) {
			t.Helper()
			f.fake.Account = otherAccount
			_, err := f.complete(t, f.admin, f.authorize(t))
			require.NoError(t, err)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, g := newGatedFixture(t)
			tokens := f.service.DriveTokens(f.pool)
			g.holdBefore(isRefresh)
			result := startToken(t.Context(), tokens)
			held := g.next(t)
			g.hold(nil)
			tt.during(t, f)
			held.finish()
			require.ErrorIs(t, receive(t, result, "the refresh has finished").err, tt.wantErr)
			if tt.wantWarn {
				assert.Contains(t, g.logs.String(), warning)
			} else {
				assert.NotContains(t, g.logs.String(), warning)
			}
		})
	}
}

// TestDownloadsSurviveFailedRefreshes は、並列の Download で、作り直しの失敗に巻き込まれる呼び出しの数を確認する。
func TestDownloadsSurviveFailedRefreshes(t *testing.T) {
	t.Parallel()
	const parallel = 10
	f, g := newGatedFixture(t)
	for range 10 {
		tokens := f.service.DriveTokens(f.pool)
		g.failRefreshes(1)
		var failed atomic.Int32
		var wg sync.WaitGroup
		for range parallel {
			wg.Go(func() {
				body, err := f.service.DriveClient(tokens).Download(t.Context(), "a", 0)
				if err != nil {
					failed.Add(1)

					return
				}
				_ = body.Close()
			})
		}
		wg.Wait()
		assert.Equal(t, int32(1), failed.Load(), "only the caller that started the failed refresh fails")
	}
}

// TestRefreshErrorNeedsReconnect は、アクセストークンの作り直しで、再試行しても同じエラーが返ったときだけ、接続し直しが必要だと
// 分かるようにすることを確認する (#3245)。
func TestRefreshErrorNeedsReconnect(t *testing.T) {
	t.Parallel()

	refuse := func(code string) func(*testing.T, *fixture) {
		return func(_ *testing.T, f *fixture) { f.fake.RefreshError = code }
	}
	tests := []struct {
		name      string
		sabotage  func(t *testing.T, f *fixture)
		reconnect bool
	}{
		{name: "クライアント ID だけを変えた", reconnect: true, sabotage: func(t *testing.T, f *fixture) {
			t.Helper()
			require.NoError(t, f.service.UpdateApp(t.Context(), f.pool, audit.User(f.admin.UserID),
				&google.AppChanges{ClientID: "another-client", ClientSecret: nil}))
		}},
		{name: "invalid_grant", reconnect: true, sabotage: refuse("invalid_grant")},
		{name: "unauthorized_client", reconnect: true, sabotage: refuse("unauthorized_client")},
		{name: "ほかのエラー", reconnect: false, sabotage: refuse("temporarily_unavailable")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.registerApp(t)
			_, err := f.complete(t, f.admin, f.authorize(t))
			require.NoError(t, err)
			tt.sabotage(t, f)

			tokens := f.service.DriveTokens(f.pool)
			_, err = tokens.Token(t.Context())
			require.Error(t, err)
			assert.Equal(t, tt.reconnect, errors.Is(err, google.ErrNotConnected))
			connected, err := tokens.Connected(t.Context())
			require.NoError(t, err)
			assert.Equal(t, !tt.reconnect, connected)
			drive, err := f.service.Drive(t.Context(), f.pool)
			require.NoError(t, err)
			assert.Equal(t, tt.reconnect, drive.RevokedAt != nil)
		})
	}
}
