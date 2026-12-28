package kago_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
)

// poolUnmounted は、このロールにマウントしていないプールの ID。
const poolUnmounted = "unmounted"

// assertNoTemporaryFile は、dir の中に、WriteFile の一時ファイル (.tmp) が残っていないことを確認する。
func assertNoTemporaryFile(t *testing.T, dir string) {
	t.Helper()

	matches, err := filepath.Glob(filepath.Join(dir, "*.tmp"))
	require.NoError(t, err)
	assert.Empty(t, matches)
}

// TestWriteFile は、まだないディレクトリを作って書き、長い内容を短い内容で置き換えても古い末尾を残さないことを確認する (#2350)。
func TestWriteFile(t *testing.T) {
	t.Parallel()

	mount := t.TempDir()
	store := kago.New(map[string]string{poolMain: mount}, nil)
	rel := filepath.Join("GR", "2026", "thumbnail.webp")

	require.NoError(t, store.WriteFile(poolMain, rel, []byte("long content")))
	got, err := os.ReadFile(filepath.Join(mount, rel))
	require.NoError(t, err)
	assert.Equal(t, "long content", string(got))

	require.NoError(t, store.WriteFile(poolMain, rel, []byte("short")))
	got, err = os.ReadFile(filepath.Join(mount, rel))
	require.NoError(t, err)
	assert.Equal(t, "short", string(got))
	assertNoTemporaryFile(t, filepath.Dir(filepath.Join(mount, rel)))
}

// TestWriteFileLongName は、名前が長さの上限 (255 バイト) いっぱいのファイルも書けることを確認する。
func TestWriteFileLongName(t *testing.T) {
	t.Parallel()

	mount := t.TempDir()
	store := kago.New(map[string]string{poolMain: mount}, nil)
	rel := filepath.Join("GR", strings.Repeat("あ", 82)+"a.chapter")

	require.NoError(t, store.WriteFile(poolMain, rel, []byte("content")))
	got, err := os.ReadFile(filepath.Join(mount, rel))
	require.NoError(t, err)
	assert.Equal(t, "content", string(got))
	assertNoTemporaryFile(t, filepath.Dir(filepath.Join(mount, rel)))
}

// TestWriteFileStaysInPool は、プールの外を指すパスやシンボリックリンクを渡しても、プールの外のファイルを作らず、書き換えないことを確認する (#2350)。
func TestWriteFileStaysInPool(t *testing.T) {
	t.Parallel()

	const original = "outside"
	tests := []struct {
		name string
		// setup は、プール mount とプールの外 outside にファイルやリンクを置き、WriteFile に渡すパスを返す。
		setup   func(t *testing.T, mount, outside string) string
		wantErr error
	}{
		{
			name:    "絶対パス",
			setup:   func(_ *testing.T, _, outside string) string { return filepath.Join(outside, "secret") },
			wantErr: kago.ErrInvalidPath,
		},
		{
			name: "親のディレクトリへ出るパス",
			setup: func(_ *testing.T, _, outside string) string {
				return filepath.Join("..", filepath.Base(outside), "secret")
			},
			wantErr: kago.ErrInvalidPath,
		},
		{
			name: "プールの外を指す親のディレクトリのリンク",
			setup: func(t *testing.T, mount, outside string) string {
				t.Helper()
				require.NoError(t, os.Symlink(outside, filepath.Join(mount, "linked")))

				return filepath.Join("linked", "secret")
			},
			wantErr: nil,
		},
		{
			name: "プールの外を指す一時ファイルのリンク",
			setup: func(t *testing.T, mount, outside string) string {
				t.Helper()
				require.NoError(t, os.Symlink(filepath.Join(outside, "secret"), filepath.Join(mount, "index.tmp")))

				return "index"
			},
			wantErr: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mount, outside := t.TempDir(), t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(outside, "secret"), []byte(original), 0o600))
			store := kago.New(map[string]string{poolMain: mount}, nil)

			err := store.WriteFile(poolMain, tt.setup(t, mount, outside), []byte("written"))
			require.Error(t, err)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			}
			got, err := os.ReadFile(filepath.Join(outside, "secret"))
			require.NoError(t, err)
			assert.Equal(t, original, string(got))
			entries, err := os.ReadDir(outside)
			require.NoError(t, err)
			assert.Len(t, entries, 1)
		})
	}
}

// TestWriteFileReplacesLink は、書く先がプールの外を指すシンボリックリンクなら、リンクを置き換え、リンクの先を書き換えないことを確認する (#2350)。
func TestWriteFileReplacesLink(t *testing.T) {
	t.Parallel()

	mount, outside := t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "secret"), []byte("outside"), 0o600))
	require.NoError(t, os.Symlink(filepath.Join(outside, "secret"), filepath.Join(mount, "index")))
	store := kago.New(map[string]string{poolMain: mount}, nil)

	require.NoError(t, store.WriteFile(poolMain, "index", []byte("written")))
	got, err := os.ReadFile(filepath.Join(outside, "secret"))
	require.NoError(t, err)
	assert.Equal(t, "outside", string(got))
	info, err := os.Lstat(filepath.Join(mount, "index"))
	require.NoError(t, err)
	assert.True(t, info.Mode().IsRegular())
	got, err = os.ReadFile(filepath.Join(mount, "index"))
	require.NoError(t, err)
	assert.Equal(t, "written", string(got))
}

// TestWriteFileRenameFailure は、書く先が空でないディレクトリで名前を変えられなければ、エラーを返し、
// ディレクトリの内容を残し、一時ファイルを消すことを確認する (#2350)。
func TestWriteFileRenameFailure(t *testing.T) {
	t.Parallel()

	mount := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(mount, "index"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(mount, "index", "kept"), []byte("kept"), 0o600))
	store := kago.New(map[string]string{poolMain: mount}, nil)

	require.Error(t, store.WriteFile(poolMain, "index", []byte("written")))
	got, err := os.ReadFile(filepath.Join(mount, "index", "kept"))
	require.NoError(t, err)
	assert.Equal(t, "kept", string(got))
	assertNoTemporaryFile(t, mount)
}

// TestWriteFileUnknownPool は、このロールにマウントされていないプールには書かないことを確認する (#2350)。
func TestWriteFileUnknownPool(t *testing.T) {
	t.Parallel()

	store := kago.New(map[string]string{poolMain: t.TempDir()}, nil)
	require.ErrorIs(t, store.WriteFile(poolUnmounted, "index", []byte("written")), kago.ErrPoolNotMounted)
}

// TestWriteFileDataLocation は、生成ファイルを録画のプールでなく、データディレクトリの「セグメントのファイルの ID/名前」に書き、
// 別のファイルの ID の生成ファイルと混ぜないことを確認する (設計書 5.6、#2350)。
func TestWriteFileDataLocation(t *testing.T) {
	t.Parallel()

	mount, dataRoot := t.TempDir(), t.TempDir()
	store := kago.New(map[string]string{poolMain: mount}, nil).WithDataDir(dataRoot)
	first, second := uuid.New(), uuid.New()
	for _, fileID := range []uuid.UUID{first, second} {
		loc := kago.DataLocation(fileID, kago.IndexFileName)
		require.NoError(t, store.WriteFile(loc.PoolID, loc.Path, []byte(fileID.String())))
	}

	for _, fileID := range []uuid.UUID{first, second} {
		got, err := os.ReadFile(filepath.Join(dataRoot, fileID.String(), kago.IndexFileName))
		require.NoError(t, err)
		assert.Equal(t, fileID.String(), string(got))
	}
	entries, err := os.ReadDir(mount)
	require.NoError(t, err)
	assert.Empty(t, entries)
	// データディレクトリがなければ、生成ファイルを書かない。
	loc := kago.DataLocation(first, kago.IndexFileName)
	require.ErrorIs(t, kago.New(map[string]string{poolMain: mount}, nil).WriteFile(loc.PoolID, loc.Path, []byte("i")), kago.ErrPoolNotMounted)
}

// TestStatAndExists は、ファイルがないことだけを「ない」と返し、パスやプールの問題はエラーにすることを確認する (#2350)。
func TestStatAndExists(t *testing.T) {
	t.Parallel()

	mount, outside := t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(mount, segmentFile), []byte("ts data"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0o600))
	require.NoError(t, os.Symlink(filepath.Join(outside, "secret"), filepath.Join(mount, "link.m2ts")))
	gone := filepath.Join(t.TempDir(), "gone")
	store := kago.New(map[string]string{poolMain: mount, "gone": gone}, nil)

	tests := []struct {
		name       string
		poolID     string
		rel        string
		wantExists bool
		// wantSize は、Stat が返すファイルの大きさ。-1 なら Stat はエラーを返す。
		wantSize int64
		// wantErr は、Exists と Stat が返すエラーが包む kago のエラー。nil ならエラーの種類は確認しない。
		wantErr error
		// wantExistErr は、Exists がエラーを返すかどうか。
		wantExistErr bool
	}{
		{name: "ある", poolID: poolMain, rel: segmentFile, wantExists: true, wantSize: 7, wantErr: nil, wantExistErr: false},
		{name: "ない", poolID: poolMain, rel: "missing.m2ts", wantExists: false, wantSize: -1, wantErr: nil, wantExistErr: false},
		{name: "プールの外を指すリンク", poolID: poolMain, rel: "link.m2ts", wantExists: false, wantSize: -1, wantErr: nil, wantExistErr: true},
		{name: "プールの外のパス", poolID: poolMain, rel: "../secret", wantExists: false, wantSize: -1, wantErr: kago.ErrInvalidPath, wantExistErr: true},
		{name: "マウントしていないプール", poolID: poolUnmounted, rel: segmentFile, wantExists: false, wantSize: -1, wantErr: kago.ErrPoolNotMounted, wantExistErr: true},
		{name: "マウント先がない", poolID: "gone", rel: segmentFile, wantExists: false, wantSize: -1, wantErr: nil, wantExistErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			exists, err := store.Exists(tt.poolID, tt.rel)
			if tt.wantExistErr {
				require.Error(t, err)
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
				}
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantExists, exists)

			info, err := store.Stat(tt.poolID, tt.rel)
			if tt.wantSize < 0 {
				require.Error(t, err)
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
				}

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantSize, info.Size())
			assert.True(t, info.Mode().IsRegular())
		})
	}
}

// TestPoolFreeSpace は、プールの空き容量を取得した値のまま返し、取得のエラーを包んで返すことを確認する (#2350)。
// マウントしていないプールでは空き容量を取得しない。
func TestPoolFreeSpace(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		poolID  string
		free    map[string]uint64
		want    uint64
		wantErr error
		// wantCalled は、空き容量を取得する関数を呼ぶかどうか。
		wantCalled bool
	}{
		{name: "空き容量", poolID: poolMain, free: map[string]uint64{mountFast: 42 * gib}, want: 42 * gib, wantErr: nil, wantCalled: true},
		{name: "空き容量が 0", poolID: poolMain, free: map[string]uint64{mountFast: 0}, want: 0, wantErr: nil, wantCalled: true},
		{name: "取得できない", poolID: poolMain, free: map[string]uint64{}, want: 0, wantErr: errStatfs, wantCalled: true},
		{name: "マウントしていないプール", poolID: poolUnmounted, free: map[string]uint64{mountFast: 42 * gib}, want: 0, wantErr: kago.ErrPoolNotMounted, wantCalled: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			called := false
			freeSpace := fakeFreeSpace(tt.free)
			store := kago.New(map[string]string{poolMain: mountFast}, func(path string) (uint64, error) {
				called = true

				return freeSpace(path)
			})
			got, err := store.PoolFreeSpace(tt.poolID)
			assert.Equal(t, tt.wantCalled, called)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
