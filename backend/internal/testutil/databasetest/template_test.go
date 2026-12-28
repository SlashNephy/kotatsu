package databasetest_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
)

// TestNewMigrated は、複製したデータベースのスキーマが最新で、1 つに書いた行がほかのデータベースに現れないことを確認する。
func TestNewMigrated(t *testing.T) {
	t.Parallel()

	written, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(written.Close)
	require.NoError(t, database.CheckSchema(t.Context(), written))
	require.NoError(t, jobs.CheckSchema(t.Context(), written))
	_, err = written.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	require.NoError(t, err)

	other, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(other.Close)
	var count int
	require.NoError(t, other.QueryRow(t.Context(), "SELECT count(*) FROM channel_types").Scan(&count))
	assert.Zero(t, count)
}
