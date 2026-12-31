//go:build unix

package kyusu_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
)

// TestCUDACacheEnv は、NVENC のときに、GPU のコードのキャッシュを Kotatsu だけが書けるディレクトリに置かせることを確認する (#3434)。
// ほかのユーザーが書けるディレクトリには置かず、利用者が環境変数で選んだ場所も変えない。
// 環境変数を変えるので、t.Parallel にしない。
func TestCUDACacheEnv(t *testing.T) {
	const cache = "cuda-cache"
	tests := []struct {
		name    string
		encoder string
		// env は、利用者が設定した CUDA_CACHE_PATH。
		env string
		// configured は、作業ディレクトリを設定しているかどうか。
		configured bool
		// setup は、キャッシュを置くディレクトリ dir に前もってものを置く。
		setup func(t *testing.T, dir string)
		// otherUser は、Kotatsu を、テストを流しているのとは別のユーザーとして扱うかどうか。
		otherUser bool
		want      bool
	}{
		{name: "nvenc with the default work directory", encoder: config.EncoderNVENC, want: true},
		{name: "nvenc with a configured work directory", encoder: config.EncoderNVENC, configured: true, want: true},
		{name: "another encoder", encoder: config.EncoderVAAPI, configured: true},
		{name: "the user chose the location", encoder: config.EncoderNVENC, env: "/var/cache/cuda", configured: true},
		{
			name: "the cache of the previous run remains", encoder: config.EncoderNVENC, configured: true, want: true,
			setup: func(t *testing.T, dir string) {
				t.Helper()
				require.NoError(t, os.Mkdir(dir, 0o700))
			},
		},
		{
			name: "the cache directory is writable by other users", encoder: config.EncoderNVENC, configured: true,
			setup: func(t *testing.T, dir string) {
				t.Helper()
				require.NoError(t, os.Mkdir(dir, 0o700))
				require.NoError(t, os.Chmod(dir, 0o777))
			},
		},
		{
			name: "the cache directory is owned by another user", encoder: config.EncoderNVENC, configured: true, otherUser: true,
			setup: func(t *testing.T, dir string) {
				t.Helper()
				require.NoError(t, os.Mkdir(dir, 0o700))
			},
		},
		{
			name: "the cache directory is a symbolic link", encoder: config.EncoderNVENC, configured: true,
			setup: func(t *testing.T, dir string) {
				t.Helper()
				require.NoError(t, os.Symlink(t.TempDir(), dir))
			},
		},
		{
			name: "the default work directory is writable by other users", encoder: config.EncoderNVENC,
			setup: func(t *testing.T, dir string) {
				t.Helper()
				require.NoError(t, os.Mkdir(filepath.Dir(dir), 0o700))
				require.NoError(t, os.Chmod(filepath.Dir(dir), 0o777))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			t.Setenv("CUDA_CACHE_PATH", tt.env)
			workDir, parent := "", filepath.Join(tmp, "kotatsu-kyusu")
			if tt.configured {
				workDir = t.TempDir()
				parent = workDir
			}
			dir := filepath.Join(parent, cache)
			if tt.setup != nil {
				tt.setup(t, dir)
			}
			uid := os.Geteuid()
			if tt.otherUser {
				uid++
			}

			env := kyusu.CUDACacheEnvAs(&config.Kyusu{Encoder: tt.encoder, VAAPIDevice: "", WorkDir: workDir}, uid, slog.New(slog.DiscardHandler))

			if !tt.want {
				// nil なら、FFmpeg は Kotatsu の環境変数をそのまま引き継ぐ。空のスライスでは、環境変数をすべて失う。
				assert.Nil(t, env)

				return
			}
			assert.Contains(t, env, "CUDA_CACHE_PATH="+dir)
			assert.Contains(t, env, "TMPDIR="+tmp, "the other variables are inherited")
			info, err := os.Lstat(dir)
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
		})
	}
}
