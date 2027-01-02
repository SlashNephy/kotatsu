package graph_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

const deletionCandidatesQuery = `query($id: String!, $first: Int!) { deletionCandidates(poolId: $id, first: $first) { recording { id } size } }`

// TestDeletionCandidates は、管理者が、次に消える録画を消す順に読め、保護すると外れ、ほかのロールは使えないことを確認する (#3274)。
func TestDeletionCandidates(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	admin := f.as(t, adminName, domain.RoleAdmin)
	oldest := f.addRecording(t, dir, "古い録画", "completed", 3*time.Hour)
	middle := f.addRecording(t, dir, "次に古い録画", "completed", 2*time.Hour)
	newest := f.addRecording(t, dir, "新しい録画", "completed", time.Hour)
	_, err := f.pool.Exec(t.Context(), "INSERT INTO storage_pools (id, priority, min_free_bytes, updated_at) VALUES ($1, 0, 1, now())", poolMain)
	require.NoError(t, err)

	list := func(first int) []string {
		var got struct {
			DeletionCandidates []struct {
				Recording struct {
					ID string `json:"id"`
				} `json:"recording"`
				Size int64 `json:"size"`
			} `json:"deletionCandidates"`
		}
		require.Empty(t, admin.query(t, deletionCandidatesQuery, map[string]any{varID: poolMain, varFirst: first}, &got))
		ids := make([]string, 0, len(got.DeletionCandidates))
		for _, c := range got.DeletionCandidates {
			assert.Positive(t, c.Size)
			ids = append(ids, c.Recording.ID)
		}

		return ids
	}
	assert.Equal(t, []string{oldest, middle, newest}, list(50))
	assert.Equal(t, []string{oldest, middle}, list(2))

	var ignored struct{}
	require.Empty(t, admin.query(t, `mutation($id: ID!) { setRecordingProtected(id: $id, protected: true) { id } }`, map[string]any{"id": oldest}, &ignored))
	assert.Equal(t, []string{middle, newest}, list(50))

	assert.Equal(t, []string{codeForbidden}, f.query(t, deletionCandidatesQuery, map[string]any{varID: poolMain, varFirst: 1}, &ignored))
	for _, first := range []int{0, 51} {
		assert.Equal(t, []string{"BAD_USER_INPUT"}, admin.query(t, deletionCandidatesQuery, map[string]any{varID: poolMain, varFirst: first}, &ignored))
	}
}
