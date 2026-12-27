package kago_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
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

// writePool は、プールのディレクトリ dir に、ファイル paths を置く。
func writePool(t *testing.T, dir string, paths ...string) {
	t.Helper()

	for _, path := range paths {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, path)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, path), []byte("ts"), 0o600))
	}
}

// unreadablePaths は、走査で読めずに飛ばしたディレクトリのパスを返す。
func unreadablePaths(t *testing.T, scanned *kago.ScanResult) []string {
	t.Helper()

	paths := make([]string, 0, len(scanned.Unreadable))
	for _, dir := range scanned.Unreadable {
		require.ErrorIs(t, dir.Err, fs.ErrPermission)
		paths = append(paths, dir.Path)
	}

	return paths
}

// TestScanUnreadableDirectory は、読む権限のないディレクトリだけを飛ばし、飛ばしたことを 1 回ずつ返すことと、
// プールのディレクトリそのものを読めなければエラーを返すことを確認する。
func TestScanUnreadableDirectory(t *testing.T) {
	t.Parallel()

	const (
		hidden = "番組/中"
		first  = hidden + "/1.m2ts"
		second = hidden + "/2.m2ts"
		before = "あ.m2ts"
		after  = "番組/後.m2ts"
	)
	tests := []struct {
		name string
		// dir は、権限を mode にするディレクトリ。
		dir            string
		mode           os.FileMode
		wantErr        bool
		wantPaths      []string
		wantUnreadable []string
	}{
		{name: "一覧も中のファイルも読めない", dir: hidden, mode: 0, wantPaths: []string{before, after}, wantUnreadable: []string{hidden}},
		{name: "一覧だけ読める", dir: hidden, mode: 0o600, wantPaths: []string{before, after}, wantUnreadable: []string{hidden}},
		{name: "中のファイルだけ読める", dir: hidden, mode: 0o300, wantPaths: []string{before, after}, wantUnreadable: []string{hidden}},
		{name: "すべて読める", dir: hidden, mode: 0o700, wantPaths: []string{before, first, second, after}, wantUnreadable: []string{}},
		{name: "プールを読めない", dir: ".", mode: 0, wantErr: true},
		{name: "プールの一覧だけ読める", dir: ".", mode: 0o600, wantErr: true},
		{name: "プールの中のファイルだけ読める", dir: ".", mode: 0o300, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir, nested := t.TempDir(), t.TempDir()
			writePool(t, dir, before, first, second, after)
			hide(t, filepath.Join(dir, tt.dir), tt.mode)
			// ほかのプールがあると、ScanOwn は、ディレクトリごとに同じかを確認する。
			store := kago.New(map[string]string{poolMain: dir, "nested": nested}, nil)
			for _, scan := range []func(string) (*kago.ScanResult, error){store.Scan, store.ScanOwn} {
				scanned, err := scan(poolMain)
				if tt.wantErr {
					require.ErrorIs(t, err, fs.ErrPermission)

					continue
				}
				require.NoError(t, err)
				assert.ElementsMatch(t, tt.wantPaths, entryPaths(scanned.Entries))
				assert.Equal(t, tt.wantUnreadable, unreadablePaths(t, scanned))
			}
		})
	}
}

// TestScanUnreadableSegmentDirectory は、読めない生成ファイルのディレクトリを飛ばし、ほかのものは返すことを確認する。
func TestScanUnreadableSegmentDirectory(t *testing.T) {
	t.Parallel()

	const other = "0199f0a0-0000-7000-8000-000000000002"
	for _, mode := range []os.FileMode{0, 0o600} {
		t.Run(mode.String(), func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			writePool(t, dir, segmentDirID+"/"+kago.IndexFileName, other+"/"+kago.IndexFileName)
			hide(t, filepath.Join(dir, segmentDirID), mode)

			scanned, err := kago.New(nil, nil).WithDataDir(dir).Scan(kago.DataPoolID)
			require.NoError(t, err)
			assert.Equal(t, []string{other}, entryPaths(scanned.Entries))
			assert.Equal(t, []string{segmentDirID}, unreadablePaths(t, scanned))
		})
	}
}

// TestScanImportableDirectory は、指定したディレクトリの中だけを走査することを確認する。
// 外に読めないディレクトリがあっても影響を受けず、指定したディレクトリかその親を読めなければ、エラーを返す。
func TestScanImportableDirectory(t *testing.T) {
	t.Parallel()

	const (
		importDir = "親/import"
		inside    = importDir + "/中/a.ts"
	)
	tests := []struct {
		name string
		dir  string
		// hidden は、読む権限をなくすディレクトリ。空ならどれも読める。
		hidden         string
		wantErr        bool
		wantPaths      []string
		wantUnreadable []string
	}{
		{name: "中だけを返す", dir: importDir, wantPaths: []string{inside}, wantUnreadable: []string{}},
		{name: "空ならプールの全体", dir: "", wantPaths: []string{inside, "親/import-2/b.ts", "親/c.ts", "d.ts", "別/e.ts"}, wantUnreadable: []string{}},
		{name: "ないディレクトリ", dir: "ない", wantPaths: []string{}, wantUnreadable: []string{}},
		{name: "ファイル", dir: "d.ts", wantPaths: []string{}, wantUnreadable: []string{}},
		{name: "隠しディレクトリの中", dir: ".隠し/import", wantPaths: []string{}, wantUnreadable: []string{}},
		{name: "シンボリックリンク", dir: "リンク", wantPaths: []string{}, wantUnreadable: []string{}},
		{name: "タイムシフトのディレクトリの中", dir: "timeshift/1", wantPaths: []string{}, wantUnreadable: []string{}},
		{name: "外を読めない", dir: importDir, hidden: "別", wantPaths: []string{inside}, wantUnreadable: []string{}},
		{name: "隣を読めない", dir: importDir, hidden: "親/import-2", wantPaths: []string{inside}, wantUnreadable: []string{}},
		{name: "中を読めない", dir: importDir, hidden: "親/import/中", wantPaths: []string{}, wantUnreadable: []string{"親/import/中"}},
		{name: "指定したディレクトリを読めない", dir: importDir, hidden: importDir, wantErr: true},
		{name: "親を読めない", dir: importDir, hidden: "親", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			writePool(t, dir, inside, "親/import-2/b.ts", "親/c.ts", "d.ts", "別/e.ts", ".隠し/import/f.ts", "timeshift/1/g.ts")
			require.NoError(t, os.Symlink(filepath.Join(dir, "別"), filepath.Join(dir, "リンク")))
			if tt.hidden != "" {
				hide(t, filepath.Join(dir, tt.hidden), 0)
			}
			store := kago.New(map[string]string{poolMain: dir}, nil).WithTimeshiftDir(filepath.Join(dir, "timeshift"))

			scanned, err := store.ScanImportable(poolMain, tt.dir)
			if tt.wantErr {
				require.ErrorIs(t, err, fs.ErrPermission)

				return
			}
			require.NoError(t, err)
			assert.ElementsMatch(t, tt.wantPaths, entryPaths(scanned.Entries))
			assert.Equal(t, tt.wantUnreadable, unreadablePaths(t, scanned))
		})
	}
}

// brokenFS は、ディレクトリ dir の一覧を読むと err になるファイルシステム。
type brokenFS struct {
	fs.FS

	dir string
	err error
}

func (f brokenFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == f.dir {
		return nil, &fs.PathError{Op: "readdirent", Path: name, Err: f.err}
	}

	return fs.ReadDir(f.FS, name)
}

// TestScanReadError は、ディスクの障害かもしれない、権限のほかの理由で読めないディレクトリを、飛ばさずにエラーにすることを確認する。
func TestScanReadError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		err     error
		wantErr bool
	}{
		{name: "入出力のエラー", err: syscall.EIO, wantErr: true},
		{name: "操作が許可されていない", err: syscall.EPERM, wantErr: false},
		{name: "権限がない", err: syscall.EACCES, wantErr: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			writePool(t, dir, "中/a.m2ts", "b.m2ts")
			scanned, err := kago.ScanThrough(dir, func(fsys fs.FS) fs.FS { return brokenFS{FS: fsys, dir: "中", err: tt.err} })
			if tt.wantErr {
				require.ErrorIs(t, err, tt.err)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, []string{"b.m2ts"}, entryPaths(scanned.Entries))
			assert.Equal(t, []string{"中"}, unreadablePaths(t, scanned))
		})
	}
}
