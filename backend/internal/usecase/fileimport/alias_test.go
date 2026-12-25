package fileimport_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/fileimport"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
)

// TestApplyRecordedUnderAnotherPath は、記録のパスと、走査で見つけたプールやパスが違っても、同じファイルならインポートしないことと、
// 同じファイルかを確認できなければ、理由を出して飛ばすことを確認する (設計書 6.5)。
// 大文字と小文字を区別するファイルシステムでは、NTFS や APFS の代わりに、同じファイルへのハードリンクを置く。
func TestApplyRecordedUnderAnotherPath(t *testing.T) {
	t.Parallel()

	const (
		subPoolID = "sub"
		// nameA は、fileA のファイル名。
		nameA = "a.ts"
	)
	tests := []struct {
		name string
		// recordedPool と recordedPath は、DB に記録した場所。
		recordedPool, recordedPath string
		// sub は、2 つ目のプールの、1 つ目のプールの中のパス。空ならマウントしない。
		sub string
		// link は、recordedPath を fileA へのハードリンクにするかどうか。
		link                       bool
		imported, already, skipped int
	}{
		{name: "大文字と小文字だけ違う同じファイル", recordedPool: poolID, recordedPath: "import/A.ts", sub: "other", link: true, imported: 0, already: 1, skipped: 0},
		{name: "ほかのプールで記録した同じファイル", recordedPool: subPoolID, recordedPath: nameA, sub: importDir, imported: 0, already: 1, skipped: 0},
		{name: "同じディレクトリのほかのプールで記録した同じファイル", recordedPool: subPoolID, recordedPath: fileA, sub: ".", imported: 0, already: 1, skipped: 0},
		{name: "ほかのプールの、名前が同じだけのファイル", recordedPool: subPoolID, recordedPath: nameA, sub: "other", imported: 1, already: 0, skipped: 0},
		{name: "マウントしていないプールの、名前が同じファイル", recordedPool: subPoolID, recordedPath: nameA, sub: "", imported: 0, already: 0, skipped: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newApplyFixture(t, knownServiceID)
			f.write(t, fileA, loadTestTS(t), time.Hour)
			f.write(t, "other/a.txt", []byte("other"), time.Hour)
			already := tt.already
			if tt.link {
				if _, err := os.Stat(filepath.Join(f.dir, tt.recordedPath)); err != nil {
					require.NoError(t, os.Link(filepath.Join(f.dir, fileA), filepath.Join(f.dir, tt.recordedPath)))
					// ハードリンクを置いたので、記録のパスそのものも走査で見つかる。
					already++
				}
			}
			recordingID, now := id.New(), f.clock.Now()
			_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, protected, recorded_from, created_at, updated_at)
				VALUES ($1, $2, '録画', '', $3, $3, 'completed', false, $3, $3, $3)`, recordingID, knownServiceID, now)
			require.NoError(t, err)
			_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
				VALUES ($1, $2, 'segment', $3, $4, 2, $5, $5, $5)`, id.New(), recordingID, tt.recordedPool, tt.recordedPath, now)
			require.NoError(t, err)
			pools := map[string]string{poolID: f.dir}
			if tt.sub != "" {
				pools[subPoolID] = filepath.Join(f.dir, tt.sub)
			}
			inserter, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
			require.NoError(t, err)
			f.importer = fileimport.NewImporter(f.clock, audit.NewRecorder(f.clock), inserter, kago.New(pools, nil))

			result := f.apply(t, false)
			assert.Len(t, result.Imported, tt.imported)
			assert.Equal(t, already, result.AlreadyRecorded)
			assert.Len(t, result.Skipped, tt.skipped)
			assert.Equal(t, 1+tt.imported, f.count(t, countRecordings))
		})
	}
}

// TestApplyFilesInUse は、記録した録画ファイルでなくても、録り続けているタイムシフトのチャンクと、つないだ後に消すのを待っている
// 元のファイルはインポートしないことを確認する (設計書 6.5)。
func TestApplyFilesInUse(t *testing.T) {
	t.Parallel()

	const (
		chunk = "import/timeshift/1/chunk.m2ts"
		// unrecorded は、記録する前に止まったチャンク。
		unrecorded = "import/timeshift/1/unrecorded.m2ts"
		joined     = "import/joined.m2ts"
	)
	tests := []struct {
		name string
		// timeshiftDir は、このインスタンスにタイムシフトのディレクトリを設定するかどうか。
		// 設定していれば、その中を探さない。設定していなければ、記録のあるチャンクと同じ名前のファイルを、確認できずに飛ばす。
		timeshiftDir bool
		files        []string
		skipped      int
	}{
		{name: "タイムシフトのディレクトリを設定している", timeshiftDir: true, files: []string{chunk, unrecorded, joined}, skipped: 0},
		{name: "タイムシフトのディレクトリを設定していない", timeshiftDir: false, files: []string{chunk, joined}, skipped: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newApplyFixture(t, knownServiceID)
			for _, file := range tt.files {
				f.write(t, file, loadTestTS(t), time.Hour)
			}
			started := f.clock.Now()
			require.NoError(t, sqlc.New(f.pool).InsertTimeshiftChunk(t.Context(), sqlc.InsertTimeshiftChunkParams{
				ID: id.New(), ServiceID: knownServiceID, Path: "1/chunk.m2ts", Size: 1, StartedAt: started, Now: started,
			}))
			inserter, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
			require.NoError(t, err)
			_, err = inserter.Insert(t.Context(), segjoin.FinalizeArgs{
				RecordingID: id.New(), FileID: id.New(), PoolID: poolID, Path: "import/first.m2ts",
				Removed: []segjoin.File{{ID: id.New(), PoolID: poolID, Path: joined}},
			}, nil)
			require.NoError(t, err)
			store := kago.New(map[string]string{poolID: f.dir}, nil).WithDataDir(t.TempDir())
			if tt.timeshiftDir {
				store = store.WithTimeshiftDir(filepath.Join(f.dir, "import/timeshift"))
			}
			f.importer = fileimport.NewImporter(f.clock, audit.NewRecorder(f.clock), inserter, store)

			result := f.apply(t, false)
			assert.Empty(t, result.Imported)
			assert.Equal(t, 1, result.AlreadyRecorded)
			assert.Len(t, result.Skipped, tt.skipped)
		})
	}
}

// TestApplySameFileTwice は、同じファイルを指す、大文字と小文字だけ違う名前が両方見つかっても、1 回だけインポートすることを確認する。
func TestApplySameFileTwice(t *testing.T) {
	t.Parallel()

	f := newApplyFixture(t, knownServiceID)
	f.write(t, fileA, loadTestTS(t), time.Hour)
	other := filepath.Join(f.dir, "import/A.ts")
	if _, err := os.Stat(other); err == nil {
		t.Skip("the file system does not distinguish the names")
	}
	require.NoError(t, os.Link(filepath.Join(f.dir, fileA), other))

	result := f.apply(t, false)
	assert.Len(t, result.Imported, 1)
	assert.Equal(t, 1, result.AlreadyRecorded)
	assert.Equal(t, 1, f.count(t, countRecordings))
}
