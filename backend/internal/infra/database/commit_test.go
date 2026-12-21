package database_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
)

// TestResolveCommit は、COMMIT を送った後に接続が切れても、確定したかどうかを DB で確認できることを確認する (#2968)。
func TestResolveCommit(t *testing.T) {
	t.Parallel()

	for name, delivered := range map[string]bool{"確定した後に応答が失われた": true, "確定する前に切れた": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			pool := open(t, databasetest.New(t))
			_, err := pool.Exec(t.Context(), "CREATE TABLE items (id int PRIMARY KEY, name text NOT NULL)")
			require.NoError(t, err)
			_, err = pool.Exec(t.Context(), "INSERT INTO items VALUES (1, 'before')")
			require.NoError(t, err)
			lossy := databasetest.NewLostCommit(t, pool, "UPDATE items", delivered)

			err = database.BeginFunc(t.Context(), lossy.Pool, func(tx pgx.Tx) error {
				_, err := tx.Exec(t.Context(), "UPDATE items SET name = 'after'")

				return err
			})
			require.True(t, lossy.Lost())
			var unknown *database.CommitUnknownError
			require.ErrorAs(t, err, &unknown)

			err = database.ResolveCommit(t.Context(), database.ResolveCommitTimeout, err, func(ctx context.Context) (bool, error) {
				var item string
				err := pool.QueryRow(ctx, "SELECT name FROM items WHERE id = 1 FOR UPDATE").Scan(&item)

				return item == "after", err
			})
			if delivered {
				require.NoError(t, err)

				return
			}
			require.Error(t, err)
			assert.NotErrorAs(t, err, &unknown, "the caller can undo what it did")
		})
	}
}

// TestBeginFuncKnowsTheOutcome は、確定していないと分かるエラーを、結果が分からないものとして扱わないことを確認する。
func TestBeginFuncKnowsTheOutcome(t *testing.T) {
	t.Parallel()

	pool := open(t, databasetest.New(t))
	_, err := pool.Exec(t.Context(), "CREATE TABLE items (id int UNIQUE DEFERRABLE INITIALLY DEFERRED)")
	require.NoError(t, err)
	errFailed := errors.New("failed before the commit")
	tests := []struct {
		name string
		fn   func(ctx context.Context, tx pgx.Tx) error
		want func(t *testing.T, err error)
	}{
		{
			name: "コミットする前に失敗した", fn: func(context.Context, pgx.Tx) error { return errFailed },
			want: func(t *testing.T, err error) { t.Helper(); require.ErrorIs(t, err, errFailed) },
		},
		{
			name: "コミットで制約に反した",
			fn: func(ctx context.Context, tx pgx.Tx) error {
				_, err := tx.Exec(ctx, "INSERT INTO items VALUES (1), (1)")

				return err
			},
			want: func(t *testing.T, err error) {
				t.Helper()
				var pgErr *pgconn.PgError
				require.ErrorAs(t, err, &pgErr)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := database.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error { return tt.fn(t.Context(), tx) })
			tt.want(t, err)
			var unknown *database.CommitUnknownError
			assert.NotErrorAs(t, err, &unknown)
			assert.Equal(t, err, database.ResolveCommit(t.Context(), database.ResolveCommitTimeout, err, func(context.Context) (bool, error) {
				assert.Fail(t, "the outcome is already known")

				return false, nil
			}))
		})
	}
}
