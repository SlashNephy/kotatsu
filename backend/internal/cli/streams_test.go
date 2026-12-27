package cli_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/registry"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
)

// TestTenbanServesStreams は、tenban が、映像の配信 (/internal/streams/*) を echo のルーターで受け (#1606)、
// mux のときと同じく、セッションの Cookie で認可し、パスの名前付きの部分をハンドラーに渡すことを確認する。
// この tenban には、チューナーサーバーも kyusu もないので、届いた配信は、流せずに終わる。
func TestTenbanServesStreams(t *testing.T) {
	t.Parallel()

	base, pool := startTenban(t)
	clk := new(clock.Real)
	user, err := auth.NewUsers(clk).Create(t.Context(), pool, &auth.NewUser{
		Username: "streams", DisplayName: "Streams", Role: domain.RoleViewer, PasswordHash: nil,
	})
	require.NoError(t, err)
	session, _, err := auth.NewSessions(nil).Create(t.Context(), pool, user.ID, nil)
	require.NoError(t, err)
	const (
		live      = "/internal/streams/services/3273601024"
		recording = "/internal/streams/recordings/0199d000-0000-7000-8000-000000000999"
		// timeshift は、kyusu へプロキシする HLS のバッファの ID (<サービス>-<時刻>)。直に流すバッファは、サービスの ID と ?from= で選ぶ。
		timeshift = "/internal/streams/timeshift/3273601024-1763000000"
	)

	tests := []struct {
		name       string
		method     string
		path       string
		session    string
		wantStatus int
		wantAllow  string
	}{
		{name: "live without session", method: http.MethodGet, path: live, session: "", wantStatus: http.StatusUnauthorized, wantAllow: ""},
		{name: "live", method: http.MethodGet, path: live, session: session, wantStatus: http.StatusServiceUnavailable, wantAllow: ""},
		{name: "live HEAD", method: http.MethodHead, path: live, session: session, wantStatus: http.StatusServiceUnavailable, wantAllow: ""},
		{name: "live with invalid ID", method: http.MethodGet, path: "/internal/streams/services/abc", session: session, wantStatus: http.StatusBadRequest, wantAllow: ""},
		{name: "data broadcast", method: http.MethodGet, path: live + "/data-broadcast", session: session, wantStatus: http.StatusServiceUnavailable, wantAllow: ""},
		{name: "live HLS", method: http.MethodGet, path: live + "/hls/720p/0/index.m3u8", session: session, wantStatus: http.StatusServiceUnavailable, wantAllow: ""},
		{name: "recording", method: http.MethodGet, path: recording, session: session, wantStatus: http.StatusNotFound, wantAllow: ""},
		{name: "recording HLS", method: http.MethodGet, path: recording + "/hls/720p/0/index.m3u8", session: session, wantStatus: http.StatusServiceUnavailable, wantAllow: ""},
		// :file と :id は、包んだハンドラーが r.PathValue で読む。読めない形なら 400 になる。
		{name: "recording file with invalid file ID", method: http.MethodGet, path: recording + "/files/a.txt", session: session, wantStatus: http.StatusBadRequest, wantAllow: ""},
		{name: "timeshift without from", method: http.MethodGet, path: "/internal/streams/timeshift/3273601024", session: session, wantStatus: http.StatusBadRequest, wantAllow: ""},
		{name: "recording file", method: http.MethodGet, path: recording + "/files/0199d000-0000-7000-8000-000000000001", session: session, wantStatus: http.StatusNotFound, wantAllow: ""},
		{name: "timeshift with invalid ID", method: http.MethodGet, path: "/internal/streams/timeshift/3273601024-x", session: session, wantStatus: http.StatusBadRequest, wantAllow: ""},
		{name: "timeshift HLS", method: http.MethodGet, path: timeshift + "/hls/720p/0/index.m3u8", session: session, wantStatus: http.StatusServiceUnavailable, wantAllow: ""},
		{name: "POST to live", method: http.MethodPost, path: live, session: session, wantStatus: http.StatusMethodNotAllowed, wantAllow: "GET, HEAD"},
		{name: "probe without session", method: http.MethodGet, path: "/internal/streams/probe?bytes=65536", session: "", wantStatus: http.StatusUnauthorized, wantAllow: ""},
		{name: "probe", method: http.MethodGet, path: "/internal/streams/probe?bytes=65536", session: session, wantStatus: http.StatusOK, wantAllow: ""},
		{name: "unknown stream path", method: http.MethodGet, path: "/internal/streams/nope", session: session, wantStatus: http.StatusNotFound, wantAllow: ""},
	}
	client := httpclienttest.New(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			status, allow, body := doAuthRequest(t, client, tt.method, base+tt.path, tt.session, "")
			assert.Equal(t, tt.wantStatus, status, body)
			assert.Equal(t, tt.wantAllow, allow)
		})
	}
}

// TestTenbanStreamsLive は、echo のルーターで受けたライブ視聴の配信が、チューナーサーバーの TS をそのまま流すことを確認する (#1606)。
func TestTenbanStreamsLive(t *testing.T) {
	t.Parallel()

	ts := bytes.Repeat(append([]byte{0x47, 0x1F, 0xFF, 0x10}, make([]byte, 184)...), 64)
	tuner := httptest.NewServer(faketuner.New(faketuner.DefaultOptions(time.Now(), ts)))
	t.Cleanup(tuner.Close)
	base, pool := startTenbanWithEnv(t, map[string]string{"KOTATSU_TUNER_URL": tuner.URL})
	clk := new(clock.Real)
	user, err := auth.NewUsers(clk).Create(t.Context(), pool, &auth.NewUser{
		Username: "live", DisplayName: "Live", Role: domain.RoleViewer, PasswordHash: nil,
	})
	require.NoError(t, err)
	session, _, err := auth.NewSessions(nil).Create(t.Context(), pool, user.ID, nil)
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/internal/streams/services/3273601024", http.NoBody)
	require.NoError(t, err)
	req.Header.Set("Cookie", auth.CookieName+"="+session)
	resp, err := httpclienttest.New(t).Do(req)
	require.NoError(t, err)
	defer func() {
		_ = resp.Body.Close()
	}()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "video/mp2t", resp.Header.Get("Content-Type"))
	// 流れ続ける配信なので、TS のパケットを 8 つ読んだら切る。
	packet := make([]byte, 188*8)
	_, err = io.ReadFull(resp.Body, packet)
	require.NoError(t, err)
	assert.Equal(t, ts[:len(packet)], packet)
}

// TestTenbanAbortsCutOffHLS は、kyusu の応答がセグメントの途中で切れたら、tenban のルーターとミドルウェアを通しても、
// クライアントへの応答が打ち切られ、panic のスタックをログに残さないことを確認する。
func TestTenbanAbortsCutOffHLS(t *testing.T) {
	t.Parallel()

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, 188*1000))
		_ = http.NewResponseController(w).Flush()
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(backend.Close)
	var mu sync.Mutex
	var buf bytes.Buffer
	base, pool := startTenbanWithLogger(t, slog.New(slog.NewJSONHandler(&lockedWriter{mu: &mu, w: &buf}, nil)), nil)
	clk := new(clock.Real)
	require.NoError(t, registry.New(pool, clk, uuid.New()).Register(t.Context(), roleKyusu, backend.Listener.Addr().String()))
	user, err := auth.NewUsers(clk).Create(t.Context(), pool, &auth.NewUser{
		Username: "cutoff", DisplayName: "Cut Off", Role: domain.RoleViewer, PasswordHash: nil,
	})
	require.NoError(t, err)
	session, _, err := auth.NewSessions(nil).Create(t.Context(), pool, user.ID, nil)
	require.NoError(t, err)

	client := httpclienttest.New(t)
	for _, path := range []string{
		"/internal/streams/services/3273601024/hls/720p/0/segment00001.ts",
		"/internal/streams/recordings/0199d000-0000-7000-8000-000000000999/hls/720p/0/segment00001.ts",
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+path, http.NoBody)
		require.NoError(t, err)
		req.Header.Set("Cookie", auth.CookieName+"="+session)
		resp, err := client.Do(req)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		_, err = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		require.ErrorIs(t, err, io.ErrUnexpectedEOF, path)
	}

	mu.Lock()
	defer mu.Unlock()
	logs := buf.String()
	assert.Equal(t, 2, strings.Count(logs, "the response from kyusu was cut off"), logs)
	assert.NotContains(t, logs, "panic")
	assert.NotContains(t, logs, `"level":"ERROR"`)
}

// TestTenbanRejectsCrossSiteStreams は、映像の配信 (/internal/streams/*) が、ほかのサイトから遷移した要求 (Sec-Fetch-Site: cross-site) を
// 拒否することを確認する (#2372、設計書 9.5)。セッションの Cookie は SameSite=Lax なので、ほかのサイトのリンクを踏ませると、Cookie が付いて届く。
// 画面からの要求 (same-origin)、URL を直に開いた要求 (none)、ヘッダーを送らない外部のプレイヤーは、今までどおり受け付ける。
func TestTenbanRejectsCrossSiteStreams(t *testing.T) {
	t.Parallel()

	base, pool := startTenban(t)
	clk := new(clock.Real)
	user, err := auth.NewUsers(clk).Create(t.Context(), pool, &auth.NewUser{
		Username: "crosssite", DisplayName: "Cross Site", Role: domain.RoleViewer, PasswordHash: nil,
	})
	require.NoError(t, err)
	session, _, err := auth.NewSessions(nil).Create(t.Context(), pool, user.ID, nil)
	require.NoError(t, err)
	const (
		live       = "/internal/streams/services/3273601024"
		recording  = "/internal/streams/recordings/0199d000-0000-7000-8000-000000000999"
		probe      = "/internal/streams/probe?bytes=65536"
		crossSite  = "cross-site"
		sameOrigin = "same-origin"
	)

	// 受け付けたときの応答は、TestTenbanServesStreams と同じく、チューナーサーバーも kyusu もない tenban のもの。
	tests := []struct {
		name       string
		path       string
		site       string
		wantStatus int
	}{
		{name: "ライブにほかのサイトから", path: live, site: crossSite, wantStatus: http.StatusForbidden},
		{name: "データ放送にほかのサイトから", path: live + "/data-broadcast", site: crossSite, wantStatus: http.StatusForbidden},
		{name: "ライブの HLS にほかのサイトから", path: live + "/hls/720p/0/index.m3u8", site: crossSite, wantStatus: http.StatusForbidden},
		{name: "録画にほかのサイトから", path: recording, site: crossSite, wantStatus: http.StatusForbidden},
		{name: "プローブにほかのサイトから", path: probe, site: crossSite, wantStatus: http.StatusForbidden},
		{name: "ライブを画面から", path: live, site: sameOrigin, wantStatus: http.StatusServiceUnavailable},
		{name: "ライブを同じサイトから", path: live, site: "same-site", wantStatus: http.StatusServiceUnavailable},
		{name: "ライブの URL を直に開いた", path: live, site: "none", wantStatus: http.StatusServiceUnavailable},
		{name: "ライブにヘッダーなし", path: live, site: "", wantStatus: http.StatusServiceUnavailable},
		{name: "録画を画面から", path: recording, site: sameOrigin, wantStatus: http.StatusNotFound},
		{name: "プローブを画面から", path: probe, site: sameOrigin, wantStatus: http.StatusOK},
	}
	client := httpclienttest.New(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+tt.path, http.NoBody)
			require.NoError(t, err)
			req.Header.Set("Cookie", auth.CookieName+"="+session)
			if tt.site != "" {
				req.Header.Set("Sec-Fetch-Site", tt.site)
			}
			resp, err := client.Do(req)
			require.NoError(t, err)
			defer func() {
				_ = resp.Body.Close()
			}()
			assert.Equal(t, tt.wantStatus, resp.StatusCode)
		})
	}
}
