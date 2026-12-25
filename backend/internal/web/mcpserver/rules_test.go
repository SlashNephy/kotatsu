package mcpserver_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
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

// TestListRulesWithManyRules は、ルールが多くても、既定の件数で続きを読んでいけば、応答の大きさの上限を超えずに、すべてのルールを 1 回ずつ返すことを確認する。
func TestListRulesWithManyRules(t *testing.T) {
	t.Parallel()

	// 1 回の応答にまとめると、大きさの上限を超える件数にする。
	const rules = 70
	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	user, err := auth.NewUsers(new(clock.Real)).Create(t.Context(), pool, &auth.NewUser{
		Username: "member", DisplayName: "member", Role: domain.RoleMember, PasswordHash: nil,
	})
	require.NoError(t, err)
	logger := slog.New(slog.DiscardHandler)
	f := &fixture{auth: &fakeAuthenticator{enabled: true, userID: user.ID}}
	handler, err := mcpserver.NewHandler(f.auth, graph.NewHandlers(&graph.Options{DB: pool, Logger: logger}).Internal, graph.Schema(), logger)
	require.NoError(t, err)
	f.server = httptest.NewServer(handler)
	t.Cleanup(f.server.Close)
	f.auth.resource = f.server.URL + "/mcp"
	write := f.connect(t, writeAccess, "")
	want := map[string]int{}
	for i := range rules {
		name := fmt.Sprintf("こたつの連続ドラマ%03d", i)
		want[name] = 1
		result, err := write.CallTool(t.Context(), &mcp.CallToolParams{Name: "create_rule", Arguments: map[string]any{varInput: map[string]any{
			"name": name, "settings": map[string]any{},
			"conditions": map[string]any{varKeywords: []map[string]any{{"text": name, "fields": []string{"NAME"}}}},
		}}})
		require.NoError(t, err)
		require.False(t, result.IsError)
	}

	read := f.connect(t, readAccess, "")
	seen := map[string]int{}
	arguments := map[string]any{}
	for {
		result, err := read.CallTool(t.Context(), &mcp.CallToolParams{Name: toolListRules, Arguments: arguments})
		require.NoError(t, err)
		require.Len(t, result.Content, 1)
		text, ok := result.Content[0].(*mcp.TextContent)
		require.True(t, ok)
		require.False(t, result.IsError, text.Text)
		var page struct {
			RuleConnection struct {
				Edges []struct {
					Node struct {
						Name string `json:"name"`
					} `json:"node"`
				} `json:"edges"`
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
			} `json:"ruleConnection"`
		}
		require.NoError(t, json.Unmarshal([]byte(text.Text), &page))
		require.NotEmpty(t, page.RuleConnection.Edges)
		for _, edge := range page.RuleConnection.Edges {
			seen[edge.Node.Name]++
		}
		if !page.RuleConnection.PageInfo.HasNextPage {
			break
		}
		arguments["after"] = page.RuleConnection.PageInfo.EndCursor
	}
	assert.Equal(t, want, seen)
}
