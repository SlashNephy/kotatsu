package cli_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/registry"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/web/streamapi"
)

// gzipCoding は、gzip の Accept-Encoding と Content-Encoding の値。
const gzipCoding = "gzip"

// TestTenbanCompressesResponses は、tenban が、画面とクライアントが繰り返し読む大きなテキストの応答だけを gzip で圧縮し、
// 映像、プローブのデータ、秘密の値を含む応答を圧縮しないことを、ルートごとに確認する (設計書 9.1)。
func TestTenbanCompressesResponses(t *testing.T) {
	t.Parallel()

	base, pool := startTenban(t)
	clk := new(clock.Real)
	user, err := auth.NewUsers(clk).Create(t.Context(), pool, &auth.NewUser{
		Username: "compress", DisplayName: "Compress", Role: domain.RoleAdmin, PasswordHash: nil,
	})
	require.NoError(t, err)
	session, _, err := auth.NewSessions(nil).Create(t.Context(), pool, user.ID, nil)
	require.NoError(t, err)
	apiToken, _, err := auth.NewAPITokens(pool, clk, audit.NewRecorder(clk)).Create(t.Context(), audit.User(user.ID), user.ID, "compress")
	require.NoError(t, err)
	iptvToken, _, err := auth.NewIPTVFeeds(pool, clk, audit.NewRecorder(clk)).Create(t.Context(), audit.User(user.ID), user.ID)
	require.NoError(t, err)
	_, err = settings.NewStore(clk, audit.NewRecorder(clk)).Update(t.Context(), pool, audit.System("test"),
		&settings.Changes{EPGStationAPIEnabled: new(true), IPTVFeedsEnabled: new(true)})
	require.NoError(t, err)
	// サービスの一覧を、圧縮する大きさ (1 KiB) より大きくする。
	_, err = pool.Exec(t.Context(), `INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 0)`)
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		SELECT 3273600000 + sid, 32736, sid, 'こたつテスト' || sid, 'こたつテスト' || sid, 1, 'GR', '27', now(), now() FROM generate_series(1024, 1063) AS sid`)
	require.NoError(t, err)

	// kyusu の代わりに、プレイリストと、同じ内容を繰り返すセグメントを返す。セグメントは圧縮すれば縮むので、圧縮したかを大きさでも見分けられる。
	fakeKyusu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/"+kyusu.PlaylistName) {
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, "#EXTM3U\n"+strings.Repeat("#EXTINF:2.0,\nsegment.ts\n", 1000))

			return
		}
		w.Header().Set("Content-Type", "video/mp2t")
		_, _ = w.Write(bytes.Repeat([]byte{0x47, 0x1F, 0xFF, 0x10}, 47*64))
	}))
	t.Cleanup(fakeKyusu.Close)
	// ハートビートを書き続けないので、並列のテストの順番を待つ間に止まったとみなされないよう、先の時刻で登録する。
	require.NoError(t, registry.New(pool, clocktest.NewFake(time.Now().Add(time.Hour)), uuid.New()).Register(t.Context(), kyusu.Role, strings.TrimPrefix(fakeKyusu.URL, "http://")))

	const (
		liveHLS      = "/internal/streams/services/3273601024/hls/720p/0/"
		recordingHLS = "/internal/streams/recordings/0199d000-0000-7000-8000-000000000999/hls/720p/0/"
		timeshiftHLS = "/internal/streams/timeshift/3273601024-1763000000/hls/720p/0/"
		segment      = "segment0.ts"
	)
	tests := []struct {
		name   string
		method string
		path   string
		body   string
		// accept は、Accept-Encoding の値。空なら gzip。
		accept     string
		compressed bool
		// large は、圧縮しない応答が、大きさだけなら圧縮する大きさであることを確認するかどうか。
		large bool
	}{
		{name: "GraphQL の大きな応答", method: http.MethodPost, path: graphQLPath, body: screenRequest(t, "servicesQuery"), compressed: true},
		{name: "GraphQL の小さな応答", method: http.MethodPost, path: graphQLPath, body: screenRequest(t, rootViewerQuery), compressed: false},
		// Webhook の URL は、それ自体が秘密のトークンを含むことがある (設計書 9.5)。
		{name: "Webhook の URL を含む GraphQL の応答", method: http.MethodPost, path: graphQLPath, body: screenRequest(t, "integrationsQuery"), compressed: false, large: true},
		{name: "gzip を拒むクライアント", method: http.MethodPost, path: graphQLPath, body: screenRequest(t, "servicesQuery"), accept: "gzip;q=0, *", compressed: false},
		{name: "ライブ視聴のプレイリスト", method: http.MethodGet, path: liveHLS + kyusu.PlaylistName, compressed: true},
		{name: "録画のプレイリスト", method: http.MethodGet, path: recordingHLS + kyusu.PlaylistName, compressed: true},
		{name: "タイムシフトのプレイリスト", method: http.MethodGet, path: timeshiftHLS + kyusu.PlaylistName, compressed: true},
		{name: "プレイリストの HEAD", method: http.MethodHead, path: recordingHLS + kyusu.PlaylistName, compressed: false},
		{name: "ライブ視聴のセグメント", method: http.MethodGet, path: liveHLS + segment, compressed: false},
		{name: "録画のセグメント", method: http.MethodGet, path: recordingHLS + segment, compressed: false},
		// 回線の速さを計測するデータなので、圧縮すると計測を誤る (設計書 7.3)。
		{name: "プローブのデータ", method: http.MethodGet, path: streamapi.ProbePath + "?bytes=65536", compressed: false},
		{name: "EPGStation 互換の API", method: http.MethodGet, path: "/api/epgstation/api/channels", compressed: true},
		// M3U と XMLTV は、本文に配信の URL の秘密の値を含む。
		{name: "IPTV の M3U", method: http.MethodGet, path: "/api/iptv/" + iptvToken + "/channels.m3u", compressed: false},
		{name: "IPTV の XMLTV", method: http.MethodGet, path: "/api/iptv/" + iptvToken + "/guide.xml", compressed: false},
	}
	client := httpclienttest.New(t)
	fetch := func(t *testing.T, method, path, body, accept string) (http.Header, []byte) {
		t.Helper()

		req, err := http.NewRequestWithContext(t.Context(), method, base+path, strings.NewReader(body))
		require.NoError(t, err)
		// 明示して送ると、net/http のクライアントは応答を展開しない。
		req.Header.Set("Accept-Encoding", accept)
		req.Header.Set("Authorization", "Bearer "+apiToken)
		req.Header.Set("Cookie", auth.CookieName+"="+session)
		if body != "" {
			req.Header.Set("Content-Type", jsonContentType)
		}
		resp, err := client.Do(req)
		require.NoError(t, err)
		defer func() {
			_ = resp.Body.Close()
		}()
		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode, string(raw))

		return resp.Header, raw
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			accept := tt.accept
			if accept == "" {
				accept = gzipCoding
			}
			header, got := fetch(t, tt.method, tt.path, tt.body, accept)
			if !tt.compressed {
				assert.Empty(t, header.Get("Content-Encoding"))
				assert.NotContains(t, string(got), `"errors"`)
				if tt.large {
					assert.GreaterOrEqual(t, len(got), 1<<10, "the response must be large enough to be compressed")
				}

				return
			}
			require.Equal(t, gzipCoding, header.Get("Content-Encoding"), string(got))
			plainHeader, want := fetch(t, tt.method, tt.path, tt.body, "identity")
			assert.Empty(t, plainHeader.Get("Content-Encoding"))
			assert.Equal(t, plainHeader.Get("Content-Type"), header.Get("Content-Type"))
			assert.Equal(t, plainHeader.Get("Cache-Control"), header.Get("Cache-Control"))
			assert.Less(t, len(got), len(want)/2)
			zr, err := gzip.NewReader(bytes.NewReader(got))
			require.NoError(t, err)
			decoded, err := io.ReadAll(zr)
			require.NoError(t, err)
			assert.Equal(t, string(want), string(decoded))
		})
	}
}
