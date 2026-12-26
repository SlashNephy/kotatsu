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
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/autocaption"
	"github.com/SlashNephy/kotatsu/internal/usecase/capture"
	"github.com/SlashNephy/kotatsu/internal/usecase/library"
)

const (
	// subPoolID は、2 つ目のプール。
	subPoolID = "sub"
	// thumbnailName は、生成ファイルのディレクトリに置く代表画像の名前。
	thumbnailName = "thumbnail.jpg"
)

// insertSegment は、プール pool の path を、fixture の録画のセグメントとして記録し、その ID を返す。
func (f *fixture) insertSegment(t *testing.T, pool, path string) uuid.UUID {
	t.Helper()

	fileID := id.New()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		SELECT $1, id, 'segment', $2, $3, 2, $4, $4, $4 FROM recordings LIMIT 1`, fileID, pool, path, f.clock.Now())
	require.NoError(t, err)

	return fileID
}

// libraryOf は、プール pools とデータディレクトリ data を使う Library を返す。
func (f *fixture) libraryOf(pools map[string]string, data string) *library.Library {
	return library.New(f.clock, audit.NewRecorder(f.clock), kago.New(pools, nil).WithDataDir(data), slog.New(slog.DiscardHandler))
}

// saveCapture は、データディレクトリ data にキャプチャを 1 つ残し、その画像の場所を返す。
func (f *fixture) saveCapture(t *testing.T, data string) *kago.Location {
	t.Helper()

	require.NoError(t, os.MkdirAll(data, 0o755))
	captures := capture.New(kago.New(nil, nil).WithDataDir(data), f.clock, slog.New(slog.DiscardHandler), 0)
	saved, err := captures.Save(t.Context(), f.pool, f.userID, &capture.Upload{
		ServiceName: "こたつテスト1", ProgramName: nil, Caption: nil, RecordingID: nil, Position: nil,
		BroadcastAt: f.clock.Now(), TakenAt: f.clock.Now(), Image: []byte("\x89PNG\r\n\x1a\nimage"),
	})
	require.NoError(t, err)

	return kago.CaptureLocation(f.userID, saved.ID)
}

func writeFile(t *testing.T, path string) {
	t.Helper()

	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("ts"), 0o600))
}

// targetsOf は、ファイル path を、それを含む dirs (プールの ID からディレクトリへの対応) のすべての側から指す OrphanTarget を返す。
func targetsOf(t *testing.T, dirs map[string]string, path string) []*library.OrphanTarget {
	t.Helper()

	resolved, err := filepath.EvalSymlinks(path)
	require.NoError(t, err)
	targets := make([]*library.OrphanTarget, 0, len(dirs))
	for pool, dir := range dirs {
		root, err := filepath.EvalSymlinks(dir)
		require.NoError(t, err)
		if rel, err := filepath.Rel(root, resolved); err == nil && filepath.IsLocal(rel) {
			targets = append(targets, &library.OrphanTarget{PoolID: pool, Path: filepath.ToSlash(rel), SegmentDir: false})
		}
	}

	return targets
}

// TestOrphansOverlappingDirectories は、プールやデータディレクトリが重なっていて、同じファイルをいくつもの場所から見つけても、
// 記録のあるファイルとその生成ファイルを出さず、消すよう頼まれても消さないことと、記録のないファイルは 1 回だけ出して消せることを確認する。
func TestOrphansOverlappingDirectories(t *testing.T) {
	t.Parallel()

	const (
		mainDir = "main"
		subDir  = "sub"
		dataDir = "data"
		// linkTarget は、subLink の指す、1 つ目のプールの中のディレクトリ。
		linkTarget = "main/中"
		subLink    = "link"
	)
	tests := []struct {
		name string
		// main、sub、data は、2 つのプールとデータディレクトリの、一時ディレクトリの中のパス。
		main, sub, data string
	}{
		{name: "重ならない", main: mainDir, sub: subDir, data: dataDir},
		{name: "プールがほかのプールの中", main: mainDir, sub: "main/sub", data: dataDir},
		{name: "2 つのプールが同じディレクトリ", main: mainDir, sub: mainDir, data: dataDir},
		{name: "プールがデータディレクトリの中", main: "data/main", sub: subDir, data: dataDir},
		{name: "データディレクトリがプールの中", main: mainDir, sub: subDir, data: "main/data"},
		{name: "プールとデータディレクトリが同じディレクトリ", main: mainDir, sub: subDir, data: mainDir},
		{name: "シンボリックリンクの先がほかのプールの中", main: mainDir, sub: subLink, data: dataDir},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.recording(t, completed, false)
			base := t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(base, linkTarget), 0o755))
			require.NoError(t, os.Symlink(filepath.Join(base, linkTarget), filepath.Join(base, subLink)))
			data := filepath.Join(base, tt.data)
			pools := map[string]string{poolID: filepath.Join(base, tt.main), subPoolID: filepath.Join(base, tt.sub)}
			recorded := []string{filepath.Join(data, filepath.FromSlash(f.saveCapture(t, data).Path))}
			strays := make([]string, 0, len(pools))
			for pool, dir := range pools {
				path := "番組/" + pool + ".m2ts"
				fileID := f.insertSegment(t, pool, path)
				recorded = append(recorded, filepath.Join(dir, path), filepath.Join(data, fileID.String(), thumbnailName))
				strays = append(strays, filepath.Join(dir, "番組/消し忘れ-"+pool+".m2ts"))
			}
			for _, path := range slices.Concat(recorded, strays) {
				writeFile(t, path)
			}
			// 書いてから時間が経ったものにする。
			f.clock.Advance(time.Since(f.clock.Now()) + 2*time.Hour)
			lib := f.libraryOf(pools, data)

			found, err := lib.FindOrphans(t.Context(), f.pool)
			require.NoError(t, err)
			names := make([]string, 0, len(found))
			strayTargets := make([]*library.OrphanTarget, 0, len(found))
			for _, file := range found {
				names = append(names, filepath.Base(file.Entry.Path))
				strayTargets = append(strayTargets, &library.OrphanTarget{PoolID: file.PoolID, Path: file.Entry.Path, SegmentDir: file.Entry.SegmentDir})
			}
			assert.ElementsMatch(t, []string{"消し忘れ-main.m2ts", "消し忘れ-sub.m2ts"}, names)

			// 重なりのどの側のパスで頼まれても、記録のあるファイルは消さない。
			dirs := map[string]string{poolID: pools[poolID], subPoolID: pools[subPoolID], kago.DataPoolID: data}
			targets := make([]*library.OrphanTarget, 0, len(recorded)*len(dirs))
			for _, path := range recorded {
				targets = append(targets, targetsOf(t, dirs, path)...)
			}
			result, err := lib.DeleteOrphans(t.Context(), f.pool, audit.User(f.userID), targets)
			require.NoError(t, err)
			assert.Zero(t, result.Deleted)

			_, err = lib.DeleteOrphans(t.Context(), f.pool, audit.User(f.userID), strayTargets)
			require.NoError(t, err)
			for _, path := range recorded {
				assert.FileExists(t, path)
			}
			for _, path := range strays {
				assert.NoFileExists(t, path)
			}
		})
	}
}

// TestOrphansOfUnavailablePool は、DB にあるプールの中を確認できないとき、そのプールの録画ファイルと同じ名前のファイルは、
// 同じファイルかもしれないので、出さず、消すよう頼まれても消さないことを確認する。名前の違うファイルは出す。
func TestOrphansOfUnavailablePool(t *testing.T) {
	t.Parallel()

	const (
		shared = "番組/録画済み.m2ts"
		other  = "番組/別の番組.m2ts"
	)
	tests := []struct {
		name string
		// sub は、2 つ目のプールのディレクトリを用意し、パスを返す。空なら、このインスタンスにマウントしない。
		sub    func(t *testing.T) string
		orphan bool
	}{
		{name: "マウントしていない", sub: func(*testing.T) string { return "" }, orphan: false},
		{name: "空のディレクトリ", sub: func(t *testing.T) string {
			t.Helper()

			return t.TempDir()
		}, orphan: false},
		{name: "ファイルだけがない", sub: func(t *testing.T) string {
			t.Helper()
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, "ほかの録画.m2ts"))

			return dir
		}, orphan: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.recording(t, completed, false)
			f.insertSegment(t, subPoolID, shared)
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, shared))
			writeFile(t, filepath.Join(dir, other))
			pools := map[string]string{poolID: dir}
			if sub := tt.sub(t); sub != "" {
				pools[subPoolID] = sub
			}
			f.clock.Advance(time.Since(f.clock.Now()) + 2*time.Hour)
			lib := f.libraryOf(pools, t.TempDir())

			found, err := lib.FindOrphans(t.Context(), f.pool)
			require.NoError(t, err)
			paths := []string{}
			for _, file := range found {
				if file.PoolID == poolID {
					paths = append(paths, file.Entry.Path)
				}
			}
			want := []string{other}
			if tt.orphan {
				want = append(want, shared)
			}
			assert.ElementsMatch(t, want, paths)

			result, err := lib.DeleteOrphans(t.Context(), f.pool, audit.User(f.userID), []*library.OrphanTarget{{PoolID: poolID, Path: shared, SegmentDir: false}})
			require.NoError(t, err)
			if tt.orphan {
				assert.Equal(t, &library.DeleteOrphansResult{Deleted: 1, Skipped: 0}, result)

				return
			}
			assert.Equal(t, &library.DeleteOrphansResult{Deleted: 0, Skipped: 1}, result)
			assert.FileExists(t, filepath.Join(dir, shared))
		})
	}
}

// TestFindOrphansLeftoverHardLink は、名前の付け直しの途中で落ちて別のディレクトリに残った、録画ファイルへのハードリンクを、
// ファイル名が同じでも、DB にないファイルとして返すことを確認する (設計書 4.7)。消しても録画は残る。
func TestFindOrphansLeftoverHardLink(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.recording(t, completed, false)
	leftover := "前の名前/" + recordingName + ".m2ts"
	require.NoError(t, os.Mkdir(filepath.Join(f.dir, "前の名前"), 0o755))
	require.NoError(t, os.Link(filepath.Join(f.dir, recordingName+".m2ts"), filepath.Join(f.dir, leftover)))
	f.clock.Advance(time.Since(f.clock.Now()) + 2*time.Hour)

	assert.Equal(t, []orphan{{pool: poolID, path: leftover, segmentDir: false}}, f.orphans(t))
}

// TestOrphansUnavailableDirInPool は、データディレクトリとタイムシフトのディレクトリがプールの中に見えていて、このインスタンスでは
// 設定していないか、マウントが外れているとき、生成ファイル、キャプチャの画像、ライブラリのファイルのインデックス、録り続けているチャンクを、
// プールのファイルとして出さず、消さないことを確認する。
func TestOrphansUnavailableDirInPool(t *testing.T) {
	t.Parallel()

	emptyDir := func(t *testing.T) string {
		t.Helper()

		return t.TempDir()
	}
	missingDir := func(t *testing.T) string {
		t.Helper()

		return filepath.Join(t.TempDir(), "missing")
	}
	tests := []struct {
		name string
		// data と timeshift は、設定するディレクトリを返す。nil なら設定しない。
		data, timeshift func(t *testing.T) string
		// searchFails は、データディレクトリを走査できず、探すこと自体が失敗するかどうか。
		searchFails bool
	}{
		{name: "設定していない", data: nil, timeshift: nil, searchFails: false},
		{name: "空のディレクトリ", data: emptyDir, timeshift: emptyDir, searchFails: false},
		{name: "タイムシフトのディレクトリがない", data: emptyDir, timeshift: missingDir, searchFails: false},
		{name: "データディレクトリがない", data: missingDir, timeshift: nil, searchFails: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.recording(t, completed, false)
			fileID := f.insertSegment(t, poolID, "番組/録画済み.m2ts")
			started := f.clock.Now()
			require.NoError(t, sqlc.New(f.pool).InsertTimeshiftChunk(t.Context(), sqlc.InsertTimeshiftChunkParams{
				ID: id.New(), ServiceID: serviceID, Path: "1/chunk.m2ts", Size: 2, StartedAt: started, Now: started,
			}))
			dir := t.TempDir()
			const stray = "消し忘れ.m2ts"
			kept := []string{
				"data/" + fileID.String() + "/" + thumbnailName,
				"data/" + f.saveCapture(t, filepath.Join(dir, "data")).Path,
				"data/" + kago.LibraryIndexDir + "/0123456789abcdef0123456789abcdef/" + kago.IndexFileName,
				"timeshift/1/chunk.m2ts",
			}
			for _, path := range append([]string{stray}, kept...) {
				writeFile(t, filepath.Join(dir, filepath.FromSlash(path)))
			}
			f.clock.Advance(time.Since(f.clock.Now()) + 2*time.Hour)
			store := kago.New(map[string]string{poolID: dir}, nil)
			if tt.data != nil {
				store = store.WithDataDir(tt.data(t))
			}
			if tt.timeshift != nil {
				store = store.WithTimeshiftDir(tt.timeshift(t))
			}
			lib := library.New(f.clock, audit.NewRecorder(f.clock), store, slog.New(slog.DiscardHandler))

			found, err := lib.FindOrphans(t.Context(), f.pool)
			if tt.searchFails {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Len(t, found, 1)
				assert.Equal(t, stray, found[0].Entry.Path)
			}

			targets := make([]*library.OrphanTarget, 0, len(kept))
			for _, path := range kept {
				targets = append(targets, &library.OrphanTarget{PoolID: poolID, Path: path, SegmentDir: false})
			}
			result, err := lib.DeleteOrphans(t.Context(), f.pool, audit.User(f.userID), targets)
			require.NoError(t, err)
			assert.Equal(t, &library.DeleteOrphansResult{Deleted: 0, Skipped: len(kept)}, result)
			for _, path := range kept {
				assert.FileExists(t, filepath.Join(dir, filepath.FromSlash(path)))
			}
		})
	}
}

// TestDeleteOrphansThroughSymlink は、データディレクトリの中を指すシンボリックリンクを通るパスで頼まれても、生成ファイルを消さないことを確認する。
func TestDeleteOrphansThroughSymlink(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.recording(t, completed, false)
	dir := t.TempDir()
	generated := filepath.Join(dir, "data", id.New().String())
	writeFile(t, filepath.Join(generated, thumbnailName))
	require.NoError(t, os.Symlink(generated, filepath.Join(dir, "link")))
	f.clock.Advance(time.Since(f.clock.Now()) + 2*time.Hour)

	result, err := f.libraryOf(map[string]string{poolID: dir}, filepath.Join(dir, "data")).DeleteOrphans(t.Context(), f.pool, audit.User(f.userID),
		[]*library.OrphanTarget{{PoolID: poolID, Path: "link/" + thumbnailName, SegmentDir: false}})
	require.NoError(t, err)
	assert.Equal(t, &library.DeleteOrphansResult{Deleted: 0, Skipped: 1}, result)
	assert.FileExists(t, filepath.Join(generated, thumbnailName))
}

// TestDeleteOrphansLogsUncheckedFiles は、DB にあるかを確認できずに消さなかったとき、その理由をログに残すことと、
// DB にあると分かって消さなかったときは残さないことを確認する。
func TestDeleteOrphansLogsUncheckedFiles(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// recordedPool は、消すよう頼むファイルと同じ名前の録画ファイルを記録したプール。
		recordedPool string
		logged       bool
	}{
		{name: "マウントしていないプールの録画と同じ名前", recordedPool: subPoolID, logged: true},
		{name: "記録のあるファイル", recordedPool: poolID, logged: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			const path = "番組/録画済み.m2ts"
			f := newFixture(t)
			f.recording(t, completed, false)
			f.insertSegment(t, tt.recordedPool, path)
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, path))
			f.clock.Advance(time.Since(f.clock.Now()) + 2*time.Hour)
			var logs bytes.Buffer
			lib := library.New(f.clock, audit.NewRecorder(f.clock), kago.New(map[string]string{poolID: dir}, nil).WithDataDir(t.TempDir()),
				slog.New(slog.NewTextHandler(&logs, nil)))

			result, err := lib.DeleteOrphans(t.Context(), f.pool, audit.User(f.userID), []*library.OrphanTarget{{PoolID: poolID, Path: path, SegmentDir: false}})
			require.NoError(t, err)
			assert.Equal(t, &library.DeleteOrphansResult{Deleted: 0, Skipped: 1}, result)
			if tt.logged {
				assert.Contains(t, logs.String(), kago.ErrPoolNotMounted.Error())
			} else {
				assert.Empty(t, logs.String())
			}
		})
	}
}

// TestDeleteOrphansUninspectableRecord は、記録した場所の 1 つを確認できないと、名前の違うファイルも、一覧には出すが消さないことを確認する。
// 記録したパスがシンボリックリンクで、消すよう頼まれたファイルがその先かもしれないためである。
func TestDeleteOrphansUninspectableRecord(t *testing.T) {
	t.Parallel()

	const leftover = "別/0001.m2ts"
	tests := []struct {
		name     string
		recorded string
		want     *library.DeleteOrphansResult
	}{
		{name: "ディレクトリを開けない", recorded: "loop/録画済み.m2ts", want: &library.DeleteOrphansResult{Deleted: 0, Skipped: 1}},
		// ファイルシステムに置けない長さの名前なら、シンボリックリンクもない。
		{name: "名前が長すぎる", recorded: strings.Repeat("a", 300) + ".m2ts", want: &library.DeleteOrphansResult{Deleted: 1, Skipped: 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.recording(t, completed, false)
			f.insertSegment(t, poolID, tt.recorded)
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, leftover))
			// 自分自身を指すシンボリックリンクの中は、確認できない。
			require.NoError(t, os.Symlink(filepath.Join(dir, "loop"), filepath.Join(dir, "loop")))
			f.clock.Advance(time.Since(f.clock.Now()) + 2*time.Hour)
			var logs bytes.Buffer
			lib := library.New(f.clock, audit.NewRecorder(f.clock), kago.New(map[string]string{poolID: dir}, nil).WithDataDir(t.TempDir()),
				slog.New(slog.NewTextHandler(&logs, nil)))

			found, err := lib.FindOrphans(t.Context(), f.pool)
			require.NoError(t, err)
			require.Len(t, found, 1)
			assert.Equal(t, leftover, found[0].Entry.Path)

			result, err := lib.DeleteOrphans(t.Context(), f.pool, audit.User(f.userID), []*library.OrphanTarget{{PoolID: poolID, Path: leftover, SegmentDir: false}})
			require.NoError(t, err)
			assert.Equal(t, tt.want, result)
			if tt.want.Skipped > 0 {
				assert.FileExists(t, filepath.Join(dir, leftover))
				assert.Contains(t, logs.String(), "failed to inspect a file in pool")
			} else {
				assert.NoFileExists(t, filepath.Join(dir, leftover))
				assert.Empty(t, logs.String())
			}
		})
	}
}

// TestOrphansLinkedFromDataDir は、データディレクトリに手で置いたモデルが、別の名前のファイルへのシンボリックリンクのとき、
// その先のファイルを出さず、消すよう頼まれても消さないことを確認する。
func TestOrphansLinkedFromDataDir(t *testing.T) {
	t.Parallel()

	const model = "whisper/ggml-custom.bin"
	f := newFixture(t)
	f.recording(t, completed, false)
	data := t.TempDir()
	writeFile(t, filepath.Join(data, model))
	link := filepath.Join(data, filepath.FromSlash(autocaption.DefaultModelPath))
	require.NoError(t, os.MkdirAll(filepath.Dir(link), 0o755))
	require.NoError(t, os.Symlink(filepath.Join(data, model), link))
	f.clock.Advance(time.Since(f.clock.Now()) + 2*time.Hour)
	lib := f.libraryOf(map[string]string{poolID: t.TempDir()}, data)

	found, err := lib.FindOrphans(t.Context(), f.pool)
	require.NoError(t, err)
	assert.Empty(t, found)

	result, err := lib.DeleteOrphans(t.Context(), f.pool, audit.User(f.userID), []*library.OrphanTarget{{PoolID: kago.DataPoolID, Path: model, SegmentDir: false}})
	require.NoError(t, err)
	assert.Equal(t, &library.DeleteOrphansResult{Deleted: 0, Skipped: 1}, result)
	assert.FileExists(t, filepath.Join(data, model))
}

// TestDeleteOrphanSegmentDirUninspectableRecord は、記録した場所の 1 つを確認できなくても、DB にない録画の生成ファイルのディレクトリは
// 消せることを確認する。持ち主は、ディレクトリの名前の ID で分かる。
func TestDeleteOrphanSegmentDirUninspectableRecord(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.recording(t, completed, false)
	f.insertSegment(t, poolID, "loop/録画済み.m2ts")
	dir, data := t.TempDir(), t.TempDir()
	require.NoError(t, os.Symlink(filepath.Join(dir, "loop"), filepath.Join(dir, "loop")))
	segment := id.New().String()
	writeFile(t, filepath.Join(data, segment, thumbnailName))
	f.clock.Advance(time.Since(f.clock.Now()) + 2*time.Hour)

	result, err := f.libraryOf(map[string]string{poolID: dir}, data).DeleteOrphans(t.Context(), f.pool, audit.User(f.userID),
		[]*library.OrphanTarget{{PoolID: kago.DataPoolID, Path: segment, SegmentDir: true}})
	require.NoError(t, err)
	assert.Equal(t, &library.DeleteOrphansResult{Deleted: 1, Skipped: 0}, result)
	assert.NoDirExists(t, filepath.Join(data, segment))
}
