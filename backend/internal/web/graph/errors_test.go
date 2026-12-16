package graph_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

// TestDatabaseOutageIsUnavailable は、DB が止まっているための失敗だけを、送り直せば通る UNAVAILABLE にし、
// どちらのエラーでも、詳細を応答に出さないことを確認する (#2814)。
func TestDatabaseOutageIsUnavailable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error
		wantCode graph.Code
		want     string
	}{
		{
			name: "the database is shutting down", err: fmt.Errorf("failed to list services: %w", &pgconn.PgError{Code: "57P01", Message: "detail of the failure"}),
			wantCode: graph.CodeUnavailable, want: "the database is unavailable",
		},
		{
			name: "a query failed", err: fmt.Errorf("failed to list services: %w", &pgconn.PgError{Code: "42703", Message: "detail of the failure"}),
			wantCode: graph.CodeInternal, want: "internal error",
		},
		{name: "another failure", err: errors.New("detail of the failure"), wantCode: graph.CodeInternal, want: "internal error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := graph.PresentError(t.Context(), tt.err)
			assert.Equal(t, tt.want, got.Message)
			assert.Equal(t, map[string]any{"code": tt.wantCode}, got.Extensions)
		})
	}
}
