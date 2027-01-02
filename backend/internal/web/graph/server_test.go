package graph_test

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/lib/clientinfo"
	"github.com/SlashNephy/kotatsu/internal/lib/netactivity"
	"github.com/SlashNephy/kotatsu/internal/lib/password"
	"github.com/SlashNephy/kotatsu/internal/lib/publicnet"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/testutil/passwordtest"
	"github.com/SlashNephy/kotatsu/internal/usecase/animerecord"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/drama"
	"github.com/SlashNephy/kotatsu/internal/usecase/dramarecord"
	"github.com/SlashNephy/kotatsu/internal/usecase/oauth"
	"github.com/SlashNephy/kotatsu/internal/usecase/player"
	"github.com/SlashNephy/kotatsu/internal/usecase/webhook"
	"github.com/SlashNephy/kotatsu/internal/usecase/webpush"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const (
	contentTypeJSON    = "application/json"
	introspectionQuery = `{"query":"{ __schema { queryType { name } } }"}`
	viewerQuery        = `{"query":"{ viewer { id username displayName role } }"}`
	badUserInput       = `"code":"BAD_USER_INPUT"`
	// complexityLimitExceeded は、複雑度が上限を超えたクエリを拒んだ応答の本文に含まれる文字列。
	complexityLimitExceeded = `"code":"COMPLEXITY_LIMIT_EXCEEDED"`
	// parseFailed は、クエリを構文解析できずに拒んだ応答の本文に含まれる文字列。
	parseFailed = `"code":"GRAPHQL_PARSE_FAILED"`
	// validationFailed は、クエリか変数の検証で拒んだ応答の本文に含まれる文字列。
	validationFailed = `"code":"GRAPHQL_VALIDATION_FAILED"`
)

func testNow() time.Time {
	return time.Date(2026, 10, 10, 12, 10, 0, 0, time.UTC)
}

type fixture struct {
	pool     *pgxpool.Pool
	server   *httptest.Server
	clock    *clocktest.Fake
	sessions *auth.Sessions
	passkeys *auth.Passkeys
	// userID は、ログイン済みのユーザーの ID。
	userID uuid.UUID
	// token は、ログイン済みのセッションのトークン。
	token string
}

// as は、role のユーザーでログインしたセッションで、同じサーバーを使う fixture を返す。
func (f *fixture) as(t *testing.T, username string, role domain.Role) *fixture {
	t.Helper()

	user, err := auth.NewUsers(f.clock).Create(t.Context(), f.pool, &auth.NewUser{
		Username: username, DisplayName: username, Role: role, PasswordHash: nil,
	})
	require.NoError(t, err)
	token, _, err := f.sessions.Create(t.Context(), f.pool, user.ID, nil)
	require.NoError(t, err)

	return &fixture{pool: f.pool, server: f.server, clock: f.clock, sessions: f.sessions, passkeys: f.passkeys, userID: user.ID, token: token}
}

// withNewSession は、同じユーザーの別のセッション (別の端末) で、同じサーバーを使う fixture を返す。
func (f *fixture) withNewSession(t *testing.T) *fixture {
	t.Helper()

	token, _, err := f.sessions.Create(t.Context(), f.pool, f.userID, nil)
	require.NoError(t, err)

	return &fixture{pool: f.pool, server: f.server, clock: f.clock, sessions: f.sessions, passkeys: f.passkeys, userID: f.userID, token: token}
}

// newFixture は、ログイン済みのセッションを 1 つ持つ DB と、セッションのミドルウェアを通した /graphql を用意する。
func newFixture(tb testing.TB, opts *graph.Options) *fixture {
	tb.Helper()

	return newFixtureWith(tb, opts, false)
}

// newFixtureWithChanges は、newFixture に加えて、変更の subscription のため、本物の Watcher で変更の通知を見張る。
// Watcher は LISTEN の接続を 1 つ持つので、DB の接続の数を抑えるよう、要るテストでだけ使う。
func newFixtureWithChanges(t *testing.T) *fixture {
	t.Helper()

	return newFixtureWith(t, nil, true)
}

// startChanges は、変更の通知を見張る Broadcaster を、テストが終わるまで動かす。
func startChanges(tb testing.TB, pool *pgxpool.Pool) *notify.Broadcaster {
	tb.Helper()

	watcher, err := notify.NewWatcher(tb.Context(), pool, slog.New(slog.DiscardHandler), graph.WatchedChannels(),
		notify.WatcherOptions{UseListen: true, PollInterval: time.Second})
	require.NoError(tb, err)
	changes := notify.NewBroadcaster(watcher)
	ctx, stop := context.WithCancel(tb.Context())
	done := make(chan error, 1)
	go func() {
		done <- changes.Run(ctx)
	}()
	tb.Cleanup(func() {
		stop()
		assert.NoError(tb, <-done)
	})

	return changes
}

func newFixtureWith(tb testing.TB, opts *graph.Options, watchChanges bool) *fixture {
	tb.Helper()

	pool, err := database.Open(tb.Context(), databasetest.NewMigrated(tb))
	require.NoError(tb, err)
	tb.Cleanup(pool.Close)

	clk := clocktest.NewFake(testNow())
	user, err := auth.NewUsers(clk).Create(tb.Context(), pool, &auth.NewUser{
		Username: testUsername, DisplayName: "こたつ", Role: domain.RoleMember, PasswordHash: nil,
	})
	require.NoError(tb, err)
	sessions := auth.NewSessions(&auth.SessionsOptions{IdleTimeout: 0, AbsoluteTimeout: 0, IsSecure: nil, Clock: clk})
	token, _, err := sessions.Create(tb.Context(), pool, user.ID, nil)
	require.NoError(tb, err)

	if opts == nil {
		opts = &graph.Options{}
	}
	opts.DB, opts.Clock = pool, clk
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	opts.SecondFactors, err = auth.NewSecondFactors(clk, audit.NewRecorder(clk), "kotatsu-graph-test-application-key-0123456789")
	require.NoError(tb, err)
	// 強度の判定は、-race で遅い zxcvbn-ts の代わりに、決まったパスワードと、ユーザー名を含むパスワードを弱いとみなすものにする。
	policy, err := password.NewPolicy(&password.PolicyOptions{
		HIBP: nil, StrengthTimeout: 0, Estimator: passwordtest.NewEstimator("kotatsukotatsu"), Logger: slog.New(slog.DiscardHandler),
	})
	require.NoError(tb, err)
	opts.UserAdmin = auth.NewUserAdmin(clk, audit.NewRecorder(clk), policy)
	opts.Passwords = auth.NewPasswords(clk, audit.NewRecorder(clk), policy)
	opts.Sessions = sessions
	opts.Webhooks, err = webhook.NewStore(clk, audit.NewRecorder(clk), "kotatsu-graph-test-application-key-0123456789")
	require.NoError(tb, err)
	opts.WebPush, err = webpush.NewService(clk, "kotatsu-graph-test-application-key-0123456789")
	require.NoError(tb, err)
	opts.APITokens = auth.NewAPITokens(pool, clk, audit.NewRecorder(clk))
	opts.CalendarFeeds = auth.NewCalendarFeeds(pool, clk, audit.NewRecorder(clk))
	opts.IPTVFeeds = auth.NewIPTVFeeds(pool, clk, audit.NewRecorder(clk))
	opts.OAuth = oauth.NewServer(pool, clk, oauth.NewFetcher(clk, publicnet.NewGuard(slog.New(slog.DiscardHandler)), nil), audit.NewRecorder(clk))
	opts.Players = player.NewService(pool, clk)
	// 記録先には問い合わせない。届かないアドレスに向けておく。
	applicationKey := "kotatsu-graph-test-application-key-0123456789"
	if opts.AnimeRecords == nil {
		opts.AnimeRecords, err = animerecord.NewService(&animerecord.Options{
			Clock: clk, Recorder: audit.NewRecorder(clk), AppSecret: applicationKey,
			Destinations: []animerecord.Destination{
				animerecord.NewAnnict(animerecord.NewHTTPClient(nil, netactivity.PurposeAnimeLink), clk, "http://127.0.0.1:9"),
				animerecord.NewAniList(animerecord.NewHTTPClient(nil, netactivity.PurposeAnimeLink), clk, "http://127.0.0.1:9"),
			},
			Logger: slog.New(slog.DiscardHandler),
		})
		require.NoError(tb, err)
	}
	if opts.DramaRecords == nil {
		opts.DramaRecords, err = dramarecord.NewService(&dramarecord.Options{
			Clock: clk, Recorder: audit.NewRecorder(clk), AppSecret: applicationKey,
			Destinations: []dramarecord.Destination{
				dramarecord.NewSimkl(dramarecord.NewHTTPClient(nil, netactivity.PurposeDramaLink), clk, "http://127.0.0.1:9"),
			},
			Logger: slog.New(slog.DiscardHandler), Inserter: nil, RequestInterval: 0,
		})
		require.NoError(tb, err)
	}
	opts.DramaTokens, err = drama.NewTokens(clk, audit.NewRecorder(clk), "kotatsu-graph-test-application-key-0123456789")
	require.NoError(tb, err)
	opts.Passkeys = auth.NewPasskeys(&auth.PasskeysOptions{
		Clock: clk, Recorder: audit.NewRecorder(clk), Logger: slog.New(slog.DiscardHandler), Sessions: sessions,
	})
	if watchChanges {
		opts.Changes = startChanges(tb, pool)
	}
	// リゾルバーのテストは、クエリの本文を /graphql に送る。画面と同じく ID を送るテストは、screenPath に送る。
	handlers := graph.NewHandlers(opts)
	mux := http.NewServeMux()
	mux.Handle("/graphql", withClientInfo(sessions.Middleware(pool)(handlers.Internal)))
	mux.Handle(screenPath, withClientInfo(sessions.Middleware(pool)(handlers.Screen)))
	server := httptest.NewServer(mux)
	tb.Cleanup(server.Close)

	return &fixture{pool: pool, server: server, clock: clk, sessions: sessions, passkeys: opts.Passkeys, userID: user.ID, token: token}
}

// withClientInfo は、web/httpserver のアクセスの制限と同じく、送信元を context に入れる。OAuth の認可は、送信元のオリジンを使う。
func withClientInfo(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client := &clientinfo.Client{IP: netip.MustParseAddr("127.0.0.1"), Secure: false, Host: r.Host}
		next.ServeHTTP(w, r.WithContext(clientinfo.With(r.Context(), client)))
	})
}

// screenPath は、newFixture が、画面のクエリの ID だけを受け付けるハンドラーを登録するパス。
const screenPath = "/internal/graphql"

type request struct {
	// path は、送る先。空なら /graphql。
	path        string
	method      string
	contentType string
	accept      string
	body        string
	loggedIn    bool
}

func (f *fixture) do(t *testing.T, req request) (int, string) {
	t.Helper()

	r, err := http.NewRequestWithContext(t.Context(), req.method, f.server.URL+cmp.Or(req.path, "/graphql"), strings.NewReader(req.body))
	require.NoError(t, err)
	if req.contentType != "" {
		r.Header.Set("Content-Type", req.contentType)
	}
	if req.accept != "" {
		r.Header.Set("Accept", req.accept)
	}
	if req.loggedIn {
		r.Header.Set("Cookie", auth.CookieName+"="+f.token)
	}
	resp, err := httpclienttest.New(t).Do(r)
	require.NoError(t, err)
	defer func() {
		_ = resp.Body.Close()
	}()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return resp.StatusCode, string(body)
}

// unauthenticatedBody は、ログインしていないリクエストを拒んだ応答の本文に含まれる文字列。
const unauthenticatedBody = `"code":"UNAUTHENTICATED"`

func TestHandler(t *testing.T) {
	t.Parallel()

	london, err := time.LoadLocation("Europe/London")
	require.NoError(t, err)

	tests := []struct {
		name       string
		opts       *graph.Options
		req        request
		wantStatus int
		// wantBody は、応答の本文に含まれるべき文字列。
		wantBody []string
	}{
		{
			name:       "logged-in user gets the viewer",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, body: viewerQuery, loggedIn: true},
			wantStatus: http.StatusOK,
			wantBody:   []string{usernameBody, `"displayName":"こたつ"`, roleBody},
		},
		{
			name:       "unauthenticated request is rejected before GraphQL",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, body: viewerQuery, loggedIn: false},
			wantStatus: http.StatusUnauthorized,
			wantBody:   []string{unauthenticatedBody},
		},
		{
			// テストのバイナリにはバージョンを埋め込まず、VCS の情報もないので dev になる。
			name:       "logged-in user gets the app version",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, body: `{"query":"{ version { version revision modified } }"}`, loggedIn: true},
			wantStatus: http.StatusOK,
			wantBody:   []string{`"version":{"version":"dev","revision":null,"modified":false}`},
		},
		{
			name:       "logged-in user gets the time zone",
			opts:       &graph.Options{Location: london},
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, body: `{"query":"{ timeZone }"}`, loggedIn: true},
			wantStatus: http.StatusOK,
			wantBody:   []string{`"timeZone":"Europe/London"`},
		},
		{
			name:       "unauthenticated version query is rejected",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, body: `{"query":"{ version { version } }"}`, loggedIn: false},
			wantStatus: http.StatusUnauthorized,
			wantBody:   []string{unauthenticatedBody},
		},
		{
			// 一覧はビルドで出力するので、テストのバイナリに含まれるとは限らない。ログインしたユーザーには、エラーにせず返すことだけを見る。
			name:       "logged-in user gets the Go module licenses",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, body: `{"query":"{ goModuleLicenses { path } }"}`, loggedIn: true},
			wantStatus: http.StatusOK,
			wantBody:   []string{`{"data":{"goModuleLicenses":`},
		},
		{
			name:       "unauthenticated Go module licenses query is rejected",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, body: `{"query":"{ goModuleLicenses { path } }"}`, loggedIn: false},
			wantStatus: http.StatusUnauthorized,
			wantBody:   []string{unauthenticatedBody},
		},
		{
			name:       "unauthenticated introspection is rejected",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, body: introspectionQuery, loggedIn: false},
			wantStatus: http.StatusUnauthorized,
			wantBody:   []string{unauthenticatedBody},
		},
		{
			name:       "introspection is disabled for logged-in users too",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, body: introspectionQuery, loggedIn: true},
			wantStatus: http.StatusOK,
			wantBody:   []string{nullData},
		},
		{
			name:       "unknown field is a validation error, not an internal error",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, body: `{"query":"{ viewer { nope } }"}`, loggedIn: true},
			wantStatus: http.StatusUnprocessableEntity,
			wantBody:   []string{validationFailed, `Cannot query field \"nope\"`},
		},
		{
			name:       "syntax error is a parse error, not an internal error",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, body: `{"query":"{ viewer { "}`, loggedIn: true},
			wantStatus: http.StatusUnprocessableEntity,
			wantBody:   []string{parseFailed},
		},
		{
			name:       "GET query is rejected",
			req:        request{method: http.MethodGet, contentType: "", body: "", loggedIn: true},
			wantStatus: http.StatusMethodNotAllowed,
			wantBody:   []string{badUserInput},
		},
		{
			name:       "form post is rejected",
			req:        request{method: http.MethodPost, contentType: "application/x-www-form-urlencoded", body: "query={viewer{id}}", loggedIn: true},
			wantStatus: http.StatusUnsupportedMediaType,
			wantBody:   []string{badUserInput},
		},
		{
			name:       "text/plain post is rejected",
			req:        request{method: http.MethodPost, contentType: "text/plain", body: viewerQuery, loggedIn: true},
			wantStatus: http.StatusUnsupportedMediaType,
			wantBody:   []string{badUserInput},
		},
		{
			name:       "too deep query is rejected",
			opts:       &graph.Options{MaxDepth: 1},
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, body: viewerQuery, loggedIn: true},
			wantStatus: http.StatusOK,
			wantBody:   []string{depthExceeded, nullData},
		},
		{
			name: "fragments are counted in the depth",
			opts: &graph.Options{MaxDepth: 1},
			req: request{
				method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true,
				body: `{"query":"{ ...v } fragment v on Query { viewer { id } }"}`,
			},
			wantStatus: http.StatusOK,
			wantBody:   []string{depthExceeded},
		},
		{
			// 重い検索を、エイリアスで並べて多数実行させない (#541)。
			name: "many heavy searches with aliases are rejected before running",
			opts: nil,
			req: request{
				method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true,
				body: `{"query":"{ a: searchPrograms(conditions: {}) { pageInfo { hasNextPage } } b: searchPrograms(conditions: {}) { pageInfo { hasNextPage } } c: searchPrograms(conditions: {}) { pageInfo { hasNextPage } } d: searchPrograms(conditions: {}) { pageInfo { hasNextPage } } }"}`,
			},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded},
		},
		{
			// 番組の検索と同じ枠で照合する、録画のキーワードと字幕の検索も、重く数える (#2368)。
			name:       "many recording keyword searches with aliases are rejected before running",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: aliased(`recordings(filter: {keywords: [{text: "a", fields: [NAME]}]}) { pageInfo { hasNextPage } }`)},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded},
		},
		{
			name:       "many recording exclude keyword searches with aliases are rejected before running",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: aliased(`recordings(filter: {excludeKeywords: [{text: "a", fields: [NAME]}]}) { pageInfo { hasNextPage } }`)},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded},
		},
		{
			name:       "many recording caption searches with aliases are rejected before running",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: aliased(`recordings(filter: {captionKeywords: [{text: "a"}]}) { pageInfo { hasNextPage } }`)},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded},
		},
		{
			// キーワードで照合しない録画の一覧は、重く数えない。
			name:       "many recording lists with aliases are allowed",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: aliased(`recordings(filter: {keyword: "a"}) { pageInfo { hasNextPage } }`)},
			wantStatus: http.StatusOK,
			wantBody:   []string{`"a3":{"pageInfo":{"hasNextPage":false}}`},
		},
		{
			name:       "many skipped duplicate lists with aliases are rejected before running",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: aliased(`skippedDuplicates { reason }`)},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded},
		},
		{
			name:       "many library searches with aliases are rejected before running",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: aliased(`librarySearch(library: "a", path: "", query: "a") { truncated }`)},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded},
		},
		{
			name:       "many guides with aliases are rejected before running",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: aliased(`guide(from: "2026-10-10T00:00:00Z", to: "2026-10-18T00:00:00Z") { service { id } }`)},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded},
		},
		{
			// ヘッダーの検索の番組と録画は、番組の検索と録画のキーワードの検索と同じく重く数える。
			name:       "many site searches for programs with aliases are rejected before running",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: aliased(`siteSearch(query: "a") { programs(first: 1) { pageInfo { hasNextPage } } }`)},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded},
		},
		{
			name:       "many site searches for recordings with aliases are rejected before running",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: aliased(`siteSearch(query: "a") { recordings(first: 1) { pageInfo { hasNextPage } } }`)},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded},
		},
		{
			// 1 つの siteSearch の中でフィールドを並べても、フィールドごとに数える。
			name:       "many program searches in a site search are rejected before running",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: aliasedInSiteSearch(`programs(first: 1) { pageInfo { hasNextPage } }`, 4)},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded},
		},
		{
			// ヘッダーの検索のライブラリは、すべてのライブラリをたどるので、重く数える (#2802)。
			name:       "many library searches in a site search are rejected before running",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: aliasedInSiteSearch(`libraryFiles(first: 1) { hasMore }`, 4)},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded},
		},
		{
			// ヘッダーの検索のルールと予約は、一覧をまとめて読むので、多くは並べさせない。
			name:       "many rule lists in a site search are rejected before running",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: aliasedInSiteSearch(`rules(first: 1) { totalCount }`, 14)},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded},
		},
		{
			name:       "many watch rule lists in a site search are rejected before running",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: aliasedInSiteSearch(`watchRules(first: 1) { totalCount }`, 14)},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded},
		},
		{
			name:       "many reservation lists in a site search are rejected before running",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: aliasedInSiteSearch(`reservations(first: 1) { totalCount }`, 14)},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded},
		},
		{
			name:       "many watch reservation lists in a site search are rejected before running",
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: aliasedInSiteSearch(`watchReservations(first: 1) { totalCount }`, 14)},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded},
		},
		{
			name:       "too complex query is rejected",
			opts:       &graph.Options{MaxComplexity: 2},
			req:        request{method: http.MethodPost, contentType: contentTypeJSON, body: viewerQuery, loggedIn: true},
			wantStatus: http.StatusOK,
			wantBody:   []string{complexityLimitExceeded, nullData},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			status, body := newFixture(t, tt.opts).do(t, tt.req)
			assert.Equal(t, tt.wantStatus, status, body)
			for _, want := range tt.wantBody {
				assert.Contains(t, body, want)
			}
		})
	}
}

// aliased は、field をエイリアスで 4 つ並べたクエリの、リクエストの本文を返す。
func aliased(field string) string {
	var query strings.Builder
	query.WriteString("{")
	for i := range 4 {
		fmt.Fprintf(&query, " a%d: %s", i, field)
	}
	query.WriteString(" }")
	body, err := json.Marshal(map[string]string{varQuery: query.String()})
	if err != nil {
		panic(err)
	}

	return string(body)
}

// aliasedInSiteSearch は、1 つの siteSearch の中で field をエイリアスで count 個並べたクエリの、リクエストの本文を返す。
func aliasedInSiteSearch(field string, count int) string {
	var query strings.Builder
	query.WriteString(`{ siteSearch(query: "a") {`)
	for i := range count {
		fmt.Fprintf(&query, " a%d: %s", i, field)
	}
	query.WriteString(" } }")
	body, err := json.Marshal(map[string]string{varQuery: query.String()})
	if err != nil {
		panic(err)
	}

	return string(body)
}

// TestListComplexity は、一覧の子のフィールドを件数に応じて数え、要素ごとに DB を読むフィールドを、多くの件数の一覧では選ばせないことを確認する (#2825)。
func TestListComplexity(t *testing.T) {
	t.Parallel()

	const emptyList = `"recordings":{"edges":[]}`
	const guideRange = `from: "2026-10-10T00:00:00Z", to: "2026-10-18T00:00:00Z"`
	tests := []struct {
		name  string
		query string
		want  string
	}{
		{
			name:  "reading the database many times for each of a few items is allowed",
			query: `{ recordings(first: 20) { edges { node { nextEpisodes { id } } } } }`, want: emptyList,
		},
		{
			name:  "reading the database many times for each of many items is rejected",
			query: `{ recordings(first: 200) { edges { node { nextEpisodes { id } } } } }`, want: complexityLimitExceeded,
		},
		{
			name:  "one database read for each of many items is allowed",
			query: `{ recordings(first: 200) { edges { node { cmSections { from } } } } }`, want: emptyList,
		},
		{
			name: "several database reads for each of many items are rejected",
			query: `{ recordings(first: 200) { edges { node {
				streamQuality { pid } cmSections { from } cmDetection { state } autoCaptions { text } autoCaptionsStatus { state } } } } }`,
			want: complexityLimitExceeded,
		},
		{
			name:  "fields loaded in batches are allowed for many items",
			query: `{ recordings(first: 200) { edges { node { service { id name } dramaEpisode { series { tmdbId } } } } } }`, want: emptyList,
		},
		{
			name: "lists without a page size are counted as many items",
			query: `{ a: pinnedServices { ...reads } b: pinnedServices { ...reads } c: pinnedServices { ...reads } d: pinnedServices { ...reads } }
				fragment reads on Service { videoFormat timeshiftBuffer { from } timeshiftPrograms { startAt } }`,
			want: complexityLimitExceeded,
		},
		{
			name: "the services recorded for timeshift are counted as many items",
			query: `{ a: timeshiftServices { ...reads } b: timeshiftServices { ...reads } c: timeshiftServices { ...reads } d: timeshiftServices { ...reads } }
				fragment reads on Service { videoFormat timeshiftBuffer { from } timeshiftPrograms { startAt } }`,
			want: complexityLimitExceeded,
		},
		{
			name:  "the services of the caption keywords are counted as many items",
			query: `{ captionKeywords { services { id name videoFormat timeshiftBuffer { from } } } }`, want: complexityLimitExceeded,
		},
		{
			name:  "reading each recording of the caption scenes is counted by the number of scenes",
			query: `{ captionScenes(first: 100) { edges { node { recording { nextEpisodes { id } } } } } }`, want: complexityLimitExceeded,
		},
		{
			name:  "searching the database for each program of the guide is rejected",
			query: `{ guide(` + guideRange + `) { programs { ruleKeyword } } }`, want: complexityLimitExceeded,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			body, err := json.Marshal(map[string]string{varQuery: tt.query})
			require.NoError(t, err)
			status, got := newFixture(t, nil).do(t, request{method: http.MethodPost, contentType: contentTypeJSON, loggedIn: true, body: string(body)})
			assert.Equal(t, http.StatusOK, status)
			assert.Contains(t, got, tt.want)
		})
	}
}

// TestFragmentExpansionIsBounded は、フラグメントを展開すると大きくなるクエリを、深さと複雑度の確認で長く待たずに拒むことを確認する (#2367)。
// 各フラグメントが次のフラグメントを 2 回ずつ展開すると、展開した後の大きさはフラグメントの数に対して指数的に増える。
func TestFragmentExpansionIsBounded(t *testing.T) {
	t.Parallel()

	const fragments = 26
	tests := []struct {
		name string
		// spread は、i 番目のフラグメントが、次のフラグメント next を展開する選択。
		spread func(next string) string
	}{
		{
			name:   "fragment spreads the next twice",
			spread: func(next string) string { return "..." + next + " ..." + next },
		},
		{
			name:   "fragment spreads the next in two inline fragments",
			spread: func(next string) string { return "... on Query { ..." + next + " } ... on Query { ..." + next + " }" },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var query strings.Builder
			query.WriteString("{ ...f0 }")
			for i := range fragments {
				fmt.Fprintf(&query, " fragment f%d on Query { %s }", i, tt.spread(fmt.Sprintf("f%d", i+1)))
			}
			fmt.Fprintf(&query, " fragment f%d on Query { viewer { id } }", fragments)
			body, err := json.Marshal(map[string]string{varQuery: query.String()})
			require.NoError(t, err)

			f := newFixture(t, nil)
			started := time.Now()
			status, got := f.do(t, request{method: http.MethodPost, contentType: contentTypeJSON, body: string(body), loggedIn: true})
			assert.Less(t, time.Since(started), 5*time.Second)
			assert.Equal(t, http.StatusOK, status, got)
			assert.Contains(t, got, complexityLimitExceeded)
		})
	}
}

// TestQueryTokensAreLimited は、字句の多すぎるクエリを、検証する前に拒むことを確認する。
// 検証には、同じ名前で並べたフィールドの数の 2 乗に比例する時間がかかる。
func TestQueryTokensAreLimited(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// fields は、並べるフィールドの数。前後の括弧と合わせた数が、クエリの字句の数になる。
		fields     int
		wantStatus int
		wantBody   string
	}{
		{name: "at the limit", fields: graph.MaxQueryTokens - 2, wantStatus: http.StatusOK, wantBody: complexityLimitExceeded},
		{name: "over the limit", fields: graph.MaxQueryTokens - 1, wantStatus: http.StatusUnprocessableEntity, wantBody: parseFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			body, err := json.Marshal(map[string]string{varQuery: "{" + strings.Repeat("__typename ", tt.fields) + "}"})
			require.NoError(t, err)

			f := newFixture(t, nil)
			status, got := f.do(t, request{method: http.MethodPost, contentType: contentTypeJSON, body: string(body), loggedIn: true})
			assert.Equal(t, tt.wantStatus, status, got)
			assert.Contains(t, got, tt.wantBody)
		})
	}
}

// TestSubscriptionOverSSE は、subscription が SSE で届き、送るものがない間も、接続を保つためのコメントが一定の間隔で届くことを確認する (#3069)。
// 何も送らないと、無通信の接続を切るリバースプロキシが購読を切る。
func TestSubscriptionOverSSE(t *testing.T) {
	t.Parallel()

	f := newFixtureWith(t, &graph.Options{HeartbeatInterval: 10 * time.Millisecond}, true)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, f.server.URL+"/graphql", strings.NewReader(`{"query":"subscription { viewerSettingsChanged }"}`))
	require.NoError(t, err)
	r.Header.Set("Content-Type", contentTypeJSON)
	r.Header.Set("Accept", "text/event-stream")
	r.Header.Set("Cookie", auth.CookieName+"="+f.token)
	resp, err := httpclienttest.New(t).Do(r)
	require.NoError(t, err)
	defer func() {
		_ = resp.Body.Close()
	}()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/event-stream")

	// 今のバージョンが SSE の next イベントとして 1 回届いた後は、設定が変わらないので、コメントだけが届く。
	scanner := bufio.NewScanner(resp.Body)
	events, pings := 0, 0
	for pings < 2 && scanner.Scan() {
		switch line := scanner.Text(); {
		case strings.HasPrefix(line, "data: "):
			assert.Contains(t, line, `"viewerSettingsChanged":0`)
			events++
		case line == ": ping" && events > 0:
			pings++
		}
	}
	assert.Equal(t, 1, events)
	assert.Equal(t, 2, pings)
}

// TestSubscriptionEndsWhenSessionIsRevoked は、接続中の subscription (SSE) が、セッションを失効させたら切れることを確認する。
func TestSubscriptionEndsWhenSessionIsRevoked(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		update string
	}{
		{name: "revoked", update: "UPDATE sessions SET revoked_at = now() WHERE user_id = $1"},
		// 購読は始めたときのロールで届けるデータを決めるので、ロールが変わったら切り、つなぎ直させる。
		{name: "role changed", update: "UPDATE users SET role = CASE WHEN role = 'viewer' THEN 'member' ELSE 'viewer' END WHERE id = $1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixtureWith(t, &graph.Options{HeartbeatInterval: 10 * time.Millisecond}, true)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			r, err := http.NewRequestWithContext(ctx, http.MethodPost, f.server.URL+"/graphql", strings.NewReader(`{"query":"subscription { viewerSettingsChanged }"}`))
			require.NoError(t, err)
			r.Header.Set("Content-Type", contentTypeJSON)
			r.Header.Set("Accept", "text/event-stream")
			r.Header.Set("Cookie", auth.CookieName+"="+f.token)
			resp, err := httpclienttest.New(t).Do(r)
			require.NoError(t, err)
			defer func() {
				_ = resp.Body.Close()
			}()
			require.Equal(t, http.StatusOK, resp.StatusCode)
			reader := bufio.NewReader(resp.Body)
			_, err = reader.ReadString('\n')
			require.NoError(t, err)

			_, err = f.pool.Exec(t.Context(), tt.update, f.userID)
			require.NoError(t, err)

			// 使えなくなった後は、応答が終わる。終わらなければ、期限で読み込みが失敗する。
			_, err = io.Copy(io.Discard, reader)
			require.NoError(t, err, "the subscription must end")
		})
	}
}
