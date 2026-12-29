package cli_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/cli"
	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
)

// TestTenbanServesEPGStationAPI は、tenban が EPGStation 互換の API (/api/epgstation/api/*) を、API トークンでだけ受け付けることを確認する
// (#431、設計書 9.8)。セッションの Cookie では受け付けない。チューナーサーバーを設定していないので、ロゴとライブ視聴は 503 になる。
// あわせて、外部プレイヤー向けの /api/streams/* は署名だけで、画面の /internal/streams/* はセッションだけで認可することを確認する (#1605)。
// epgstationVersionPath は、EPGStation 互換の API のバージョンを返す端点。
const epgstationVersionPath = "/api/epgstation/api/version"

// 認可を通ったら、ない録画は 404 になるので、401 と分けて見られる。
func TestTenbanServesEPGStationAPI(t *testing.T) {
	t.Parallel()

	dbConfig := databasetest.New(t)
	env := testEnv()
	env["KOTATSU_DATABASE_URL"] = dbConfig.URL.Value()
	opts := cli.DefaultOptions(slog.New(slog.DiscardHandler))
	opts.LookupEnv = func(key string) (string, bool) {
		v, ok := env[key]

		return v, ok
	}
	opts.Roles = filterRoles(opts.Roles, roleTenban)
	addresses := make(chan string, 1)
	opts.RunRegistry = func(ctx context.Context, _ *slog.Logger, _ *cli.Deps, _ []string, listenAddr string) error {
		addresses <- listenAddr
		<-ctx.Done()

		return nil
	}
	migrateCmd := cli.NewCommand(opts)
	migrateCmd.SetArgs([]string{subcommandMigrate})
	require.NoError(t, migrateCmd.ExecuteContext(t.Context()))

	pool, err := database.Open(t.Context(), dbConfig)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	clk := new(clock.Real)
	user, err := auth.NewUsers(clk).Create(t.Context(), pool, &auth.NewUser{
		Username: adminUsername, DisplayName: "こたつ", Role: domain.RoleViewer, PasswordHash: nil,
	})
	require.NoError(t, err)
	session, _, err := auth.NewSessions(nil).Create(t.Context(), pool, user.ID, nil)
	require.NoError(t, err)
	token, _, err := auth.NewAPITokens(pool, clk, audit.NewRecorder(clk)).Create(t.Context(), audit.User(user.ID), user.ID, "kiririn")
	require.NoError(t, err)
	// 外部プレイヤー用の署名付き URL は、管理者が有効にしている間だけ受け付ける (#1755)。
	_, err = settings.NewStore(clk, audit.NewRecorder(clk)).Update(t.Context(), pool, audit.System("test"), &settings.Changes{ExternalPlayerURLsEnabled: new(true), EPGStationAPIEnabled: new(true)})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	cmd := cli.NewCommand(opts)
	cmd.SetArgs([]string{roleTenban})
	done := make(chan error, 1)
	go func() {
		done <- cmd.ExecuteContext(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		assert.NoError(t, <-done)
	})
	base := "http://" + <-addresses
	signer, err := stream.NewSigner(testKeyMaterial)
	require.NoError(t, err)
	missing := "/recordings/0199d000-0000-7000-8000-000000000999"
	expiresAt := clk.Now().Add(stream.LiveURLLifetime)

	tests := []struct {
		name   string
		path   string
		cookie bool
		bearer bool
		want   int
		// head は、GET ではなく HEAD で送るかどうか。http.ServeMux の GET のパターンは HEAD にも答えたので、echo に移しても答える (#1606)。
		head bool
	}{
		{name: "トークン", path: epgstationVersionPath, cookie: false, bearer: true, want: http.StatusOK},
		{name: "セッションの Cookie だけ", path: epgstationVersionPath, cookie: true, bearer: false, want: http.StatusUnauthorized},
		{name: "どちらもない", path: "/api/epgstation/api/channels", cookie: false, bearer: false, want: http.StatusUnauthorized},
		{name: "ロゴ", path: "/api/epgstation/api/channels/3273601024/logo", cookie: false, bearer: true, want: http.StatusServiceUnavailable},
		{name: "ライブ視聴", path: "/api/epgstation/api/streams/live/3273601024/m2ts?mode=0", cookie: false, bearer: true, want: http.StatusServiceUnavailable},
		{name: "ない録画の動画", path: "/api/epgstation/api/videos/999999", cookie: false, bearer: true, want: http.StatusNotFound},
		{name: "ない録画のサムネイル", path: "/api/epgstation/api/thumbnails/999999", cookie: false, bearer: true, want: http.StatusNotFound},
		{name: "用意していない API", path: "/api/epgstation/api/reserves", cookie: false, bearer: true, want: http.StatusNotFound},
		{name: "用意していない API にトークンなし", path: "/api/epgstation/api/reserves", cookie: false, bearer: false, want: http.StatusUnauthorized},
		{name: "ない録画", path: "/api/epgstation/api/recorded/999999", cookie: false, bearer: true, want: http.StatusNotFound},
		{name: "用意していない API の深いパス", path: "/api/epgstation/api/reserves/1/detail", cookie: false, bearer: true, want: http.StatusNotFound},
		{name: "トークンを HEAD で", path: epgstationVersionPath, cookie: false, bearer: true, want: http.StatusOK, head: true},
		// 録画の ID は、包んだハンドラーが r.PathValue("id") で読む。数でなければ 400 になる。
		{name: "録画の ID が数でない", path: "/api/epgstation/api/recorded/abc", cookie: false, bearer: true, want: http.StatusBadRequest},
		{name: "前の EPGStation 互換のパス", path: "/api/version", cookie: false, bearer: true, want: http.StatusNotFound},
		{name: "署名付き URL", path: issueSigned(t, pool, signer, stream.SignedPathPrefix+missing[1:], user.ID, expiresAt), cookie: false, bearer: false, want: http.StatusNotFound},
		{name: "署名付き URL を HEAD で", path: issueSigned(t, pool, signer, stream.SignedPathPrefix+missing[1:], user.ID, expiresAt), cookie: false, bearer: false, want: http.StatusNotFound, head: true},
		// 配信のハンドラーは、r.PathValue("id") で録画とサービスを読む。読めなければ 400 になる。
		// この tenban にはチューナーサーバーがないので、ライブ視聴は 503 になる。
		{name: "署名付き URL のライブ視聴", path: issueSigned(t, pool, signer, stream.SignedPathPrefix+"services/3273601024", user.ID, expiresAt), cookie: false, bearer: false, want: http.StatusServiceUnavailable},
		{name: "署名付き URL の録画の ID が違う形", path: issueSigned(t, pool, signer, stream.SignedPathPrefix+"recordings/abc", user.ID, expiresAt), cookie: false, bearer: false, want: http.StatusBadRequest},
		{name: "署名付き URL の経路にセッションの Cookie だけ", path: stream.SignedPathPrefix + missing[1:], cookie: true, bearer: false, want: http.StatusUnauthorized},
		{name: "画面の経路にセッションの Cookie", path: "/internal/streams" + missing, cookie: true, bearer: false, want: http.StatusNotFound},
		{name: "画面の経路の知らないパス", path: "/internal/nope", cookie: true, bearer: false, want: http.StatusNotFound},
		{name: "GraphQL の下の知らないパス", path: "/internal/graphql/nope", cookie: true, bearer: false, want: http.StatusNotFound},
		{name: "画面の経路に署名だけ", path: signer.Sign("/internal/streams"+missing, user.ID, uuid.New(), expiresAt).URL, cookie: false, bearer: false, want: http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			method := http.MethodGet
			if tt.head {
				method = http.MethodHead
			}
			req, err := http.NewRequestWithContext(t.Context(), method, base+tt.path, http.NoBody)
			require.NoError(t, err)
			if tt.cookie {
				req.Header.Set("Cookie", auth.CookieName+"="+session)
			}
			if tt.bearer {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			resp, err := httpclienttest.New(t).Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.Equal(t, tt.want, resp.StatusCode)
			// EPGStation 互換の API は、認証や共有のハンドラーのエラーも、EPGStation と同じ形の JSON で返す (#3350)。
			if strings.HasPrefix(tt.path, "/api/epgstation/") && tt.want >= http.StatusBadRequest {
				var body struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
				}
				require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
				assert.Equal(t, tt.want, body.Code)
				assert.NotEmpty(t, body.Message)
			}
		})
	}
}

// issueSigned は、userID が resource を expiresAt まで見られる URL の記録を作り、その記録で署名した URL を返す (#1757)。
func issueSigned(t *testing.T, pool *pgxpool.Pool, signer *stream.Signer, resource string, userID uuid.UUID, expiresAt time.Time) string {
	t.Helper()

	clk := new(clock.Real)
	urlID := uuid.New()
	err := auth.NewStreamURLs(pool, clk, audit.NewRecorder(clk), nil).Create(t.Context(), audit.User(userID), &auth.NewStreamURL{
		ID: urlID, UserID: userID, Resource: resource, TargetName: "こたつテスト1", ExpiresAt: expiresAt,
	})
	require.NoError(t, err)

	return signer.Sign(resource, userID, urlID, expiresAt).URL
}

// TestTenbanHidesEPGStationAPIWhileDisabled は、管理者が EPGStation 互換の API を有効にしていなければ、
// 正しいトークンでも、API があることを通知しないよう 404 を返し、有効にしたら答えることを確認する (#1769)。
func TestTenbanHidesEPGStationAPIWhileDisabled(t *testing.T) {
	t.Parallel()

	base, pool := startTenban(t)
	clk := new(clock.Real)
	user, err := auth.NewUsers(clk).Create(t.Context(), pool, &auth.NewUser{Username: "epgstation", DisplayName: "EPGStation", Role: domain.RoleMember, PasswordHash: nil})
	require.NoError(t, err)
	token, _, err := auth.NewAPITokens(pool, clk, audit.NewRecorder(clk)).Create(t.Context(), audit.User(user.ID), user.ID, "kiririn")
	require.NoError(t, err)
	get := func(t *testing.T, bearer string) int {
		t.Helper()

		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+epgstationVersionPath, http.NoBody)
		require.NoError(t, err)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := httpclienttest.New(t).Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()

		return resp.StatusCode
	}

	// 順に設定を変えるので、行ごとに並行させない。
	tests := []struct {
		name       string
		enabled    *bool
		wantStatus int
	}{
		{name: "既定では無効", enabled: nil, wantStatus: http.StatusNotFound},
		{name: "有効にした", enabled: new(true), wantStatus: http.StatusOK},
		{name: "無効に戻した", enabled: new(false), wantStatus: http.StatusNotFound},
	}
	for _, tt := range tests {
		if tt.enabled != nil {
			_, err := settings.NewStore(clk, audit.NewRecorder(clk)).Update(t.Context(), pool, audit.System("test"), &settings.Changes{EPGStationAPIEnabled: tt.enabled})
			require.NoError(t, err)
		}
		assert.Equal(t, tt.wantStatus, get(t, token), tt.name)
	}
	// 無効の間は、トークンを確認する前に 404 を返すので、トークンがなくても 401 にしない。
	assert.Equal(t, http.StatusNotFound, get(t, ""), "without a token while disabled")
}
