package database_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
)

func TestIsUnavailable(t *testing.T) {
	t.Parallel()

	refused := &net.OpError{Op: "dial", Net: "tcp", Source: nil, Addr: nil, Err: syscall.ECONNREFUSED}
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "connection refused", err: fmt.Errorf("failed to renew: %w", refused), want: true},
		{name: "connection already closed", err: fmt.Errorf("failed to commit: %w", pgconn.ErrConnClosed), want: true},
		{name: "connection lost in the middle", err: fmt.Errorf("failed to read: %w", io.ErrUnexpectedEOF), want: true},
		{name: "server shutting down", err: &pgconn.PgError{Code: "57P01"}, want: true},
		{name: "server starting up", err: &pgconn.PgError{Code: "57P03"}, want: true},
		{name: "query timed out", err: fmt.Errorf("failed to renew: %w", context.DeadlineExceeded), want: true},
		{name: "unique violation", err: &pgconn.PgError{Code: "23505"}, want: false},
		{name: "statement timeout", err: &pgconn.PgError{Code: "57014"}, want: false},
		{name: "unrelated error", err: errors.New("the pool is not mounted"), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, database.IsUnavailable(tt.err))
		})
	}
}

// TestIsServerDown は、DB のエラーと決められるものだけを返し、ほかのサーバーとの通信の失敗も混ざるエラーを含めないことを確認する (#2814)。
func TestIsServerDown(t *testing.T) {
	t.Parallel()

	config, err := pgconn.ParseConfig("postgres://postgres@127.0.0.1:9/postgres?sslmode=disable")
	require.NoError(t, err)
	_, connectErr := pgconn.ConnectConfig(t.Context(), config)
	require.Error(t, connectErr)
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "cannot connect to the database", err: fmt.Errorf("failed to list services: %w", connectErr), want: true},
		{name: "server shutting down", err: &pgconn.PgError{Code: "57P01"}, want: true},
		{name: "server starting up", err: &pgconn.PgError{Code: "57P03"}, want: true},
		{name: "another server closed the connection", err: &net.OpError{Op: "read", Net: "tcp4", Source: nil, Addr: nil, Err: syscall.ECONNRESET}, want: false},
		{name: "timed out", err: context.DeadlineExceeded, want: false},
		{name: "constraint violation", err: &pgconn.PgError{Code: "23505"}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, database.IsServerDown(tt.err))
		})
	}
}

func TestIsTransient(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "connection lost in the middle", err: fmt.Errorf("failed to read: %w", io.ErrUnexpectedEOF), want: true},
		{name: "serialization failure", err: fmt.Errorf("failed to save: %w", &pgconn.PgError{Code: "40001"}), want: true},
		{name: "deadlock", err: &pgconn.PgError{Code: "40P01"}, want: true},
		{name: "lock timeout", err: &pgconn.PgError{Code: "55P03"}, want: true},
		{name: "statement timeout", err: &pgconn.PgError{Code: "57014"}, want: true},
		{name: "unique violation", err: &pgconn.PgError{Code: "23505"}, want: false},
		{name: "undefined column", err: &pgconn.PgError{Code: "42703"}, want: false},
		{name: "unrelated error", err: errors.New("the pool is not mounted"), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, database.IsTransient(tt.err))
		})
	}
}
