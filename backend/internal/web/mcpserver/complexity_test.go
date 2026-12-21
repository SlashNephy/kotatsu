package mcpserver_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
	"github.com/SlashNephy/kotatsu/internal/web/mcpserver"
)

// varFirst は、一覧の件数の変数。ほかは、読み取りのツールの名前。
const (
	varFirst             = "first"
	toolGetReservation   = "get_reservation"
	toolGetRule          = "get_rule"
	toolListReservations = "list_reservations"
	toolListRules        = "list_rules"
	toolListServices     = "list_services"
	toolSearchPrograms   = "search_programs"
	toolSearchRecordings = "search_recordings"
)

// TestReadToolsFitComplexityLimit は、読み取りのツールが、受け付ける最大の件数でも、GraphQL の複雑度の上限に収まることを確認する (#2825)。
// 一覧の子のフィールドは件数に応じて数えるので、ツールが返す項目を増やすと、上限を超えて読めなくなるおそれがある。
func TestReadToolsFitComplexityLimit(t *testing.T) {
	t.Parallel()

	const from, to = "2026-10-10T00:00:00Z", "2026-10-11T00:00:00Z"
	keyword := []map[string]any{{"text": "a", "fields": []string{"NAME"}}}
	variables := map[string]map[string]any{
		toolListServices:     {},
		toolSearchPrograms:   {"conditions": map[string]any{"keywords": keyword}, varFirst: 100},
		toolListReservations: {"from": from, "to": to, varFirst: 100},
		toolGetReservation:   {"id": graph.GlobalID("Reservation", uuid.New().String())},
		toolListRules:        {},
		toolGetRule:          {"id": graph.GlobalID("Rule", uuid.New().String())},
		toolSearchRecordings: {"filter": map[string]any{"keywords": keyword}, varFirst: 200},
	}
	pool, err := database.Open(t.Context(), databasetest.New(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	logger := slog.New(slog.DiscardHandler)
	require.NoError(t, database.Migrate(t.Context(), logger, new(clock.Real), pool))
	handler := graph.NewHandlers(&graph.Options{DB: pool, Logger: logger}).Internal
	principal := &auth.Principal{UserID: uuid.New(), Role: domain.RoleAdmin}

	for name, query := range mcpserver.ReadQueries() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			require.Contains(t, variables, name, "add the variables of the new tool with the largest page size")
			body, err := json.Marshal(map[string]any{"query": query, "variables": variables[name]})
			require.NoError(t, err)
			req := httptest.NewRequestWithContext(auth.WithPrincipal(t.Context(), principal), http.MethodPost, "/", strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusOK, rec.Code)
			// 見つからないことのほかは、どのエラーも返さない。
			if !strings.Contains(rec.Body.String(), `"code":"NOT_FOUND"`) {
				assert.NotContains(t, rec.Body.String(), `"errors"`)
			}
		})
	}
}
