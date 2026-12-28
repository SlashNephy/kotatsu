package segjoin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
)

const (
	poolID    = "main"
	serviceID = 3273601024
	// window は、テストで重なりを探す範囲。testdata/ts/test.ts の全体が入る大きさにする。
	window = 4 << 20
	// kindRecordingJoin などは、投入されるジョブの種類。
	kindRecordingJoin = "recording_join"
	kindFinalize      = "recording_join_finalize"
	kindThumbnail     = "thumbnail_generate"
	kindAnalyze       = "recording_analyze"
	kindSettle        = "recording_settle"
	// filesKey は、録画の完了の通知の材料のうち、セグメントの一覧のキー。
	filesKey = "files"
	// joinKey は、録画の完了の通知の材料のうち、セグメントをつなぐかどうかのキー。
	joinKey = "joinSegments"
)

type fixture struct {
	pool     *pgxpool.Pool
	clock    *clocktest.Fake
	dir      string
	dataRoot string
	store    *kago.Store
	inserter *jobs.Client
	original []byte
	// segmentIDs は、recording で作ったセグメントのファイルの ID を、プール内の相対パスで検索する。
	segmentIDs map[string]uuid.UUID
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	clk := clocktest.NewFake(time.Date(2026, 10, 12, 21, 0, 0, 0, time.UTC))
	_, err = pool.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES ($1, 32736, 1024, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', $2, $2)`, serviceID, clk.Now())
	require.NoError(t, err)
	inserter, err := jobs.NewClient(pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
	require.NoError(t, err)
	original, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "ts", "test.ts"))
	require.NoError(t, err)
	dir, dataRoot := t.TempDir(), t.TempDir()

	return &fixture{
		pool: pool, clock: clk, dir: dir, dataRoot: dataRoot, store: kago.New(map[string]string{poolID: dir}, nil).WithDataDir(dataRoot),
		inserter: inserter, original: original, segmentIDs: map[string]uuid.UUID{},
	}
}

// segment は、録画のセグメントの内容と、表す時間。
type segment struct {
	data       []byte
	start, end time.Duration
}

// recording は、segments を持つ、完了した録画を作る。各セグメントには、生成ファイルのディレクトリにインデックスの記録も作る。
// セグメントは、mikan が書くのと同じく、名前が確定する前の .part の付いた名前で置く (#2449)。
func (f *fixture) recording(t *testing.T, segments []segment) (uuid.UUID, []string) {
	t.Helper()

	return f.recordingNamed(t, "", segments)
}

// recordingNamed は、recording と同じ録画を、ファイルの名前の先頭に prefix を付けて作る。
func (f *fixture) recordingNamed(t *testing.T, prefix string, segments []segment) (uuid.UUID, []string) {
	t.Helper()

	recordingID := id.New()
	now := f.clock.Now()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, protected, recorded_from, created_at, updated_at)
		VALUES ($1, NULL, $2, NULL, '録画', '', $3, $3, 'completed', false, $3, $3, $3)`, recordingID, serviceID, now)
	require.NoError(t, err)
	paths := make([]string, 0, len(segments))
	for i, seg := range segments {
		path := filepath.Join("録画", prefix+[]string{"a.m2ts", "b.m2ts", "c.m2ts"}[i]) + kago.PartSuffix
		require.NoError(t, os.MkdirAll(filepath.Join(f.dir, "録画"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, path), seg.data, 0o600))
		segmentID := id.New()
		f.segmentIDs[path] = segmentID
		segmentDir, err := f.store.CreateSegmentDir(segmentID)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(f.dataRoot, segmentDir.Path, "index"), []byte("index"), 0o600))
		_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
			VALUES ($1, $2, 'segment', $3, $4, $5, $6, $7, $6)`, segmentID, recordingID, poolID, path, len(seg.data), now.Add(seg.start), now.Add(seg.end))
		require.NoError(t, err)
		paths = append(paths, path)
	}

	return recordingID, paths
}

// files は、録画ファイルの記録を、種類とプール内の相対パスと大きさで返す。
func (f *fixture) files(t *testing.T, recordingID uuid.UUID) []string {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT kind || ' ' || path || ' ' || size FROM recording_files WHERE recording_id = $1 ORDER BY started_at, kind", recordingID)
	require.NoError(t, err)
	files, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)

	return files
}

// jobs は、投入されたジョブの種類と引数を返す。
func (f *fixture) jobs(t *testing.T) map[string]json.RawMessage {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT kind, args FROM river_job ORDER BY id")
	require.NoError(t, err)
	got := map[string]json.RawMessage{}
	for rows.Next() {
		var kind string
		var args json.RawMessage
		require.NoError(t, rows.Scan(&kind, &args))
		got[kind] = args
	}
	require.NoError(t, rows.Err())

	return got
}

func (f *fixture) join(t *testing.T, recordingID uuid.UUID) error {
	t.Helper()

	worker := segjoin.NewJoinWorker(f.pool, f.store, f.inserter, slog.New(slog.DiscardHandler), window)

	return worker.Work(t.Context(), &river.Job[segjoin.JoinArgs]{JobRow: new(rivertype.JobRow), Args: segjoin.JoinArgs{RecordingID: recordingID}})
}

func (f *fixture) finalize(t *testing.T, args json.RawMessage) error {
	t.Helper()

	return f.finalizeLogging(t, slog.DiscardHandler, args)
}

// finalizeLogging は、ログを handler に書いて、置き換えのジョブを動かす。
func (f *fixture) finalizeLogging(t *testing.T, handler slog.Handler, args json.RawMessage) error {
	t.Helper()

	var finalize segjoin.FinalizeArgs
	require.NoError(t, json.Unmarshal(args, &finalize))
	worker := segjoin.NewFinalizeWorker(f.pool, f.store, f.inserter, slog.New(handler), time.Now)

	return worker.Work(t.Context(), &river.Job[segjoin.FinalizeArgs]{JobRow: new(rivertype.JobRow), Args: finalize})
}

// shiftPATCC は、PAT のパケットの continuity_counter を delta だけずらした複製を返す。
// 引き継いだ mikan は、チューナーサーバーの別のクライアントなので、PAT の continuity_counter だけが違うストリームを受け取る。
func shiftPATCC(b []byte, delta byte) []byte {
	shifted := bytes.Clone(b)
	for i := 0; i+ts.PacketSize <= len(shifted); i += ts.PacketSize {
		if shifted[i+1]&0x1F == 0 && shifted[i+2] == 0 {
			shifted[i+3] = shifted[i+3]&0xF0 | (shifted[i+3]+delta)&0x0F
		}
	}

	return shifted
}

func TestJoin(t *testing.T) {
	t.Parallel()

	at := func(b []byte, fraction float64) int {
		return int(float64(len(b)/ts.PacketSize)*fraction) * ts.PacketSize
	}

	tests := []struct {
		name string
		// segments は、テストの TS からセグメントを作る。
		segments func(original []byte) []segment
		// want は、つないだファイルの内容。nil なら、つながずに分けたまま残す。
		want func(original []byte) []byte
	}{
		{
			name: "引き継ぎで重なった 2 つを、録り続けたものと同じ 1 つにする",
			segments: func(o []byte) []segment {
				return []segment{
					{data: o[:at(o, 2.0/3)], start: 0, end: 40 * time.Second},
					{data: shiftPATCC(o[at(o, 1.0/3):], 7), start: 20 * time.Second, end: 60 * time.Second},
				}
			},
			want: func(o []byte) []byte { return o },
		},
		{
			name: "再起動で欠けた 2 つは、欠けたまま後ろにつなぐ",
			segments: func(o []byte) []segment {
				return []segment{
					{data: o[:at(o, 1.0/3)], start: 0, end: 20 * time.Second},
					{data: o[at(o, 2.0/3):], start: 40 * time.Second, end: 60 * time.Second},
				}
			},
			want: func(o []byte) []byte { return append(bytes.Clone(o[:at(o, 1.0/3)]), o[at(o, 2.0/3):]...) },
		},
		{
			name: "重なっているはずのパケットが違えば、分けたまま残す",
			segments: func(o []byte) []segment {
				next := bytes.Clone(o[at(o, 1.0/3):])
				next[at(o, 1.0/6)+100] ^= 0xFF

				return []segment{
					{data: o[:at(o, 2.0/3)], start: 0, end: 40 * time.Second},
					{data: next, start: 20 * time.Second, end: 60 * time.Second},
				}
			},
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			segments := tt.segments(f.original)
			recordingID, paths := f.recording(t, segments)
			before := f.files(t, recordingID)

			require.NoError(t, f.join(t, recordingID))

			if tt.want == nil {
				// 分けたまま残すセグメントは、名前を確定させる (#2449)。
				settled := []string{}
				for i, file := range before {
					settled = append(settled, strings.Replace(file, paths[i], kago.TrimPart(paths[i]), 1))
					assert.NoFileExists(t, filepath.Join(f.dir, paths[i]))
					assert.FileExists(t, filepath.Join(f.dir, kago.TrimPart(paths[i])))
				}
				assert.Equal(t, settled, f.files(t, recordingID))
				assert.NoFileExists(t, filepath.Join(f.dir, paths[0]+".joining"))
				queued := f.jobs(t)
				assert.Contains(t, queued, kindThumbnail)
				assert.NotContains(t, queued, kindFinalize)

				return
			}
			want := tt.want(f.original)
			// 記録は、最初のセグメントの 1 行だけになる。インデックスは作り直すので消える。
			assert.Equal(t, []string{"segment " + paths[0] + " " + strconv.Itoa(len(want))}, f.files(t, recordingID))
			// セグメントごとの位置の差を残す (#2398)。どちらの場合も、2 つ目のセグメントの始まりは、つないだファイルの at(o, 1/3) に入る。
			for i, shift := range []int64{0, int64(at(f.original, 1.0/3))} {
				row, err := sqlc.New(f.pool).GetRecordingJoinShift(t.Context(), f.segmentIDs[paths[i]])
				require.NoError(t, err)
				assert.Equal(t, f.segmentIDs[paths[0]], row.ID)
				assert.Equal(t, shift, row.Shift, "the shift of segment %d", i)
			}
			queued := f.jobs(t)
			require.Contains(t, queued, kindFinalize)

			require.NoError(t, f.finalize(t, queued[kindFinalize]))
			// つないだファイルは、名前を確定させた最初のセグメントの名前に置く (#2449)。
			joined := kago.TrimPart(paths[0])
			assert.Equal(t, []string{"segment " + joined + " " + strconv.Itoa(len(want))}, f.files(t, recordingID))
			assert.NoFileExists(t, filepath.Join(f.dir, paths[0]))
			got, err := os.ReadFile(filepath.Join(f.dir, joined))
			require.NoError(t, err)
			assert.True(t, bytes.Equal(want, got), "the joined file differs from the expected stream")
			assert.NoFileExists(t, filepath.Join(f.dir, paths[0]+".joining"))
			// つないだ元のセグメントは、生成ファイルのディレクトリごと消える。
			assert.NoFileExists(t, filepath.Join(f.dir, paths[1]))
			assert.NoDirExists(t, filepath.Join(f.dataRoot, f.segmentIDs[paths[1]].String()))
			// 置き換えた最初のセグメントのインデックスは合わなくなるので消え、解析のジョブが作り直す。
			// 新しく録った録画なので、インポートした録画の解析 (優先度 4) の後ろで待たせない。
			assert.NoFileExists(t, filepath.Join(f.dataRoot, kago.IndexLocation(f.segmentIDs[paths[0]]).Path))
			assert.Contains(t, f.jobs(t), kindAnalyze)
			var priority int
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT priority FROM river_job WHERE kind = $1", kindAnalyze).Scan(&priority))
			assert.Equal(t, jobs.PriorityDefault, priority)

			// やり直しても、同じ結果になる。
			require.NoError(t, f.finalize(t, queued[kindFinalize]))
			got, err = os.ReadFile(filepath.Join(f.dir, joined))
			require.NoError(t, err)
			assert.True(t, bytes.Equal(want, got))
			assert.Equal(t, []string{"segment " + joined + " " + strconv.Itoa(len(want))}, f.files(t, recordingID))
		})
	}
}

// TestJoinLongName は、録画ファイルの名前が長さの上限いっぱいでも、つなげることを確認する。
// つないでいる途中のファイルは、録画ファイルの名前に接尾辞を付けるので、そのままではファイルシステムの上限を超える。
func TestJoinLongName(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	half := len(f.original) / ts.PacketSize / 2 * ts.PacketSize
	// 確定した名前は 250 バイト。.part を付けると、ちょうど上限の 255 バイトになる。
	recordingID, paths := f.recordingNamed(t, strings.Repeat("あ", 81)+"a", []segment{
		{data: f.original[:half], start: 0, end: 30 * time.Second},
		{data: f.original[half:], start: 30 * time.Second, end: 60 * time.Second},
	})

	require.NoError(t, f.join(t, recordingID))
	require.Len(t, f.files(t, recordingID), 1)
	args, ok := f.jobs(t)[segjoin.FinalizeArgs{}.Kind()]
	require.True(t, ok)
	require.NoError(t, f.finalize(t, args))
	joined, err := os.ReadFile(filepath.Join(f.dir, strings.TrimSuffix(paths[0], kago.PartSuffix)))
	require.NoError(t, err)
	assert.Equal(t, f.original, joined)
	entries, err := os.ReadDir(filepath.Join(f.dir, "録画"))
	require.NoError(t, err)
	assert.Len(t, entries, 1)
}

func TestEnqueuer(t *testing.T) {
	t.Parallel()

	twoFiles := []map[string]string{{"poolId": poolID, "path": "a.m2ts"}, {"poolId": poolID, "path": "b.m2ts"}}
	tests := []struct {
		name    string
		kind    domain.NotificationKind
		payload map[string]any
		want    []string
	}{
		{
			name: "分かれていて、つなぐ設定なら、つなぐ", kind: domain.NotificationKindRecordingCompleted,
			payload: map[string]any{joinKey: true, filesKey: twoFiles}, want: []string{kindRecordingJoin},
		},
		{
			// 名前は録画を終えた mikan が確定させるが、確定できなかったときのために、確定させるジョブも入れる (#2449)。
			name: "つながない設定なら、名前を確定させて画像を作る", kind: domain.NotificationKindRecordingCompleted,
			payload: map[string]any{joinKey: false, filesKey: twoFiles}, want: []string{kindSettle, kindThumbnail},
		},
		{
			name: "分かれていなければ、名前を確定させて画像を作る", kind: domain.NotificationKindRecordingCompleted,
			payload: map[string]any{joinKey: true, filesKey: twoFiles[:1]}, want: []string{kindSettle, kindThumbnail},
		},
		{
			// 録画を失敗にした neko は、プールをマウントしていないことがあるので、ジョブで確定させる (#2449)。
			name: "録画の失敗では、名前を確定させる", kind: domain.NotificationKindRecordingFailed,
			payload: map[string]any{joinKey: true, filesKey: twoFiles}, want: []string{kindSettle},
		},
		{
			name: "中止した録画は、完了した録画と同じくつなぐ", kind: domain.NotificationKindRecordingStopped,
			payload: map[string]any{joinKey: true, filesKey: twoFiles}, want: []string{kindRecordingJoin},
		},
		{
			name: "何も録れないうちに中止した録画では、画像を作らない", kind: domain.NotificationKindRecordingStopped,
			payload: map[string]any{joinKey: true, filesKey: []map[string]string{}}, want: []string{kindSettle},
		},
		{
			name: "ほかの通知では、何もしない", kind: domain.NotificationKindRecordingStarted,
			payload: map[string]any{joinKey: true, filesKey: twoFiles}, want: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := id.New()
			tt.payload["recordingId"] = recordingID.String()
			require.NoError(t, notification.Emit(t.Context(), f.pool, f.clock, tt.kind, tt.payload))
			n, err := notification.NewDispatcher(f.pool, f.clock, segjoin.NewEnqueuer(f.inserter)).DispatchOnce(t.Context())
			require.NoError(t, err)
			assert.Equal(t, 1, n)

			queued := f.jobs(t)
			assert.ElementsMatch(t, tt.want, slices.Collect(maps.Keys(queued)))
			for _, kind := range tt.want {
				var args struct {
					RecordingID uuid.UUID `json:"recordingId"`
				}
				require.NoError(t, json.Unmarshal(queued[kind], &args))
				assert.Equal(t, recordingID, args.RecordingID)
			}
		})
	}
}

// hookDB は、トランザクションを始める前に hook を呼び、最初のコミットに成功しても commitErr を返す DB。
// 結合の途中で録画が消されたときと、コミットの結果があいまいなときを作るのに使う。
type hookDB struct {
	*pgxpool.Pool

	hook      func(ctx context.Context)
	commitErr error
	// commitDelay は、commitErr を返してから、実際にコミットするまでの時間。0 なら、コミットしてから返す。
	commitDelay time.Duration
	// commitLost は、commitErr を返すときに、コミットせずに取り消すかどうか。
	commitLost bool
}

func (db *hookDB) Begin(ctx context.Context) (pgx.Tx, error) {
	if db.hook != nil {
		db.hook(ctx)
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}

	return &hookTx{Tx: tx, db: db}, nil
}

type hookTx struct {
	pgx.Tx

	db *hookDB
	// late は、commitDelay の後にコミットするかどうか。その間は、pgx.BeginFunc が呼ぶ Rollback で取り消さない。
	late bool
}

func (tx *hookTx) Commit(ctx context.Context) error {
	commitErr := tx.db.commitErr
	tx.db.commitErr = nil
	if commitErr != nil && tx.db.commitLost {
		return errors.Join(commitErr, tx.Tx.Rollback(ctx))
	}
	if commitErr != nil && tx.db.commitDelay > 0 {
		tx.late = true
		time.AfterFunc(tx.db.commitDelay, func() { _ = tx.Tx.Commit(context.WithoutCancel(ctx)) })

		return commitErr
	}
	if err := tx.Tx.Commit(ctx); err != nil {
		return err
	}

	return commitErr
}

func (tx *hookTx) Rollback(ctx context.Context) error {
	if tx.late {
		return nil
	}

	return tx.Tx.Rollback(ctx)
}

// overlapping は、引き継ぎで重なった 2 つのセグメント。つなぐと、元の TS と同じになる。
func overlapping(o []byte) []segment {
	at := int(float64(len(o)/ts.PacketSize)*2.0/3) * ts.PacketSize
	from := int(float64(len(o)/ts.PacketSize)*1.0/3) * ts.PacketSize

	return []segment{
		{data: o[:at], start: 0, end: 40 * time.Second},
		{data: shiftPATCC(o[from:], 7), start: 20 * time.Second, end: 60 * time.Second},
	}
}

// TestJoinKeepsJoinedFileWhenCommitIsAmbiguous は、コミットの結果があいまい (実際には確定したのに、エラーが返った) でも、
// つないだファイルを消さず、後の置き換えで録画の後半を失わないことを確認する (#514)。
func TestJoinKeepsJoinedFileWhenCommitIsAmbiguous(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		err   error
		delay time.Duration
	}{
		{name: "確定した後に接続が切れた", err: errors.New("connection reset by peer"), delay: 0},
		{
			name:  "確定した後に、DB が止まるときのエラーが届いた",
			err:   &pgconn.PgError{Severity: "FATAL", Code: "57P01", Message: "terminating connection due to administrator command"},
			delay: 0,
		},
		{name: "接続が切れた後に、DB が確定した", err: errors.New("connection reset by peer"), delay: 300 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID, paths := f.recording(t, overlapping(f.original))
			db := &hookDB{Pool: f.pool, hook: nil, commitErr: tt.err, commitDelay: tt.delay}
			worker := segjoin.NewJoinWorker(db, f.store, f.inserter, slog.New(slog.DiscardHandler), window)

			require.NoError(t, worker.Work(t.Context(), &river.Job[segjoin.JoinArgs]{JobRow: new(rivertype.JobRow), Args: segjoin.JoinArgs{RecordingID: recordingID}}))
			assert.FileExists(t, filepath.Join(f.dir, paths[0]+".joining"))

			queued := f.jobs(t)
			require.Contains(t, queued, kindFinalize)
			require.NoError(t, f.finalize(t, queued[kindFinalize]))
			got, err := os.ReadFile(filepath.Join(f.dir, kago.TrimPart(paths[0])))
			require.NoError(t, err)
			assert.True(t, bytes.Equal(f.original, got), "the joined file differs from the original stream")
		})
	}
}

// TestJoinRemovesJoinedFileWhenCommitIsLost は、コミットを送った後に接続が切れ、確定していなかったと確認できたら、
// つないだファイルを消して、やり直せることを確認する。
func TestJoinRemovesJoinedFileWhenCommitIsLost(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	db := &hookDB{Pool: f.pool, hook: nil, commitErr: errors.New("connection reset by peer"), commitLost: true}
	worker := segjoin.NewJoinWorker(db, f.store, f.inserter, slog.New(slog.DiscardHandler), window)

	require.Error(t, worker.Work(t.Context(), &river.Job[segjoin.JoinArgs]{JobRow: new(rivertype.JobRow), Args: segjoin.JoinArgs{RecordingID: recordingID}}))
	assert.NoFileExists(t, filepath.Join(f.dir, paths[0]+".joining"))
	assert.NotContains(t, f.jobs(t), kindFinalize)

	require.NoError(t, f.join(t, recordingID))
	queued := f.jobs(t)
	require.Contains(t, queued, kindFinalize)
	require.NoError(t, f.finalize(t, queued[kindFinalize]))
	got, err := os.ReadFile(filepath.Join(f.dir, kago.TrimPart(paths[0])))
	require.NoError(t, err)
	assert.True(t, bytes.Equal(f.original, got), "the joined file differs from the original stream")
}

// TestJoinRerunWaitsForFinalize は、つないだ結果を確定した後、置き換えのジョブより先に、つなぐジョブがもう一度走っても、
// つなぐ前のセグメントの名前を確定させず、後の置き換えで録画の後半を失わないことを確認する。
// 確定した直後にプロセスが落ちたか、確定したかどうかを確認できなかったときに、つなぐジョブがやり直される (設計書 5.4)。
func TestJoinRerunWaitsForFinalize(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	require.NoError(t, f.join(t, recordingID))
	queued := f.jobs(t)
	require.Contains(t, queued, kindFinalize)

	require.NoError(t, f.join(t, recordingID))
	assert.FileExists(t, filepath.Join(f.dir, paths[0]), "the name must not be settled before the replacement")

	require.NoError(t, f.finalize(t, queued[kindFinalize]))
	settled := kago.TrimPart(paths[0])
	assert.Equal(t, []string{fmt.Sprintf("segment %s %d", settled, len(f.original))}, f.files(t, recordingID))
	got, err := os.ReadFile(filepath.Join(f.dir, settled))
	require.NoError(t, err)
	assert.True(t, bytes.Equal(f.original, got), "the recording lost the joined file")
}

// TestJoinCancelsWhenRecordingIsDeleted は、つないでいる間に録画が消されたら、つないだファイルを消して取りやめることを確認する (#514)。
func TestJoinCancelsWhenRecordingIsDeleted(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	db := &hookDB{Pool: f.pool, hook: func(ctx context.Context) {
		_, err := f.pool.Exec(ctx, "DELETE FROM recordings WHERE id = $1", recordingID)
		require.NoError(t, err)
	}, commitErr: nil}
	worker := segjoin.NewJoinWorker(db, f.store, f.inserter, slog.New(slog.DiscardHandler), window)

	err := worker.Work(t.Context(), &river.Job[segjoin.JoinArgs]{JobRow: new(rivertype.JobRow), Args: segjoin.JoinArgs{RecordingID: recordingID}})
	var cancel *river.JobCancelError
	require.ErrorAs(t, err, &cancel)
	assert.NoFileExists(t, filepath.Join(f.dir, paths[0]+".joining"))
	assert.NotContains(t, f.jobs(t), kindFinalize)
}

// TestFinalizeWaitsForUnmountedPool は、プールがマウントされていなければ、取りやめずに後でやり直すことを確認する (#514)。
func TestFinalizeWaitsForUnmountedPool(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	require.NoError(t, f.join(t, recordingID))
	queued := f.jobs(t)
	require.Contains(t, queued, kindFinalize)
	var args segjoin.FinalizeArgs
	require.NoError(t, json.Unmarshal(queued[kindFinalize], &args))

	unmounted := segjoin.NewFinalizeWorker(f.pool, kago.New(map[string]string{}, nil), f.inserter, slog.New(slog.DiscardHandler), time.Now)
	err := unmounted.Work(t.Context(), &river.Job[segjoin.FinalizeArgs]{JobRow: new(rivertype.JobRow), Args: args})
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
	// 置き換えていないので、元のセグメントは残る。
	assert.FileExists(t, filepath.Join(f.dir, paths[1]))
	assert.FileExists(t, filepath.Join(f.dir, paths[0]+".joining"))
}

// TestFinalizeCleansUpDeletedRecording は、つないだ後に録画が消されていたら、置き換えずに、つないだファイルと元のセグメントを消すことを確認する (#514)。
func TestFinalizeCleansUpDeletedRecording(t *testing.T) {
	t.Parallel()

	for name, prefix := range map[string]string{"短い名前": "", "上限を超えるので切り詰める名前": strings.Repeat("あ", 81) + "a"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID, paths := f.recordingNamed(t, prefix, overlapping(f.original))
			require.NoError(t, f.join(t, recordingID))
			assert.FileExists(t, filepath.Join(f.dir, segjoin.JoiningPath(paths[0])))
			queued := f.jobs(t)
			require.Contains(t, queued, kindFinalize)
			// 録画を消すと、DB にある最初のセグメントのファイルだけが消える。
			_, err := f.pool.Exec(t.Context(), "DELETE FROM recordings WHERE id = $1", recordingID)
			require.NoError(t, err)
			require.NoError(t, os.Remove(filepath.Join(f.dir, paths[0])))

			require.NoError(t, f.finalize(t, queued[kindFinalize]))
			for _, path := range append(paths, segjoin.JoiningPath(paths[0])) {
				assert.NoFileExists(t, filepath.Join(f.dir, path))
			}
			assert.NotContains(t, f.jobs(t), kindAnalyze)
		})
	}
}

// TestFinalizeEndsForDeletedRecordingOnDetachedPool は、つないだ後に録画が消されていたら、プールのディレクトリが見えなくても、
// 待ち続けずに終えることを確認する (設計書 5.4)。
func TestFinalizeEndsForDeletedRecordingOnDetachedPool(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, _ := f.recording(t, overlapping(f.original))
	require.NoError(t, f.join(t, recordingID))
	queued := f.jobs(t)
	require.Contains(t, queued, kindFinalize)
	_, err := f.pool.Exec(t.Context(), "DELETE FROM recordings WHERE id = $1", recordingID)
	require.NoError(t, err)

	restore := hidePool(t, f.dir)
	var logs bytes.Buffer
	err = f.finalizeLogging(t, slog.NewTextHandler(&logs, nil), queued[kindFinalize])
	restore()
	require.NoError(t, err)
	assert.Contains(t, logs.String(), "pool_id="+poolID)
	assert.NotContains(t, f.jobs(t), kindAnalyze)
}

// TestFinalizeWithUnconfiguredPool は、つないだ後にプールが設定からなくなったとき、録画が消されていれば、消せるファイルだけを消し、
// 残したファイルをログに残して終えることを確認する (設計書 5.4)。録画があれば、ファイルを消さずに待つ。
func TestFinalizeWithUnconfiguredPool(t *testing.T) {
	t.Parallel()

	const otherPool = "other"
	tests := []struct {
		name string
		// unconfigured は、設定からなくなるプール。最初のセグメントは poolID に、消すセグメントは otherPool にある。
		unconfigured string
		deleted      bool
		wantJoining  bool
		wantRemoved  bool
	}{
		{name: "録画が消され、つないだファイルのプールがない", unconfigured: poolID, deleted: true, wantJoining: true, wantRemoved: false},
		{name: "録画が消され、消すセグメントのプールがない", unconfigured: otherPool, deleted: true, wantJoining: false, wantRemoved: true},
		{name: "録画があり、つないだファイルのプールがない", unconfigured: poolID, deleted: false, wantJoining: true, wantRemoved: true},
		{name: "録画があり、消すセグメントのプールがない", unconfigured: otherPool, deleted: false, wantJoining: true, wantRemoved: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID, paths := f.recording(t, overlapping(f.original))
			other := t.TempDir()
			removed := filepath.Join(other, filepath.Base(paths[1]))
			require.NoError(t, os.Rename(filepath.Join(f.dir, paths[1]), removed))
			_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET pool_id = $1, path = $2 WHERE recording_id = $3 AND path = $4",
				otherPool, filepath.Base(paths[1]), recordingID, paths[1])
			require.NoError(t, err)
			mounts := map[string]string{poolID: f.dir, otherPool: other}
			f.store = kago.New(maps.Clone(mounts), nil).WithDataDir(f.dataRoot)
			require.NoError(t, f.join(t, recordingID))
			queued := f.jobs(t)
			require.Contains(t, queued, kindFinalize)
			if tt.deleted {
				_, err := f.pool.Exec(t.Context(), "DELETE FROM recordings WHERE id = $1", recordingID)
				require.NoError(t, err)
			}
			delete(mounts, tt.unconfigured)
			f.store = kago.New(mounts, nil).WithDataDir(f.dataRoot)

			var logs bytes.Buffer
			err = f.finalizeLogging(t, slog.NewTextHandler(&logs, nil), queued[kindFinalize])
			joining := filepath.Join(f.dir, segjoin.JoiningPath(paths[0]))
			if tt.deleted {
				require.NoError(t, err)
				assert.Contains(t, logs.String(), "pool_id="+tt.unconfigured)
			} else {
				var snooze *river.JobSnoozeError
				require.ErrorAs(t, err, &snooze)
			}
			for path, want := range map[string]bool{joining: tt.wantJoining, removed: tt.wantRemoved} {
				if want {
					assert.FileExists(t, path)
				} else {
					assert.NoFileExists(t, path)
				}
			}
			assert.NotContains(t, f.jobs(t), kindAnalyze)
		})
	}
}

// TestFinalizeWaitsForDetachedPool は、つないだ後にディスクが外れ、プールのディレクトリが空かなくなっていれば、置き換えを済ませたとみなさずに、
// 後でやり直すことを確認する (#3225)。済ませたとみなすと、つなぎ直しても、つないだファイルが録画に入らず、録画の後半を失う。
func TestFinalizeWaitsForDetachedPool(t *testing.T) {
	t.Parallel()

	for name, mountPoint := range map[string]bool{emptyMountPoint: true, missingDirectory: false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID, paths := f.recording(t, overlapping(f.original))
			require.NoError(t, f.join(t, recordingID))
			queued := f.jobs(t)
			require.Contains(t, queued, kindFinalize)
			detached := filepath.Join(t.TempDir(), "detached")
			require.NoError(t, os.Rename(f.dir, detached))
			if mountPoint {
				require.NoError(t, os.Mkdir(f.dir, 0o755))
			}

			var snooze *river.JobSnoozeError
			require.ErrorAs(t, f.finalize(t, queued[kindFinalize]), &snooze)

			// つなぎ直すと、つないだファイルに置き換わる。
			require.NoError(t, os.RemoveAll(f.dir))
			require.NoError(t, os.Rename(detached, f.dir))
			require.NoError(t, f.finalize(t, queued[kindFinalize]))
			joined, err := os.ReadFile(filepath.Join(f.dir, strings.TrimSuffix(paths[0], kago.PartSuffix)))
			require.NoError(t, err)
			assert.Equal(t, f.original, joined)
			assert.NoFileExists(t, filepath.Join(f.dir, paths[1]))
		})
	}
}

// TestFinalizeWaitsForDetachedPoolOfRemovedSegment は、消すセグメントだけが、外れたディスクのプールにあるときも、
// 消したとみなさずに待つことを確認する。消してプールが空になった後は、やり直しても待たない。
func TestFinalizeWaitsForDetachedPoolOfRemovedSegment(t *testing.T) {
	t.Parallel()

	const otherPool = "other"
	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	other := t.TempDir()
	removed := filepath.Join(other, filepath.Base(paths[1]))
	require.NoError(t, os.Rename(filepath.Join(f.dir, paths[1]), removed))
	_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET pool_id = $1, path = $2 WHERE recording_id = $3 AND path = $4",
		otherPool, filepath.Base(paths[1]), recordingID, paths[1])
	require.NoError(t, err)
	f.store = kago.New(map[string]string{poolID: f.dir, otherPool: other}, nil).WithDataDir(f.dataRoot)
	require.NoError(t, f.join(t, recordingID))
	queued := f.jobs(t)
	require.Contains(t, queued, kindFinalize)

	restore := hidePool(t, other)
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, f.finalize(t, queued[kindFinalize]), &snooze)
	restore()
	assert.FileExists(t, removed)

	require.NoError(t, f.finalize(t, queued[kindFinalize]))
	assert.NoFileExists(t, removed)
	require.NoError(t, f.finalize(t, queued[kindFinalize]), "the pool emptied by the finalization is not treated as detached")
}

// TestFinalizeWaitsForReaders は、録画ファイルをほかのジョブが読んでいる (録画ごとのロックを持っている) 間は、置き換えずに後でやり直すことを確認する (#1719)。
// 置き換えが終わるまでは、置き換えのジョブが残っていることを、ファイルを読むジョブに通知する。
func TestFinalizeWaitsForReaders(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	require.NoError(t, f.join(t, recordingID))
	queued := f.jobs(t)
	require.Contains(t, queued, kindFinalize)
	pending, err := segjoin.FinalizePending(t.Context(), f.pool, recordingID)
	require.NoError(t, err)
	assert.True(t, pending, "the finalization is pending after the join")

	conn, err := f.pool.Acquire(t.Context())
	require.NoError(t, err)
	defer conn.Release()
	_, err = conn.Exec(t.Context(), "SELECT pg_advisory_lock(hashtext('kotatsu.segjoin'), hashtext($1::text))", recordingID.String())
	require.NoError(t, err)

	var snooze *river.JobSnoozeError
	require.ErrorAs(t, f.finalize(t, queued[kindFinalize]), &snooze)
	assert.FileExists(t, filepath.Join(f.dir, paths[0]+".joining"), "the first segment is not replaced while another job reads it")
	assert.FileExists(t, filepath.Join(f.dir, paths[1]))

	_, err = conn.Exec(t.Context(), "SELECT pg_advisory_unlock(hashtext('kotatsu.segjoin'), hashtext($1::text))", recordingID.String())
	require.NoError(t, err)
	require.NoError(t, f.finalize(t, queued[kindFinalize]))
	assert.NoFileExists(t, filepath.Join(f.dir, paths[0]+".joining"))
	assert.NoFileExists(t, filepath.Join(f.dir, paths[1]))
}

// TestFinalizeIsNotDiscarded は、置き換えに失敗し続けても、River がジョブを破棄せず、置き換えが終わっていないとみなし続けることを確認する (#3030)。
// 破棄すると、つなぐ前のセグメントが DB にないファイルとして扱われ、消されて録画の後半を失う。
func TestFinalizeIsNotDiscarded(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	require.NoError(t, f.join(t, recordingID))
	// 最初のセグメントの名前に、空でないディレクトリを置き、置き換えを失敗させる。
	first := filepath.Join(f.dir, paths[0])
	require.NoError(t, os.Remove(first))
	require.NoError(t, os.MkdirAll(filepath.Join(first, "blocker"), 0o755))
	// River の既定の回数 (25 回) の最後の 1 回にする。
	_, err := f.pool.Exec(t.Context(), "UPDATE river_job SET attempt = 24 WHERE kind = $1", kindFinalize)
	require.NoError(t, err)

	workers := river.NewWorkers()
	river.AddWorker(workers, segjoin.NewFinalizeWorker(f.pool, f.store, f.inserter, slog.New(slog.DiscardHandler), time.Now))
	client, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: workers, PeriodicJobs: nil})
	require.NoError(t, err)
	require.NoError(t, client.Start(t.Context()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
		defer cancel()
		assert.NoError(t, client.Stop(ctx))
	})

	state := ""
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		require.NoError(c, f.pool.QueryRow(t.Context(),
			"SELECT state FROM river_job WHERE kind = $1 AND attempt >= 25 AND state <> 'running'", kindFinalize).Scan(&state))
	}, 30*time.Second, 100*time.Millisecond)
	assert.NotEqual(t, string(rivertype.JobStateDiscarded), state)
	pending, err := segjoin.FinalizePending(t.Context(), f.pool, recordingID)
	require.NoError(t, err)
	assert.True(t, pending)
	assert.FileExists(t, filepath.Join(f.dir, paths[1]))
}

// TestFinalizeNextRetry は、やり直す間隔が、失敗するたびに延び、1 日で頭打ちになることを確認する (#3030)。
func TestFinalizeNextRetry(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		errors int
		// min と max は、次にやり直すまでの時間の範囲。River の既定の間隔は、前後に 10% 揺れる。
		min, max time.Duration
	}{
		{name: "最初の失敗の後は、すぐにやり直す", errors: 0, min: 0, max: 2 * time.Second},
		{name: "失敗が続くと、間隔を延ばす", errors: 9, min: 2 * time.Hour, max: 4 * time.Hour},
		{name: "1 日より長くは空けない", errors: 24, min: 24 * time.Hour, max: 24 * time.Hour},
		{name: "River の既定の間隔があふれる回数でも、1 日で頭打ちにする", errors: 1000, min: 24 * time.Hour, max: 24 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			worker := segjoin.NewFinalizeWorker(nil, nil, nil, slog.New(slog.DiscardHandler), time.Now)
			before := time.Now()
			next := worker.NextRetry(&river.Job[segjoin.FinalizeArgs]{JobRow: &rivertype.JobRow{Errors: make([]rivertype.AttemptError, tt.errors)}})
			after := time.Now()
			assert.False(t, next.Before(before.Add(tt.min)), "next retry: %s", next.Sub(before))
			assert.False(t, next.After(after.Add(tt.max)), "next retry: %s", next.Sub(after))
		})
	}
}

// TestJoinSnoozesWhileAnotherJoinRuns は、同じ録画をほかでつないでいる間は、つながずに後でやり直すことを確認する (#515)。
// 時間の上限を超えたジョブが救出され、ほかの nekonote が同じ一時ファイルを開き直して壊さないようにする。
func TestJoinSnoozesWhileAnotherJoinRuns(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	conn, err := f.pool.Acquire(t.Context())
	require.NoError(t, err)
	defer conn.Release()
	_, err = conn.Exec(t.Context(), "SELECT pg_advisory_lock(hashtext('kotatsu.segjoin'), hashtext($1::text))", recordingID.String())
	require.NoError(t, err)

	err = f.join(t, recordingID)
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
	assert.NoFileExists(t, filepath.Join(f.dir, paths[0]+".joining"))
	assert.NotContains(t, f.jobs(t), kindFinalize)

	// ほかのつなぐ処理が終われば、つなげる。
	_, err = conn.Exec(t.Context(), "SELECT pg_advisory_unlock(hashtext('kotatsu.segjoin'), hashtext($1::text))", recordingID.String())
	require.NoError(t, err)
	require.NoError(t, f.join(t, recordingID))
	assert.Contains(t, f.jobs(t), kindFinalize)
}

// TestJoinKeepsSplitWithoutRoom は、つないだファイルを書く空きがなければ、つながずに分けたまま残すことを確認する (#515)。
// つないでいる間は全長分をもう 1 本使うので、容量の管理に古い録画を消させたり、並行する録画を失敗させたりしないようにする。
func TestJoinKeepsSplitWithoutRoom(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	before := f.files(t, recordingID)
	_, err := f.pool.Exec(t.Context(), "INSERT INTO storage_pools (id, priority, min_free_bytes, updated_at) VALUES ($1, 0, $2, $3)",
		poolID, len(f.original), f.clock.Now())
	require.NoError(t, err)
	// 空きは全長の 1.5 倍あるが、書いた後に閾値 (全長) を下回る。
	room := uint64(len(f.original)) * 3 / 2
	store := kago.New(map[string]string{poolID: f.dir}, func(string) (uint64, error) { return room, nil })
	worker := segjoin.NewJoinWorker(f.pool, store, f.inserter, slog.New(slog.DiscardHandler), window)

	require.NoError(t, worker.Work(t.Context(), &river.Job[segjoin.JoinArgs]{JobRow: new(rivertype.JobRow), Args: segjoin.JoinArgs{RecordingID: recordingID}}))
	// 分けたまま残すセグメントは、名前を確定させる (#2449)。
	settled := make([]string, 0, len(before))
	for _, file := range before {
		settled = append(settled, strings.Replace(file, kago.PartSuffix, "", 1))
	}
	assert.Equal(t, settled, f.files(t, recordingID))
	for _, path := range paths {
		assert.FileExists(t, filepath.Join(f.dir, kago.TrimPart(path)))
	}
	assert.NoFileExists(t, filepath.Join(f.dir, paths[0]+".joining"))
	queued := f.jobs(t)
	assert.Contains(t, queued, kindThumbnail)
	assert.NotContains(t, queued, kindFinalize)
}

// TestSettleWorker は、名前を確定させるジョブが、セグメントの .part を外して記録を書き換え、ほかのジョブが録画ファイルを
// 使っている間とプールがマウントされていない間は、後でやり直すことを確認する (#2449)。
func TestSettleWorker(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// prepare は、ジョブを動かす前の状態を作り、ジョブに使う保存先を返す。
		prepare    func(t *testing.T, f *fixture, recordingID uuid.UUID) *kago.Store
		wantSnooze bool
	}{
		{
			name:       "removes the suffix",
			prepare:    func(_ *testing.T, f *fixture, _ uuid.UUID) *kago.Store { return f.store },
			wantSnooze: false,
		},
		{
			name: "waits while another job holds the lock",
			prepare: func(t *testing.T, f *fixture, recordingID uuid.UUID) *kago.Store {
				t.Helper()
				conn, err := f.pool.Acquire(t.Context())
				require.NoError(t, err)
				t.Cleanup(conn.Release)
				var locked bool
				require.NoError(t, conn.QueryRow(t.Context(),
					"SELECT pg_try_advisory_lock(hashtext('kotatsu.segjoin'), hashtext($1))", recordingID.String()).Scan(&locked))
				require.True(t, locked)

				return f.store
			},
			wantSnooze: true,
		},
		{
			name: "waits for the joined file to replace the segments",
			prepare: func(t *testing.T, f *fixture, recordingID uuid.UUID) *kago.Store {
				t.Helper()
				args := segjoin.FinalizeArgs{RecordingID: recordingID, FileID: id.New(), PoolID: poolID, Path: "a.m2ts.part", Removed: []segjoin.File{}}
				_, err := f.inserter.Insert(t.Context(), args, nil)
				require.NoError(t, err)

				return f.store
			},
			wantSnooze: true,
		},
		{
			name:       "waits for the pool to be mounted",
			prepare:    func(_ *testing.T, _ *fixture, _ uuid.UUID) *kago.Store { return kago.New(map[string]string{}, nil) },
			wantSnooze: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID, paths := f.recording(t, overlapping(f.original))
			_, err := f.pool.Exec(t.Context(), "UPDATE recordings SET state = 'failed' WHERE id = $1", recordingID)
			require.NoError(t, err)
			before := f.files(t, recordingID)
			store := tt.prepare(t, f, recordingID)

			worker := segjoin.NewSettleWorker(f.pool, store, slog.New(slog.DiscardHandler))
			err = worker.Work(t.Context(), &river.Job[segjoin.SettleArgs]{JobRow: new(rivertype.JobRow), Args: segjoin.SettleArgs{RecordingID: recordingID}})

			if tt.wantSnooze {
				var snooze *river.JobSnoozeError
				require.ErrorAs(t, err, &snooze)
				assert.Equal(t, before, f.files(t, recordingID))
				for _, path := range paths {
					assert.FileExists(t, filepath.Join(f.dir, path))
				}

				return
			}
			require.NoError(t, err)
			settled := []string{}
			for _, file := range before {
				settled = append(settled, strings.Replace(file, kago.PartSuffix, "", 1))
			}
			assert.Equal(t, settled, f.files(t, recordingID))
			for _, path := range paths {
				assert.NoFileExists(t, filepath.Join(f.dir, path))
				assert.FileExists(t, filepath.Join(f.dir, kago.TrimPart(path)))
			}
		})
	}
}

// TestSweepWorker は、録画を終えてから時間が過ぎても名前が確定していない録画に、確定させるジョブを投入することを確認する (#2449)。
// つなぐジョブなどが終わっていない録画と、終えたばかりの録画と、確定した録画には投入しない。
func TestSweepWorker(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// prepare は、ジョブを動かす前の状態を作る。
		prepare func(t *testing.T, f *fixture, recordingID uuid.UUID)
		// after は、録画を終えてから定期ジョブが動くまでの時間。
		after time.Duration
		want  bool
	}{
		{
			name:    "a recording left with .part is settled",
			prepare: func(*testing.T, *fixture, uuid.UUID) {},
			after:   2 * time.Hour,
			want:    true,
		},
		{
			name:    "a recording just finished is left to the jobs of its event",
			prepare: func(*testing.T, *fixture, uuid.UUID) {},
			after:   time.Minute,
			want:    false,
		},
		{
			name: "a recording waiting to be joined is left to the join",
			prepare: func(t *testing.T, f *fixture, recordingID uuid.UUID) {
				t.Helper()
				_, err := f.inserter.Insert(t.Context(), segjoin.JoinArgs{RecordingID: recordingID}, nil)
				require.NoError(t, err)
			},
			after: 2 * time.Hour,
			want:  false,
		},
		{
			name: "a settled recording is skipped",
			prepare: func(t *testing.T, f *fixture, recordingID uuid.UUID) {
				t.Helper()
				_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET path = replace(path, '.part', '') WHERE recording_id = $1", recordingID)
				require.NoError(t, err)
			},
			after: 2 * time.Hour,
			want:  false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID, _ := f.recording(t, overlapping(f.original))
			tt.prepare(t, f, recordingID)
			worker := segjoin.NewSweepWorker(f.pool, f.inserter, func() time.Time { return f.clock.Now().Add(tt.after) })

			n, err := worker.RunOnce(t.Context())
			require.NoError(t, err)
			queued := f.jobs(t)
			if !tt.want {
				assert.Zero(t, n)
				assert.NotContains(t, queued, kindSettle)

				return
			}
			assert.Equal(t, 1, n)
			require.Contains(t, queued, kindSettle)
			var args segjoin.SettleArgs
			require.NoError(t, json.Unmarshal(queued[kindSettle], &args))
			assert.Equal(t, recordingID, args.RecordingID)
		})
	}
}

// TestJoinWaitsForUnmountedPoolToSettle は、つながずに残す録画の名前を確定させるときに、プールがマウントされていなければ、
// 取りやめずに後でやり直すことを確認する (#2449)。
func TestJoinWaitsForUnmountedPoolToSettle(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original)[:1])
	worker := segjoin.NewJoinWorker(f.pool, kago.New(map[string]string{}, nil), f.inserter, slog.New(slog.DiscardHandler), window)

	err := worker.Work(t.Context(), &river.Job[segjoin.JoinArgs]{JobRow: new(rivertype.JobRow), Args: segjoin.JoinArgs{RecordingID: recordingID}})
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
	assert.FileExists(t, filepath.Join(f.dir, paths[0]))
	assert.NotContains(t, f.jobs(t), kindThumbnail)
}

// TestJoinWaitsForUnavailablePool は、分かれたセグメントをつなぐときに、保存先のプールを確認できなければ、取りやめずに待ち、
// 見えるようになったらつなぐことを確認する。待たないと、3 回のやり直しを数十秒で使い切って破棄され、録画が分かれたまま残る。
func TestJoinWaitsForUnavailablePool(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// hide は、プールのディレクトリ dir を見えなくし、元に戻す関数を返す。nil なら、プールを設定から外す。
		hide func(t *testing.T, dir string) func()
	}{
		{name: "設定にない", hide: nil},
		{name: missingDirectory, hide: hidePool},
		{name: emptyMountPoint, hide: func(t *testing.T, dir string) func() {
			t.Helper()
			restore := hidePool(t, dir)
			require.NoError(t, os.Mkdir(dir, 0o755))

			return func() {
				require.NoError(t, os.Remove(dir))
				restore()
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID, paths := f.recording(t, overlapping(f.original))
			store, restore := kago.New(map[string]string{}, nil), func() {}
			if tt.hide != nil {
				store, restore = f.store, tt.hide(t, f.dir)
			}
			worker := segjoin.NewJoinWorker(f.pool, store, f.inserter, slog.New(slog.DiscardHandler), window)

			err := worker.Work(t.Context(), &river.Job[segjoin.JoinArgs]{JobRow: new(rivertype.JobRow), Args: segjoin.JoinArgs{RecordingID: recordingID}})
			restore()
			var snooze *river.JobSnoozeError
			require.ErrorAs(t, err, &snooze)
			assert.Len(t, f.files(t, recordingID), len(paths))

			require.NoError(t, f.join(t, recordingID))
			assert.Contains(t, f.jobs(t), kindFinalize)
			assert.Len(t, f.files(t, recordingID), 1)
		})
	}
}

// TestJoinWaitsForDetachedPoolToSettle は、つなぐものがない録画でも、プールのディレクトリが見えなければ、
// ファイルがないとみなさずに待ち、見えるようになったら名前を確定させることを確認する。
func TestJoinWaitsForDetachedPoolToSettle(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original)[:1])

	restore := hidePool(t, f.dir)
	err := f.join(t, recordingID)
	restore()
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
	assert.NotContains(t, f.jobs(t), kindThumbnail)

	require.NoError(t, f.join(t, recordingID))
	assert.FileExists(t, filepath.Join(f.dir, kago.TrimPart(paths[0])))
	assert.Contains(t, f.jobs(t), kindThumbnail)
}

// TestSettleWorkerWhenCommitResponseIsLost は、名前を確定させるコミットの直後に接続が切れても、ファイルと記録のパスが食い違わず、
// 確定していなければ、やり直して確定できることを確認する (#2968)。
func TestSettleWorkerWhenCommitResponseIsLost(t *testing.T) {
	t.Parallel()

	for name, delivered := range map[string]bool{"確定した後に応答が失われた": true, "確定する前に切れた": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID, paths := f.recording(t, overlapping(f.original))
			before := f.files(t, recordingID)
			lossy := databasetest.NewLostCommit(t, f.pool, "name: SetRecordingFilePath ", delivered)
			worker := segjoin.NewSettleWorker(lossy.Pool, f.store, slog.New(slog.DiscardHandler))
			work := func() error {
				return worker.Work(t.Context(), &river.Job[segjoin.SettleArgs]{JobRow: new(rivertype.JobRow), Args: segjoin.SettleArgs{RecordingID: recordingID}})
			}

			err := work()
			require.True(t, lossy.Lost())
			if !delivered {
				require.Error(t, err)
				assert.Equal(t, before, f.files(t, recordingID))
				for _, path := range paths {
					assert.FileExists(t, filepath.Join(f.dir, path), "the file is moved back to the recorded path")
				}
				err = work()
			}
			require.NoError(t, err)
			for i, path := range paths {
				assert.Contains(t, f.files(t, recordingID)[i], " "+kago.TrimPart(path)+" ")
				assert.FileExists(t, filepath.Join(f.dir, kago.TrimPart(path)))
			}
		})
	}
}

// TestSettleWorkerAdoptsFileAlreadySettled は、名前を移した後、記録を書き換える前に mikan が落ちたときのように、ファイルだけが
// 確定した名前になっていれば、記録を合わせることを確認する (#2968)。ほかの録画のものかもしれないファイルには合わせない。
func TestSettleWorkerAdoptsFileAlreadySettled(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// prepare は、確定した名前 (プール内のパス) にあるファイルを変える。
		prepare   func(t *testing.T, f *fixture, settled string)
		wantAdopt bool
	}{
		{name: "書き終えたときの大きさと同じ", prepare: func(*testing.T, *fixture, string) {}, wantAdopt: true},
		{
			name: "大きさが違う",
			prepare: func(t *testing.T, f *fixture, settled string) {
				t.Helper()
				require.NoError(t, os.WriteFile(filepath.Join(f.dir, settled), []byte("other"), 0o600))
			},
		},
		{
			name: "ほかの記録が使っている",
			prepare: func(t *testing.T, f *fixture, settled string) {
				t.Helper()
				_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, created_at)
					SELECT $1, recording_id, 'other', pool_id, $2, size, started_at + interval '1 hour', created_at FROM recording_files`, id.New(), settled)
				require.NoError(t, err)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID, paths := f.recording(t, []segment{{data: f.original, start: 0, end: time.Minute}})
			settled := kago.TrimPart(paths[0])
			require.NoError(t, os.Rename(filepath.Join(f.dir, paths[0]), filepath.Join(f.dir, settled)))
			tt.prepare(t, f, settled)

			worker := segjoin.NewSettleWorker(f.pool, f.store, slog.New(slog.DiscardHandler))
			require.NoError(t, worker.Work(t.Context(), &river.Job[segjoin.SettleArgs]{JobRow: new(rivertype.JobRow), Args: segjoin.SettleArgs{RecordingID: recordingID}}))
			want := paths[0]
			if tt.wantAdopt {
				want = settled
			}
			assert.Contains(t, f.files(t, recordingID)[0], " "+want+" ")
		})
	}
}

// TestSettlePending は、これから名前を確定させるセグメントがあれば真を返し、確定させるジョブを動かしても .part のまま残るセグメントでは、
// 呼ぶ側がいつまでも待たないよう、偽を返すことを確認する。
func TestSettlePending(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// prepare は、セグメントのファイル path (プール内のパス) の状態を変える。
		prepare func(t *testing.T, f *fixture, recordingID uuid.UUID, path string)
		// unmounted は、プールをマウントしていないかどうか。
		unmounted bool
		want      bool
	}{
		{name: "確定していない", prepare: func(*testing.T, *fixture, uuid.UUID, string) {}, unmounted: false, want: true},
		{
			name: "確定した",
			prepare: func(t *testing.T, f *fixture, recordingID uuid.UUID, _ string) {
				t.Helper()
				worker := segjoin.NewSettleWorker(f.pool, f.store, slog.New(slog.DiscardHandler))
				require.NoError(t, worker.Work(t.Context(), &river.Job[segjoin.SettleArgs]{JobRow: new(rivertype.JobRow), Args: segjoin.SettleArgs{RecordingID: recordingID}}))
			},
			unmounted: false, want: false,
		},
		{
			name: "記録を書き換える前に止まり、ファイルだけが確定した名前になっている",
			prepare: func(t *testing.T, f *fixture, _ uuid.UUID, path string) {
				t.Helper()
				require.NoError(t, os.Rename(filepath.Join(f.dir, path), filepath.Join(f.dir, kago.TrimPart(path))))
			},
			unmounted: false, want: true,
		},
		{
			name: "ファイルがない",
			prepare: func(t *testing.T, f *fixture, _ uuid.UUID, path string) {
				t.Helper()
				require.NoError(t, os.Remove(filepath.Join(f.dir, path)))
			},
			unmounted: false, want: false,
		},
		{name: "プールがマウントされていない", prepare: func(*testing.T, *fixture, uuid.UUID, string) {}, unmounted: true, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID, paths := f.recording(t, []segment{{data: f.original, start: 0, end: time.Minute}})
			tt.prepare(t, f, recordingID, paths[0])
			store := f.store
			if tt.unmounted {
				store = kago.New(map[string]string{}, nil)
			}
			files, err := sqlc.New(f.pool).ListRecordingFiles(t.Context(), recordingID)
			require.NoError(t, err)

			pending, err := segjoin.SettlePending(t.Context(), f.pool, store, files)

			require.NoError(t, err)
			assert.Equal(t, tt.want, pending)
		})
	}
}
