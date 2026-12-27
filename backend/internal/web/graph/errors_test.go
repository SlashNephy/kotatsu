package graph_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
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

			got := graph.PresentError(t.Context(), slog.New(slog.DiscardHandler), tt.err)
			assert.Equal(t, tt.want, got.Message)
			assert.Equal(t, map[string]any{"code": tt.wantCode}, got.Extensions)
		})
	}
}

// TestCanceledRequestsAreNotLogged は、画面が問い合わせを取り消したための失敗は記録せず、ほかの失敗は ERROR で記録することを確認する。
func TestCanceledRequestsAreNotLogged(t *testing.T) {
	t.Parallel()

	alive := func(ctx context.Context) (context.Context, context.CancelFunc) { return ctx, func() {} }
	canceled := func(ctx context.Context) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(ctx)
		cancel()

		return ctx, cancel
	}
	expired := func(ctx context.Context) (context.Context, context.CancelFunc) { return context.WithTimeout(ctx, 0) }

	tests := []struct {
		name    string
		request func(ctx context.Context) (context.Context, context.CancelFunc)
		err     error
		wantLog bool
	}{
		{name: "取り消した問い合わせ", request: canceled, err: fmt.Errorf("failed to list services: %w", context.Canceled), wantLog: false},
		{name: "取り消した後の、ほかの失敗", request: canceled, err: errors.New("the disk is full"), wantLog: true},
		{name: "取り消していない問い合わせの中の取り消し", request: alive, err: fmt.Errorf("failed to list services: %w", context.Canceled), wantLog: true},
		{name: "時間切れ", request: expired, err: fmt.Errorf("failed to list services: %w", context.DeadlineExceeded), wantLog: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := tt.request(t.Context())
			defer cancel()
			var logs bytes.Buffer
			got := graph.PresentError(ctx, slog.New(slog.NewTextHandler(&logs, nil)), tt.err)

			assert.Equal(t, map[string]any{"code": graph.CodeInternal}, got.Extensions)
			if tt.wantLog {
				assert.Contains(t, logs.String(), "level=ERROR")
			} else {
				assert.Empty(t, logs.String())
			}
		})
	}
}
