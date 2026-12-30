package graph_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const (
	orphanFilesQuery = `{ orphanFiles { poolId path segmentDir size foreignFiles } }`
	orphanFileName   = "消し忘れ.m2ts"
	// orphanSegmentDir は、持ち主のセグメントのファイルが DB にない、データディレクトリの生成ファイルのディレクトリ。
	orphanSegmentDir = "0199f0a0-0000-7000-8000-00000000dead"
	// foreignSegmentDir は、Kotatsu が作っていないファイルのある、持ち主のないディレクトリ。
	foreignSegmentDir    = "0199f0a0-0000-7000-8000-00000000feed"
	deleteOrphanMutation = `mutation($files: [OrphanFileInput!]!) { deleteOrphanFiles(files: $files) { deleted skipped } }`
	varFiles             = "files"
)

// TestOrphanFiles は、管理者が、DB にないファイルを探して消せ、録画ファイルは消さず、ほかのロールは使えないことを確認する。
func TestOrphanFiles(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	f.addRecording(t, dir, remainingRecordingName, "completed", time.Hour)
	require.NoError(t, os.WriteFile(filepath.Join(dir, orphanFileName), []byte("orphan"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dataRootOf(dir), orphanSegmentDir), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dataRootOf(dir), orphanSegmentDir, "thumbnail.jpg"), []byte("jpeg"), 0o600))
	// Kotatsu が作っていないファイルのあるディレクトリは、名前を添えて出し、消さない (#3285)。
	require.NoError(t, os.MkdirAll(filepath.Join(dataRootOf(dir), foreignSegmentDir), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dataRootOf(dir), foreignSegmentDir, "notes.txt"), []byte("notes"), 0o600))
	// 書くか名前を変えてから時間が経ったファイルだけを、DB にないとみなす。
	f.clock.Advance(time.Since(f.clock.Now()) + 2*time.Hour)
	admin := f.as(t, adminName, domain.RoleAdmin)
	// 時計を今まで進めるので、fixture が最初に作ったセッションは、無操作の期限を過ぎている。進めた後に作り直す。
	member := f.as(t, "orphan-member", domain.RoleMember)

	type orphanFile struct {
		PoolID       *string  `json:"poolId"`
		Path         string   `json:"path"`
		SegmentDir   bool     `json:"segmentDir"`
		Size         int64    `json:"size"`
		ForeignFiles []string `json:"foreignFiles"`
	}
	var found struct {
		OrphanFiles []orphanFile `json:"orphanFiles"`
	}
	require.Empty(t, admin.query(t, orphanFilesQuery, nil, &found))
	// データディレクトリはプールではないので、プールの ID を返さない。
	assert.Equal(t, []orphanFile{
		{PoolID: new(poolMain), Path: orphanFileName, SegmentDir: false, Size: 6, ForeignFiles: []string{}},
		{PoolID: nil, Path: orphanSegmentDir, SegmentDir: true, Size: 4, ForeignFiles: []string{}},
		{PoolID: nil, Path: foreignSegmentDir, SegmentDir: true, Size: 5, ForeignFiles: []string{"notes.txt"}},
	}, found.OrphanFiles)

	var deleted struct {
		DeleteOrphanFiles struct {
			Deleted int `json:"deleted"`
			Skipped int `json:"skipped"`
		} `json:"deleteOrphanFiles"`
	}
	files := []orphanFileInput{
		{PoolID: new(poolMain), Path: orphanFileName, SegmentDir: false},
		{PoolID: nil, Path: orphanSegmentDir, SegmentDir: true},
		{PoolID: nil, Path: foreignSegmentDir, SegmentDir: true},
		{PoolID: new(poolMain), Path: remainingRecordingName + ".m2ts", SegmentDir: false},
	}
	require.Empty(t, admin.query(t, deleteOrphanMutation, map[string]any{varFiles: files}, &deleted))
	assert.Equal(t, 2, deleted.DeleteOrphanFiles.Deleted)
	assert.Equal(t, 2, deleted.DeleteOrphanFiles.Skipped)
	assert.FileExists(t, filepath.Join(dataRootOf(dir), foreignSegmentDir, "notes.txt"))
	assert.NoFileExists(t, filepath.Join(dir, orphanFileName))
	assert.NoDirExists(t, filepath.Join(dataRootOf(dir), orphanSegmentDir))
	assert.FileExists(t, filepath.Join(dir, remainingRecordingName+".m2ts"))

	var ignored struct{}
	assert.Equal(t, []string{codeForbidden}, member.query(t, orphanFilesQuery, nil, &ignored))
	assert.Equal(t, []string{codeForbidden}, member.query(t, deleteOrphanMutation, map[string]any{varFiles: files[:1]}, &ignored))
}

// TestOrphanFilesTimeshiftDirInPool は、タイムシフトのディレクトリがプールの中に見えていても、録り続けているチャンクを、
// DB にないファイルとして出さず、消さないことを確認する。設定のパスが重ならなくても、バインドマウントで重なることがある。
func TestOrphanFilesTimeshiftDirInPool(t *testing.T) {
	t.Parallel()

	const chunk = "timeshift/1/chunk.m2ts"
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "timeshift/1"), 0o755))
	for _, path := range []string{chunk, orphanFileName} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, path), []byte("ts"), 0o600))
	}
	f := newFixture(t, &graph.Options{Pools: map[string]string{poolMain: dir}, TimeshiftDir: filepath.Join(dir, "timeshift")})
	f.clock.Advance(time.Since(f.clock.Now()) + 2*time.Hour)
	admin := f.as(t, adminName, domain.RoleAdmin)

	var found struct {
		OrphanFiles []struct {
			Path string `json:"path"`
		} `json:"orphanFiles"`
	}
	require.Empty(t, admin.query(t, orphanFilesQuery, nil, &found))
	require.Len(t, found.OrphanFiles, 1)
	assert.Equal(t, orphanFileName, found.OrphanFiles[0].Path)

	var ignored struct{}
	require.Empty(t, admin.query(t, deleteOrphanMutation, map[string]any{varFiles: []orphanFileInput{{PoolID: new(poolMain), Path: chunk, SegmentDir: false}}}, &ignored))
	assert.FileExists(t, filepath.Join(dir, chunk))
}
