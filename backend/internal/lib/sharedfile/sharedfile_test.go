package sharedfile_test

import (
	"errors"
	"fmt"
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

// TestReadDuringReplaceAndRemove は、ほかの処理がファイルを置き換えたり消したりしている間に読んでも、内容を読めるか、
// os.ErrNotExist になることを確認する。Windows では、消えかけのファイルを開くと、アクセスを拒否されたエラーになる。
func TestReadDuringReplaceAndRemove(t *testing.T) {
	t.Parallel()

	reads := map[string]func(path string) ([]byte, error){
		"Open": func(path string) ([]byte, error) {
			file, err := sharedfile.Open(path)
			if err != nil {
				return nil, err
			}
			defer file.Close()

			return io.ReadAll(file)
		},
		"ReadFile": sharedfile.ReadFile,
	}
	for name, read := range reads {
		for _, remove := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/remove=%t", name, remove), func(t *testing.T) {
				t.Parallel()

				dir := t.TempDir()
				path := filepath.Join(dir, "index")
				require.NoError(t, os.WriteFile(path, []byte("content"), 0o600))
				var rewriteErr error
				done := make(chan struct{})
				go func() {
					defer close(done)
					rewriteErr = rewrite(path, remove, 500)
				}()
				// 途中で失敗しても、書き終えてから、dir を消させる。
				t.Cleanup(func() { <-done })
				for {
					select {
					case <-done:
						require.NoError(t, rewriteErr)

						return
					default:
					}
					data, err := read(path)
					if remove && errors.Is(err, os.ErrNotExist) {
						continue
					}
					require.NoError(t, err)
					require.Equal(t, "content", string(data))
				}
			})
		}
	}
}

// rewrite は、path のファイルを times 回置き換える。remove なら、置き換える前に、前のファイルを消す。
func rewrite(path string, remove bool, times int) error {
	for range times {
		if remove {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
		if err := os.WriteFile(path+".tmp", []byte("content"), 0o600); err != nil {
			return err
		}
		if err := sharedfile.Rename(path+".tmp", path); err != nil {
			return err
		}
	}

	return nil
}
