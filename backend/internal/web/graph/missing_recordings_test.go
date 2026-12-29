package graph_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
)

const (
	missingRecordingsQuery = `{ missingRecordings { recording { id name } segments missingSegments deletesRecording } }`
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
		Segments         int  `json:"segments"`
		MissingSegments  int  `json:"missingSegments"`
		DeletesRecording bool `json:"deletesRecording"`
	}
	var found struct {
		MissingRecordings []missing `json:"missingRecordings"`
	}
	require.Empty(t, admin.query(t, missingRecordingsQuery, nil, &found))
	require.Len(t, found.MissingRecordings, 1)
	assert.Equal(t, gone, found.MissingRecordings[0].Recording.ID)
	assert.Equal(t, 1, found.MissingRecordings[0].MissingSegments)
	assert.True(t, found.MissingRecordings[0].DeletesRecording)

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

// TestMissingRecordingsWithRemainingVideo は、セグメントがなくなっても MP4 が残っている録画を片付けると、録画が残り、
// 残った MP4 を録画の画面から見られ、見つからない録画にも DB にないファイルにも出ないことを確認する (#3301)。
func TestMissingRecordingsWithRemainingVideo(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	recording := f.addRecording(t, dir, remainingRecordingName, "completed", time.Hour)
	mp4 := remainingRecordingName + ".720p.mp4"
	require.NoError(t, os.WriteFile(filepath.Join(dir, mp4), []byte("mp4"), 0o600))
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		SELECT $1, recording_id, 'other', pool_id, $2, 3, started_at, ended_at, created_at FROM recording_files WHERE path = $3`,
		id.New(), mp4, remainingRecordingName+".m2ts")
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(dir, remainingRecordingName+".m2ts")))
	// 書いてから時間が経ったファイルだけが、DB にないファイルの対象になる。
	f.clock.Advance(time.Since(f.clock.Now()) + 2*time.Hour)
	admin := f.as(t, adminName, domain.RoleAdmin)

	var found struct {
		MissingRecordings []struct {
			DeletesRecording bool `json:"deletesRecording"`
		} `json:"missingRecordings"`
	}
	require.Empty(t, admin.query(t, missingRecordingsQuery, nil, &found))
	require.Len(t, found.MissingRecordings, 1)
	assert.False(t, found.MissingRecordings[0].DeletesRecording)

	var cleaned struct {
		CleanUpMissingRecordings struct {
			DeletedRecordings int `json:"deletedRecordings"`
			PrunedSegments    int `json:"prunedSegments"`
			Skipped           int `json:"skipped"`
		} `json:"cleanUpMissingRecordings"`
	}
	require.Empty(t, admin.query(t, cleanUpMissingMutation, map[string]any{varIDs: []string{recording}}, &cleaned))
	assert.Zero(t, cleaned.CleanUpMissingRecordings.DeletedRecordings)
	assert.Equal(t, 1, cleaned.CleanUpMissingRecordings.PrunedSegments)

	require.Empty(t, admin.query(t, missingRecordingsQuery, nil, &found))
	assert.Empty(t, found.MissingRecordings)
	var orphans struct {
		OrphanFiles []struct {
			Path string `json:"path"`
		} `json:"orphanFiles"`
	}
	require.Empty(t, admin.query(t, orphanFilesQuery, nil, &orphans))
	assert.Empty(t, orphans.OrphanFiles)

	var page recordingPage
	require.Empty(t, admin.query(t, listRecordings, map[string]any{varFirst: 10, varAfter: nil, varFilter: nil}, &page))
	assert.Equal(t, []string{remainingRecordingName}, page.names())

	type file struct {
		Kind string  `json:"kind"`
		Path string  `json:"path"`
		URL  *string `json:"url"`
	}
	var detail struct {
		Node struct {
			State        string  `json:"state"`
			ThumbnailURL *string `json:"thumbnailUrl"`
			Files        []file  `json:"files"`
		} `json:"node"`
	}
	require.Empty(t, admin.query(t, `query($id: ID!) { node(id: $id) { ... on Recording { state thumbnailUrl files { kind path url } } } }`,
		map[string]any{"id": recording}, &detail))
	assert.Equal(t, "COMPLETED", detail.Node.State)
	assert.Nil(t, detail.Node.ThumbnailURL)
	require.Len(t, detail.Node.Files, 1)
	assert.Equal(t, "OTHER", detail.Node.Files[0].Kind)
	assert.Equal(t, mp4, detail.Node.Files[0].Path)
	assert.NotNil(t, detail.Node.Files[0].URL)
}
