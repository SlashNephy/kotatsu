package sharedfile_test

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/sharedfile"
)

// TestOpenLetsOthersRemoveAndRename は、開いている間も、ほかの処理がファイルを消したり名前を変えたりできることを確認する (#1096)。
// Windows の os.Open で開くと、どちらも共有違反で失敗する。
func TestOpenLetsOthersRemoveAndRename(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		op   func(dir, path string) error
	}{
		{name: "remove", op: func(_, path string) error { return os.Remove(path) }},
		{name: "rename", op: func(dir, path string) error { return os.Rename(path, filepath.Join(dir, "renamed.ts")) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			path := filepath.Join(dir, "segment.ts")
			require.NoError(t, os.WriteFile(path, []byte("ts"), 0o600))
			file, err := sharedfile.Open(path)
			require.NoError(t, err)
			t.Cleanup(func() { _ = file.Close() })

			require.NoError(t, tt.op(dir, path))
			data, err := io.ReadAll(file)
			require.NoError(t, err)
			assert.Equal(t, "ts", string(data), "the open file is still readable")
		})
	}
}

// TestReadFile は、ReadFile がファイルの内容を返し、なければ os.ErrNotExist を返すことを確認する。
func TestReadFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "playlist.m3u8")
	require.NoError(t, os.WriteFile(path, []byte("#EXTM3U"), 0o600))

	data, err := sharedfile.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "#EXTM3U", string(data))
	_, err = sharedfile.ReadFile(filepath.Join(dir, "missing"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

// TestRenameReplaces は、Rename が、移す先にあるファイルを置き換えることを確認する。
func TestRenameReplaces(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	from, to := filepath.Join(dir, "index.tmp"), filepath.Join(dir, "index")
	require.NoError(t, os.WriteFile(from, []byte("new"), 0o600))
	require.NoError(t, os.WriteFile(to, []byte("old"), 0o600))

	require.NoError(t, sharedfile.Rename(from, to))
	data, err := os.ReadFile(to)
	require.NoError(t, err)
	assert.Equal(t, "new", string(data))
	_, err = os.Stat(from)
	require.ErrorIs(t, err, os.ErrNotExist)
}

// TestRenameReplacesAnOpenFile は、Open で開いている読み手がいても、Rename が移す先を置き換え、
// 読み手は置き換える前の内容を読み続けられることを確認する (#1096)。
// Windows では POSIX の意味の rename が要る。wine はこれに対応しないので、wine では失敗する。
func TestRenameReplacesAnOpenFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	from, to := filepath.Join(dir, "index.tmp"), filepath.Join(dir, "index")
	require.NoError(t, os.WriteFile(from, []byte("new"), 0o600))
	require.NoError(t, os.WriteFile(to, []byte("old"), 0o600))
	reader, err := sharedfile.Open(to)
	require.NoError(t, err)
	t.Cleanup(func() { _ = reader.Close() })

	require.NoError(t, sharedfile.Rename(from, to))
	data, err := os.ReadFile(to)
	require.NoError(t, err)
	assert.Equal(t, "new", string(data))
	old, err := io.ReadAll(reader)
	require.NoError(t, err)
	assert.Equal(t, "old", string(old))
}

// TestReadDuringRename は、Rename が置き換えている間に読んでも、置き換える前か後の内容を読めることを確認する。
func TestReadDuringRename(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		read func(path string) ([]byte, error)
	}{
		{name: "Open", read: func(path string) ([]byte, error) {
			file, err := sharedfile.Open(path)
			if err != nil {
				return nil, err
			}
			defer file.Close()

			return io.ReadAll(file)
		}},
		{name: "ReadFile", read: sharedfile.ReadFile},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			from, to := filepath.Join(dir, "index.tmp"), filepath.Join(dir, "index")
			require.NoError(t, os.WriteFile(to, []byte("content"), 0o600))
			replaced := make(chan error, 1)
			go func() {
				for range 2000 {
					if err := os.WriteFile(from, []byte("content"), 0o600); err != nil {
						replaced <- err

						return
					}
					if err := sharedfile.Rename(from, to); err != nil {
						replaced <- err

						return
					}
				}
				replaced <- nil
			}()
			for {
				select {
				case err := <-replaced:
					require.NoError(t, err)

					return
				default:
				}
				data, err := tt.read(to)
				require.NoError(t, err)
				require.Equal(t, "content", string(data))
			}
		})
	}
}
