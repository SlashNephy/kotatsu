package library_test

import (
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/library"
)

const (
	poolID    = "main"
	serviceID = 3273601024
	// recordingName は、テストの録画の名前。録画ファイルは「録画.m2ts」になる。
	recordingName = "録画"
	completed     = "completed"
	// deletedAction は、録画を消したときの監査ログの操作の名前。
	deletedAction = "recording.deleted"
)

type fixture struct {
	pool  *pgxpool.Pool
	clock *clocktest.Fake
	dir   string
	// dataRoot は、データディレクトリ。
	dataRoot string
	// timeshiftRoot は、タイムシフトのディレクトリ。
	timeshiftRoot string
	library       *library.Library
	userID        uuid.UUID
	// segmentID は、最後に recording で作ったセグメントのファイルの ID。
	segmentID uuid.UUID
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	clk := clocktest.NewFake(time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC))
	_, err = pool.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES ($1, 32736, 1024, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', $2, $2)`, serviceID, clk.Now())
	require.NoError(t, err)
	userID := id.New()
	require.NoError(t, sqlc.New(pool).InsertUser(t.Context(), sqlc.InsertUserParams{
		ID: userID, Username: "mikan", DisplayName: "みかん", Role: "member", PasswordHash: nil, CreatedAt: clk.Now(),
	}))
	dir, dataRoot, timeshiftRoot := t.TempDir(), t.TempDir(), t.TempDir()
	store := kago.New(map[string]string{poolID: dir}, nil).WithDataDir(dataRoot).WithTimeshiftDir(timeshiftRoot)

	return &fixture{
		pool: pool, clock: clk, dir: dir, dataRoot: dataRoot, timeshiftRoot: timeshiftRoot,
		library: library.New(clk, audit.NewRecorder(clk), store, slog.New(slog.DiscardHandler)), userID: userID, segmentID: uuid.Nil(),
	}
}

// otherUser は、fixture のユーザーとは別のユーザーを作り、その ID を返す。
func (f *fixture) otherUser(t *testing.T) uuid.UUID {
	t.Helper()

	otherID := id.New()
	require.NoError(t, sqlc.New(f.pool).InsertUser(t.Context(), sqlc.InsertUserParams{
		ID: otherID, Username: "guest", DisplayName: "guest", Role: "member", PasswordHash: nil, CreatedAt: f.clock.Now(),
	}))

	return otherID
}

// recording は、録画と、その録画ファイルとインデックスを作る。
func (f *fixture) recording(t *testing.T, state string, protected bool) uuid.UUID {
	t.Helper()

	const name = recordingName
	recordingID := id.New()
	now := f.clock.Now()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, protected, recorded_from, created_at, updated_at)
		VALUES ($1, NULL, $2, NULL, $3, '', $4, $4, $5, $6, $4, $4, $4)`, recordingID, serviceID, name, now, state, protected)
	require.NoError(t, err)
	path := name + ".m2ts"
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, path), []byte("ts"), 0o600))
	f.segmentID = id.New()
	index := kago.IndexLocation(f.segmentID)
	require.NoError(t, os.Mkdir(filepath.Join(f.dataRoot, f.segmentID.String()), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(f.dataRoot, index.Path), []byte("index"), 0o600))
	// EPGStation からインポートした録画には、エンコード済みの MP4 のような、その他のファイルもある。
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, name+".mp4"), []byte("mp4"), 0o600))
	for _, file := range []struct {
		id               uuid.UUID
		kind, pool, path string
	}{{f.segmentID, "segment", poolID, path}, {id.New(), "other", poolID, name + ".mp4"}} {
		_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
			VALUES ($1, $2, $3, $4, $5, 2, $6, $6, $6)`, file.id, recordingID, file.kind, file.pool, file.path, now)
		require.NoError(t, err)
	}
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at)
		VALUES ($1, $2, $3, $3, $4, $4, $4)`, id.New(), serviceID, name, now)
	require.NoError(t, err)

	return recordingID
}

func (f *fixture) actions(t *testing.T, recordingID uuid.UUID) []string {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT action FROM audit_events WHERE target_type = 'recording' AND target_id = $1 ORDER BY occurred_at, id",
		recordingID.String())
	require.NoError(t, err)
	actions, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)

	return actions
}

// recordingsVersion は、録画の変更の通知のバージョンを読む。
const recordingsVersion = "SELECT coalesce((SELECT version FROM change_versions WHERE channel = 'recordings'), 0)"

func (f *fixture) count(t *testing.T, query string) int {
	t.Helper()

	var n int
	require.NoError(t, f.pool.QueryRow(t.Context(), query).Scan(&n))

	return n
}

// TestDelete は、録画を消すと、録画ファイルと生成ファイルが消え、録画履歴は残り、監査ログに残ることを確認する (設計書 4.4、9.7)。
// 保護した録画と、録画中の録画は消さない。
func TestDelete(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		state     string
		protected bool
		missing   bool
		wantErr   error
	}{
		{name: "録画済みの録画", state: completed, protected: false, missing: false, wantErr: nil},
		{name: "失敗した録画", state: "failed", protected: false, missing: false, wantErr: nil},
		{name: "保護した録画", state: completed, protected: true, missing: false, wantErr: library.ErrProtected},
		{name: "録画中の録画", state: "recording", protected: false, missing: false, wantErr: library.ErrRecording},
		{name: "ない録画", state: completed, protected: false, missing: true, wantErr: library.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.recording(t, tt.state, tt.protected)
			target := recordingID
			if tt.missing {
				target = id.New()
			}

			err := f.library.Delete(t.Context(), f.pool, audit.User(f.userID), target, "user")
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM recordings"))
				for _, path := range []string{"録画.m2ts", "録画.mp4"} {
					_, err := os.Stat(filepath.Join(f.dir, path))
					require.NoError(t, err, "%s is kept", path)
				}
				assert.Empty(t, f.actions(t, recordingID))

				return
			}
			require.NoError(t, err)
			assert.Zero(t, f.count(t, "SELECT count(*) FROM recordings"))
			assert.Zero(t, f.count(t, "SELECT count(*) FROM recording_files"))
			for _, path := range []string{filepath.Join(f.dir, "録画.m2ts"), filepath.Join(f.dataRoot, f.segmentID.String()), filepath.Join(f.dir, "録画.mp4")} {
				_, err := os.Stat(path)
				require.ErrorIs(t, err, fs.ErrNotExist, path)
			}
			assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM recording_history"), "the history is kept")
			assert.Equal(t, []string{deletedAction}, f.actions(t, recordingID))
			assert.Equal(t, 1, f.count(t, recordingsVersion))
		})
	}
}

// TestDeleteKeepsExternalFiles は、プールにあった TS をインポートしたファイル (external) は、録画を消しても残し、
// 生成ファイルと、Kotatsu が作ったほかのファイルは消すことを確認する (#1734)。
func TestDeleteKeepsExternalFiles(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, completed, false)
	_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET external = true WHERE id = $1", f.segmentID)
	require.NoError(t, err)

	require.NoError(t, f.library.Delete(t.Context(), f.pool, audit.User(f.userID), recordingID, "user"))
	assert.Zero(t, f.count(t, "SELECT count(*) FROM recordings"))
	_, err = os.Stat(filepath.Join(f.dir, "録画.m2ts"))
	require.NoError(t, err, "the imported file is kept")
	for _, path := range []string{filepath.Join(f.dataRoot, f.segmentID.String()), filepath.Join(f.dir, "録画.mp4")} {
		_, err := os.Stat(path)
		require.ErrorIs(t, err, fs.ErrNotExist, path)
	}
}

// TestSetProtected は、保護のマークを付け外しし、変えたときだけ監査ログに残すことを確認する。
func TestSetProtected(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, completed, false)
	for _, protected := range []bool{true, true, false} {
		require.NoError(t, f.library.SetProtected(t.Context(), f.pool, audit.User(f.userID), recordingID, protected))
		assert.Equal(t, protected, f.count(t, "SELECT count(*) FROM recordings WHERE protected") == 1)
	}
	assert.Equal(t, []string{"recording.protected", "recording.unprotected"}, f.actions(t, recordingID))
	// 変えたときだけ、録画の変更を通知する (#868)。
	assert.Equal(t, 2, f.count(t, recordingsVersion))
	require.ErrorIs(t, f.library.SetProtected(t.Context(), f.pool, audit.User(f.userID), id.New(), true), library.ErrNotFound)
}

// TestSetTags は、タグを置き換え、名前を整えて、監査ログに残すことを確認する。
func TestSetTags(t *testing.T) {
	t.Parallel()

	tooMany := make([]string, 21)
	for i := range tooMany {
		tooMany[i] = strings.Repeat("あ", i+1)
	}
	tests := []struct {
		name    string
		tags    []string
		want    []string
		wantErr error
	}{
		{name: "前後の空白を落とし、重なりを除いて、名前の順に並べる", tags: []string{" アニメ ", "ドラマ", "アニメ"}, want: []string{"アニメ", "ドラマ"}, wantErr: nil},
		{name: "空にする", tags: []string{}, want: []string{}, wantErr: nil},
		{name: "空の名前", tags: []string{" "}, want: nil, wantErr: library.ErrInvalidTags},
		{name: "長すぎる名前", tags: []string{strings.Repeat("あ", 51)}, want: nil, wantErr: library.ErrInvalidTags},
		{name: "多すぎるタグ", tags: tooMany, want: nil, wantErr: library.ErrInvalidTags},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.recording(t, completed, false)
			_, err := f.library.SetTags(t.Context(), f.pool, audit.User(f.userID), recordingID, []string{"古いタグ"})
			require.NoError(t, err)

			got, err := f.library.SetTags(t.Context(), f.pool, audit.User(f.userID), recordingID, tt.tags)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			rows, err := sqlc.New(f.pool).ListRecordingTags(t.Context(), []uuid.UUID{recordingID})
			require.NoError(t, err)
			stored := []string{}
			for _, row := range rows {
				stored = append(stored, row.Name)
			}
			assert.Equal(t, tt.want, stored)
			assert.Equal(t, []string{"recording.tagged", "recording.tagged"}, f.actions(t, recordingID))

			// 同じタグに置き換えても、変わらないので、監査ログに残さない。
			_, err = f.library.SetTags(t.Context(), f.pool, audit.User(f.userID), recordingID, tt.tags)
			require.NoError(t, err)
			assert.Len(t, f.actions(t, recordingID), 2)
		})
	}
}

// TestListRecordingTags は、指定した録画のタグだけを、録画ごとに名前の順で返し、件数には指定していない録画も数えることを確認する。
func TestListRecordingTags(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	tagged := [][]string{{"b", "a"}, {"b"}, {"b", "c"}, {}}
	ids := make([]uuid.UUID, 0, len(tagged))
	for _, tags := range tagged {
		recordingID := id.New()
		_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
			VALUES ($1, $2, $3, '', $4, $4, $5, $4, $4, $4)`, recordingID, serviceID, recordingName, f.clock.Now(), completed)
		require.NoError(t, err)
		_, err = f.library.SetTags(t.Context(), f.pool, audit.User(f.userID), recordingID, tags)
		require.NoError(t, err)
		ids = append(ids, recordingID)
	}

	rows, err := sqlc.New(f.pool).ListRecordingTags(t.Context(), []uuid.UUID{ids[0], ids[1], ids[3]})
	require.NoError(t, err)

	got := map[uuid.UUID][]string{}
	for _, row := range rows {
		got[row.RecordingID] = append(got[row.RecordingID], fmt.Sprintf("%s %d", row.Name, row.Recordings))
	}
	assert.Equal(t, map[uuid.UUID][]string{ids[0]: {"a 1", "b 3"}, ids[1]: {"b 3"}}, got)
}

// TestClearProgress は、ユーザーの再生位置を消し、再生位置がなくても失敗しないことを確認する (#1074)。
func TestClearProgress(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		saved bool
	}{
		{name: "再生位置がある", saved: true},
		{name: "再生位置がない", saved: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.recording(t, completed, false)
			if tt.saved {
				require.NoError(t, f.library.SaveProgress(t.Context(), f.pool, f.userID, recordingID, time.Minute))
			}
			require.NoError(t, f.library.ClearProgress(t.Context(), f.pool, f.userID, recordingID))
			rows, err := sqlc.New(f.pool).ListWatchProgress(t.Context(), sqlc.ListWatchProgressParams{UserID: f.userID, RecordingIds: []uuid.UUID{recordingID}})
			require.NoError(t, err)
			assert.Empty(t, rows)
			assert.Empty(t, f.actions(t, recordingID))
		})
	}
}

// TestClearAllProgress は、自分の再生位置だけをすべて消すことを確認する (#1366)。
func TestClearAllProgress(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	first, second := f.recording(t, completed, false), id.New()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, protected, recorded_from, created_at, updated_at)
		VALUES ($1, NULL, $2, NULL, 'second', '', $3, $3, $4, false, $3, $3, $3)`, second, serviceID, f.clock.Now(), completed)
	require.NoError(t, err)
	otherID := f.otherUser(t)
	require.NoError(t, f.library.SaveProgress(t.Context(), f.pool, f.userID, first, time.Minute))
	require.NoError(t, f.library.SaveProgress(t.Context(), f.pool, f.userID, second, time.Minute))
	require.NoError(t, f.library.SaveProgress(t.Context(), f.pool, otherID, first, time.Minute))
	// ライブラリのファイルの再生位置 (#1734) も消す。
	require.NoError(t, f.library.SaveFileProgress(t.Context(), f.pool, f.userID, fileTarget(libraryFileID, "a.ts"), time.Minute))
	require.NoError(t, f.library.SaveFileProgress(t.Context(), f.pool, otherID, fileTarget(libraryFileID, "a.ts"), time.Minute))

	deleted, err := f.library.ClearAllProgress(t.Context(), f.pool, f.userID)
	require.NoError(t, err)
	assert.Equal(t, int64(3), deleted)
	assert.Equal(t, 0, f.count(t, "SELECT count(*) FROM watch_progress WHERE user_id = '"+f.userID.String()+"'"))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM watch_progress WHERE user_id = '"+otherID.String()+"'"), "ほかのユーザーの再生位置は残す")
	assert.Equal(t, 0, f.count(t, "SELECT count(*) FROM library_watch_progress WHERE user_id = '"+f.userID.String()+"'"))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM library_watch_progress WHERE user_id = '"+otherID.String()+"'"), "ほかのユーザーの再生位置は残す")
	assert.Empty(t, f.actions(t, first), "再生位置は個人のものなので、監査ログに残さない")
}

// TestPruneProgress は、最後に更新してから保持期間を過ぎた再生位置だけを消し、無期限なら消さないことを確認する (#1366)。
func TestPruneProgress(t *testing.T) {
	t.Parallel()

	const retention = 365 * 24 * time.Hour
	tests := []struct {
		name      string
		age       time.Duration
		retention time.Duration
		want      int64
	}{
		{name: "保持期間を過ぎた", age: retention + time.Hour, retention: retention, want: 2},
		{name: "保持期間の内", age: retention - time.Hour, retention: retention, want: 0},
		{name: "無期限", age: 10 * retention, retention: -1, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.recording(t, completed, false)
			require.NoError(t, f.library.SaveProgress(t.Context(), f.pool, f.userID, recordingID, time.Minute))
			require.NoError(t, f.library.SaveFileProgress(t.Context(), f.pool, f.userID, fileTarget(libraryFileID, "a.ts"), time.Minute))
			_, err := f.pool.Exec(t.Context(), "UPDATE watch_progress SET updated_at = $1", f.clock.Now().Add(-tt.age))
			require.NoError(t, err)
			_, err = f.pool.Exec(t.Context(), "UPDATE library_watch_progress SET updated_at = $1", f.clock.Now().Add(-tt.age))
			require.NoError(t, err)

			deleted, err := library.PruneProgress(t.Context(), f.pool, f.clock, tt.retention)
			require.NoError(t, err)
			assert.Equal(t, tt.want, deleted)
			assert.Equal(t, 1-int(tt.want)/2, f.count(t, "SELECT count(*) FROM watch_progress"))
			assert.Equal(t, 1-int(tt.want)/2, f.count(t, "SELECT count(*) FROM library_watch_progress"))
		})
	}
}

// libraryFileID は、テストで再生位置を保存するライブラリのファイルの ID (filelib.FileID の形)。
const libraryFileID = "0123456789abcdef0123456789abcdef"

// TestSaveFileProgress は、ライブラリのファイルの再生位置を、ユーザーごとに保存し、上書きし、引けることを確認する (#1734)。
func TestSaveFileProgress(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, ok, err := library.FileProgress(t.Context(), f.pool, f.userID, libraryFileID)
	require.NoError(t, err)
	assert.False(t, ok, "保存する前は、再生位置がない")
	for _, position := range []time.Duration{90 * time.Second, 15*time.Minute + 500*time.Millisecond} {
		require.NoError(t, f.library.SaveFileProgress(t.Context(), f.pool, f.userID, fileTarget(libraryFileID, "a.ts"), position))
		got, ok, err := library.FileProgress(t.Context(), f.pool, f.userID, libraryFileID)
		require.NoError(t, err)
		assert.True(t, ok)
		assert.Equal(t, position, got)
	}
	require.ErrorIs(t, f.library.SaveFileProgress(t.Context(), f.pool, f.userID, fileTarget(libraryFileID, "a.ts"), -time.Second), library.ErrInvalidPosition)
}

// fileTarget は、テストのライブラリ archive の、パス p のファイル fileID を返す。
func fileTarget(fileID, p string) *library.FileProgressTarget {
	return &library.FileProgressTarget{FileID: fileID, Library: "archive", Path: p, Name: p, Duration: new(30 * time.Minute)}
}

// TestSaveFileProgressReplacesPreviousFile は、同じパスのファイルを書き換えて ID が変わったら、前のファイルの再生位置を消し、
// 続きから見るに同じファイルを 2 つ並べないことを確認する (#2297)。ほかのパスと、ほかのユーザーの再生位置は残す。
func TestSaveFileProgressReplacesPreviousFile(t *testing.T) {
	t.Parallel()

	const rewrittenID, otherFileID = "fedcba9876543210fedcba9876543210", "00112233445566778899aabbccddeeff"
	f := newFixture(t)
	otherID := f.otherUser(t)
	require.NoError(t, f.library.SaveFileProgress(t.Context(), f.pool, f.userID, fileTarget(libraryFileID, "a.ts"), time.Minute))
	require.NoError(t, f.library.SaveFileProgress(t.Context(), f.pool, f.userID, fileTarget(otherFileID, "b.ts"), time.Minute))
	require.NoError(t, f.library.SaveFileProgress(t.Context(), f.pool, otherID, fileTarget(libraryFileID, "a.ts"), time.Minute))

	require.NoError(t, f.library.SaveFileProgress(t.Context(), f.pool, f.userID, fileTarget(rewrittenID, "a.ts"), 2*time.Minute))

	_, ok, err := library.FileProgress(t.Context(), f.pool, f.userID, libraryFileID)
	require.NoError(t, err)
	assert.False(t, ok, "書き換える前のファイルの再生位置は消す")
	for _, tt := range []struct {
		userID uuid.UUID
		fileID string
	}{{f.userID, rewrittenID}, {f.userID, otherFileID}, {otherID, libraryFileID}} {
		_, ok, err := library.FileProgress(t.Context(), f.pool, tt.userID, tt.fileID)
		require.NoError(t, err)
		assert.True(t, ok, tt.fileID)
	}
}

// TestClearFileProgress は、自分の、ライブラリのファイルの再生位置だけを消し、なくても失敗しないことを確認する (#2297)。
func TestClearFileProgress(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	otherID := f.otherUser(t)
	require.NoError(t, f.library.SaveFileProgress(t.Context(), f.pool, f.userID, fileTarget(libraryFileID, "a.ts"), time.Minute))
	require.NoError(t, f.library.SaveFileProgress(t.Context(), f.pool, otherID, fileTarget(libraryFileID, "a.ts"), time.Minute))

	for range 2 {
		require.NoError(t, f.library.ClearFileProgress(t.Context(), f.pool, f.userID, libraryFileID))
	}
	_, ok, err := library.FileProgress(t.Context(), f.pool, f.userID, libraryFileID)
	require.NoError(t, err)
	assert.False(t, ok)
	_, ok, err = library.FileProgress(t.Context(), f.pool, otherID, libraryFileID)
	require.NoError(t, err)
	assert.True(t, ok, "ほかのユーザーの再生位置は残す")
}

// TestSaveProgress は、ユーザーごとに再生位置を保存し、上書きすることを確認する。
func TestSaveProgress(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, completed, false)
	for _, position := range []time.Duration{90 * time.Second, 15*time.Minute + 500*time.Millisecond} {
		require.NoError(t, f.library.SaveProgress(t.Context(), f.pool, f.userID, recordingID, position))
		rows, err := sqlc.New(f.pool).ListWatchProgress(t.Context(), sqlc.ListWatchProgressParams{UserID: f.userID, RecordingIds: []uuid.UUID{recordingID}})
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, position.Milliseconds(), rows[0].PositionMs)
	}
	require.ErrorIs(t, f.library.SaveProgress(t.Context(), f.pool, f.userID, id.New(), time.Second), library.ErrNotFound)
	require.ErrorIs(t, f.library.SaveProgress(t.Context(), f.pool, f.userID, recordingID, -time.Second), library.ErrInvalidPosition)
	// 再生位置は個人のものなので、監査ログに残さない。
	assert.Empty(t, f.actions(t, recordingID))
}

// finish は、録画 recordingID を、録り始めてから length 後に録り終えたことにする。
func (f *fixture) finish(t *testing.T, recordingID uuid.UUID, length time.Duration) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), "UPDATE recordings SET recorded_until = recorded_from + $2 WHERE id = $1", recordingID, length)
	require.NoError(t, err)
}

// watched は、ユーザーが録画を視聴済みにした付け方を返す。視聴済みでなければ、空の文字列を返す。
func (f *fixture) watched(t *testing.T, userID, recordingID uuid.UUID) string {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT source FROM recording_watched WHERE user_id = $1 AND recording_id = $2", userID, recordingID)
	require.NoError(t, err)
	sources, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	if len(sources) == 0 {
		return ""
	}

	return sources[0]
}

// TestSaveProgressMarksWatched は、再生位置を保存したときに、終わりの 10 秒以内か長さの 90% 以上まで見ていたら、
// その録画を視聴済みにすることを確認する (#2183)。録画中の録画は、終わりが決まっていないので付けない。
func TestSaveProgressMarksWatched(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// length は、録画の長さ。0 なら、録画中にする。
		length   time.Duration
		position time.Duration
		want     string
	}{
		{name: "長い録画は、長さの 90% の手前では付けない", length: 30 * time.Minute, position: 27*time.Minute - time.Millisecond, want: ""},
		{name: "長い録画は、長さの 90% で付ける", length: 30 * time.Minute, position: 27 * time.Minute, want: "playback"},
		{name: "短い録画は、終わりの 10 秒より前では付けない", length: time.Minute, position: 50*time.Second - time.Millisecond, want: ""},
		{name: "短い録画は、終わりの 10 秒以内で付ける", length: time.Minute, position: 50 * time.Second, want: "playback"},
		{name: "録画中の録画は付けない", length: 0, position: time.Hour, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.recording(t, completed, false)
			if tt.length > 0 {
				f.finish(t, recordingID, tt.length)
			}
			otherID := f.otherUser(t)
			require.NoError(t, f.library.SaveProgress(t.Context(), f.pool, f.userID, recordingID, tt.position))
			assert.Equal(t, tt.want, f.watched(t, f.userID, recordingID))
			assert.Empty(t, f.watched(t, otherID, recordingID), "ほかのユーザーの録画は視聴済みにしない")
			assert.Empty(t, f.actions(t, recordingID), "視聴済みの記録は個人のものなので、監査ログに残さない")
		})
	}
}

// TestWatchedOutlivesProgress は、再生位置を消しても、保持期間が過ぎても、巻き戻して見直しても、
// 視聴済みの記録が残ることを確認する (#2183)。
func TestWatchedOutlivesProgress(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		do   func(t *testing.T, f *fixture, recordingID uuid.UUID)
	}{
		{name: "録画の再生位置を消す", do: func(t *testing.T, f *fixture, recordingID uuid.UUID) {
			t.Helper()
			require.NoError(t, f.library.ClearProgress(t.Context(), f.pool, f.userID, recordingID))
		}},
		{name: "再生位置をすべて消す", do: func(t *testing.T, f *fixture, _ uuid.UUID) {
			t.Helper()
			_, err := f.library.ClearAllProgress(t.Context(), f.pool, f.userID)
			require.NoError(t, err)
		}},
		{name: "保持期間が過ぎる", do: func(t *testing.T, f *fixture, _ uuid.UUID) {
			t.Helper()
			f.clock.Advance(48 * time.Hour)
			_, err := library.PruneProgress(t.Context(), f.pool, f.clock, 24*time.Hour)
			require.NoError(t, err)
		}},
		{name: "始まりの近くから見直す", do: func(t *testing.T, f *fixture, recordingID uuid.UUID) {
			t.Helper()
			require.NoError(t, f.library.SaveProgress(t.Context(), f.pool, f.userID, recordingID, time.Minute))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.recording(t, completed, false)
			f.finish(t, recordingID, 30*time.Minute)
			require.NoError(t, f.library.SaveProgress(t.Context(), f.pool, f.userID, recordingID, 29*time.Minute))
			require.Equal(t, "playback", f.watched(t, f.userID, recordingID))

			tt.do(t, f, recordingID)
			assert.Equal(t, "playback", f.watched(t, f.userID, recordingID))
		})
	}
}

// TestSetWatched は、録画を手で視聴済みにし、取り消せることを確認する (#2183)。再生位置は変えず、ほかのユーザーの記録も変えない。
func TestSetWatched(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, completed, false)
	f.finish(t, recordingID, 30*time.Minute)
	otherID := f.otherUser(t)
	require.NoError(t, f.library.SaveProgress(t.Context(), f.pool, f.userID, recordingID, time.Minute))
	require.NoError(t, f.library.SaveProgress(t.Context(), f.pool, otherID, recordingID, 29*time.Minute))

	require.NoError(t, f.library.SetWatched(t.Context(), f.pool, f.userID, recordingID, true))
	assert.Equal(t, "manual", f.watched(t, f.userID, recordingID))
	// 手で付けた録画を終わりの近くまで見ても、付け方は変えない。
	require.NoError(t, f.library.SaveProgress(t.Context(), f.pool, f.userID, recordingID, 29*time.Minute))
	assert.Equal(t, "manual", f.watched(t, f.userID, recordingID))

	require.NoError(t, f.library.SetWatched(t.Context(), f.pool, f.userID, recordingID, false))
	assert.Empty(t, f.watched(t, f.userID, recordingID))
	assert.Equal(t, "playback", f.watched(t, otherID, recordingID), "ほかのユーザーの記録は残す")
	// 視聴済みでない録画の取り消しは、何もしない。
	require.NoError(t, f.library.SetWatched(t.Context(), f.pool, f.userID, recordingID, false))
	assert.Equal(t, 2, f.count(t, "SELECT count(*) FROM watch_progress"), "再生位置は変えない")

	require.ErrorIs(t, f.library.SetWatched(t.Context(), f.pool, f.userID, id.New(), true), library.ErrNotFound)
	assert.Empty(t, f.actions(t, recordingID), "視聴済みの記録は個人のものなので、監査ログに残さない")

	// 録画を消すと、視聴済みの記録も消える。
	require.NoError(t, f.library.SetWatched(t.Context(), f.pool, f.userID, recordingID, true))
	_, err := f.pool.Exec(t.Context(), "DELETE FROM recordings WHERE id = $1", recordingID)
	require.NoError(t, err)
	assert.Equal(t, 0, f.count(t, "SELECT count(*) FROM recording_watched"))
}
