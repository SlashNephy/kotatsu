package persistedquery_test

import (
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/persistedquery"
)

type row struct {
	ID           string
	Body         string
	RegisteredAt time.Time
}

func listRows(t *testing.T, pool *pgxpool.Pool) map[string]row {
	t.Helper()

	result, err := pool.Query(t.Context(), "SELECT id, body, registered_at FROM persisted_queries")
	require.NoError(t, err)
	rows, err := pgx.CollectRows(result, pgx.RowToStructByPos[row])
	require.NoError(t, err)
	byID := make(map[string]row, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}

	return byID
}

// TestRegister は、登録が、自分の対応表の行だけの時刻を進め、ほかのバージョンが登録した行を残すことを確認する。
func TestRegister(t *testing.T) {
	t.Parallel()

	const (
		removedID = "removed"
		keptID    = "kept"
		keptBody  = "{ b }"
		addedID   = "added"
	)
	pool, err := database.Open(t.Context(), databasetest.New(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))

	oldAt, err := persistedquery.Register(t.Context(), pool, map[string]string{removedID: "{ a }", keptID: keptBody})
	require.NoError(t, err)
	newAt, err := persistedquery.Register(t.Context(), pool, map[string]string{keptID: keptBody, addedID: "{ c }"})
	require.NoError(t, err)
	require.True(t, newAt.After(oldAt))

	got := listRows(t, pool)
	require.Len(t, got, 3)
	for id, want := range map[string]row{
		removedID: {ID: removedID, Body: "{ a }", RegisteredAt: oldAt},
		keptID:    {ID: keptID, Body: keptBody, RegisteredAt: newAt},
		addedID:   {ID: "added", Body: "{ c }", RegisteredAt: newAt},
	} {
		assert.Equal(t, want.Body, got[id].Body, id)
		assert.True(t, want.RegisteredAt.Equal(got[id].RegisteredAt), id)
	}

	// 並行に登録した tenban のほうが新しい時刻を書いていたら、戻さない。
	later := newAt.Add(time.Hour)
	_, err = pool.Exec(t.Context(), "UPDATE persisted_queries SET registered_at = $1 WHERE id = 'kept'", later)
	require.NoError(t, err)
	_, err = persistedquery.Register(t.Context(), pool, map[string]string{keptID: keptBody})
	require.NoError(t, err)
	assert.True(t, later.Equal(listRows(t, pool)[keptID].RegisteredAt))
}
