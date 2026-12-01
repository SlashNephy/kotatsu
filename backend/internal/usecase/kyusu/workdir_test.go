//go:build unix

package kyusu_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
)

// TestPrepareWorkDir は、作業ディレクトリの下に HLS を置くディレクトリを作り直すとき、設定のない既定の場所 (OS の一時ディレクトリの下) が
// ほかのユーザーに先に作られていたら、それを使わずに別のディレクトリを作ることを確認する (#2378)。
// TMPDIR を変えるので、t.Parallel にしない。
func TestPrepareWorkDir(t *testing.T) {
	tests := []struct {
		name string
		// setup は、OS の一時ディレクトリ (tmp) に前もってものを置く。設定の作業ディレクトリを使うなら、そのパスを返す。
		setup func(t *testing.T, tmp string) string
		// uid は、Kotatsu のユーザーとして扱う uid。-1 なら、テストを流しているユーザー。
		uid int
		// wantDefault は、既定の場所 (tmp/kotatsu-kyusu) を使うかどうか。
		wantDefault bool
	}{
		{name: "the default location does not exist", setup: func(*testing.T, string) string { return "" }, uid: -1, wantDefault: true},
		{
			name: "the default location was created by Kotatsu",
			setup: func(t *testing.T, tmp string) string {
				t.Helper()
				require.NoError(t, os.Mkdir(filepath.Join(tmp, "kotatsu-kyusu"), 0o700))

				return ""
			},
			uid:         -1,
			wantDefault: true,
		},
		{
			name: "the default location is writable by other users",
			setup: func(t *testing.T, tmp string) string {
				t.Helper()
				dir := filepath.Join(tmp, "kotatsu-kyusu")
				require.NoError(t, os.Mkdir(dir, 0o700))
				require.NoError(t, os.Chmod(dir, 0o777))

				return ""
			},
			uid:         -1,
			wantDefault: false,
		},
		{
			name: "the default location is writable by the group",
			setup: func(t *testing.T, tmp string) string {
				t.Helper()
				dir := filepath.Join(tmp, "kotatsu-kyusu")
				require.NoError(t, os.Mkdir(dir, 0o700))
				require.NoError(t, os.Chmod(dir, 0o770))

				return ""
			},
			uid:         -1,
			wantDefault: false,
		},
		{
			name: "the default location is owned by another user",
			setup: func(t *testing.T, tmp string) string {
				t.Helper()
				require.NoError(t, os.Mkdir(filepath.Join(tmp, "kotatsu-kyusu"), 0o700))

				return ""
			},
			uid:         os.Geteuid() + 1,
			wantDefault: false,
		},
		{
			name: "the default location is a symbolic link",
			setup: func(t *testing.T, tmp string) string {
				t.Helper()
				target := t.TempDir()
				require.NoError(t, os.Symlink(target, filepath.Join(tmp, "kotatsu-kyusu")))

				return ""
			},
			uid:         -1,
			wantDefault: false,
		},
		{
			// Kubernetes の emptyDir (root の持ち物で、誰でも書ける) のように、管理者が設定したディレクトリは、そのまま使う。
			name: "a configured directory owned by another user and writable by other users",
			setup: func(t *testing.T, _ string) string {
				t.Helper()
				dir := t.TempDir()
				require.NoError(t, os.Chmod(dir, 0o777))

				return dir
			},
			uid:         os.Geteuid() + 1,
			wantDefault: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			configured := tt.setup(t, tmp)
			uid := tt.uid
			if uid == -1 {
				uid = os.Geteuid()
			}

			dir, err := kyusu.PrepareWorkDirAs(configured, "live", uid, slog.New(slog.DiscardHandler))
			require.NoError(t, err)

			assert.Equal(t, "live", filepath.Base(dir))
			info, err := os.Lstat(dir)
			require.NoError(t, err)
			assert.True(t, info.IsDir())
			assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
			switch {
			case configured != "":
				assert.Equal(t, filepath.Join(configured, "live"), dir)
			case tt.wantDefault:
				assert.Equal(t, filepath.Join(tmp, "kotatsu-kyusu", "live"), dir)
			default:
				// 既定の場所を避け、一時ディレクトリの下に、Kotatsu だけが書けるディレクトリを作る。
				parent := filepath.Dir(dir)
				assert.Equal(t, tmp, filepath.Dir(parent))
				assert.NotEqual(t, filepath.Join(tmp, "kotatsu-kyusu"), parent)
				parentInfo, err := os.Lstat(parent)
				require.NoError(t, err)
				assert.Equal(t, os.FileMode(0o700), parentInfo.Mode().Perm())
			}
		})
	}
}
