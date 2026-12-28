package kago_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
)

// TestMove は、移動を始めてから終えるか戻すまで元の名前にもファイルが残り、その間に移した先の名前を
// 消されたり置き換えられたりしても、録画の内容を失わないことを確認する。
func TestMove(t *testing.T) {
	t.Parallel()

	const (
		from  = "old/録画.m2ts"
		to    = "new/録画.m2ts"
		body  = "recording"
		other = "other"
	)
	tests := map[string]struct {
		// during は、移動を始めてから終えるまでの間に起きること。
		during  func(t *testing.T, mount string)
		end     func(m *kago.Move) error
		wantErr bool
		want    map[string]string
	}{
		"終える": {end: (*kago.Move).Finish, want: map[string]string{to: body}},
		"戻す":  {end: (*kago.Move).Undo, want: map[string]string{from: body}},
		"移した先を消されてから終える": {
			during: func(t *testing.T, mount string) {
				t.Helper()
				require.NoError(t, os.RemoveAll(filepath.Join(mount, "new")))
			},
			end: (*kago.Move).Finish, want: map[string]string{to: body},
		},
		"移した先を置き換えられてから終える": {
			during: func(t *testing.T, mount string) {
				t.Helper()
				replaceFile(t, filepath.Join(mount, to), other)
			},
			end: (*kago.Move).Finish, wantErr: true, want: map[string]string{from: body, to: other},
		},
		"移した先を置き換えられてから戻す": {
			during: func(t *testing.T, mount string) {
				t.Helper()
				replaceFile(t, filepath.Join(mount, to), other)
			},
			end: (*kago.Move).Undo, want: map[string]string{from: body, to: other},
		},
		"元の名前を消されてから戻す": {
			during: func(t *testing.T, mount string) {
				t.Helper()
				require.NoError(t, os.RemoveAll(filepath.Join(mount, "old")))
			},
			end: (*kago.Move).Undo, want: map[string]string{from: body},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			mount := t.TempDir()
			store := kago.New(map[string]string{poolMain: mount}, nil)
			require.NoError(t, os.Mkdir(filepath.Join(mount, "old"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(mount, from), []byte(body), 0o600))

			move, err := store.BeginMove(poolMain, from, to)
			require.NoError(t, err)
			assert.Equal(t, to, move.To())
			assert.Equal(t, map[string]string{from: body, to: body}, readFiles(t, mount))
			if tt.during != nil {
				tt.during(t, mount)
			}

			err = tt.end(move)
			assert.Equal(t, tt.wantErr, err != nil, "%v", err)
			assert.Equal(t, tt.want, readFiles(t, mount))
			for _, dir := range []string{"old", "new"} {
				entries, err := os.ReadDir(filepath.Join(mount, dir))
				assert.True(t, err != nil || len(entries) > 0, "the emptied directory %s is removed", dir)
			}
		})
	}
}

// TestMoveAfterCrash は、前の付け直しが途中で落ちて、移す先にハードリンクが残っていても、移動を終えれば元の名前を、
// 戻せば移す先の名前を消すことを確認する。
func TestMoveAfterCrash(t *testing.T) {
	t.Parallel()

	for name, to := range map[string]string{"同じディレクトリ": "old/new.m2ts", "別のディレクトリ": "new/old.m2ts"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			const from = "old/old.m2ts"
			mount := t.TempDir()
			store := kago.New(map[string]string{poolMain: mount}, nil)
			require.NoError(t, os.Mkdir(filepath.Join(mount, "old"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(mount, from), []byte("recording"), 0o600))
			begin := func() *kago.Move {
				move, err := store.BeginMove(poolMain, from, to)
				require.NoError(t, err)

				return move
			}

			begin()
			require.NoError(t, begin().Undo())
			assert.Equal(t, map[string]string{from: "recording"}, readFiles(t, mount))

			begin()
			require.NoError(t, begin().Finish())
			assert.Equal(t, map[string]string{to: "recording"}, readFiles(t, mount))
		})
	}
}

// TestMoveThroughLinkedDirectory は、シンボリックリンクのディレクトリを通して、移す先が元の名前と同じ場所を指すときに、
// ただ 1 つの名前を消さないことを確認する。
func TestMoveThroughLinkedDirectory(t *testing.T) {
	t.Parallel()

	mount := t.TempDir()
	store := kago.New(map[string]string{poolMain: mount}, nil)
	require.NoError(t, os.Mkdir(filepath.Join(mount, "real"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(mount, "real", "a.m2ts"), []byte("recording"), 0o600))
	require.NoError(t, os.Symlink("real", filepath.Join(mount, "alias")))

	move, err := store.BeginMove(poolMain, "real/a.m2ts", "alias/a.m2ts")
	require.NoError(t, err)
	require.NoError(t, move.Finish())
	assert.FileExists(t, filepath.Join(mount, "real", "a.m2ts"))
}

// TestMoveKeepsLinkedDirectories は、プールの中を指すシンボリックリンクの下から録画を移しても、リンクを消さないことを確認する (#3281)。
func TestMoveKeepsLinkedDirectories(t *testing.T) {
	t.Parallel()

	const target, link, linked, moved = "disk2", "link", "link/a.m2ts", "moved.m2ts"
	tests := []struct {
		name string
		// from は、移す前のファイル。want は、移した後のファイル。
		from, want string
		move       func(store *kago.Store) error
	}{
		{name: "BeginMove で移して Finish で終える", from: linked, want: moved, move: func(store *kago.Store) error {
			move, err := store.BeginMove(poolMain, linked, moved)
			if err != nil {
				return err
			}

			return move.Finish()
		}},
		{name: "BeginRename で移して Finish で終える", from: linked, want: moved, move: func(store *kago.Store) error {
			move, err := store.BeginRename(poolMain, linked, "", moved, 1)
			if err != nil {
				return err
			}

			return move.Finish()
		}},
		{name: "リンクの下に移して Undo で戻す", from: moved, want: moved, move: func(store *kago.Store) error {
			move, err := store.BeginMove(poolMain, moved, linked)
			if err != nil {
				return err
			}

			return move.Undo()
		}},
		{name: "Restore で戻す", from: linked, want: moved, move: func(store *kago.Store) error {
			return store.Restore(poolMain, linked, moved)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mount := t.TempDir()
			linkDirectory(t, mount, target, link)
			require.NoError(t, os.WriteFile(filepath.Join(mount, tt.from), []byte("recording"), 0o600))

			require.NoError(t, tt.move(kago.New(map[string]string{poolMain: mount}, nil)))

			assert.FileExists(t, filepath.Join(mount, tt.want))
			assertLinkedDirectory(t, mount, target, link)
			assert.NoFileExists(t, filepath.Join(mount, linked))
		})
	}
}

// TestMoveWithoutHardLinks は、ハードリンクを作れないときは、すぐに名前を変え、終えることも戻すこともできることを確認する。
// ハードリンクを作れないものとして、ディレクトリを移す。
func TestMoveWithoutHardLinks(t *testing.T) {
	t.Parallel()

	mount := t.TempDir()
	store := kago.New(map[string]string{poolMain: mount}, nil)
	require.NoError(t, os.Mkdir(filepath.Join(mount, "a"), 0o755))

	move, err := store.BeginMove(poolMain, "a", "b")
	require.NoError(t, err)
	assert.NoDirExists(t, filepath.Join(mount, "a"))
	require.NoError(t, move.Finish())
	assert.DirExists(t, filepath.Join(mount, "b"))

	require.NoError(t, move.Undo())
	assert.DirExists(t, filepath.Join(mount, "a"))
	assert.NoDirExists(t, filepath.Join(mount, "b"))
}

// TestBeginMoveKeepsAnotherFile は、移す先に別のファイルがあれば、上書きせずに失敗することを確認する。
func TestBeginMoveKeepsAnotherFile(t *testing.T) {
	t.Parallel()

	mount := t.TempDir()
	store := kago.New(map[string]string{poolMain: mount}, nil)
	want := map[string]string{"a.m2ts": "a", "b.m2ts": "b"}
	for name, body := range want {
		require.NoError(t, os.WriteFile(filepath.Join(mount, name), []byte(body), 0o600))
	}

	_, err := store.BeginMove(poolMain, "a.m2ts", "b.m2ts")
	require.Error(t, err)
	assert.Equal(t, want, readFiles(t, mount))
}

// replaceFile は、name を消して、body を書いた別のファイルを作る。
func replaceFile(t *testing.T, name, body string) {
	t.Helper()

	require.NoError(t, os.Remove(name))
	require.NoError(t, os.WriteFile(name, []byte(body), 0o600))
}

// readFiles は、dir の下のファイルの内容を、dir からの相対パス (/ 区切り) ごとに返す。
func readFiles(t *testing.T, dir string) map[string]string {
	t.Helper()

	files := map[string]string{}
	root := os.DirFS(dir)
	require.NoError(t, fs.WalkDir(root, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(root, p)
		files[p] = string(body)

		return err
	}))

	return files
}
