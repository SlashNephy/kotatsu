package library_test

import (
	"encoding/json"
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
	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/library"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
)

const (
	orphanName = "消し忘れ.m2ts"
	// orphanSegmentDir は、持ち主のセグメントのファイルが DB にない、生成ファイルのディレクトリ。
	orphanSegmentDir = "0199f0a0-0000-7000-8000-00000000dead"
	removedByJoin    = "つなぐ元.m2ts"
	// timeshiftChunk は、タイムシフトのディレクトリにある、DB にないチャンクのファイル。
	timeshiftChunk = "1/chunk.m2ts"
	// removedByJoinSegmentDir は、つなぐ元のセグメントの生成ファイルのディレクトリ。
	removedByJoinSegmentDir = "0199f0a0-0000-7000-8000-00000000beef"
)

// orphanFixture は、録画 1 つと、DB にないファイル、使っているファイル、書いたばかりのファイル、走査しないファイルを置いたプールを作る。
func orphanFixture(t *testing.T) *fixture {
	t.Helper()

	f := newFixture(t)
	f.recording(t, completed, false)
	write := func(root, rel string) {
		path := filepath.Join(root, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte("data"), 0o600))
	}
	for _, rel := range []string{orphanName, recordingName + ".m2ts.joining", removedByJoin, ".DS_Store", "lost+found/#123"} {
		write(f.dir, rel)
	}
	write(f.timeshiftRoot, timeshiftChunk)
	for _, rel := range []string{orphanSegmentDir + "/thumbnail.jpg", removedByJoinSegmentDir + "/index", "main/古い録画.m2ts.kotatsu/index"} {
		write(f.dataRoot, rel)
	}
	// 名前を変えた日時 (ctime) は戻せないので、時計を進めて、ここまでに書いたファイルを、書いてから時間が経ったものにする。
	f.clock.Advance(time.Since(f.clock.Now()) + 2*time.Hour)
	// 書いたばかりのファイルは、録画を始めたところで、まだ DB にないことがある。
	write(f.dir, "録画中.m2ts")
	recent := f.clock.Now().Add(-time.Minute)
	require.NoError(t, os.Chtimes(filepath.Join(f.dir, "録画中.m2ts"), recent, recent))

	// 置き換えるジョブが終わるまで、つなぐ元のファイルは残っている。
	args, err := json.Marshal(segjoin.FinalizeArgs{
		RecordingID: f.userID, PoolID: poolID, Path: recordingName + ".m2ts",
		Removed: []segjoin.File{{ID: uuid.MustParse(removedByJoinSegmentDir), PoolID: poolID, Path: removedByJoin}},
	})
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "INSERT INTO river_job (kind, args, max_attempts, queue) VALUES ($1, $2, 25, 'default')",
		new(segjoin.FinalizeArgs).Kind(), args)
	require.NoError(t, err)

	return f
}

type orphan struct {
	pool       string
	path       string
	segmentDir bool
}

func (f *fixture) orphans(t *testing.T) []orphan {
	t.Helper()

	found, err := f.library.FindOrphans(t.Context(), f.pool)
	require.NoError(t, err)
	result := make([]orphan, 0, len(found))
	for _, file := range found {
		result = append(result, orphan{pool: file.PoolID, path: file.Entry.Path, segmentDir: file.Entry.SegmentDir})
	}

	return result
}

// TestFindOrphans は、DB にないファイルと、持ち主のない生成ファイルのディレクトリだけを返し、
// 録画ファイルとその生成ファイル、つないでいる途中のファイルとつなぐ元のファイルとその生成ファイル、書いたばかりのファイル、
// 隠しファイルと lost+found は返さないことを確認する。データディレクトリにある、ID の名前でないものは、ファイルとして返す。
func TestFindOrphans(t *testing.T) {
	t.Parallel()

	f := orphanFixture(t)
	assert.ElementsMatch(t, []orphan{
		{pool: poolID, path: orphanName, segmentDir: false},
		{pool: kago.DataPoolID, path: orphanSegmentDir, segmentDir: true},
		{pool: kago.DataPoolID, path: "main/古い録画.m2ts.kotatsu/index", segmentDir: false},
	}, f.orphans(t))
}

// TestFindOrphansLeftByFinalization は、つないだ後に消された録画のファイルが、置き換えのジョブが終わった後もプールに残っていれば、
// DB にないファイルとして返すことを確認する。プールが見えない間にジョブが終わると、ファイルが残る (設計書 5.4)。
func TestFindOrphansLeftByFinalization(t *testing.T) {
	t.Parallel()

	f := orphanFixture(t)
	left := []orphan{
		{pool: poolID, path: recordingName + ".m2ts.joining", segmentDir: false},
		{pool: poolID, path: removedByJoin, segmentDir: false},
	}
	_, err := f.pool.Exec(t.Context(), "DELETE FROM recordings")
	require.NoError(t, err)
	assert.NotContains(t, f.orphans(t), left[1], "the job still uses the file")

	_, err = f.pool.Exec(t.Context(), "UPDATE river_job SET state = 'completed', finalized_at = now() WHERE kind = $1", new(segjoin.FinalizeArgs).Kind())
	require.NoError(t, err)
	assert.Subset(t, f.orphans(t), left)
}

// TestFindOrphansKeepsJoiningFileWithLongName は、名前の長い録画をつないでいる途中のファイルを、DB にないファイルとしないことを確認する。
// 長い名前は切り詰めて接尾辞を付けるので、接尾辞を外しても録画ファイルの名前に戻らない。
func TestFindOrphansKeepsJoiningFileWithLongName(t *testing.T) {
	t.Parallel()

	const extension = ".m2ts" + kago.PartSuffix
	tests := []struct {
		name string
		// base は、録画ファイルの名前の拡張子より前。found は、つないでいる途中のファイルの、走査で見つかる名前を返す。
		base  string
		found func(joining string) string
	}{
		{name: "DB の名前から求めた名前", base: strings.Repeat("あ", 81) + "a", found: func(joining string) string { return joining }},
		{name: "大文字と小文字だけ違う同じファイル", base: strings.Repeat("a", 244), found: strings.ToUpper},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := orphanFixture(t)
			recorded := tt.base + extension
			_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET path = $1 WHERE path = $2", recorded, recordingName+".m2ts")
			require.NoError(t, err)
			joining := segjoin.JoiningPath(recorded)
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, joining), []byte("data"), 0o600))
			found := tt.found(joining)
			if _, err := os.Stat(filepath.Join(f.dir, found)); err != nil {
				require.NoError(t, os.Link(filepath.Join(f.dir, joining), filepath.Join(f.dir, found)))
			}
			f.clock.Advance(2 * time.Hour)

			assert.NotContains(t, f.orphans(t), orphan{pool: poolID, path: found, segmentDir: false})
		})
	}
}

// TestFindOrphansSameFileWithAnotherName は、DB のパスと、走査して見つけた名前が、大文字と小文字や Unicode の正規化だけ違っていても、
// ファイルシステムが同じファイルとみなすなら、DB にないファイルとしないことを確認する (#1095)。
// 大文字と小文字を区別する (NFD に変えない) ファイルシステムでは、NTFS や APFS、HFS+ の代わりに、同じファイルへのハードリンクを置く。
func TestFindOrphansSameFileWithAnotherName(t *testing.T) {
	t.Parallel()

	const (
		// nfc は DB に記録した名前で、nfd は同じ名前を NFD にしたもの。
		nfc = "ガイド.m2ts"
		nfd = "\u30ab\u3099イト\u3099.m2ts"
	)
	tests := []struct {
		name string
		// recorded は DB に記録したパスで、found は、走査で見つかる、名前の違うパス。
		recorded, found string
		// link は、found を recorded へのハードリンクにするかどうか。そうでなければ、別のファイルにする。
		link   bool
		orphan bool
	}{
		{name: "大文字と小文字だけ違う同じファイル", recorded: recordingName + ".m2ts", found: recordingName + ".M2TS", link: true, orphan: false},
		{name: "正規化だけ違う同じファイル", recorded: nfc, found: nfd, link: true, orphan: false},
		{name: "大文字と小文字だけ違う別のファイル", recorded: recordingName + ".m2ts", found: recordingName + ".M2TS", link: false, orphan: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := orphanFixture(t)
			if tt.recorded != recordingName+".m2ts" {
				require.NoError(t, os.WriteFile(filepath.Join(f.dir, tt.recorded), []byte("ts"), 0o600))
				_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
					SELECT $1, id, 'segment', $2, $3, 2, $4, $4, $4 FROM recordings LIMIT 1`, id.New(), poolID, tt.recorded, f.clock.Now())
				require.NoError(t, err)
			}
			// 区別しないファイルシステムでは、found はすでに recorded と同じファイルを指す。
			_, err := os.Stat(filepath.Join(f.dir, tt.found))
			sameName := err == nil
			switch {
			case tt.link && !sameName:
				require.NoError(t, os.Link(filepath.Join(f.dir, tt.recorded), filepath.Join(f.dir, tt.found)))
			case !tt.link && sameName:
				t.Skip("the file system does not distinguish the names")
			case !tt.link:
				require.NoError(t, os.WriteFile(filepath.Join(f.dir, tt.found), []byte("other"), 0o600))
			}
			// 書いてから時間が経ったものにする。
			f.clock.Advance(2 * time.Hour)

			assert.Equal(t, tt.orphan, slices.Contains(f.orphans(t), orphan{pool: poolID, path: tt.found, segmentDir: false}))
		})
	}
}

// TestFindOrphansTimeshiftIndex は、データディレクトリにあるタイムシフトのチャンクのインデックスのディレクトリを、
// チャンクの行がある間は返さず、行を消した後は返すことを確認する。
func TestFindOrphansTimeshiftIndex(t *testing.T) {
	t.Parallel()

	f := orphanFixture(t)
	chunkID := id.New()
	started := f.clock.Now().Add(-time.Hour)
	require.NoError(t, sqlc.New(f.pool).InsertTimeshiftChunk(t.Context(), sqlc.InsertTimeshiftChunkParams{
		ID: chunkID, ServiceID: serviceID, Path: "1/chunk.m2ts", Size: 4, StartedAt: started, Now: started,
	}))
	index := filepath.Join(f.dataRoot, chunkID.String(), "index")
	require.NoError(t, os.MkdirAll(filepath.Dir(index), 0o755))
	require.NoError(t, os.WriteFile(index, []byte("index"), 0o600))
	// 書いてから時間が経ったものにする。
	f.clock.Advance(2 * time.Hour)
	indexDir := orphan{pool: kago.DataPoolID, path: chunkID.String(), segmentDir: true}

	tests := []struct {
		name      string
		deleteRow bool
		orphan    bool
	}{
		{name: "チャンクの行がある間は出さない", deleteRow: false, orphan: false},
		{name: "チャンクの行を消した後は出す", deleteRow: true, orphan: true},
	}
	for _, tt := range tests {
		if tt.deleteRow {
			_, err := sqlc.New(f.pool).DeleteTimeshiftChunk(t.Context(), chunkID)
			require.NoError(t, err)
		}
		assert.Equal(t, tt.orphan, slices.Contains(f.orphans(t), indexDir), tt.name)
	}
}

// TestFindOrphansCaptures は、データディレクトリにあるキャプチャの画像を、行がある間は返さず、
// 行のない画像は、DB にないファイルとして返すことを確認する (設計書 5.6、7.5)。
func TestFindOrphansCaptures(t *testing.T) {
	t.Parallel()

	f := orphanFixture(t)
	kept := f.saveCapture(t, f.dataRoot)
	// 記録する前に止まった画像のように、行のない画像を置く。
	stray := kago.CaptureLocation(f.userID, id.New())
	require.NoError(t, os.WriteFile(filepath.Join(f.dataRoot, stray.Path), []byte("\x89PNG\r\n\x1a\nstray"), 0o600))
	// 書いてから時間が経ったものにする。
	f.clock.Advance(2 * time.Hour)

	found := f.orphans(t)
	assert.NotContains(t, found, orphan{pool: kago.DataPoolID, path: kept.Path, segmentDir: false})
	assert.Contains(t, found, orphan{pool: kago.DataPoolID, path: stray.Path, segmentDir: false})
}

// TestFindOrphansCaptionModels は、データディレクトリの既定の場所に置いた字幕の自動生成のモデルを返さず、
// ダウンロードの途中で止まった .part は、DB にないファイルとして返すことを確認する (#1682)。
func TestFindOrphansCaptionModels(t *testing.T) {
	t.Parallel()

	f := orphanFixture(t)
	require.NoError(t, os.MkdirAll(filepath.Join(f.dataRoot, "whisper"), 0o755))
	tests := []struct {
		name   string
		path   string
		orphan bool
	}{
		{name: "書き起こしのモデル", path: "whisper/ggml-model.bin", orphan: false},
		{name: "VAD のモデル", path: "whisper/ggml-silero-vad.bin", orphan: false},
		{name: "途中で止まったダウンロード", path: "whisper/ggml-model.bin.part", orphan: true},
	}
	for _, tt := range tests {
		require.NoError(t, os.WriteFile(filepath.Join(f.dataRoot, filepath.FromSlash(tt.path)), []byte("model"), 0o600))
	}
	// 書いてから時間が経ったものにする。
	f.clock.Advance(2 * time.Hour)

	found := f.orphans(t)
	for _, tt := range tests {
		assert.Equal(t, tt.orphan, slices.Contains(found, orphan{pool: kago.DataPoolID, path: tt.path, segmentDir: false}), tt.name)
	}
}

// TestFindOrphansFilesUsedByKotatsu は、データディレクトリにある、Kotatsu が使うファイルを返さないことを確認する。
// スリープから起こす予約の時刻のファイル (sleep-wake) と、設定でデータディレクトリの下に置いた whisper.cpp のコマンドとモデルが当たる。
func TestFindOrphansFilesUsedByKotatsu(t *testing.T) {
	t.Parallel()

	f := orphanFixture(t)
	require.NoError(t, os.MkdirAll(filepath.Join(f.dataRoot, "whisper"), 0o755))
	f.library.WithCaptions(&config.Captions{
		WhisperCommand: filepath.Join(f.dataRoot, "whisper", "whisper-cli"), WhisperModel: filepath.Join(f.dataRoot, "whisper", "custom.bin"),
		VADCommand: "", VADModel: "",
	})
	tests := []struct {
		name   string
		path   string
		orphan bool
	}{
		{name: "スリープから起こす予約の時刻", path: "sleep-wake", orphan: false},
		{name: "設定に書いた whisper-cli", path: "whisper/whisper-cli", orphan: false},
		{name: "設定に書いたモデル", path: "whisper/custom.bin", orphan: false},
		{name: "設定に書いていないファイル", path: "whisper/unused.bin", orphan: true},
	}
	for _, tt := range tests {
		require.NoError(t, os.WriteFile(filepath.Join(f.dataRoot, filepath.FromSlash(tt.path)), []byte("data"), 0o600))
	}
	// 書いてから時間が経ったものにする。
	f.clock.Advance(2 * time.Hour)

	found := f.orphans(t)
	for _, tt := range tests {
		assert.Equal(t, tt.orphan, slices.Contains(found, orphan{pool: kago.DataPoolID, path: tt.path, segmentDir: false}), tt.name)
	}
}

// TestFindOrphansLibraryIndexes は、データディレクトリに置いたライブラリのファイルのインデックス (#1734) を、DB に行がなくても返さないことを確認する。
// 名前が同じだけの、インデックスの保存先の外のファイルは返す。
func TestFindOrphansLibraryIndexes(t *testing.T) {
	t.Parallel()

	f := orphanFixture(t)
	require.NoError(t, os.MkdirAll(filepath.Join(f.dataRoot, kago.LibraryIndexDir, "0123456789abcdef0123456789abcdef"), 0o755))
	tests := []struct {
		name   string
		path   string
		orphan bool
	}{
		{name: "作り終えた索引", path: kago.LibraryIndexDir + "/0123456789abcdef0123456789abcdef/index", orphan: false},
		{name: "元のファイルの記録", path: kago.LibraryIndexDir + "/0123456789abcdef0123456789abcdef/source.json", orphan: false},
		{name: "索引の置き場の外", path: kago.LibraryIndexDir + ".index", orphan: true},
	}
	for _, tt := range tests {
		require.NoError(t, os.WriteFile(filepath.Join(f.dataRoot, filepath.FromSlash(tt.path)), []byte("index"), 0o600))
	}
	f.clock.Advance(2 * time.Hour)

	found := f.orphans(t)
	for _, tt := range tests {
		assert.Equal(t, tt.orphan, slices.Contains(found, orphan{pool: kago.DataPoolID, path: tt.path, segmentDir: false}), tt.name)
	}
}

// TestOrphanSegmentDirWithForeignFiles は、生成ファイルのディレクトリに Kotatsu が作る名前でないファイルがあれば、その名前を添えて一覧に出し、
// 頼まれても消さないことを確認する (#3285、設計書 5.6)。書いている途中で残った一時ファイルは、Kotatsu が作ったものとして一緒に消す。
func TestOrphanSegmentDirWithForeignFiles(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		files   []string
		foreign []string
	}{
		{name: "Kotatsu が作るファイルだけ", files: []string{kago.IndexFileName, "thumbnail.jpg", "preview.jpg", "preview.json"}, foreign: []string{}},
		{name: "書いている途中の一時ファイル", files: []string{"index.tmp", "thumbnail.jpg.tmp", "preview.jpg.tmp", "preview.json.tmp"}, foreign: []string{}},
		{name: "知らないファイルがある", files: []string{kago.IndexFileName, "notes.txt", "family.jpg"}, foreign: []string{"family.jpg", "notes.txt"}},
		{name: "隠しファイルがある", files: []string{kago.IndexFileName, ".hidden"}, foreign: []string{".hidden"}},
		{name: "知らない一時ファイルがある", files: []string{"notes.txt.tmp"}, foreign: []string{"notes.txt.tmp"}},
		{name: "大文字と小文字が違う", files: []string{"Thumbnail.JPG"}, foreign: []string{"Thumbnail.JPG"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := orphanFixture(t)
			dir := id.New().String()
			require.NoError(t, os.Mkdir(filepath.Join(f.dataRoot, dir), 0o755))
			for _, name := range tt.files {
				require.NoError(t, os.WriteFile(filepath.Join(f.dataRoot, dir, name), []byte("data"), 0o600))
			}
			// 書いてから時間が経ったものにする。
			f.clock.Advance(2 * time.Hour)

			found, err := f.library.FindOrphans(t.Context(), f.pool)
			require.NoError(t, err)
			at := slices.IndexFunc(found, func(o *library.OrphanFile) bool { return o.Entry.Path == dir })
			require.GreaterOrEqual(t, at, 0)
			assert.Equal(t, tt.foreign, found[at].Entry.ForeignFiles)

			result, err := f.library.DeleteOrphans(t.Context(), f.pool, audit.User(f.userID),
				[]*library.OrphanTarget{{PoolID: kago.DataPoolID, Path: dir, SegmentDir: true}})
			require.NoError(t, err)
			if len(tt.foreign) == 0 {
				assert.Equal(t, &library.DeleteOrphansResult{Deleted: 1, Skipped: 0}, result)
				assert.NoDirExists(t, filepath.Join(f.dataRoot, dir))

				return
			}
			assert.Equal(t, &library.DeleteOrphansResult{Deleted: 0, Skipped: 1}, result)
			for _, name := range tt.files {
				assert.FileExists(t, filepath.Join(f.dataRoot, dir, name))
			}
		})
	}
}

// TestDeleteOrphans は、DB にないファイルを確認し直して消し、監査ログに残すことと、使っているファイルやプールの外は消さないことを確認する。
func TestDeleteOrphans(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		pool       string
		path       string
		segmentDir bool
		deleted    bool
	}{
		{name: "DB にないファイルを消す", pool: poolID, path: orphanName, segmentDir: false, deleted: true},
		{name: "持ち主のない生成ファイルのディレクトリを消す", pool: kago.DataPoolID, path: orphanSegmentDir, segmentDir: true, deleted: true},
		{name: "録画ファイルは消さない", pool: poolID, path: recordingName + ".m2ts", segmentDir: false, deleted: false},
		{name: "録画の生成ファイルのディレクトリは消さない", pool: kago.DataPoolID, path: "", segmentDir: true, deleted: false},
		{name: "生成ファイルのディレクトリの中は消さない", pool: kago.DataPoolID, path: orphanSegmentDir + "/thumbnail.jpg", segmentDir: false, deleted: false},
		{name: "プールの中は生成ファイルのディレクトリとしては消さない", pool: poolID, path: orphanSegmentDir, segmentDir: true, deleted: false},
		{name: "つないでいる途中のファイルは消さない", pool: poolID, path: recordingName + ".m2ts.joining", segmentDir: false, deleted: false},
		{name: "つなぐ元のファイルは消さない", pool: poolID, path: removedByJoin, segmentDir: false, deleted: false},
		{name: "つなぐ元の生成ファイルのディレクトリは消さない", pool: kago.DataPoolID, path: removedByJoinSegmentDir, segmentDir: true, deleted: false},
		{name: "書いたばかりのファイルは消さない", pool: poolID, path: "録画中.m2ts", segmentDir: false, deleted: false},
		{name: "隠しファイルは消さない", pool: poolID, path: ".DS_Store", segmentDir: false, deleted: false},
		{name: "ファイルを生成ファイルのディレクトリとしては消さない", pool: poolID, path: orphanName, segmentDir: true, deleted: false},
		{name: "プールの外は消さない", pool: poolID, path: "../" + orphanName, segmentDir: false, deleted: false},
		{name: "タイムシフトのバッファは消さない", pool: kago.TimeshiftPoolID, path: timeshiftChunk, segmentDir: false, deleted: false},
		{name: "ないファイル", pool: poolID, path: "ない.m2ts", segmentDir: false, deleted: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := orphanFixture(t)
			path := tt.path
			if path == "" {
				// 録画の生成ファイルのディレクトリ。ID は fixture を作るまで分からない。
				path = f.segmentID.String()
			}
			result, err := f.library.DeleteOrphans(t.Context(), f.pool, audit.User(f.userID),
				[]*library.OrphanTarget{{PoolID: tt.pool, Path: path, SegmentDir: tt.segmentDir}})
			require.NoError(t, err)
			var events int
			require.NoError(t, f.pool.QueryRow(t.Context(),
				"SELECT count(*) FROM audit_events WHERE action = 'storage_file.deleted' AND target_id = $1 AND summary->>'path' = $2",
				tt.pool, path).Scan(&events))
			if !tt.deleted {
				assert.Equal(t, &library.DeleteOrphansResult{Deleted: 0, Skipped: 1}, result)
				assert.Zero(t, events)
				assert.FileExists(t, filepath.Join(f.timeshiftRoot, timeshiftChunk))

				return
			}
			root := f.dir
			if tt.pool == kago.DataPoolID {
				root = f.dataRoot
			}
			assert.Equal(t, &library.DeleteOrphansResult{Deleted: 1, Skipped: 0}, result)
			assert.NoFileExists(t, filepath.Join(root, path))
			assert.NoDirExists(t, filepath.Join(root, path))
			assert.Equal(t, 1, events)
			assert.NotContains(t, f.orphans(t), orphan{pool: tt.pool, path: path, segmentDir: tt.segmentDir})
			assert.FileExists(t, filepath.Join(f.dir, recordingName+".m2ts"))
			assert.DirExists(t, filepath.Join(f.dataRoot, f.segmentID.String()))
		})
	}
}
