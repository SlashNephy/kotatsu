package library_test

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/library"
)

// hide は、ディレクトリ dir を、権限 mode で読めなくする。テストが終わったら戻す。
func hide(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()

	if os.Geteuid() <= 0 {
		t.Skip("the permissions of a directory do not restrict root, and Windows does not have them")
	}
	require.NoError(t, os.Chmod(dir, mode))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}

// TestOrphansUnreadableDirectory は、プールとデータディレクトリの中に、読む権限のないディレクトリがあっても、ほかの場所の DB にないファイルを出し、
// 飛ばしたことを 1 行のログにまとめることを確認する。読めないディレクトリの中に記録のあるファイルかもしれないものは、消すよう頼まれても消さない。
func TestOrphansUnreadableDirectory(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		mode os.FileMode
		// comparable は、記録のあるファイルと実体を比較できるかどうか。
		comparable bool
	}{
		{name: "一覧も中のファイルも読めない", mode: 0, comparable: false},
		{name: "一覧だけ読める", mode: 0o600, comparable: false},
		{name: "中のファイルだけ読める", mode: 0o300, comparable: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			const (
				hiddenDir = "読めない"
				// recordedName は、読めないディレクトリの中に記録のある録画ファイル。sameName は、外にある、名前だけが同じファイル。
				recordedName = hiddenDir + "/録画.m2ts"
				sameName     = "番組/録画.m2ts"
				// linkName は、記録のあるシンボリックリンク。linkTarget は、その先のファイル。
				linkName   = hiddenDir + "/リンク.m2ts"
				linkTarget = "番組/リンクの先.m2ts"
				stray      = "番組/消し忘れ.m2ts"
				subStray   = "別のプールの消し忘れ.m2ts"
			)
			f := newFixture(t)
			recordingID := f.recording(t, completed, false)
			sub := t.TempDir()
			for _, path := range []string{recordedName, sameName, linkTarget, stray} {
				writeFile(t, filepath.Join(f.dir, path))
			}
			writeFile(t, filepath.Join(sub, subStray))
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, sameName), []byte("別の内容"), 0o600))
			require.NoError(t, os.Symlink(filepath.Join(f.dir, linkTarget), filepath.Join(f.dir, linkName)))
			f.insertSegment(t, poolID, recordedName)
			f.insertSegment(t, poolID, linkName)
			hiddenSegment, orphanSegment := id.New().String(), id.New().String()
			for _, dir := range []string{hiddenSegment, orphanSegment} {
				writeFile(t, filepath.Join(f.dataRoot, dir, thumbnailName))
			}
			hide(t, filepath.Join(f.dir, hiddenDir), tt.mode)
			hide(t, filepath.Join(f.dataRoot, hiddenSegment), 0)
			f.clock.Advance(time.Since(f.clock.Now()) + 2*time.Hour)
			var logs bytes.Buffer
			store := kago.NewOrdered(map[string]string{poolID: f.dir, subPoolID: sub}, []string{poolID, subPoolID}, nil).WithDataDir(f.dataRoot)
			f.library = library.New(f.clock, audit.NewRecorder(f.clock), store, slog.New(slog.NewTextHandler(&logs, nil)))

			found := f.orphans(t)
			assert.Contains(t, found, orphan{pool: poolID, path: stray, segmentDir: false})
			assert.Contains(t, found, orphan{pool: subPoolID, path: subStray, segmentDir: false})
			assert.Contains(t, found, orphan{pool: kago.DataPoolID, path: orphanSegment, segmentDir: true})
			for _, o := range found {
				assert.False(t, strings.HasPrefix(o.path, hiddenDir), "found %s", o.path)
				assert.NotEqual(t, hiddenSegment, o.path)
			}
			assert.Equal(t, 1, strings.Count(logs.String(), "skipped directories that cannot be read"), logs.String())
			assert.Contains(t, logs.String(), "directories=2")

			// 記録のあるファイルと同じかを確認できない間は、名前の同じファイルを出さない。
			assert.Equal(t, tt.comparable, slices.Contains(found, orphan{pool: poolID, path: sameName, segmentDir: false}))
			// 記録のあるシンボリックリンクの先かもしれないファイルは、消すよう頼まれても消さない。
			result, err := f.library.DeleteOrphans(t.Context(), f.pool, audit.User(f.userID),
				[]*library.OrphanTarget{{PoolID: poolID, Path: linkTarget, SegmentDir: false}})
			require.NoError(t, err)
			assert.Equal(t, &library.DeleteOrphansResult{Deleted: 0, Skipped: 1}, result)
			assert.FileExists(t, filepath.Join(f.dir, linkTarget))
			// 読めないディレクトリの中のファイルは、消すよう頼まれても消さない。
			_, err = f.library.DeleteOrphans(t.Context(), f.pool, audit.User(f.userID),
				[]*library.OrphanTarget{{PoolID: poolID, Path: recordedName, SegmentDir: false}})
			require.ErrorIs(t, err, os.ErrPermission)
			// 読めないディレクトリの中の録画を、見つからない録画として出さず、頼まれても DB から消さない。
			_, err = f.library.FindMissing(t.Context(), f.pool)
			require.ErrorIs(t, err, os.ErrPermission)
			_, err = f.library.CleanUpMissing(t.Context(), f.pool, nil, audit.User(f.userID), recordingID)
			require.ErrorIs(t, err, os.ErrPermission)
			assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM recordings"))

			require.NoError(t, os.Chmod(filepath.Join(f.dir, hiddenDir), 0o700))
			assert.FileExists(t, filepath.Join(f.dir, recordedName))
		})
	}
}
