package capture_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/capture"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

const (
	serviceID = 3273601024
	// maxImageBytes は、テストで受け付ける画像の大きさの上限。大きすぎる画像を、20 MiB を作らずに確認する。
	maxImageBytes = 64
)

// pngImage は、PNG の先頭の 8 バイトを持つ、テストの画像。
const pngImage = "\x89PNG\r\n\x1a\nimage"

type fixture struct {
	pool     *pgxpool.Pool
	clock    *clocktest.Fake
	dataRoot string
	captures *capture.Captures
	// users は、名前ごとのユーザーの ID。
	users map[string]uuid.UUID
	// recordingID は、テストの録画の ID。
	recordingID uuid.UUID
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	clk := clocktest.NewFake(time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC))
	users := map[string]uuid.UUID{}
	for _, name := range []string{"alice", "bob"} {
		user, err := auth.NewUsers(clk).Create(t.Context(), pool, &auth.NewUser{
			Username: name, DisplayName: name, Role: domain.RoleViewer, PasswordHash: nil,
		})
		require.NoError(t, err)
		users[name] = user.ID
	}
	_, err = pool.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES ($1, 32736, 1024, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', $2, $2)`, serviceID, clk.Now())
	require.NoError(t, err)
	recordingID := id.New()
	_, err = pool.Exec(t.Context(), `INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
		VALUES ($1, $2, '録画', '', $3, $3, 'completed', $3, $3, $3)`, recordingID, serviceID, clk.Now())
	require.NoError(t, err)
	dataRoot := t.TempDir()

	return &fixture{
		pool: pool, clock: clk, dataRoot: dataRoot, users: users, recordingID: recordingID,
		captures: capture.New(kago.New(nil, func(string) (uint64, error) { return 1 << 40, nil }).WithDataDir(dataRoot), clk, slog.New(slog.DiscardHandler), maxImageBytes),
	}
}

// upload は、こたつテスト1 で撮った、番組名と字幕のあるキャプチャを返す。
func (f *fixture) upload() *capture.Upload {
	return &capture.Upload{
		ServiceName: "ＮＨＫ総合", ProgramName: new("ニュース"), Caption: new("こんにちは"), RecordingID: nil, Position: nil,
		BroadcastAt: f.clock.Now().Add(-time.Minute), TakenAt: f.clock.Now(), Image: []byte(pngImage),
	}
}

// files は、データディレクトリにあるファイルの、相対パスを返す。
func (f *fixture) files(t *testing.T) []string {
	t.Helper()

	files := []string{}
	require.NoError(t, filepath.WalkDir(f.dataRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(f.dataRoot, path)
		files = append(files, filepath.ToSlash(rel))

		return err
	}))

	return files
}

// testLibrary と testFileID は、テストでキャプチャを撮ったことにするライブラリの名前と、ファイルの ID。
const (
	testLibrary = "anime"
	testFileID  = "abc"
)

// TestSave は、画像をデータディレクトリの「captures/ユーザーの ID/キャプチャの ID.png」に書き、撮った場面の情報を残すことを確認する。
func TestSave(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		recordingID func(f *fixture) *uuid.UUID
		// libraryFile は、ライブラリのファイルで撮ったときのファイル (#2931)。
		libraryFile *domain.CaptureLibraryFile
		// wantRecording は、残したキャプチャが、録画と再生位置を持つかどうか。
		wantRecording bool
	}{
		{name: "ライブで撮ったもの", recordingID: func(*fixture) *uuid.UUID { return nil }, wantRecording: false},
		{name: "録画で撮ったもの", recordingID: func(f *fixture) *uuid.UUID { return &f.recordingID }, wantRecording: true},
		{name: "撮った後に消された録画", recordingID: func(*fixture) *uuid.UUID { return new(id.New()) }, wantRecording: false},
		{
			name: "ライブラリのファイルで撮ったもの", recordingID: func(*fixture) *uuid.UUID { return nil },
			libraryFile: &domain.CaptureLibraryFile{Library: testLibrary, Path: "show/ep1.ts", FileID: testFileID},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			upload := f.upload()
			upload.RecordingID = tt.recordingID(f)
			upload.LibraryFile = tt.libraryFile
			if upload.RecordingID != nil || upload.LibraryFile != nil {
				upload.Position = new(90 * time.Second)
			}
			saved, err := f.captures.Save(t.Context(), f.pool, f.users["alice"], upload)
			require.NoError(t, err)

			location := kago.CaptureLocation(f.users["alice"], saved.ID)
			assert.Equal(t, []string{location.Path}, f.files(t))
			data, err := os.ReadFile(filepath.Join(f.dataRoot, location.Path))
			require.NoError(t, err)
			assert.Equal(t, []byte(pngImage), data)

			got, err := query.New(f.pool).GetCapture(t.Context(), f.users["alice"], saved.ID)
			require.NoError(t, err)
			assert.Equal(t, "ＮＨＫ総合", got.ServiceName)
			assert.Equal(t, new("ニュース"), got.ProgramName)
			assert.Equal(t, new("こんにちは"), got.Caption)
			assert.Equal(t, int64(len(pngImage)), got.Size)
			assert.True(t, upload.BroadcastAt.Equal(got.BroadcastAt))
			assert.Equal(t, tt.libraryFile, got.LibraryFile)
			switch {
			case tt.wantRecording:
				assert.Equal(t, &f.recordingID, got.RecordingID)
				assert.Equal(t, new(90*time.Second), got.Position)
			case tt.libraryFile != nil:
				// ライブラリのファイルの位置は、録画がなくても残す。
				assert.Nil(t, got.RecordingID)
				assert.Equal(t, new(90*time.Second), got.Position)
			default:
				assert.Nil(t, got.RecordingID)
				assert.Nil(t, got.Position)
			}
		})
	}
}

// lossyDB は、キャプチャの INSERT を実行した後に、接続が切れたことにする DB。
type lossyDB struct {
	*pgxpool.Pool

	// before は、INSERT を実行する前に呼ぶ。nil なら呼ばない。
	before func()
	// skipInsert は、INSERT を実行せずに、接続が切れたことにするかどうか。
	skipInsert bool
	// commitAfter は、INSERT のトランザクションを、接続が切れた後に確定するまでの時間。0 なら、切れる前に確定する。
	commitAfter time.Duration
	// insertErr は、INSERT が返すエラー。nil なら、接続が切れたエラーを返す。
	insertErr error
	// retryErr は、INSERT の後の問い合わせが返すエラー。nil なら、実際に問い合わせる。
	retryErr error
	inserted bool
}

func (db *lossyDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	switch {
	case !db.inserted && strings.Contains(sql, "INSERT INTO captures"):
		db.inserted = true
		if db.before != nil {
			db.before()

			return db.Pool.QueryRow(ctx, sql, args...)
		}
		if db.commitAfter > 0 {
			tx, err := db.Begin(ctx)
			if err != nil {
				return failedRow{err: err}
			}
			if _, err := tx.Exec(ctx, sql, args...); err != nil {
				return failedRow{err: errors.Join(err, tx.Rollback(ctx))}
			}
			time.AfterFunc(db.commitAfter, func() { _ = tx.Commit(context.WithoutCancel(ctx)) })
		} else if !db.skipInsert {
			if _, err := db.Exec(ctx, sql, args...); err != nil {
				return failedRow{err: err}
			}
		}

		if db.insertErr != nil {
			return failedRow{err: db.insertErr}
		}

		return failedRow{err: errors.New("connection reset by peer")}
	case db.inserted && db.retryErr != nil:
		return failedRow{err: db.retryErr}
	default:
		return db.Pool.QueryRow(ctx, sql, args...)
	}
}

// failedRow は、読むと err を返す行。
type failedRow struct {
	err error
}

var _ pgx.Row = new(failedRow)

func (r failedRow) Scan(...any) error { return r.err }

// TestSaveWhenInsertOutcomeIsUnknown は、行を記録した結果が分からなくても、開けないキャプチャを一覧に残さないことを確認する。
func TestSaveWhenInsertOutcomeIsUnknown(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		skipInsert  bool
		commitAfter time.Duration
		insertErr   error
		retryErr    error
		cancel      bool
		wantErr     bool
		wantFiles   int
		wantRows    int
	}{
		{name: "記録した後に接続が切れた", wantErr: false, wantFiles: 1, wantRows: 1},
		{name: "サーバーで記録している途中に接続が切れた", commitAfter: 300 * time.Millisecond, wantErr: false, wantFiles: 1, wantRows: 1},
		{name: "記録する前に接続が切れた", skipInsert: true, wantErr: false, wantFiles: 1, wantRows: 1},
		// 画像だけが残っても、管理者が保存先の画面から消せる。
		{name: "記録したかどうかも確認できない", retryErr: errors.New("connection refused"), wantErr: true, wantFiles: 1, wantRows: 1},
		// やり直しが拒否されても、1 回目が記録したかは分からない。
		{name: "やり直しを DB が打ち切った", retryErr: &pgconn.PgError{Code: "57014"}, wantErr: true, wantFiles: 1, wantRows: 1},
		{name: "接続プーラーが接続の切断を返した", insertErr: &pgconn.PgError{Code: "08P01"}, wantErr: false, wantFiles: 1, wantRows: 1},
		{name: "DB が記録を拒否した", skipInsert: true, insertErr: &pgconn.PgError{Code: "23503"}, wantErr: true, wantFiles: 0, wantRows: 0},
		{name: "記録する前に要求が取り消された", cancel: true, wantErr: false, wantFiles: 1, wantRows: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			db := &lossyDB{Pool: f.pool, skipInsert: tt.skipInsert, commitAfter: tt.commitAfter, insertErr: tt.insertErr, retryErr: tt.retryErr}
			if tt.cancel {
				db.before = cancel
			}
			saved, err := f.captures.Save(ctx, db, f.users["alice"], f.upload())
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, []string{kago.CaptureLocation(f.users["alice"], saved.ID).Path}, f.files(t))
			}
			assert.Len(t, f.files(t), tt.wantFiles)
			var rows int
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM captures").Scan(&rows))
			assert.Equal(t, tt.wantRows, rows)
		})
	}
}

// TestSaveRejects は、PNG でない画像、大きすぎる画像、足りない情報を受け付けず、画像も書かないことを確認する。
func TestSaveRejects(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		modify func(f *fixture, upload *capture.Upload)
		want   error
	}{
		{name: "PNG でない画像", modify: func(_ *fixture, u *capture.Upload) { u.Image = []byte("GIF89a....") }, want: capture.ErrInvalidImage},
		{name: "空の画像", modify: func(_ *fixture, u *capture.Upload) { u.Image = []byte{} }, want: capture.ErrInvalidImage},
		{
			name: "録画とライブラリのファイルの両方",
			modify: func(f *fixture, u *capture.Upload) {
				u.RecordingID = &f.recordingID
				u.LibraryFile = &domain.CaptureLibraryFile{Library: testLibrary, Path: "show/ep1.ts", FileID: testFileID}
			},
			want: capture.ErrInvalidMetadata,
		},
		{
			name: "パスのないライブラリのファイル",
			modify: func(_ *fixture, u *capture.Upload) {
				u.LibraryFile = &domain.CaptureLibraryFile{Library: testLibrary, Path: "", FileID: testFileID}
			},
			want: capture.ErrInvalidMetadata,
		},
		{
			name: "長すぎるライブラリのパス",
			modify: func(_ *fixture, u *capture.Upload) {
				u.LibraryFile = &domain.CaptureLibraryFile{Library: testLibrary, Path: strings.Repeat("a", 4097), FileID: testFileID}
			},
			want: capture.ErrInvalidMetadata,
		},
		{
			name: "大きすぎる画像",
			modify: func(_ *fixture, u *capture.Upload) {
				u.Image = append([]byte(pngImage), make([]byte, maxImageBytes)...)
			},
			want: capture.ErrTooLarge,
		},
		{name: "サービス名がない", modify: func(_ *fixture, u *capture.Upload) { u.ServiceName = " " }, want: capture.ErrInvalidMetadata},
		{name: "放送時刻がない", modify: func(_ *fixture, u *capture.Upload) { u.BroadcastAt = time.Time{} }, want: capture.ErrInvalidMetadata},
		{name: "UTF-8 でない番組名", modify: func(_ *fixture, u *capture.Upload) { u.ProgramName = new("\xff") }, want: capture.ErrInvalidMetadata},
		{name: "録画のない再生位置", modify: func(_ *fixture, u *capture.Upload) { u.Position = new(time.Second) }, want: capture.ErrInvalidMetadata},
		{
			name: "負の再生位置",
			modify: func(f *fixture, u *capture.Upload) {
				u.RecordingID, u.Position = &f.recordingID, new(-time.Second)
			},
			want: capture.ErrInvalidMetadata,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			upload := f.upload()
			tt.modify(f, upload)
			_, err := f.captures.Save(t.Context(), f.pool, f.users["alice"], upload)
			require.ErrorIs(t, err, tt.want)
			assert.Empty(t, f.files(t))
		})
	}
}

// TestSaveKeepsFreeSpace は、画像を書くとデータディレクトリの空き容量が、全体の設定の閾値を下回るなら、残さず、画像も書かないことを確認する (#2826)。
// 閾値が 0 のときと、空き容量を取得できない OS では、確認せずに残す。
func TestSaveKeepsFreeSpace(t *testing.T) {
	t.Parallel()

	const (
		defaultNeeded = settings.DefaultCaptureMinFreeBytes + uint64(len(pngImage))
		threshold     = int64(5_000_000_000)
		needed        = uint64(threshold) + uint64(len(pngImage))
	)
	tests := []struct {
		name string
		// minFree は、閾値の設定。nil なら既定のままにする。
		minFree   *int64
		free      uint64
		freeErr   error
		wantErr   error
		wantFiles int
	}{
		{name: "既定の閾値で、空きが足りる", free: defaultNeeded, wantFiles: 1},
		{name: "既定の閾値で、書くと空きが足りなくなる", free: defaultNeeded - 1, wantErr: capture.ErrInsufficientStorage},
		{name: "変えた閾値で、空きが足りる", minFree: new(threshold), free: needed, wantFiles: 1},
		{name: "変えた閾値で、書くと空きが足りなくなる", minFree: new(threshold), free: needed - 1, wantErr: capture.ErrInsufficientStorage},
		{name: "閾値が 0 なら確認しない", minFree: new(int64(0)), free: 0, wantFiles: 1},
		{name: "空き容量を取得できない", freeErr: errors.New("not supported"), wantFiles: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			if tt.minFree != nil {
				_, err := settings.NewStore(f.clock, audit.NewRecorder(f.clock)).
					Update(t.Context(), f.pool, audit.System("test"), &settings.Changes{CaptureMinFreeBytes: tt.minFree})
				require.NoError(t, err)
			}
			store := kago.New(nil, func(string) (uint64, error) { return tt.free, tt.freeErr }).WithDataDir(f.dataRoot)
			captures := capture.New(store, f.clock, slog.New(slog.DiscardHandler), maxImageBytes)
			_, err := captures.Save(t.Context(), f.pool, f.users["alice"], f.upload())
			require.ErrorIs(t, err, tt.wantErr)
			assert.Len(t, f.files(t), tt.wantFiles)
			listed, err := query.New(f.pool).ListCaptures(t.Context(), f.users["alice"], &query.CaptureListQuery{Keyword: "", Before: nil, Limit: 10})
			require.NoError(t, err)
			assert.Len(t, listed, tt.wantFiles)
		})
	}
}

// TestUnavailableWithoutDataDir は、データディレクトリを設定していなければ、残すのも消すのも拒否することを確認する。
func TestUnavailableWithoutDataDir(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	captures := capture.New(kago.New(nil, nil), f.clock, slog.New(slog.DiscardHandler), 0)
	assert.False(t, captures.Available())
	_, err := captures.Save(t.Context(), f.pool, f.users["alice"], f.upload())
	require.ErrorIs(t, err, capture.ErrUnavailable)
	require.ErrorIs(t, captures.Delete(t.Context(), f.pool, f.users["alice"], id.New()), capture.ErrUnavailable)
}

// TestDelete は、撮ったユーザーだけが、行と画像を消せることを確認する。
func TestDelete(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	saved, err := f.captures.Save(t.Context(), f.pool, f.users["alice"], f.upload())
	require.NoError(t, err)
	location := kago.CaptureLocation(f.users["alice"], saved.ID)

	// ほかのユーザーには、ないものとして答え、画像も残す。
	require.ErrorIs(t, f.captures.Delete(t.Context(), f.pool, f.users["bob"], saved.ID), capture.ErrNotFound)
	assert.Equal(t, []string{location.Path}, f.files(t))

	require.NoError(t, f.captures.Delete(t.Context(), f.pool, f.users["alice"], saved.ID))
	assert.Empty(t, f.files(t))
	_, err = query.New(f.pool).GetCapture(t.Context(), f.users["alice"], saved.ID)
	require.ErrorIs(t, err, pgx.ErrNoRows)
	require.ErrorIs(t, f.captures.Delete(t.Context(), f.pool, f.users["alice"], saved.ID), capture.ErrNotFound)
}

// TestPrepareUserErasure は、ユーザーを消すときに、そのユーザーのキャプチャの画像だけを消すことを確認する (#1382)。
func TestPrepareUserErasure(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, err := f.captures.Save(t.Context(), f.pool, f.users["alice"], f.upload())
	require.NoError(t, err)
	kept, err := f.captures.Save(t.Context(), f.pool, f.users["bob"], f.upload())
	require.NoError(t, err)
	tx, err := f.pool.Begin(t.Context())
	require.NoError(t, err)
	finish, err := f.captures.PrepareUserErasure(t.Context(), tx, f.users["alice"])
	require.NoError(t, err)
	require.NoError(t, tx.Commit(t.Context()))

	finish(t.Context())

	assert.Equal(t, []string{kago.CaptureLocation(f.users["bob"], kept.ID).Path}, f.files(t))
}

// TestRecordingDeletionKeepsCapture は、録画を消しても、キャプチャと画像は残し、録画の参照だけを外すことを確認する。
func TestRecordingDeletionKeepsCapture(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	upload := f.upload()
	upload.RecordingID, upload.Position = &f.recordingID, new(30*time.Second)
	saved, err := f.captures.Save(t.Context(), f.pool, f.users["alice"], upload)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "DELETE FROM recordings WHERE id = $1", f.recordingID)
	require.NoError(t, err)

	got, err := query.New(f.pool).GetCapture(t.Context(), f.users["alice"], saved.ID)
	require.NoError(t, err)
	assert.Nil(t, got.RecordingID)
	assert.Equal(t, []string{kago.CaptureLocation(f.users["alice"], saved.ID).Path}, f.files(t))
}

// TestListCaptures は、撮ったユーザーのキャプチャだけを、残した新しい順に返し、探す言葉で番組名とサービス名から絞ることを確認する。
func TestListCaptures(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	save := func(user, serviceName string, programName, caption *string) uuid.UUID {
		upload := f.upload()
		upload.ServiceName, upload.ProgramName, upload.Caption = serviceName, programName, caption
		saved, err := f.captures.Save(t.Context(), f.pool, f.users[user], upload)
		require.NoError(t, err)
		f.clock.Advance(time.Second)

		return saved.ID
	}
	news := save("alice", "ＮＨＫ総合", new("ニュース７"), new("ＫＯＴＡＴＳＵ山のふもとから、けさの様子をお伝えします"))
	anime := save("alice", "こたつテスト1", new("アニメ 100%"), nil)
	unknown := save("alice", "こたつテスト1", nil, nil)
	_ = save("bob", "ＮＨＫ総合", new("ニュース７"), new("けさの様子"))
	// 字幕の正規化したカラムがまだないキャプチャ (カラムを足す前に撮ったか、古いバイナリが書いたもの)。kotatsu migrate が埋めるまでは、字幕では探さない。
	unfilled := save("alice", "こたつテスト2", new("ドキュメンタリー"), new("けさの様子"))
	_, err := f.pool.Exec(t.Context(), "UPDATE captures SET caption_normalized = NULL WHERE id = $1", unfilled)
	require.NoError(t, err)

	tests := []struct {
		name    string
		keyword string
		want    []uuid.UUID
	}{
		{name: "絞らなければ、自分のものを新しい順に返す", keyword: "", want: []uuid.UUID{unfilled, unknown, anime, news}},
		{name: "半角と小文字でも、全角のサービス名に当たる", keyword: "nhk", want: []uuid.UUID{news}},
		{name: "空白で区切った語は、すべてを含むものだけ", keyword: "こたつ　アニメ", want: []uuid.UUID{anime}},
		{name: "番組名とサービス名にまたがる語", keyword: "ニュース 総合", want: []uuid.UUID{news}},
		{name: "LIKE の特別な文字は、文字そのものとして探す", keyword: "0%", want: []uuid.UUID{anime}},
		{name: "撮ったときの字幕の文でも探す (#2084)", keyword: "けさの様子", want: []uuid.UUID{news}},
		{name: "半角と小文字でも、全角の字幕の文に当たる", keyword: "kotatsu", want: []uuid.UUID{news}},
		{name: "番組名と字幕の文にまたがる語", keyword: "ニュース ふもと", want: []uuid.UUID{news}},
		{name: "合うものがない", keyword: "ドラマ", want: []uuid.UUID{}},
		{name: "字幕の正規化した列がまだなければ、ほかの語に当たらない", keyword: "サッカー", want: []uuid.UUID{}},
		{name: "字幕の正規化した列がまだなくても、番組名では探せる", keyword: "ドキュメンタリー", want: []uuid.UUID{unfilled}},
	}
	for _, tt := range tests {
		got, err := query.New(f.pool).ListCaptures(t.Context(), f.users["alice"], &query.CaptureListQuery{Keyword: tt.keyword, Before: nil, Limit: 10})
		require.NoError(t, err, tt.name)
		ids := make([]uuid.UUID, 0, len(got))
		for _, c := range got {
			ids = append(ids, c.ID)
		}
		assert.Equal(t, tt.want, ids, tt.name)
	}
}
