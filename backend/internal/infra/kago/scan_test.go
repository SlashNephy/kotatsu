package kago_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
)

// programFile は、テストの録画ファイルのプール内のパス。
const programFile = "番組/録画.m2ts"

// indexBody は、テストのインデックスのファイルの内容。
const indexBody = "index"

// segmentDirID は、テストの生成ファイルのディレクトリの持ち主の、セグメントのファイルの ID。
const segmentDirID = "0199f0a0-0000-7000-8000-000000000001"

// TestSegmentDirOwner は、データディレクトリの直下の、ID の名前のディレクトリから、持ち主の ID を求められることを確認する。
func TestSegmentDirOwner(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		poolID  string
		dir     string
		want    uuid.UUID
		wantErr bool
	}{
		{name: "ID の名前のディレクトリ", poolID: kago.DataPoolID, dir: segmentDirID, want: uuid.MustParse(segmentDirID)},
		{name: "プールの中は生成ファイルのディレクトリでない", poolID: poolMain, dir: segmentDirID, wantErr: true},
		{name: "ID の下のディレクトリ", poolID: kago.DataPoolID, dir: segmentDirID + "/中", wantErr: true},
		{name: "ID でない名前", poolID: kago.DataPoolID, dir: "main", wantErr: true},
		{name: "正規の形でない ID", poolID: kago.DataPoolID, dir: "{" + segmentDirID + "}", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := kago.SegmentDirOwner(tt.poolID, tt.dir)
			if tt.wantErr {
				require.ErrorIs(t, err, kago.ErrInvalidPath)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestScan は、ファイルと生成ファイルのディレクトリを返し、隠しファイル、lost+found、シンボリックリンク、
// 中にディレクトリのある生成ファイルのディレクトリは返さないことを確認する。ID の名前でないディレクトリの中は、ファイルとして返す。
func TestScan(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		poolID string
		files  map[string]string
		want   map[string]int64
	}{
		{
			name:   "pool",
			poolID: poolMain,
			files: map[string]string{
				programFile: "ts", segmentDirID + "/" + kago.IndexFileName: indexBody, ".DS_Store": "x", "lost+found/#1": "x",
			},
			want: map[string]int64{programFile: 2, segmentDirID + "/" + kago.IndexFileName: 5},
		},
		{
			name:   "segment directory",
			poolID: kago.DataPoolID,
			files: map[string]string{
				segmentDirID + "/" + kago.IndexFileName: indexBody, segmentDirID + "/preview.jpg": "jpeg",
				"0199f0a0-0000-7000-8000-000000000002/中/index": indexBody, "main/番組.m2ts.kotatsu/" + kago.IndexFileName: indexBody,
			},
			want: map[string]int64{segmentDirID: 9, "main/番組.m2ts.kotatsu/" + kago.IndexFileName: 5},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			for rel, data := range tt.files {
				require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(dir, rel), []byte(data), 0o600))
			}
			require.NoError(t, os.Symlink("/etc/hostname", filepath.Join(dir, "リンク.m2ts")))
			store := kago.New(map[string]string{poolMain: dir}, nil).WithDataDir(dir)

			scanned, err := store.Scan(tt.poolID)
			require.NoError(t, err)
			got := map[string]int64{}
			for _, entry := range scanned.Entries {
				got[entry.Path] = entry.Size
				assert.Equal(t, kago.IsSegmentDir(tt.poolID, entry.Path), entry.SegmentDir, entry.Path)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestInspectChangedAt は、名前を変えたファイルは、更新日時が古くても、変えた日時が新しくなることを確認する。
// 付け直している途中の録画ファイルを、DB にないとみなさないために使う。
func TestInspectChangedAt(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	old := time.Now().Add(-24 * time.Hour)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "前.m2ts"), []byte("ts"), 0o600))
	require.NoError(t, os.Chtimes(filepath.Join(dir, "前.m2ts"), old, old))
	before := time.Now().Add(-time.Second)
	require.NoError(t, os.Rename(filepath.Join(dir, "前.m2ts"), filepath.Join(dir, "後.m2ts")))
	store := kago.New(map[string]string{poolMain: dir}, nil)

	entry, err := store.Inspect(poolMain, "後.m2ts", false)
	require.NoError(t, err)
	assert.WithinDuration(t, old, entry.ModifiedAt, time.Second)
	assert.True(t, entry.ChangedAt.After(before), "changed at %v", entry.ChangedAt)
}

// TestScanOwnSameDirectory は、いくつものマウント先が同じディレクトリを指すとき、1 つだけが中を返すことを確認する。
// タイムシフトのチャンクと生成ファイルをプールのファイルとして扱わないよう、タイムシフトのディレクトリ、データディレクトリ、プールの順に選ぶ。
func TestScanOwnSameDirectory(t *testing.T) {
	t.Parallel()

	const second = "second"
	tests := []struct {
		name            string
		data, timeshift bool
		// want は、中を返すマウント先。どれも返さなければ空。
		want string
	}{
		{name: "2 つのプール", data: false, timeshift: false, want: poolMain},
		{name: "プールとデータディレクトリ", data: true, timeshift: false, want: kago.DataPoolID},
		{name: "プールとタイムシフトのディレクトリ", data: false, timeshift: true, want: ""},
		{name: "プールとデータディレクトリとタイムシフトのディレクトリ", data: true, timeshift: true, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "20260101T000000.m2ts"), []byte("ts"), 0o600))
			store := kago.NewOrdered(map[string]string{poolMain: dir, second: dir}, []string{poolMain, second}, nil)
			if tt.data {
				store = store.WithDataDir(dir)
			}
			if tt.timeshift {
				store = store.WithTimeshiftDir(dir)
			}

			for _, id := range store.ScanPoolIDs() {
				scanned, err := store.ScanOwn(id)
				require.NoError(t, err)
				if id == tt.want {
					assert.Len(t, scanned.Entries, 1, id)
				} else {
					assert.Empty(t, scanned.Entries, id)
				}
			}
		})
	}
}

// TestInspectThroughSymlink は、シンボリックリンクのディレクトリを通るパスを、Scan が返さないものとして拒むことを確認する。
func TestInspectThroughSymlink(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "番組"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, programFile), []byte("ts"), 0o600))
	require.NoError(t, os.Symlink("番組", filepath.Join(dir, "リンク")))
	store := kago.New(map[string]string{poolMain: dir}, nil)

	_, err := store.Inspect(poolMain, programFile, false)
	require.NoError(t, err)
	_, err = store.Inspect(poolMain, "リンク/録画.m2ts", false)
	require.ErrorIs(t, err, kago.ErrInvalidPath)
}

// TestRemoveEntryKeepsForeignFiles は、確認してから消すまでの間に、Kotatsu が作っていないファイルが生成ファイルのディレクトリに
// 入っても、消す直前に見分けて、どのファイルも消さないことを確認する (#3285)。
func TestRemoveEntryKeepsForeignFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	store := kago.New(nil, nil).WithDataDir(root)
	dir := id.New().String()
	require.NoError(t, os.Mkdir(filepath.Join(root, dir), 0o755))
	files := []string{kago.IndexFileName, "notes.txt"}
	for _, name := range files {
		require.NoError(t, os.WriteFile(filepath.Join(root, dir, name), []byte("data"), 0o600))
	}

	require.ErrorIs(t, store.RemoveEntry(kago.DataPoolID, dir, true), kago.ErrInvalidPath)
	for _, name := range files {
		assert.FileExists(t, filepath.Join(root, dir, name))
	}

	require.NoError(t, os.Remove(filepath.Join(root, dir, "notes.txt")))
	require.NoError(t, store.RemoveEntry(kago.DataPoolID, dir, true))
	assert.NoDirExists(t, filepath.Join(root, dir))
}
