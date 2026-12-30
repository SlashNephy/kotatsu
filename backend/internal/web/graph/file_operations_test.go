package graph_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
)

const renameRecordingsMutation = `mutation($ids: [ID!]!) { renameRecordingFiles(ids: $ids) { renamed skipped failed } }`

// orphanFileInput は、deleteOrphanFiles に渡す、DB にないファイル。
type orphanFileInput struct {
	PoolID     *string `json:"poolId"`
	Path       string  `json:"path"`
	SegmentDir bool    `json:"segmentDir"`
}

// TestFileOperationsDoNotRequireRecentAuthentication は、録画やファイルを消したり動かしたりする管理者の操作が、
// 第三者に影響しないので、直近の認証から時間が経っても再認証を求めないことを確認する (設計書 9.5)。
func TestFileOperationsDoNotRequireRecentAuthentication(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		mutation  string
		variables func(recordingID string) map[string]any
	}{
		{
			name:      "見つからない録画の片付け",
			mutation:  cleanUpMissingMutation,
			variables: func(recordingID string) map[string]any { return map[string]any{varIDs: []string{recordingID}} },
		},
		{
			name:     "DBにないファイルの削除",
			mutation: deleteOrphanMutation,
			variables: func(string) map[string]any {
				return map[string]any{varFiles: []*orphanFileInput{{PoolID: new(poolMain), Path: orphanFileName, SegmentDir: false}}}
			},
		},
		{
			name:      "ファイル名の付け直し",
			mutation:  renameRecordingsMutation,
			variables: func(recordingID string) map[string]any { return map[string]any{varIDs: []string{recordingID}} },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f, dir := newRecordingFixture(t)
			admin := f.as(t, adminName, domain.RoleAdmin)
			missing := f.addRecording(t, dir, missingRecordingName, "completed", 2*time.Hour)
			require.NoError(t, os.Remove(filepath.Join(dir, missingRecordingName+".m2ts")))
			require.NoError(t, os.WriteFile(filepath.Join(dir, orphanFileName), []byte("orphan"), 0o600))
			f.clock.Advance(auth.RecentAuthenticationWindow + time.Second)

			assert.Empty(t, admin.query(t, tt.mutation, tt.variables(missing), nil))
		})
	}
}

// TestRenameRecordingFilesSchedulesCheck は、名前を付け直すと、記録とファイルの食い違いを確認するジョブを、後の時刻に予約することを確認する (#3035)。
func TestRenameRecordingFilesSchedulesCheck(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	admin := f.as(t, adminName, domain.RoleAdmin)
	recordingID := f.addRecording(t, dir, missingRecordingName, "completed", 2*time.Hour)

	var got struct {
		RenameRecordingFiles struct {
			Renamed int `json:"renamed"`
		} `json:"renameRecordingFiles"`
	}
	require.Empty(t, admin.query(t, renameRecordingsMutation, map[string]any{varIDs: []string{recordingID}}, &got))
	require.Equal(t, 1, got.RenameRecordingFiles.Renamed)

	var scheduledAt time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT scheduled_at FROM river_job WHERE kind = 'recording_rename_check'").Scan(&scheduledAt))
	assert.WithinDuration(t, f.clock.Now().Add(5*time.Minute), scheduledAt, time.Second)
}
