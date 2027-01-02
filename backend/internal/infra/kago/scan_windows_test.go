package kago_test

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
)

// removeLater は、空のディレクトリ dir を、テストが終わるまで消えかけのままにする。
// 開いたまま消すと、閉じるまで一覧に残り、確認も読み取りも拒否される。
func removeLater(t *testing.T, dir string) {
	t.Helper()

	name, err := windows.UTF16PtrFromString(dir)
	require.NoError(t, err)
	handle, err := windows.CreateFile(name, windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = windows.CloseHandle(handle) })
	// FILE_DISPOSITION_INFO の DeleteFile を TRUE にする。
	remove := byte(1)
	require.NoError(t, windows.SetFileInformationByHandle(handle, windows.FileDispositionInfo, &remove, uint32(unsafe.Sizeof(remove))))
}

// TestScanVanishingDirectory は、消え終わらないディレクトリがあっても、そのディレクトリだけを飛ばし、ほかのものを返すことを確認する。
func TestScanVanishingDirectory(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		dir  string
	}{
		{name: "プールの直下", dir: "消えかけ"},
		{name: "ディレクトリの中", dir: "番組/消えかけ"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			paths := []string{"あ.m2ts", "番組/1.m2ts"}
			mount, nested := t.TempDir(), t.TempDir()
			writePool(t, mount, paths...)
			dir := filepath.Join(mount, filepath.FromSlash(tt.dir))
			require.NoError(t, os.Mkdir(dir, 0o755))
			removeLater(t, dir)
			// ほかのプールがあると、ScanOwn は、ディレクトリごとに同じかを確認する。
			store := kago.New(map[string]string{poolMain: mount, "nested": nested}, nil)

			for _, scan := range []func(string) (*kago.ScanResult, error){store.Scan, store.ScanOwn} {
				scanned, err := scan(poolMain)
				require.NoError(t, err)
				assert.ElementsMatch(t, paths, entryPaths(scanned.Entries))
				assert.Equal(t, []string{tt.dir}, unreadablePaths(t, scanned))
			}
		})
	}
}
