package graph_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

const (
	missingRecordingsQuery = `{ missingRecordings { recording { id name } segments missingSegments } }`
	cleanUpMissingMutation = `mutation($ids: [ID!]!) { cleanUpMissingRecordings(ids: $ids) { deletedRecordings prunedSegments skipped } }`
	unavailablePoolsQuery  = `{ missingRecordings { recording { id } } missingRecordingsUnavailablePools }`
	missingRecordingName   = "消えた録画"
	remainingRecordingName = "残っている録画"
)

// TestMissingRecordings は、管理者が、ファイルの見つからない録画を探して DB から消せ、ほかのロールは使えないことを確認する。
func TestMissingRecordings(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	admin := f.as(t, adminName, domain.RoleAdmin)
	gone := f.addRecording(t, dir, missingRecordingName, "completed", 2*time.Hour)
	kept := f.addRecording(t, dir, remainingRecordingName, "completed", time.Hour)
	require.NoError(t, os.Remove(filepath.Join(dir, missingRecordingName+".m2ts")))

	type missing struct {
		Recording struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"recording"`
		Segments        int `json:"segments"`
		MissingSegments int `json:"missingSegments"`
	}
	var found struct {
		MissingRecordings []missing `json:"missingRecordings"`
	}
	require.Empty(t, admin.query(t, missingRecordingsQuery, nil, &found))
	require.Len(t, found.MissingRecordings, 1)
	assert.Equal(t, gone, found.MissingRecordings[0].Recording.ID)
	assert.Equal(t, 1, found.MissingRecordings[0].MissingSegments)

	var cleaned struct {
		CleanUpMissingRecordings struct {
			DeletedRecordings int `json:"deletedRecordings"`
			PrunedSegments    int `json:"prunedSegments"`
			Skipped           int `json:"skipped"`
		} `json:"cleanUpMissingRecordings"`
	}
	// 見つかる録画を渡しても、確認し直して消さない。
	require.Empty(t, admin.query(t, cleanUpMissingMutation, map[string]any{varIDs: []string{gone, kept}}, &cleaned))
	assert.Equal(t, 1, cleaned.CleanUpMissingRecordings.DeletedRecordings)
	assert.Zero(t, cleaned.CleanUpMissingRecordings.PrunedSegments)
	require.Empty(t, admin.query(t, missingRecordingsQuery, nil, &found))
	assert.Empty(t, found.MissingRecordings)
	assert.Equal(t, []string{remainingRecordingName}, f.recordings(t, 10, nil, nil).names())

	var ignored struct{}
	assert.Equal(t, []string{codeForbidden}, f.query(t, missingRecordingsQuery, nil, &ignored))
	assert.Equal(t, []string{codeForbidden}, f.query(t, cleanUpMissingMutation, map[string]any{varIDs: []string{kept}}, &ignored))
}

// TestMissingRecordingsInEmptyPool は、プールが空なら、見つからない録画として返さず、頼まれても消さずに、確認できないプールとして返すことを確認する (#3225)。
// ディスクをつなぎ直してファイルが戻れば、確認できないプールから外れる。
func TestMissingRecordingsInEmptyPool(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	admin := f.as(t, adminName, domain.RoleAdmin)
	recordingID := f.addRecording(t, dir, remainingRecordingName, "completed", time.Hour)
	file := filepath.Join(dir, remainingRecordingName+".m2ts")
	require.NoError(t, os.Remove(file))

	type result struct {
		MissingRecordings []struct {
			Recording struct {
				ID string `json:"id"`
			} `json:"recording"`
		} `json:"missingRecordings"`
		UnavailablePools []string `json:"missingRecordingsUnavailablePools"`
	}
	var detached result
	require.Empty(t, admin.query(t, unavailablePoolsQuery, nil, &detached))
	assert.Empty(t, detached.MissingRecordings)
	assert.Equal(t, []string{poolMain}, detached.UnavailablePools)

	var cleaned struct {
		CleanUpMissingRecordings struct {
			DeletedRecordings int `json:"deletedRecordings"`
			PrunedSegments    int `json:"prunedSegments"`
		} `json:"cleanUpMissingRecordings"`
	}
	require.Empty(t, admin.query(t, cleanUpMissingMutation, map[string]any{varIDs: []string{recordingID}}, &cleaned))
	assert.Zero(t, cleaned.CleanUpMissingRecordings.DeletedRecordings)
	assert.Zero(t, cleaned.CleanUpMissingRecordings.PrunedSegments)
	assert.Equal(t, []string{remainingRecordingName}, f.recordings(t, 10, nil, nil).names(), domain.InvariantUnavailablePoolKept)

	require.NoError(t, os.WriteFile(file, []byte("ts"), 0o600))
	var attached result
	require.Empty(t, admin.query(t, unavailablePoolsQuery, nil, &attached))
	assert.Empty(t, attached.MissingRecordings)
	assert.Empty(t, attached.UnavailablePools)

	var ignored struct{}
	assert.Equal(t, []string{codeForbidden}, f.query(t, `{ missingRecordingsUnavailablePools }`, nil, &ignored))
}
