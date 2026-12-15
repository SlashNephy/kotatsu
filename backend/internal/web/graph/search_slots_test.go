package graph_test

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

// TestSearchSlots は、1 人のユーザーが検索を送り続けても、ほかのユーザーが検索の枠を確保できることを確認する。
func TestSearchSlots(t *testing.T) {
	t.Parallel()

	alice, bob, carol := uuid.New(), uuid.New(), uuid.New()
	tests := []struct {
		name string
		// running は、検索を続けているユーザー。waiting は、その後から、枠が空くのを待っているユーザー。
		running []uuid.UUID
		waiting []uuid.UUID
		user    uuid.UUID
		wantErr error
	}{
		{
			name:    "a user who keeps sending searches does not block another user",
			running: []uuid.UUID{alice, alice},
			waiting: []uuid.UUID{alice, alice, alice, alice, alice, alice},
			user:    bob,
		},
		{
			name:    "a user can run two searches at the same time",
			running: []uuid.UUID{alice},
			user:    alice,
		},
		{
			name:    "a user cannot run more searches than the limit per user",
			running: []uuid.UUID{alice, alice},
			user:    alice,
			wantErr: context.DeadlineExceeded,
		},
		{
			name:    "the limit of all users still applies",
			running: []uuid.UUID{alice, alice, bob, bob},
			user:    carol,
			wantErr: context.DeadlineExceeded,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				slots := graph.NewSearchSlots()
				releases := []func(){}
				for _, userID := range tt.running {
					release, err := slots.Acquire(t.Context(), userID)
					require.NoError(t, err)
					releases = append(releases, release)
				}
				waitCtx, stopWaiting := context.WithCancel(t.Context())
				defer stopWaiting()
				var waiters sync.WaitGroup
				for _, userID := range tt.waiting {
					waiters.Go(func() {
						_, err := slots.Acquire(waitCtx, userID)
						assert.ErrorIs(t, err, context.Canceled)
					})
				}
				synctest.Wait()

				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				release, err := slots.Acquire(ctx, tt.user)
				require.ErrorIs(t, err, tt.wantErr)
				if err == nil {
					releases = append(releases, release)
				}

				// 待つのをやめた検索と終わった検索の枠は、残さず返す。
				stopWaiting()
				waiters.Wait()
				for _, release := range releases {
					release()
				}
				assert.True(t, slots.Idle())
			})
		})
	}
}

// TestSearchesWaitForOwnSlots は、番組の検索も録画の検索も、全体の枠が空いていても、ユーザーの枠が空かなければエラーになることを確認する。
func TestSearchesWaitForOwnSlots(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		search func(ctx context.Context, slots *graph.SearchSlots) error
	}{
		{name: "programs", search: graph.CollectPrograms},
		{name: "recordings", search: graph.SearchRecordings},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				slots, userID := graph.NewSearchSlots(), uuid.New()
				for range 2 {
					_, err := slots.Acquire(t.Context(), userID)
					require.NoError(t, err)
				}

				err := tt.search(auth.WithPrincipal(t.Context(), &auth.Principal{UserID: userID}), slots)
				var got *graph.Error
				require.ErrorAs(t, err, &got)
				assert.Equal(t, graph.CodeBadUserInput, got.Code)
				assert.Contains(t, got.Message, "too many searches")
			})
		})
	}
}
