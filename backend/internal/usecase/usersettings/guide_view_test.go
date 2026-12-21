package usersettings_test

import (
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/usersettings"
)

// TestSaveGuideViewLimit は、1 ユーザーあたり MaxGuideViewsPerUser 個までしか番組表ビューを作れず、
// 上限に達しても置き換えはでき、上限はユーザーごとであることを確認する。
func TestSaveGuideViewLimit(t *testing.T) {
	t.Parallel()

	pool, err := database.Open(t.Context(), databasetest.New(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))
	clk := clocktest.NewFake(time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC))
	users := make([]uuid.UUID, 0, 2)
	for _, name := range []string{"alice", "bob"} {
		userID := id.New()
		require.NoError(t, sqlc.New(pool).InsertUser(t.Context(), sqlc.InsertUserParams{
			ID: userID, Username: name, DisplayName: name, Role: "viewer", PasswordHash: nil, CreatedAt: clk.Now(),
		}))
		users = append(users, userID)
	}
	alice, bob := users[0], users[1]
	view := func(name string) *usersettings.GuideView {
		return &usersettings.GuideView{Name: name, Settings: []byte(`{"genres":[],"excludeGenres":[],"services":[]}`), HideEmptyServices: false}
	}

	first, err := usersettings.SaveGuideView(t.Context(), pool, clk, alice, nil, view("ビュー 0"))
	require.NoError(t, err)
	// ほかの端末から同時に作っても、上限を超えない。
	const excess = 10
	errs := make([]error, usersettings.MaxGuideViewsPerUser-1+excess)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = usersettings.SaveGuideView(t.Context(), pool, clk, alice, nil, view(fmt.Sprintf("ビュー %d", i+1)))
		})
	}
	wg.Wait()
	rejected := 0
	for _, err := range errs {
		if err != nil {
			require.ErrorIs(t, err, usersettings.ErrTooManyGuideViews)
			rejected++
		}
	}
	assert.Equal(t, excess, rejected)
	var count int
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT count(*) FROM guide_views WHERE user_id = $1", alice).Scan(&count))
	assert.Equal(t, usersettings.MaxGuideViewsPerUser, count)

	// 上限に達していても、今ある番組表ビューは置き換えられる。
	updated, err := usersettings.SaveGuideView(t.Context(), pool, clk, alice, &first, view("置き換えた"))
	require.NoError(t, err)
	assert.Equal(t, first, updated)

	// 上限はユーザーごとに数える。
	_, err = usersettings.SaveGuideView(t.Context(), pool, clk, bob, nil, view("ほかのユーザー"))
	require.NoError(t, err)
}
