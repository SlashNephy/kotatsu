package graph_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/jikkyoclient"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/jikkyo"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

// TestServiceJikkyo は、サービスの実況のチャンネルを、対応表と NX-Jikkyo のチャンネルの一覧から返すことを確認する。
func TestServiceJikkyo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// channels は、NX-Jikkyo のチャンネルの一覧の本文。空なら NX-Jikkyo に届かないことにする。
		channels string
		// want は、実況のチャンネルを返すサービスの、放送のサービス ID からの対応。
		want map[int]string
	}{
		{
			name:     "対応表で見つかり、NX-Jikkyo が扱うチャンネルだけを返す",
			channels: `[{"id":"jk1","name":"NHK総合"},{"id":"jk101","name":"NHK BS"}]`,
			// サブチャンネル (0x0401) は、1 つ前のメインチャンネルに寄せる。0x0408 (jk2) と 0x0410 (jk4) は、NX-Jikkyo が扱わない。
			want: map[int]string{0x0400: "jk1", 0x0401: "jk1", 101: "jk101"},
		},
		{
			name:     "NX-Jikkyo に届かなければ、エラーにせずどれも null にする",
			channels: "",
			want:     map[int]string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			nx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.channels == "" {
					w.WriteHeader(http.StatusServiceUnavailable)

					return
				}
				_, _ = w.Write([]byte(tt.channels))
			}))
			t.Cleanup(nx.Close)
			table, err := jikkyo.NewTable(nil, clock.Real{}, nil)
			require.NoError(t, err)
			client := jikkyoclient.NewClient(&jikkyoclient.ClientOptions{NXJikkyoURL: nx.URL, KakologURL: nx.URL, HTTPClient: httpclienttest.New(t), Clock: nil})
			f := newFixture(t, &graph.Options{JikkyoTable: table, JikkyoClient: client})
			f.syncEPG(t)
			enableJikkyo(t, f)

			var got struct {
				Services []struct {
					ServiceID int `json:"serviceId"`
					Jikkyo    *struct {
						ID   string `json:"id"`
						Name string `json:"name"`
					} `json:"jikkyo"`
				} `json:"services"`
			}
			require.Empty(t, f.query(t, `{ services(includeHidden: true) { serviceId jikkyo { id name } } }`, nil, &got))
			require.Len(t, got.Services, 5)
			ids := map[int]string{}
			for _, service := range got.Services {
				if service.Jikkyo != nil {
					ids[service.ServiceID] = service.Jikkyo.ID
				}
			}
			assert.Equal(t, tt.want, ids)
		})
	}
}

// TestServiceJikkyoCanceled は、NX-Jikkyo の応答を待つ間に画面が問い合わせを取り消しても、警告を記録しないことを確認する。
func TestServiceJikkyoCanceled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	release := make(chan struct{})
	nx := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		cancel()
		<-release
	}))
	t.Cleanup(nx.Close)
	t.Cleanup(func() { close(release) })
	table, err := jikkyo.NewTable(nil, clock.Real{}, nil)
	require.NoError(t, err)
	var logs bytes.Buffer
	client := jikkyoclient.NewClient(&jikkyoclient.ClientOptions{NXJikkyoURL: nx.URL, KakologURL: nx.URL, HTTPClient: httpclienttest.New(t), Clock: nil})
	f := newFixture(t, &graph.Options{JikkyoTable: table, JikkyoClient: client, Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	f.syncEPG(t)
	enableJikkyo(t, f)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.server.URL+"/graphql", strings.NewReader(`{"query":"{ services { jikkyo { id } } }"}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", contentTypeJSON)
	req.Header.Set("Cookie", auth.CookieName+"="+f.token)
	resp, err := httpclienttest.New(t).Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
	require.ErrorIs(t, err, context.Canceled)
	// サーバーを閉じると、処理中の問い合わせが終わるまで待つ。
	f.server.Close()
	assert.Empty(t, logs.String())
}

// enableJikkyo は、全体の設定とユーザーの設定の両方で実況を有効にする。
func enableJikkyo(t *testing.T, f *fixture) {
	t.Helper()

	require.Empty(t, f.as(t, "jikkyo-admin", domain.RoleAdmin).query(t, `mutation { updateSystemSettings(input: {commentSources: [NX_JIKKYO]}) { jikkyoEnabled } }`, nil, nil))
	require.Empty(t, f.query(t, `mutation { updatePlayerSettings(input: {jikkyoEnabled: true}) { jikkyoEnabled } }`, nil, nil))
}

// TestServiceJikkyoOptIn は、全体の設定とユーザーの設定の両方で有効なときだけ NX-Jikkyo へ問い合わせ、
// ID は全体の設定だけで決まることを確認する (設計書 0.3、7.4)。
func TestServiceJikkyoOptIn(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		system       bool
		user         bool
		wantJikkyo   bool
		wantChannel  bool
		wantRequests bool
	}{
		{name: "どちらも無効", system: false, user: false, wantJikkyo: false, wantChannel: false, wantRequests: false},
		{name: "全体の設定だけが有効なら、ボタンのための ID だけを返す", system: true, user: false, wantJikkyo: false, wantChannel: true, wantRequests: false},
		{name: "ユーザーの設定だけが有効", system: false, user: true, wantJikkyo: false, wantChannel: false, wantRequests: false},
		{name: "両方が有効", system: true, user: true, wantJikkyo: true, wantChannel: true, wantRequests: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var requests atomic.Int64
			nx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				_, _ = w.Write([]byte(`[{"id":"jk1","name":"NHK総合"}]`))
			}))
			t.Cleanup(nx.Close)
			table, err := jikkyo.NewTable(nil, clock.Real{}, nil)
			require.NoError(t, err)
			client := jikkyoclient.NewClient(&jikkyoclient.ClientOptions{NXJikkyoURL: nx.URL, KakologURL: nx.URL, HTTPClient: httpclienttest.New(t), Clock: nil})
			f := newFixture(t, &graph.Options{JikkyoTable: table, JikkyoClient: client})
			f.syncEPG(t)
			if tt.system {
				require.Empty(t, f.as(t, "jikkyo-admin", domain.RoleAdmin).query(t, `mutation { updateSystemSettings(input: {commentSources: [NX_JIKKYO]}) { jikkyoEnabled } }`, nil, nil))
			}
			if tt.user {
				require.Empty(t, f.query(t, `mutation { updatePlayerSettings(input: {jikkyoEnabled: true}) { jikkyoEnabled } }`, nil, nil))
			}

			var got struct {
				Services []struct {
					ServiceID       int     `json:"serviceId"`
					JikkyoChannelID *string `json:"jikkyoChannelId"`
					Jikkyo          *struct {
						ID string `json:"id"`
					} `json:"jikkyo"`
				} `json:"services"`
			}
			require.Empty(t, f.query(t, `{ services(includeHidden: true) { serviceId jikkyoChannelId jikkyo { id } } }`, nil, &got))
			for _, service := range got.Services {
				if service.ServiceID != 0x0400 {
					continue
				}
				assert.Equal(t, tt.wantJikkyo, service.Jikkyo != nil)
				assert.Equal(t, tt.wantChannel, service.JikkyoChannelID != nil)
			}
			assert.Equal(t, tt.wantRequests, requests.Load() > 0)
		})
	}
}
