package graph_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/web/httpserver"
)

// TestSecretResponsesAreNotCompressed は、秘密の値を返す操作の応答だけを、圧縮から外すことを確認する (設計書 9.5)。
func TestSecretResponsesAreNotCompressed(t *testing.T) {
	t.Parallel()

	admin := newFixture(t, nil).as(t, adminName, domain.RoleAdmin)
	server := httptest.NewServer(httpserver.Compress(admin.server.Config.Handler))
	t.Cleanup(server.Close)
	// repeat は、field を別名で繰り返し、応答を圧縮する大きさ (1 KiB) より大きくする。
	repeat := func(field string) string {
		var b strings.Builder
		for i := range 100 {
			fmt.Fprintf(&b, " alias%d: %s", i, field)
		}

		return b.String()
	}

	tests := []struct {
		name       string
		query      string
		compressed bool
	}{
		{name: "ordinary query", query: `{ viewer {` + repeat("username") + ` } }`, compressed: true},
		// Webhook の URL は、それ自体が秘密のトークンを含むことがある。
		{name: "query with webhook URLs", query: `{ webhooks { url } viewer {` + repeat("username") + ` } }`, compressed: false},
		{name: "mutation", query: `mutation { updateSystemSettings(input: {epgstationApiEnabled: true}) {` + repeat("epgstationApiEnabled") + ` } }`, compressed: false},
	}
	client := httpclienttest.New(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			body, err := json.Marshal(struct {
				Query string `json:"query"`
			}{Query: tt.query})
			require.NoError(t, err)
			r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/graphql", strings.NewReader(string(body)))
			require.NoError(t, err)
			r.Header.Set("Content-Type", contentTypeJSON)
			r.Header.Set("Accept-Encoding", "gzip")
			r.Header.Set("Cookie", auth.CookieName+"="+admin.token)
			resp, err := client.Do(r)
			require.NoError(t, err)
			defer func() {
				_ = resp.Body.Close()
			}()
			got, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, resp.StatusCode)
			if tt.compressed {
				assert.Equal(t, "gzip", resp.Header.Get("Content-Encoding"))

				return
			}
			assert.Empty(t, resp.Header.Get("Content-Encoding"))
			assert.Greater(t, len(got), 1<<10)
			assert.NotContains(t, string(got), `"errors"`)
		})
	}
}
