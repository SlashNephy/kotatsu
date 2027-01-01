package recording_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/episode"
	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
)

const poolID = "main"

// newRecorder は、プール main を一時ディレクトリに置いた Recorder を返す。
func (f *fixture) newRecorder(t *testing.T, tuner recording.StreamOpener, freeSpace kago.FreeSpaceFunc) (*recording.Recorder, string) {
	t.Helper()

	return f.newRecorderWithPeers(t, tuner, freeSpace, nil)
}

// newRecorderWithPeers は、ほかに動いている mikan の数を peers で数える Recorder を作る。nil なら、ほかの mikan はいない。
func (f *fixture) newRecorderWithPeers(t *testing.T, tuner recording.StreamOpener, freeSpace kago.FreeSpaceFunc, peers recording.PeersFunc) (*recording.Recorder, string) {
	t.Helper()

	return f.newRecorderWithLogger(t, tuner, freeSpace, peers, slog.New(slog.DiscardHandler))
}

// newRecorderWithLogger は、logger にログを書く Recorder を作る。
func (f *fixture) newRecorderWithLogger(t *testing.T, tuner recording.StreamOpener, freeSpace kago.FreeSpaceFunc, peers recording.PeersFunc,
	logger *slog.Logger,
) (*recording.Recorder, string) {
	t.Helper()

	return f.newRecorderOn(t, f.pool, tuner, freeSpace, peers, logger)
}

// newRecorderOn は、pool で DB を読み書きする Recorder を作る。DB に届かない状態を作るテストで、切り替えられるプールを渡す。
func (f *fixture) newRecorderOn(t *testing.T, pool *pgxpool.Pool, tuner recording.StreamOpener, freeSpace kago.FreeSpaceFunc, peers recording.PeersFunc,
	logger *slog.Logger,
) (*recording.Recorder, string) {
	t.Helper()

	return f.newRecorderWithDefaults(t, pool, tuner, freeSpace, peers, logger, nil)
}

// newRecorderWithDefaults は、録画設定の全体の既定値を defaults で読む Recorder を作る。nil なら、Go の既定値に固定する。
func (f *fixture) newRecorderWithDefaults(t *testing.T, pool *pgxpool.Pool, tuner recording.StreamOpener, freeSpace kago.FreeSpaceFunc, peers recording.PeersFunc,
	logger *slog.Logger, defaults assign.DefaultsFunc,
) (*recording.Recorder, string) {
	t.Helper()

	return f.newRecorderIn(t, t.TempDir(), pool, tuner, freeSpace, peers, logger, defaults)
}

// newRecorderIn は、プール main をディレクトリ dir に置いた Recorder を作る。同じ dir を渡せば、ほかの Recorder とプールを共有する。
// 引き継ぎのように、複数の mikan が同じプールに書く場面で使う。
func (f *fixture) newRecorderIn(t *testing.T, dir string, pool *pgxpool.Pool, tuner recording.StreamOpener, freeSpace kago.FreeSpaceFunc,
	peers recording.PeersFunc, logger *slog.Logger, defaults assign.DefaultsFunc,
) (*recording.Recorder, string) {
	t.Helper()

	// 同じテストの Recorder は、データディレクトリを共有する (dataRootOf)。
	require.NoError(t, os.MkdirAll(dataRootOf(dir), 0o755))
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	require.NoError(t, err)
	if freeSpace == nil {
		freeSpace = func(string) (uint64, error) { return 1 << 40, nil }
	}
	recorder := recording.NewRecorder(pool, f.clock, tuner, kago.New(map[string]string{poolID: dir}, freeSpace).WithDataDir(dataRootOf(dir)), defaults, tokyo,
		logger, &recording.RecorderOptions{
			TuningTime: 0, Tick: 10 * time.Millisecond, RetryInterval: f.retryInterval, ReleaseAfter: 0, Peers: peers,
			DatabaseTimeout: databaseTimeoutFor(f, pool), PersistentErrorRetry: f.persistentErrorRetry, SyncFile: f.syncFile,
		})

	return recorder, dir
}

// databaseTimeoutFor は、Recorder が DB を待つ上限を返す。DB を止めるテスト (切り替えられるプール) では、詰まった問い合わせを早く打ち切るよう短くする。
// ほかは既定値にする。テストの負荷で、普通の問い合わせが DB に届かないものとして扱われないようにする。
func databaseTimeoutFor(f *fixture, pool *pgxpool.Pool) time.Duration {
	if pool == f.pool {
		return 0
	}

	return time.Second
}

// noSync は、ファイルをディスクに書き終えるのを待たない。混んだディスクの fsync は数秒かかり、開き直すたびに待つと、
// 録画の動きと関係なく waitTimeout を過ぎてしまう。
func noSync(*os.File) error { return nil }

// dataRootOf は、プールのディレクトリ dir の Recorder が使う、データディレクトリを返す。t.TempDir の隣に置く。
func dataRootOf(dir string) string {
	return filepath.Join(filepath.Dir(dir), "data")
}

// messageRecorder は、ログのメッセージを順に記録する slog.Handler。録画は別の goroutine からログを書くので、ロックで守る。
type messageRecorder struct {
	mu       sync.Mutex
	messages []string
}

func (m *messageRecorder) Enabled(context.Context, slog.Level) bool { return true }

func (m *messageRecorder) Handle(_ context.Context, record slog.Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.messages = append(m.messages, record.Message)

	return nil
}

func (m *messageRecorder) WithAttrs([]slog.Attr) slog.Handler { return m }

func (m *messageRecorder) WithGroup(string) slog.Handler { return m }

// list は、これまでに記録したメッセージを返す。
func (m *messageRecorder) list() []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	return slices.Clone(m.messages)
}

var _ slog.Handler = new(messageRecorder)

// newMessageRecorder は、何も記録していない messageRecorder を返す。
func newMessageRecorder() *messageRecorder {
	return &messageRecorder{mu: sync.Mutex{}, messages: []string{}}
}

// waitForMessage は、message を含むログが書かれるまで待つ。
func (m *messageRecorder) waitForMessage(t *testing.T, message string) {
	t.Helper()

	require.Eventually(t, func() bool {
		return slices.ContainsFunc(m.list(), func(got string) bool { return strings.Contains(got, message) })
	}, waitTimeout, 10*time.Millisecond, "waiting for the log %q", message)
}

// retrying は、録画が、ストリームを開けないか、セグメントを作れずに、やり直すときのログ。
const retrying = "; retrying"

type recorded struct {
	state         string
	failureReason *string
	drops         int64
}

func (f *fixture) recording(t *testing.T, reservationID uuid.UUID) (recorded, bool) {
	t.Helper()

	var r recorded
	err := f.pool.QueryRow(t.Context(), "SELECT state, failure_reason, drops FROM recordings WHERE reservation_id = $1", reservationID).
		Scan(&r.state, &r.failureReason, &r.drops)
	if err != nil {
		return r, false
	}

	return r, true
}

// connectionRefused は、チューナーサーバーにつながらないときのエラーの本文。録画に残す本文 (#1467) と比較する。
const connectionRefused = "connection refused"

// failureDetail は、録画に残した、失敗した理由に至ったエラーの本文を返す (#1467)。
func (f *fixture) failureDetail(t *testing.T, reservationID uuid.UUID) *string {
	t.Helper()

	var detail *string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT failure_detail FROM recordings WHERE reservation_id = $1", reservationID).Scan(&detail))

	return detail
}

// failures は、理由 reason の失敗の累計と、最後に失敗した時刻を返す (#960)。失敗したことがなければ、時刻は nil。
func (f *fixture) failures(t *testing.T, reason domain.RecordingFailureReason) (int, *time.Time) {
	t.Helper()

	var count int
	var last *time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count, last_failed_at FROM recording_failure_counts WHERE reason = $1", string(reason)).
		Scan(&count, &last))

	return count, last
}

type recordedFile struct {
	id     uuid.UUID
	kind   string
	path   string
	size   int64
	closed bool
}

func (f *fixture) files(t *testing.T, reservationID uuid.UUID) []recordedFile {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), `SELECT id, kind, path, size, ended_at IS NOT NULL FROM recording_files
		WHERE recording_id = (SELECT id FROM recordings WHERE reservation_id = $1) ORDER BY kind`, reservationID)
	require.NoError(t, err)
	defer rows.Close()
	files := []recordedFile{}
	for rows.Next() {
		var file recordedFile
		require.NoError(t, rows.Scan(&file.id, &file.kind, &file.path, &file.size, &file.closed))
		files = append(files, file)
	}
	require.NoError(t, rows.Err())

	return files
}

// session は、Recorder の Session を、担当を取ったものとして、別の goroutine で動かす。
func (f *fixture) session(t *testing.T, recorder *recording.Recorder, reservationID uuid.UUID) (context.CancelCauseFunc, <-chan error) {
	t.Helper()

	return f.sessionWith(t, recorder, &recording.Assignment{
		ID: id.New(), ReservationID: reservationID, Priority: recording.Priority, Generation: 1, HandedOver: false, PreviousLeaseExpiresAt: nil,
	})
}

// sessionWith は、Recorder の Session を、担当 assignment を取ったものとして、別の goroutine で動かす。
func (f *fixture) sessionWith(t *testing.T, recorder *recording.Recorder, assignment *recording.Assignment) (context.CancelCauseFunc, <-chan error) {
	t.Helper()

	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- recorder.Session()(ctx, assignment)
	}()
	t.Cleanup(func() { cancel(nil) })

	return cancel, done
}

func wait(t *testing.T, done <-chan error) error {
	t.Helper()

	select {
	case err := <-done:
		return err
	case <-time.After(waitTimeout):
		t.Fatal("the recording session did not return")

		return nil
	}
}

// plannedStart は、予約した番組の、マージンを含めた録画の予定の開始。
func plannedStart() time.Time {
	return programStart().Add(-domain.DefaultMarginSeconds * time.Second)
}

// TestRecorderSyncsClosedFiles は、セグメントを閉じるとき、すべて書き込んだ後の録画ファイルとインデックスを、ディスクに書き終えるまで
// 待つことを確認する (設計書 5.2)。ほかのテストは、待たないもの (noSync) に差し替えている。
func TestRecorderSyncsClosedFiles(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	var mu sync.Mutex
	// synced は、ディスクに書き終えるのを待ったファイルの名前と、そのときの大きさ。
	synced := map[string]int64{}
	f.syncFile = func(file *os.File) error {
		info, err := file.Stat()
		if err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		synced[filepath.Base(file.Name())] = info.Size()

		return nil
	}
	stream := newDrainedStream(data)
	recorder, dir := f.newRecorder(t, stream, nil)
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	select {
	case <-stream.drained:
	case <-time.After(waitTimeout):
		require.FailNow(t, "the recorder did not read the stream")
	}
	f.clock.Advance(programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second).Sub(f.clock.Now()))
	require.NoError(t, wait(t, done))

	files := f.files(t, reservationID)
	require.Len(t, files, 1)
	index, err := os.Stat(filepath.Join(dataRootOf(dir), files[0].id.String(), kago.IndexFileName))
	require.NoError(t, err)
	assert.Equal(t, map[string]int64{
		filepath.Base(files[0].path) + kago.PartSuffix: int64(len(data)),
		kago.IndexFileName: index.Size(),
	}, synced)
}

// TestRecorderRecordsUntilPlannedEnd は、予定の開始にストリームを開き、予定の終わりまで、録画ファイルとインデックスを書くことを確認する (設計書 5.1、5.2、5.3)。
func TestRecorderRecordsUntilPlannedEnd(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	recorder, dir := f.newRecorder(t, f.tuner, nil)
	_, done := f.session(t, recorder, reservationID)

	// 予定の開始までは、録画を始めない。
	time.Sleep(100 * time.Millisecond)
	_, started := f.recording(t, reservationID)
	assert.False(t, started)

	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		files := f.files(t, reservationID)

		return len(files) == 1
	}, waitTimeout, 10*time.Millisecond)
	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStateRecording), got.state)
	// 書いている間も、最終的な保存先のファイルが伸びていく (追っかけ再生のため)。
	// 名前が確定するまでは、コピーする側が除けるよう、.part を付けておく (#2449)。
	segment := f.files(t, reservationID)[0]
	assert.True(t, strings.HasSuffix(segment.path, ".m2ts"+kago.PartSuffix), segment.path)
	require.Eventually(t, func() bool {
		info, err := os.Stat(filepath.Join(dir, segment.path))

		return err == nil && info.Size() > 4<<20
	}, waitTimeout, 10*time.Millisecond)

	// 予定の終わり (番組の終わりにマージンを足した時刻) が来たら止める。
	f.clock.Advance(programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second).Sub(f.clock.Now()))
	require.NoError(t, wait(t, done))

	// 偽チューナーサーバーは、同じ TS を繰り返し流すので、つなぎ目で continuity_counter が飛び、ドロップとして数える。
	got, _ = f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStateCompletedWithErrors), got.state)
	assert.Nil(t, got.failureReason)
	assert.Positive(t, got.drops)
	// インデックスは DB に記録せず、データディレクトリの、セグメントのファイルの ID のディレクトリに置く。
	files := f.files(t, reservationID)
	require.Len(t, files, 1)
	segment = files[0]
	assert.Equal(t, "segment", segment.kind)
	indexPath := filepath.Join(dataRootOf(dir), kago.IndexLocation(segment.id).Path)
	// 既定のファイル名は、表示のタイムゾーンの放送の開始、サービス名、番組名を並べる。
	var serviceName, programName string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT s.name, r.name FROM reservations r JOIN services s ON s.id = r.service_id WHERE r.id = $1",
		reservationID).Scan(&serviceName, &programName))
	// 録画を終えたら、.part を外して名前を確定させる (#2449)。
	assert.Equal(t, "2026-10-10 2230 "+serviceName+" "+programName+".m2ts", segment.path)
	assert.NoFileExists(t, filepath.Join(dir, segment.path+kago.PartSuffix))
	// セグメントには、ストリームを受信していたチューナー (空いていた最初の GR のチューナー) を残す (#1467)。
	var tunerIndex *int64
	var tunerName *string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT tuner_index, tuner_name FROM recording_files WHERE id = $1", segment.id).Scan(&tunerIndex, &tunerName))
	assert.Equal(t, new(int64(0)), tunerIndex)
	assert.Equal(t, new("GR0"), tunerName)
	for _, file := range files {
		assert.True(t, file.closed, file.path)
		info, err := os.Stat(filepath.Join(dir, file.path))
		require.NoError(t, err)
		assert.Equal(t, file.size, info.Size(), "the size in the DB matches the file")
	}
	// セグメントには、PID ごとの内訳を残す。全 PID のドロップの合計は、録画のドロップと同じになる (#473)。
	var pidDrops, videoPackets int64
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT coalesce(sum((e->>'drops')::bigint), 0),
		coalesce(sum((e->>'packets')::bigint) FILTER (WHERE e->>'kind' = 'video'), 0)
		FROM recording_files rf JOIN recordings r ON r.id = rf.recording_id, jsonb_array_elements(rf.pid_stats) e
		WHERE r.reservation_id = $1`, reservationID).Scan(&pidDrops, &videoPackets))
	assert.Equal(t, got.drops, pidDrops)
	assert.Positive(t, videoPackets)
	// 録画には、セグメントを閉じたときのストリームの構成を残す (#2790)。PMT の映像と音声が入る。
	var pmtPID, streams int
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT (stream_structure->'programs'->0->>'pmtPid')::int,
		jsonb_array_length(stream_structure->'programs'->0->'streams') FROM recordings WHERE reservation_id = $1`, reservationID).Scan(&pmtPID, &streams))
	assert.Equal(t, 0x01F0, pmtPID)
	assert.Equal(t, 2, streams)
	// インデックスには、書きながら見つけた I フレームが入る。
	indexFile, err := os.Open(indexPath)
	require.NoError(t, err)
	defer indexFile.Close()
	entries, err := ts.ReadIndex(indexFile)
	require.NoError(t, err)
	assert.NotEmpty(t, entries)
}

// TestRecorderRecordsWithoutTuner は、受信しているチューナーを探せなくても、録画を続け、
// セグメントにはチューナーを記録しないことを確認する (#1467)。チューナーの一覧は、録画には要らない。
func TestRecorderRecordsWithoutTuner(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	recorder, _ := f.newRecorder(t, unlistableTuner{StreamOpener: f.tuner}, nil)
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool { return len(f.files(t, reservationID)) == 1 }, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second).Sub(f.clock.Now()))
	require.NoError(t, wait(t, done))

	// ドロップの有無は、モックのチューナーサーバーが TS を繰り返すつなぎ目次第なので、失敗していないことだけを見る。
	got, _ := f.recording(t, reservationID)
	assert.NotEqual(t, string(domain.RecordingStateFailed), got.state)
	assert.Nil(t, got.failureReason)
	var tunerIndex *int64
	var tunerName *string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT tuner_index, tuner_name FROM recording_files WHERE id = $1", f.files(t, reservationID)[0].id).
		Scan(&tunerIndex, &tunerName))
	assert.Nil(t, tunerIndex)
	assert.Nil(t, tunerName)
}

// unlistableTuner は、ストリームは開けるが、チューナーの一覧を返せないチューナーサーバー。
type unlistableTuner struct {
	recording.StreamOpener
}

var _ recording.TunerLister = new(unlistableTuner)

func (unlistableTuner) Tuners(context.Context) ([]*tunerserver.Tuner, error) {
	return nil, errors.New("tuner server responded 500 to GET /api/tuners")
}

// TestRecorderFinishesWhileDatabaseIsUnreachable は、予定の終わりに DB に届かなくても、録り直さずに録画を止め、
// DB が戻ってから、録画を止めた時刻で完了にすることを確認する (#1073)。DB への問い合わせが詰まっても、予定の終わりで止める。
func TestRecorderFinishesWhileDatabaseIsUnreachable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		outage func(db *databasetest.Switch)
		// noticed は、DB に届かないことに、録画が気づいたか (問い合わせが拒否されたか、詰まって待ち始めたか) を返す。
		noticed func(db *databasetest.Switch) bool
	}{
		{name: "connection refused", outage: (*databasetest.Switch).Down, noticed: func(db *databasetest.Switch) bool { return db.Refused() > 0 }},
		// 予定の終わりより前に DB を待ち始めた問い合わせが、時計を進めた後に諦めても、予定の終わりで止めたことにする (#1549)。
		{name: "queries hang", outage: (*databasetest.Switch).Hang, noticed: func(db *databasetest.Switch) bool { return db.Hung() > 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			db := databasetest.NewSwitch(t, f.pool)
			recorder, dir := f.newRecorderOn(t, db.Pool, f.tuner, nil, nil, slog.New(slog.DiscardHandler))
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			require.Eventually(t, func() bool {
				return len(f.files(t, reservationID)) == 1
			}, waitTimeout, 10*time.Millisecond)

			tt.outage(db)
			require.Eventually(t, func() bool { return tt.noticed(db) }, waitTimeout, time.Millisecond)
			plannedEnd := programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second)
			f.clock.Advance(plannedEnd.Sub(f.clock.Now()))
			// DB に届かない間も、予定の終わりで止め、新しいセグメントを作らない。止めたら、チューナーのストリームを閉じる。
			// ファイルが伸びなくなったことでは待たない。DB への問い合わせが詰まっている間は、録画を止める前でも書き込みが止まるので、
			// 止める前に時計を進めてしまい、進めた後の時刻で止めたことになる (#1129)。
			require.Eventually(t, func() bool {
				return !f.streaming(t)
			}, waitTimeout, 10*time.Millisecond, "the recorder stops at the planned end and closes the stream")
			assert.Len(t, segmentFiles(t, dir), 1)
			select {
			case err := <-done:
				t.Fatalf("the session returned before the database was reachable: %v", err)
			default:
			}
			// DB が戻ったのは、止めてからしばらく後とする。
			f.clock.Advance(5 * time.Minute)
			db.Up()
			require.NoError(t, wait(t, done))

			// 途切れていないので、partial にはならない。偽チューナーサーバーのつなぎ目のドロップは、録った長さによる。
			got, _ := f.recording(t, reservationID)
			assert.Contains(t, []string{string(domain.RecordingStateCompleted), string(domain.RecordingStateCompletedWithErrors)}, got.state)
			files := f.files(t, reservationID)
			require.Len(t, files, 1)
			assert.True(t, files[0].closed)
			var recordedUntil, endedAt time.Time
			require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT r.recorded_until, f.ended_at FROM recordings r JOIN recording_files f ON f.recording_id = r.id
				WHERE r.reservation_id = $1`, reservationID).Scan(&recordedUntil, &endedAt))
			assert.WithinDuration(t, plannedEnd, recordedUntil, time.Second, "the recording ends when it stopped, not when the database came back")
			assert.WithinDuration(t, plannedEnd, endedAt, time.Second)
		})
	}
}

// TestRecorderStartsWhileDatabaseIsUnreachable は、予定の開始に DB に届かなくても、最後に読めた予約で録画を始め、
// DB が戻ったら、録画とセグメントを、書き始めた時刻で記録することを確認する (#1073)。開始を待つ間に DB への問い合わせが詰まっても、
// 待ち続けずに始める。
func TestRecorderStartsWhileDatabaseIsUnreachable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		outage func(db *databasetest.Switch)
		// noticed は、DB に届かないことに、開始を待つ mikan が気づいたかを返す。
		noticed func(db *databasetest.Switch) bool
	}{
		{name: "connection refused", outage: (*databasetest.Switch).Down, noticed: func(db *databasetest.Switch) bool { return db.Refused() > 0 }},
		{name: "queries hang", outage: (*databasetest.Switch).Hang, noticed: func(db *databasetest.Switch) bool { return db.Hung() > 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			db := databasetest.NewSwitch(t, f.pool)
			recorder, dir := f.newRecorderOn(t, db.Pool, f.tuner, nil, nil, slog.New(slog.DiscardHandler))
			_, done := f.session(t, recorder, reservationID)
			// 担当を取った mikan は、予約を一度読んでから、開始まで待つ。
			waitForQueries(t, db)
			tt.outage(db)
			require.Eventually(t, func() bool { return tt.noticed(db) }, waitTimeout, time.Millisecond)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))

			// DB に届かなくても、ファイルに書き始める。
			require.Eventually(t, func() bool {
				return len(segmentFiles(t, dir)) == 1
			}, waitTimeout, 10*time.Millisecond)
			_, started := f.recording(t, reservationID)
			assert.False(t, started, "the recording is not saved while the database is unreachable")
			db.Up()
			// DB が戻ったら、録画が終わるのを待たずに記録する。
			require.Eventually(t, func() bool {
				return f.segments(t, reservationID) == 1
			}, waitTimeout, 10*time.Millisecond)
			var recordedFrom time.Time
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT recorded_from FROM recordings WHERE reservation_id = $1", reservationID).Scan(&recordedFrom))
			assert.True(t, plannedStart().Equal(recordedFrom), "recorded from %s", recordedFrom)

			f.clock.Advance(programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second).Sub(f.clock.Now()))
			require.NoError(t, wait(t, done))
			got, _ := f.recording(t, reservationID)
			assert.Contains(t, []string{string(domain.RecordingStateCompleted), string(domain.RecordingStateCompletedWithErrors)}, got.state)
			files := f.files(t, reservationID)
			require.Len(t, files, 1)
			assert.True(t, files[0].closed)
			info, err := os.Stat(filepath.Join(dir, files[0].path))
			require.NoError(t, err)
			assert.Equal(t, info.Size(), files[0].size)
		})
	}
}

// TestRecorderStopsWhileDatabaseHangs は、録画中に DB への問い合わせが詰まっても、mikan を止めるときと、ほかの mikan に引き継いだときに、
// DB を待ち続けずに録画をやめることを確認する。やめないと、mikan のプロセスが終わらない。
func TestRecorderStopsWhileDatabaseHangs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		cause error
	}{
		{name: "the mikan stops", cause: context.Canceled},
		{name: "another mikan took over", cause: recording.ErrHandedOver},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			db := databasetest.NewSwitch(t, f.pool)
			recorder, _ := f.newRecorderOn(t, db.Pool, f.tuner, nil, nil, slog.New(slog.DiscardHandler))
			cancel, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			require.Eventually(t, func() bool {
				return len(f.files(t, reservationID)) == 1
			}, waitTimeout, 10*time.Millisecond)

			db.Hang()
			cancel(tt.cause)
			require.ErrorIs(t, wait(t, done), tt.cause)
			// 録画は録画中のまま残し、続きを録る mikan に任せる。
			got, ok := f.recording(t, reservationID)
			require.True(t, ok)
			assert.Equal(t, string(domain.RecordingStateRecording), got.state)
		})
	}
}

// TestRecorderReopensWhileDatabaseIsUnreachable は、DB に届かない間にストリームが切れても、DB を待たずに開き直して
// 新しいセグメントに書き続け、DB が戻ったら、どのセグメントも記録することを確認する (#1073)。
func TestRecorderReopensWhileDatabaseIsUnreachable(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	db := databasetest.NewSwitch(t, f.pool)
	opened := new(atomic.Int32)
	stream := flakyStream{head: data[:188*1000], data: data, opened: opened, reopen: func() { f.clock.Advance(time.Second) }}
	recorder, dir := f.newRecorderOn(t, db.Pool, stream, nil, nil, slog.New(slog.DiscardHandler))
	_, done := f.session(t, recorder, reservationID)
	waitForQueries(t, db)
	// 録画を始める前から、ストリームが切れて開き直すまで、DB に届かない。
	db.Down()
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		return len(segmentFiles(t, dir)) >= 2
	}, waitTimeout, 10*time.Millisecond, "the recorder reopens the stream without waiting for the database")
	db.Up()
	f.clock.Advance(time.Hour)
	require.NoError(t, wait(t, done))

	// ディスクに書いたセグメントは、どれも DB に記録され、閉じている。
	files := f.files(t, reservationID)
	paths := make([]string, 0, len(files))
	for _, file := range files {
		assert.True(t, file.closed, file.path)
		paths = append(paths, file.path)
	}
	assert.ElementsMatch(t, segmentFiles(t, dir), paths)
}

// TestRecorderFailsWhileDatabaseIsUnreachable は、DB に届かずに録画を記録できていないまま、保存先に書けずに録画を失敗にするときも、
// DB が戻ってから、録画を記録して失敗にすることを確認する (#1073)。
func TestRecorderFailsWhileDatabaseIsUnreachable(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	// 番組に結びつかない時刻予約で録る。番組の予約では、番組の始まりから 30 秒の後に開き直すと EIT[p/f] を読み、
	// テストの TS には予約した番組が出ないので、遅れた番組として待ち、失敗の理由が変わる (#1046)。
	reservationID := f.reserveTime(t)
	db := databasetest.NewSwitch(t, f.pool)
	full := func(string) (uint64, error) { return 0, nil }
	logs := newMessageRecorder()
	// やり直すたびにストリームを開き直す。開き直しで失敗すると、最後の失敗の理由が変わるので、失敗しないメモリのストリームにする。
	recorder, _ := f.newRecorderOn(t, db.Pool, onceStream{data: data}, full, nil, slog.New(logs))
	_, done := f.session(t, recorder, reservationID)
	waitForQueries(t, db)
	db.Down()
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	// 保存先が一杯でも、その場では失敗にせず、予定の終わりまでやり直す (#2195)。DB に届かないまま予定の終わりを過ぎ、
	// 失敗にする記録を、DB に届くようになるまで持つ。
	logs.waitForMessage(t, "failed to create a recording file"+retrying)
	f.clock.Advance(time.Hour)
	logs.waitForMessage(t, "the database operation failed")
	db.Up()
	require.NoError(t, wait(t, done))

	got, ok := f.recording(t, reservationID)
	require.True(t, ok, "the recording is saved after the database is reachable")
	assert.Equal(t, string(domain.RecordingStateFailed), got.state)
	require.NotNil(t, got.failureReason)
	assert.Equal(t, string(domain.RecordingFailureReasonStorageFull), *got.failureReason)
}

// waitForQueries は、Recorder が、開始を待つ間に予約を何度か読み直すまで待つ。最初に予約と録画設定を読み終えたことになる。
func waitForQueries(t *testing.T, db *databasetest.Switch) {
	t.Helper()

	require.Eventually(t, func() bool {
		return db.Reached() >= 10
	}, waitTimeout, 10*time.Millisecond)
}

// TestRecorderFinishesRecordingLeftAfterPlannedEnd は、予定の終わりの後に担当を取った mikan が、前の mikan が録り終えたまま
// 録画中で残した録画を、予定の終わりで完了にすることを確認する (#1073)。DB が予定の終わりをまたいで止まり、戻った直後に
// ほかの mikan が担当を取ると、前の mikan は録画を完了にできない。
func TestRecorderFinishesRecordingLeftAfterPlannedEnd(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	plannedEnd := programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second)
	recordingID := id.New()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, recorded_from, protected, created_at, updated_at)
		VALUES ($1, $2, $3, 6, '録画', '', $4, $5, 'recording', $6, false, $6, $6)`,
		recordingID, reservationID, grService(0), programStart(), programStart().Add(30*time.Minute), plannedStart())
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'segment', $3, 'left.m2ts', 188, $4, $5, $4)`, id.New(), recordingID, poolID, plannedStart(), plannedEnd)
	require.NoError(t, err)
	f.clock.Advance(plannedEnd.Add(time.Minute).Sub(f.clock.Now()))

	recorder, _ := f.newRecorder(t, f.tuner, nil)
	_, done := f.session(t, recorder, reservationID)
	require.NoError(t, wait(t, done))

	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStateCompleted), got.state)
	var recordedUntil time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT recorded_until FROM recordings WHERE id = $1", recordingID).Scan(&recordedUntil))
	assert.True(t, plannedEnd.Equal(recordedUntil), "recorded until %s", recordedUntil)
}

// TestRecorderClosesSegmentLeftOpenJustBeforePlannedEnd は、予定の終わりの間際まで書いて落ちた mikan の録画を、予定の終わりの後に
// 担当を取った mikan が終えるとき、書きかけのセグメントを閉じることを確認する (#2719)。閉じなければ、セグメントは書いている途中の
// まま残り、録れなかった終わりの部分を途切れた区間にしない。
func TestRecorderClosesSegmentLeftOpenJustBeforePlannedEnd(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	plannedEnd := programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second)
	recordingID := id.New()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, recorded_from, protected, created_at, updated_at)
		VALUES ($1, $2, $3, 6, '録画', '', $4, $5, 'recording', $6, false, $6, $6)`,
		recordingID, reservationID, grService(0), programStart(), programStart().Add(30*time.Minute), plannedStart())
	require.NoError(t, err)

	recorder, dir := f.newRecorder(t, f.tuner, nil)
	// 落ちた mikan は、予定の終わりの 2 秒前まで書き、セグメントを書きかけ (ended_at が NULL、大きさは古い) のまま残した。
	require.NoError(t, os.WriteFile(filepath.Join(dir, "left.m2ts"), make([]byte, 5000), 0o600))
	lastWrite := plannedEnd.Add(-2 * time.Second)
	require.NoError(t, os.Chtimes(filepath.Join(dir, "left.m2ts"), lastWrite, lastWrite))
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'segment', $3, 'left.m2ts', 188, $4, NULL, $4)`, id.New(), recordingID, poolID, plannedStart())
	require.NoError(t, err)
	f.clock.Advance(plannedEnd.Add(20 * time.Second).Sub(f.clock.Now()))

	_, done := f.session(t, recorder, reservationID)
	require.NoError(t, wait(t, done))

	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStatePartial), got.state)
	// 落ちた mikan が録れなかった最後の 2 秒は、途切れた区間になる。
	var gapFrom, gapTo time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT (gaps->0->>'from')::timestamptz, (gaps->0->>'to')::timestamptz FROM recordings WHERE id = $1", recordingID).Scan(&gapFrom, &gapTo))
	assert.True(t, lastWrite.Equal(gapFrom), "gap from %s", gapFrom)
	assert.True(t, plannedEnd.Equal(gapTo), "gap to %s", gapTo)
	var (
		size    int64
		endedAt *time.Time
	)
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT size, ended_at FROM recording_files WHERE path = 'left.m2ts'").Scan(&size, &endedAt))
	assert.Equal(t, int64(5000), size)
	if assert.NotNil(t, endedAt) {
		assert.True(t, lastWrite.Equal(*endedAt), "ended at %s", *endedAt)
	}
}

// TestRecorderKeepsExtendingWhileDatabaseIsUnreachable は、番組の終了時刻が未定で延長しているときに DB に届かなくなっても、
// 最後に読めた番組の終わりで延長を続け、予定の終わりで止めてしまわないことを確認する (#1073)。
func TestRecorderKeepsExtendingWhileDatabaseIsUnreachable(t *testing.T) {
	t.Parallel()

	// EIT[p/f] のない TS にする。放送の終わりを TS から追えないので、EPG の終わりだけで延長する。
	data := bytes.Repeat(nullPacket(), 10000)
	plannedEnd := programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	db := databasetest.NewSwitch(t, f.pool)
	logs := &messageRecorder{mu: sync.Mutex{}, messages: []string{}}
	recorder, _ := f.newRecorderOn(t, db.Pool, onceStream{data: data}, nil, nil, slog.New(logs))
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		return len(f.files(t, reservationID)) >= 1
	}, waitTimeout, 10*time.Millisecond)
	_, err := f.pool.Exec(t.Context(), "UPDATE programs SET end_undecided = true WHERE service_id = $1 AND event_id = 6", grService(0))
	require.NoError(t, err)
	// 予定の終わりが来たら、5 分延ばす。
	f.clock.Advance(plannedEnd.Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		return slices.Contains(logs.list(), "the program end is undecided; extending the recording")
	}, waitTimeout, 10*time.Millisecond)

	db.Down()
	waitForRefused(t, db)
	f.clock.Advance(time.Minute)
	time.Sleep(300 * time.Millisecond)
	db.Up()
	// 延長を続けていれば、DB が戻った後も録画中のまま。止めていたら、DB が戻ったところで録画を終える。
	require.Never(t, func() bool {
		select {
		case err := <-done:
			t.Logf("the recording stopped: %v", err)

			return true
		default:
		}
		got, _ := f.recording(t, reservationID)

		return got.state != string(domain.RecordingStateRecording)
	}, 500*time.Millisecond, 10*time.Millisecond, "the recorder keeps recording while extending")
}

// waitForRefused は、DB を止めたことに、Recorder が問い合わせて気づくまで待つ。
func waitForRefused(t *testing.T, db *databasetest.Switch) {
	t.Helper()

	require.Eventually(t, func() bool {
		return db.Refused() > 0
	}, waitTimeout, 10*time.Millisecond)
}

// segmentFiles は、プールのディレクトリ dir にある録画ファイルを返す。
func segmentFiles(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := []string{}
	for _, entry := range entries {
		if !entry.IsDir() {
			names = append(names, entry.Name())
		}
	}

	return names
}

// TestRecorderStopsWhenStopped は、リースを失うか止めるときは、録画ファイルを閉じて、録画を録画中のまま残すことを確認する (設計書 5.4)。
func TestRecorderStopsWhenStopped(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	recorder, _ := f.newRecorder(t, f.tuner, nil)
	cancel, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		files := f.files(t, reservationID)

		return len(files) == 1 && files[0].kind == "segment"
	}, waitTimeout, 10*time.Millisecond)
	time.Sleep(100 * time.Millisecond)

	cancel(recording.ErrLeaseLost)
	require.ErrorIs(t, wait(t, done), recording.ErrLeaseLost)
	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStateRecording), got.state, "the successor continues the recording")
	for _, file := range f.files(t, reservationID) {
		assert.True(t, file.closed, file.path)
	}
	assert.Positive(t, f.files(t, reservationID)[0].size)
}

// TestRecorderSkipsDisabledReservations は、録画を始める前に予約を無効にしたら、録画しないことを確認する。
func TestRecorderSkipsDisabledReservations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// cancel は、録画を始める前に予約を無効にするか消す。
		cancel func(t *testing.T, f *fixture, reservationID uuid.UUID)
	}{
		{name: "無効にする", cancel: func(t *testing.T, f *fixture, reservationID uuid.UUID) {
			t.Helper()

			_, err := f.reservations.Update(t.Context(), f.pool, audit.System("test"), reservationID, &reserve.Update{Enabled: new(false)})
			require.NoError(t, err)
		}},
		{name: "消す (#304)", cancel: func(t *testing.T, f *fixture, reservationID uuid.UUID) {
			t.Helper()

			require.NoError(t, f.reservations.Delete(t.Context(), f.pool, audit.System("test"), reservationID))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			recorder, _ := f.newRecorder(t, f.tuner, nil)
			_, done := f.session(t, recorder, reservationID)
			tt.cancel(t, f, reservationID)

			require.NoError(t, wait(t, done))
			var recordings int
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM recordings").Scan(&recordings))
			assert.Zero(t, recordings)
		})
	}
}

// failingStream は、ストリームを開くと err を返す。
type failingStream struct{ err error }

// preemptedStream は、最初に開いたストリームが、チューナーを取られて読めなくなり (#1534)、その後は開けないチューナーサーバーを再現する。
type preemptedStream struct {
	mu     sync.Mutex
	opened bool
}

func (s *preemptedStream) OpenServiceStream(context.Context, int64, *tunerserver.StreamOptions) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.opened {
		return nil, fmt.Errorf("NWTV_ID_SET_CH failed: %w", tunerserver.ErrTunerUnavailable)
	}
	s.opened = true

	return io.NopCloser(iotest.ErrReader(fmt.Errorf("NetworkTV 1000: %w", tunerserver.ErrTunerPreempted))), nil
}

func (s failingStream) OpenServiceStream(context.Context, int64, *tunerserver.StreamOptions) (io.ReadCloser, error) {
	return nil, s.err
}

// attemptedStream は、ほかのストリームを包み、録画が開こうとしたら attempted に送る。
// 開こうとする前に時計を予定の終わりより後に進めると、録画は予定が過ぎたとみなして何もしないので、その前にこれを待つ (#329)。
type attemptedStream struct {
	recording.StreamOpener

	attempted chan struct{}
}

func newAttemptedStream(stream recording.StreamOpener) *attemptedStream {
	return &attemptedStream{StreamOpener: stream, attempted: make(chan struct{}, 1)}
}

func (s *attemptedStream) OpenServiceStream(ctx context.Context, serviceID int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	select {
	case s.attempted <- struct{}{}:
	default:
	}

	return s.StreamOpener.OpenServiceStream(ctx, serviceID, opts)
}

// wait は、録画がストリームを開こうとするまで待つ。
func (s *attemptedStream) wait(t *testing.T) {
	t.Helper()

	select {
	case <-s.attempted:
	case <-time.After(waitTimeout):
		require.FailNow(t, "the recorder did not open the stream")
	}
}

var _ recording.StreamOpener = new(attemptedStream)

// TestRecorderRecordsFailures は、録画できなかった理由を記録することを確認する (設計書 5.5)。
func TestRecorderRecordsFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		tuner     func(f *fixture) recording.StreamOpener
		freeSpace kago.FreeSpaceFunc
		want      domain.RecordingFailureReason
		// wantDetail は、録画に残すエラーの本文に含まれるはずの文字列 (#1467)。
		wantDetail string
	}{
		{
			name: "チューナーを確保できない",
			tuner: func(*fixture) recording.StreamOpener {
				return failingStream{err: fmt.Errorf("no available tuners: %w", tunerserver.ErrTunerUnavailable)}
			},
			freeSpace:  nil,
			want:       domain.RecordingFailureReasonTunerUnavailable,
			wantDetail: "no available tuners",
		},
		{
			// リバースプロキシが 502 を返したなど、選局を拒否したとは言えない応答。ストリームは一度も開いていないので、中断ではない。
			name: "チューナーサーバーがエラーを返す",
			tuner: func(*fixture) recording.StreamOpener {
				return failingStream{err: fmt.Errorf("upstream: context deadline exceeded: %w", tunerserver.ErrRefused)}
			},
			freeSpace:  nil,
			want:       domain.RecordingFailureReasonTunerUnavailable,
			wantDetail: "upstream: context deadline exceeded",
		},
		{
			// チューナーサーバーの設定にないチャンネル (404)。チューナーの空きがないときと分ける (#1519)。
			name: "チャンネルがない",
			tuner: func(*fixture) recording.StreamOpener {
				return failingStream{err: fmt.Errorf("tuner server responded 404: %w", tunerserver.ErrNotFound)}
			},
			freeSpace:  nil,
			want:       domain.RecordingFailureReasonTuningRefused,
			wantDetail: "responded 404",
		},
		{
			// チューナーサーバーが選局に失敗し、500 を返した (#1519)。
			name: "選局に失敗した",
			tuner: func(*fixture) recording.StreamOpener {
				return failingStream{err: fmt.Errorf("tuner server responded 500: %w", tunerserver.ErrTuningFailed)}
			},
			freeSpace:  nil,
			want:       domain.RecordingFailureReasonTuningRefused,
			wantDetail: "responded 500",
		},
		{
			// チューナーの空きを待って応答しないまま、開く時間の上限が過ぎた (#412)。
			name: "チューナーサーバーが応答を返さない",
			tuner: func(*fixture) recording.StreamOpener {
				return failingStream{err: fmt.Errorf("failed to request: %w", tunerserver.ErrStreamOpenTimeout)}
			},
			freeSpace:  nil,
			want:       domain.RecordingFailureReasonTunerUnavailable,
			wantDetail: "failed to request",
		},
		{
			// 録画中に EDCB の予約にチューナーを取られ、その後もチューナーを確保できない (#1534)。
			name:       "チューナーを取られた",
			tuner:      func(*fixture) recording.StreamOpener { return &preemptedStream{mu: sync.Mutex{}, opened: false} },
			freeSpace:  nil,
			want:       domain.RecordingFailureReasonTunerPreempted,
			wantDetail: "took the tuner",
		},
		{
			name:       "チューナーサーバーに接続できない",
			tuner:      func(*fixture) recording.StreamOpener { return failingStream{err: errors.New("connection refused")} },
			freeSpace:  nil,
			want:       domain.RecordingFailureReasonTunerServerUnreachable,
			wantDetail: connectionRefused,
		},
		{
			name:       "保存先の容量が足りない",
			tuner:      func(f *fixture) recording.StreamOpener { return f.tuner },
			freeSpace:  func(string) (uint64, error) { return 1 << 20, nil },
			want:       domain.RecordingFailureReasonStorageFull,
			wantDetail: kago.ErrNoPoolFits.Error(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			// 番組に結びつかない時刻予約で録る。番組の予約では、ストリームを開けたまま保存先に書けずにやり直すと、
			// 予定の終わりを過ぎてから遅れた番組として待ち、失敗の理由が program_not_found に変わることがある (#2235)。
			reservationID := f.reserveTime(t)
			logs := newMessageRecorder()
			recorder, _ := f.newRecorderWithLogger(t, tt.tuner(f), tt.freeSpace, nil, slog.New(logs))
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			// ストリームを開けないときも、保存先がないときも、その場では失敗にせず、予定の終わりまでやり直す (#2195)。
			// やり直し始めてから、予定の終わりまで進める。先に進めると、保存先が一杯でも、残りの時間の推定サイズが 0 になって入ってしまう。
			logs.waitForMessage(t, retrying)
			f.clock.Advance(time.Hour)

			require.NoError(t, wait(t, done))
			got, ok := f.recording(t, reservationID)
			require.True(t, ok)
			assert.Equal(t, recorded{state: string(domain.RecordingStateFailed), failureReason: new(string(tt.want)), drops: 0}, got)
			// 理由に至ったエラーの本文も残す (#1467)。
			detail := f.failureDetail(t, reservationID)
			require.NotNil(t, detail)
			assert.Contains(t, *detail, tt.wantDetail)
			// 失敗の累計にも足す (#960)。
			count, last := f.failures(t, tt.want)
			assert.Equal(t, 1, count)
			require.NotNil(t, last)
			assert.True(t, last.Equal(f.clock.Now()))
		})
	}
}

// TestRecorderTruncatesFailureDetail は、録画に残すエラーの本文を、省略記号を含めて MaxFailureDetail 文字までに切り詰めることを確認する (#1467)。
func TestRecorderTruncatesFailureDetail(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		reason string
		want   string
	}{
		{name: "上限ちょうどなら切り詰めない", reason: strings.Repeat("あ", recording.MaxFailureDetail), want: ""},
		{name: "上限を超えたら、省略記号を含めて上限まで", reason: strings.Repeat("あ", recording.MaxFailureDetail+1), want: "…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			// 本文がそのまま残るよう、ほかの文字を付けないエラーにする。
			stream := newAttemptedStream(failingStream{err: errors.New(tt.reason)})
			recorder, _ := f.newRecorder(t, stream, nil)
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			stream.wait(t)
			f.clock.Advance(time.Hour)
			require.NoError(t, wait(t, done))

			detail := f.failureDetail(t, reservationID)
			require.NotNil(t, detail)
			runes := []rune(*detail)
			assert.LessOrEqual(t, len(runes), recording.MaxFailureDetail)
			if tt.want == "" {
				assert.Equal(t, tt.reason, *detail)
			} else {
				assert.Len(t, runes, recording.MaxFailureDetail)
				assert.True(t, strings.HasSuffix(*detail, tt.want))
			}
		})
	}
}

// TestFinishRecordingCountsFailures は、録画を終えるときに、失敗に変わった録画だけを、失敗の累計に足すことを確認する (#960)。
// すでに失敗の録画を、もう一度失敗で終えても、足さない。
func TestFinishRecordingCountsFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		before domain.RecordingState
		after  domain.RecordingState
		reason *domain.RecordingFailureReason
		want   int
	}{
		{name: "録画中から失敗", before: domain.RecordingStateRecording, after: domain.RecordingStateFailed, reason: new(domain.RecordingFailureReasonCancelled), want: 1},
		{name: "失敗から失敗", before: domain.RecordingStateFailed, after: domain.RecordingStateFailed, reason: new(domain.RecordingFailureReasonCancelled), want: 0},
		{name: "録画中から完了", before: domain.RecordingStateRecording, after: domain.RecordingStateCompleted, reason: nil, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := id.New()
			now := f.clock.Now()
			_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
				state, failure_reason, recorded_from, protected, created_at, updated_at)
				VALUES ($1, NULL, $2, 6, '録画', '', $3, $3, $4, $5, $3, false, $3, $3)`, recordingID, grService(0), now, string(tt.before), tt.reason)
			require.NoError(t, err)

			require.NoError(t, sqlc.New(f.pool).FinishRecording(t.Context(), sqlc.FinishRecordingParams{
				State: tt.after, FailureReason: tt.reason, Now: &now, ID: recordingID,
			}))
			count, _ := f.failures(t, domain.RecordingFailureReasonCancelled)
			assert.Equal(t, tt.want, count)
		})
	}
}

// onceStream は、TS を 1 回だけ流し、その後は閉じるまで何も流さないストリーム。繰り返しのつなぎ目のドロップを避ける。
type onceStream struct{ data []byte }

// drainedStream は、onceStream と同じく data を流してから閉じられるまで待つ。開くたびに、録画が data を書き込んで解析し終えたら drained に送る。
// 書き始める前に止めたり終えたりすると、何も書けていないセグメントになるので、その前にこれを待つ。
type drainedStream struct {
	data    []byte
	drained chan struct{}
}

func newDrainedStream(data []byte) *drainedStream {
	return &drainedStream{data: data, drained: make(chan struct{}, 4)}
}

func (s *drainedStream) OpenServiceStream(ctx context.Context, _ int64, _ *tunerserver.StreamOptions) (io.ReadCloser, error) {
	reader, writer := io.Pipe()
	go func() {
		// io.Pipe の Write は、読む側がすべて読むまで戻らない。ただし、読んだ側が最後の分を書いて解析する前に戻ることがある。
		// 読む側は解析を終えてから次を読むので、空の Write が戻る (次の Read が来る) まで待つ。
		_, err := writer.Write(s.data)
		if err == nil {
			_, err = writer.Write(nil)
		}
		if err == nil {
			s.drained <- struct{}{}
		}
		<-ctx.Done()
		_ = writer.CloseWithError(ctx.Err())
	}()

	return reader, nil
}

// wait はストリームを 1 回読み終え、読んだ側が解析を終えるまで待つ。
func (s *drainedStream) wait(t *testing.T) {
	t.Helper()

	select {
	case <-s.drained:
	case <-time.After(waitTimeout):
		require.FailNow(t, "the recorder did not read the stream")
	}
}

var _ recording.StreamOpener = new(drainedStream)

func (s onceStream) OpenServiceStream(ctx context.Context, _ int64, _ *tunerserver.StreamOptions) (io.ReadCloser, error) {
	reader, writer := io.Pipe()
	go func() {
		_, _ = writer.Write(s.data)
		<-ctx.Done()
		_ = writer.CloseWithError(ctx.Err())
	}()

	return reader, nil
}

// TestRecorderDecidesStateFromWholeRecording は、録画を終えたときの状態を、前のセグメントも含めた録画全体のドロップで決めることを確認する。
func TestRecorderDecidesStateFromWholeRecording(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	tests := []struct {
		name string
		// earlierDrops は、引き継ぐ前のセグメントで数えたドロップ。earlierJudgedDrops は、そのうち判定対象のもの。
		earlierDrops       int64
		earlierJudgedDrops int64
		// maxDrops は、全体の設定の、録画済みとみなすドロップの上限。nil なら設定の行を作らず、既定値 (0 件) に従う。
		maxDrops    *int
		want        domain.RecordingState
		wantHistory bool
	}{
		{name: "どのセグメントにもドロップがない", earlierDrops: 0, earlierJudgedDrops: 0, maxDrops: nil, want: domain.RecordingStateCompleted, wantHistory: true},
		// 既定では、映像か音声に 1 件でもドロップがあれば、録画履歴に記録しない (付録 A)。
		{name: "既定の上限で、判定対象のドロップが 1 件", earlierDrops: 1, earlierJudgedDrops: 1, maxDrops: nil, want: domain.RecordingStateCompletedWithErrors, wantHistory: false},
		{name: "設定した上限ちょうど", earlierDrops: 4, earlierJudgedDrops: 4, maxDrops: new(4), want: domain.RecordingStateCompletedWithErrors, wantHistory: true},
		{name: "設定した上限を超える", earlierDrops: 5, earlierJudgedDrops: 5, maxDrops: new(4), want: domain.RecordingStateCompletedWithErrors, wantHistory: false},
		// 映像と音声のほかの PID のドロップは、判定対象にしない (設計書 5.5)。
		{name: "前のセグメントのドロップが映像と音声のほかの PID だけ", earlierDrops: 6, earlierJudgedDrops: 0, maxDrops: nil, want: domain.RecordingStateCompleted, wantHistory: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			if tt.maxDrops != nil {
				_, err := f.pool.Exec(t.Context(), `INSERT INTO system_settings (id, recording_defaults, archive_retention_days, history_max_drops, updated_at)
					VALUES (1, '{}', 90, $1, $2)`, *tt.maxDrops, f.clock.Now())
				require.NoError(t, err)
			}
			if tt.earlierDrops > 0 {
				_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
					state, protected, drops, judged_drops, recorded_from, created_at, updated_at)
					SELECT $1, id, service_id, event_id, name, description, start_at, end_at, 'recording', false, $2, $5, $4, $4, $4
					FROM reservations WHERE id = $3`, id.New(), tt.earlierDrops, reservationID, f.clock.Now(), tt.earlierJudgedDrops)
				require.NoError(t, err)
			}
			recorder, _ := f.newRecorder(t, onceStream{data: data}, nil)
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			require.Eventually(t, func() bool {
				files := f.files(t, reservationID)

				return len(files) == 1
			}, waitTimeout, 10*time.Millisecond)
			time.Sleep(100 * time.Millisecond)
			f.clock.Advance(time.Hour)

			require.NoError(t, wait(t, done))
			got, _ := f.recording(t, reservationID)
			assert.Equal(t, recorded{state: string(tt.want), failureReason: nil, drops: tt.earlierDrops}, got)
			assert.Equal(t, tt.wantHistory, f.historyCount(t) == 1)
		})
	}
}

// TestRecorderFailsOnUnmountedPool は、録画設定のプールがこのインスタンスにマウントされておらず、ほかに mikan もいなければ、
// 予定の終わりまでやり直し、保存先がないとして失敗にすることを確認する。
func TestRecorderFailsOnUnmountedPool(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	// 番組に結びつかない時刻予約で録る。番組の予約では grace の後にやり直して開き直すと、EIT[p/f] を読む前に
	// 予定の終わりを過ぎたときに遅れた番組として待ち、失敗の理由が program_not_found に変わる (#1046、#2235)。
	reservationID := f.reserveTime(t)
	_, err := f.pool.Exec(t.Context(), `UPDATE reservations SET settings = '{"poolId": "elsewhere"}' WHERE id = $1`, reservationID)
	require.NoError(t, err)
	logs := newMessageRecorder()
	recorder, _ := f.newRecorderWithLogger(t, f.tuner, nil, nil, slog.New(logs))
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	// ほかに mikan がいなければ、手放さずに、予定の終わりまでやり直す (#2195)。
	logs.waitForMessage(t, retrying)
	f.clock.Advance(time.Hour)

	require.NoError(t, wait(t, done))
	got, _ := f.recording(t, reservationID)
	assert.Equal(t, recorded{state: string(domain.RecordingStateFailed), failureReason: new(string(domain.RecordingFailureReasonStorageUnavailable)), drops: 0}, got)
}

// flakyStream は、最初に開いたストリームを head だけ流して切り、2 回目からは TS を 1 回だけ流す。
// 開き直すときは、reopen を呼ぶ (時計を進めて、開き直すまでにかかった時間を表す)。
type flakyStream struct {
	head   []byte
	data   []byte
	opened *atomic.Int32
	reopen func()
}

func (s flakyStream) OpenServiceStream(ctx context.Context, serviceID int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	if s.opened.Add(1) == 1 {
		return io.NopCloser(bytes.NewReader(s.head)), nil
	}
	s.reopen()

	return onceStream{data: s.data}.OpenServiceStream(ctx, serviceID, opts)
}

// shortStream は、開くたびに data を流して、すぐに切れる。開いた回数を opened に数える。
type shortStream struct {
	data   []byte
	opened *atomic.Int32
}

var _ recording.StreamOpener = new(shortStream)

func (s *shortStream) OpenServiceStream(context.Context, int64, *tunerserver.StreamOptions) (io.ReadCloser, error) {
	s.opened.Add(1)

	return io.NopCloser(bytes.NewReader(s.data)), nil
}

// endingStream は、data を流した後、close を閉じるまで待ってから、ストリームを終える。開いた回数を opened に数える。
type endingStream struct {
	data   []byte
	close  chan struct{}
	opened *atomic.Int32
}

var _ recording.StreamOpener = new(endingStream)

func (s *endingStream) OpenServiceStream(ctx context.Context, _ int64, _ *tunerserver.StreamOptions) (io.ReadCloser, error) {
	s.opened.Add(1)
	reader, writer := io.Pipe()
	go func() {
		if _, err := writer.Write(s.data); err != nil {
			return
		}
		select {
		case <-s.close:
			_ = writer.Close()
		case <-ctx.Done():
			_ = writer.CloseWithError(ctx.Err())
		}
	}()

	return reader, nil
}

type gapsAndLost struct {
	gaps        int
	programLost bool
}

func (f *fixture) gapsAndLost(t *testing.T, reservationID uuid.UUID) gapsAndLost {
	t.Helper()

	var got gapsAndLost
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT jsonb_array_length(gaps), program_lost FROM recordings WHERE reservation_id = $1", reservationID).
		Scan(&got.gaps, &got.programLost))

	return got
}

func (f *fixture) segments(t *testing.T, reservationID uuid.UUID) int {
	t.Helper()

	n := 0
	for _, file := range f.files(t, reservationID) {
		if file.kind == "segment" {
			n++
		}
	}

	return n
}

// TestRecorderDoesNotReopenAfterPlannedEnd は、予定の終わりにチューナーサーバーがストリームを閉じたとき、
// 開き直さずに録画を終えることを確認する (#305)。
func TestRecorderDoesNotReopenAfterPlannedEnd(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	opened := new(atomic.Int32)
	stream := &endingStream{data: data, close: make(chan struct{}), opened: opened}
	recorder, _ := f.newRecorder(t, stream, nil)
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		return len(f.files(t, reservationID)) == 1
	}, waitTimeout, 10*time.Millisecond)

	// 予定の終わりを過ぎてから、ストリームが閉じる。
	f.clock.Advance(programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second).Sub(f.clock.Now()))
	close(stream.close)
	require.NoError(t, wait(t, done))
	assert.Equal(t, int32(1), opened.Load())
	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStateCompleted), got.state)
}

// TestRecorderWaitsBeforeReopeningShortStreams は、開いてすぐに切れ続けるストリームを、RetryInterval に 1 回までしか開き直さないことを確認する (#305)。
func TestRecorderWaitsBeforeReopeningShortStreams(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	opened := new(atomic.Int32)
	recorder, _ := f.newRecorder(t, &shortStream{data: data[:188*100], opened: opened}, nil)
	cancel, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		return opened.Load() > 0
	}, waitTimeout, 10*time.Millisecond)

	// 開き直すのは、RetryInterval (20 ミリ秒) に 1 回までである。実際に待った時間から、開く回数の上限を求める。
	// 開き直しはセグメントを作り直すので、混んだ CI では 1 回に時間がかかる。決まった時間だけ眠らず、開き直すまで待つ (#712)。
	started := time.Now()
	require.Eventually(t, func() bool {
		return opened.Load() >= 2
	}, waitTimeout, 10*time.Millisecond, "it keeps reopening")
	time.Sleep(200 * time.Millisecond)
	cancel(nil)
	_ = wait(t, done)
	limit := int64(time.Since(started)/(20*time.Millisecond)) + 2
	assert.LessOrEqual(t, int64(opened.Load()), limit)
	assert.LessOrEqual(t, int64(f.segments(t, reservationID)), limit)
}

// TestRecorderSkipsUntilPlannedStart は、チューニングのために早く開いたストリームを予定の開始まで読み飛ばし、
// TS パケットの区切りから書き始めることを確認する (#847)。開始前のマージンが、チューニングにかかる時間のぶん長くならない。
// 読み飛ばす長さは最初に決め、経過時間で計測するので、読み飛ばしている間に壁時計が戻っても、読み飛ばし続けない。
func TestRecorderSkipsUntilPlannedStart(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	tests := []struct {
		name string
		// jump は、2 回目に読んだ後に壁時計を動かす幅。経過時間は動かさない。
		jump time.Duration
	}{
		{name: "壁時計が飛ばない", jump: 0},
		// 戻った壁時計で予定の開始を待つと、データを流し終えるまで (1000 秒余り) 読み飛ばし続け、何も書けない。
		{name: "読み捨てている間に壁時計が 1 時間戻る", jump: -time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			// 1 回の読み込みで 1000 バイト (パケットの区切りではない) を返し、そのたびに 1 秒進める。
			// チューニングにかかる時間 (5 秒) の前に開くので、5 回読むと予定の開始になる。
			reads := 0
			stream := &tickingStream{data: data, chunk: 1000, tick: func() {
				f.clock.Advance(time.Second)
				reads++
				if reads == 2 && tt.jump != 0 {
					f.clock.Set(f.clock.Now().Add(tt.jump))
				}
			}}
			recorder, dir := f.newRecorder(t, stream, nil)
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Add(-recording.DefaultTuningTime).Sub(f.clock.Now()))

			// 5000 バイトを読み飛ばし、次のパケットの区切り (27 パケット目の終わり) まで破棄する。
			skipped := 27 * 188
			require.Eventually(t, func() bool {
				files := f.files(t, reservationID)
				if len(files) != 1 {
					return false
				}
				info, err := os.Stat(filepath.Join(dir, files[0].path))

				return err == nil && info.Size() == int64(len(data)-skipped)
			}, waitTimeout, 10*time.Millisecond)
			var recordedFrom time.Time
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT recorded_from FROM recordings WHERE reservation_id = $1", reservationID).
				Scan(&recordedFrom))
			assert.True(t, plannedStart().Equal(recordedFrom), "recorded_from %s", recordedFrom)
			f.clock.Advance(time.Hour - tt.jump)
			require.NoError(t, wait(t, done))

			written, err := os.ReadFile(filepath.Join(dir, f.files(t, reservationID)[0].path))
			require.NoError(t, err)
			assert.True(t, bytes.Equal(data[skipped:], written), "the segment starts at the packet boundary after the planned start")
		})
	}
}

// TestRecorderReopensWhenInterruptedBeforePlannedStart は、予定の開始まで読み飛ばしている間にストリームが切れたら、
// 開き直して、改めて予定の開始まで読み飛ばしてから書き始めることを確認する (#847)。
func TestRecorderReopensWhenInterruptedBeforePlannedStart(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	// 最初のストリームは、2 回読ませて (2 秒進めて) 切れる。開き直したストリームは、残りの 3 秒を読み飛ばさせる。
	stream := &interruptedStream{first: data[:2000], data: data, chunk: 1000, tick: func() { f.clock.Advance(time.Second) }, opened: atomic.Int32{}}
	recorder, dir := f.newRecorder(t, stream, nil)
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Add(-recording.DefaultTuningTime).Sub(f.clock.Now()))

	// 開き直したストリームで 3000 バイトを読み飛ばし、次のパケットの区切り (16 パケット目の終わり) まで破棄する。
	skipped := 16 * 188
	require.Eventually(t, func() bool {
		files := f.files(t, reservationID)
		if len(files) != 1 {
			return false
		}
		info, err := os.Stat(filepath.Join(dir, files[0].path))

		return err == nil && info.Size() == int64(len(data)-skipped)
	}, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(time.Hour)
	require.NoError(t, wait(t, done))

	assert.Equal(t, int32(2), stream.opened.Load())
	// 書き始める前に切れたので、セグメントは 1 つだけ作る。
	assert.Equal(t, 1, f.segments(t, reservationID))
	written, err := os.ReadFile(filepath.Join(dir, f.files(t, reservationID)[0].path))
	require.NoError(t, err)
	assert.True(t, bytes.Equal(data[skipped:], written), "the segment starts at the packet boundary after the planned start")
}

// interruptedStream は、最初に開いたときは first を流して切れ、開き直したら data を流す。1 回の読み込みで chunk バイトまで流し、tick を呼ぶ。
type interruptedStream struct {
	first  []byte
	data   []byte
	chunk  int
	tick   func()
	opened atomic.Int32
}

var _ recording.StreamOpener = new(interruptedStream)

func (s *interruptedStream) OpenServiceStream(ctx context.Context, _ int64, _ *tunerserver.StreamOptions) (io.ReadCloser, error) {
	if s.opened.Add(1) == 1 {
		return &tickingReader{done: ctx.Done(), closed: make(chan struct{}), once: sync.Once{}, rest: s.first, chunk: s.chunk, tick: s.tick, cut: true}, nil
	}

	return (&tickingStream{data: s.data, chunk: s.chunk, tick: s.tick}).OpenServiceStream(ctx, 0, nil)
}

// tickingStream は、1 回の読み込みで chunk バイトまで data を流し、tick を呼ぶ。流し終えたら、閉じるか ctx が終わるまで待つ。
type tickingStream struct {
	data  []byte
	chunk int
	tick  func()
}

var _ recording.StreamOpener = new(tickingStream)

func (s *tickingStream) OpenServiceStream(ctx context.Context, _ int64, _ *tunerserver.StreamOptions) (io.ReadCloser, error) {
	return &tickingReader{done: ctx.Done(), closed: make(chan struct{}), once: sync.Once{}, rest: s.data, chunk: s.chunk, tick: s.tick, cut: false}, nil
}

type tickingReader struct {
	done   <-chan struct{}
	closed chan struct{}
	once   sync.Once
	rest   []byte
	chunk  int
	tick   func()
	// cut なら、流し終えたら待たずに切れる。
	cut bool
}

func (r *tickingReader) Read(p []byte) (int, error) {
	if len(r.rest) == 0 {
		if r.cut {
			return 0, io.ErrUnexpectedEOF
		}
		select {
		case <-r.done:
			return 0, context.Canceled
		case <-r.closed:
			return 0, io.ErrClosedPipe
		}
	}
	n := copy(p[:min(len(p), r.chunk)], r.rest)
	r.rest = r.rest[n:]
	r.tick()

	return n, nil
}

func (r *tickingReader) Close() error {
	r.once.Do(func() { close(r.closed) })

	return nil
}

// TestRecorderReconnects は、予定の終わりの前にストリームが切れたら、開き直して新しいセグメントに書き、
// 途切れた区間を記録して、録画を途切れありにすることを確認する (設計書 5.2、5.5)。
// 分かれたセグメントの名前は、つなぐなら、つないだファイルへの置き換えのジョブが確定させるので、.part を付けたまま残し、
// つながないなら、録画を終えるときに確定させる (#2449)。
func TestRecorderReconnects(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	tests := []struct {
		name     string
		join     bool
		wantPart bool
	}{
		{name: "つなぐなら、名前を確定させずに残す", join: true, wantPart: true},
		{name: "つながないなら、名前を確定させる", join: false, wantPart: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET settings = jsonb_build_object('joinSegments', $1::boolean) WHERE id = $2",
				tt.join, reservationID)
			require.NoError(t, err)
			opened := new(atomic.Int32)
			recorder, dir := f.newRecorder(t, flakyStream{head: data[:188*1000], data: data, opened: opened, reopen: func() { f.clock.Advance(time.Second) }}, nil)
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			require.Eventually(t, func() bool {
				return f.segments(t, reservationID) == 2
			}, waitTimeout, 10*time.Millisecond)
			f.clock.Advance(time.Hour)

			require.NoError(t, wait(t, done))
			assert.Equal(t, int32(2), opened.Load())
			got, _ := f.recording(t, reservationID)
			assert.Equal(t, string(domain.RecordingStatePartial), got.state)
			// 途中で切れたエラーは、録画が失敗しなかったので残さない (#1467)。
			assert.Nil(t, f.failureDetail(t, reservationID))
			assert.Equal(t, gapsAndLost{gaps: 1, programLost: false}, f.gapsAndLost(t, reservationID))
			files := f.files(t, reservationID)
			require.Len(t, files, 2)
			for _, file := range files {
				assert.True(t, file.closed, file.path)
				assert.Equal(t, tt.wantPart, kago.IsPart(file.path), file.path)
				assert.FileExists(t, filepath.Join(dir, file.path))
			}
		})
	}
}

// TestRecorderExtendsWhileEndIsUndecided は、番組の終了時刻が未定 (延長中) の間は、終わりが来るたびに録画を 5 分ずつ延ばし、
// 終了時刻が決まったら、決まった終わりと後ろのマージンまで録って止めることを確認する (設計書 5.1)。
func TestRecorderExtendsWhileEndIsUndecided(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	plannedEnd := programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second)
	tests := []struct {
		name string
		// stop は、延長を始めた後に、録画を止める出来事を起こし、止まる時刻を返す。
		stop func(t *testing.T, f *fixture, reservationID uuid.UUID) time.Time
	}{
		{name: "決まった終わりが過ぎていれば止める", stop: func(t *testing.T, f *fixture, _ uuid.UUID) time.Time {
			t.Helper()

			_, err := f.pool.Exec(t.Context(), "UPDATE programs SET end_undecided = false WHERE service_id = $1 AND event_id = 6", grService(0))
			require.NoError(t, err)

			return f.clock.Now()
		}},
		{name: "決まった終わりが先なら、そこまで録る", stop: func(t *testing.T, f *fixture, reservationID uuid.UUID) time.Time {
			t.Helper()

			// 延長を始めた後に、終了時刻が 25 分後に決まった (#512)。
			decided := f.clock.Now().Add(25 * time.Minute)
			_, err := f.pool.Exec(t.Context(), "UPDATE programs SET end_undecided = false, end_at = $2 WHERE service_id = $1 AND event_id = 6",
				grService(0), decided)
			require.NoError(t, err)
			stopsAt := decided.Add(domain.DefaultMarginSeconds * time.Second)

			// 決まった終わりとマージンの直前までは、録り続ける。
			f.clock.Advance(stopsAt.Add(-time.Second).Sub(f.clock.Now()))
			require.Never(t, func() bool {
				got, _ := f.recording(t, reservationID)

				return got.state != string(domain.RecordingStateRecording)
			}, time.Second, 10*time.Millisecond)

			return stopsAt
		}},
		{name: "未定のままでも、予定の終わりから 3 時間で止める", stop: func(*testing.T, *fixture, uuid.UUID) time.Time {
			return plannedEnd.Add(recording.MaxExtension)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			recorder, _ := f.newRecorder(t, onceStream{data: data}, nil)
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			require.Eventually(t, func() bool {
				return len(f.files(t, reservationID)) == 1
			}, waitTimeout, 10*time.Millisecond)
			_, err := f.pool.Exec(t.Context(), "UPDATE programs SET end_undecided = true WHERE service_id = $1 AND event_id = 6", grService(0))
			require.NoError(t, err)

			// 予定の終わりと、延ばした 5 分後の終わりが来ても、録り続ける。
			for _, at := range []time.Time{plannedEnd, plannedEnd.Add(recording.ExtensionStep)} {
				f.clock.Advance(at.Sub(f.clock.Now()))
				time.Sleep(100 * time.Millisecond)
				got, _ := f.recording(t, reservationID)
				require.Equal(t, string(domain.RecordingStateRecording), got.state, at)
			}

			stopsAt := tt.stop(t, f, reservationID)
			f.clock.Advance(max(stopsAt.Sub(f.clock.Now()), 0))
			require.NoError(t, wait(t, done))
			got, _ := f.recording(t, reservationID)
			assert.Equal(t, string(domain.RecordingStateCompleted), got.state)
			assert.Equal(t, gapsAndLost{gaps: 0, programLost: false}, f.gapsAndLost(t, reservationID))
		})
	}
}

// TestRecorderKeepsRecordingWhenProgramIsLost は、番組が EPG から消えたら、予定の終わりまで録って、見失ったと記録することを確認する (設計書 5.1)。
// 放送中に上流から消え、照合が消えた時刻で終わらせた番組 (vanished_at、設計書 3.3) も、消えたものとして扱う。
func TestRecorderKeepsRecordingWhenProgramIsLost(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// lose は、録画中の番組を EPG から消す。
		lose func(t *testing.T, f *fixture)
	}{
		{
			name: "program row is deleted",
			lose: func(t *testing.T, f *fixture) {
				t.Helper()
				_, err := f.pool.Exec(t.Context(), "DELETE FROM programs WHERE service_id = $1 AND event_id = 6", grService(0))
				require.NoError(t, err)
			},
		},
		{
			name: "program on air vanished from upstream",
			lose: func(t *testing.T, f *fixture) {
				t.Helper()
				_, err := f.pool.Exec(t.Context(),
					"UPDATE programs SET end_at = $2, vanished_at = $2 WHERE service_id = $1 AND event_id = 6", grService(0), f.clock.Now())
				require.NoError(t, err)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			data, err := os.ReadFile("../../../testdata/ts/test.ts")
			require.NoError(t, err)
			plannedEnd := programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second)
			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			recorder, _ := f.newRecorder(t, onceStream{data: data}, nil)
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			require.Eventually(t, func() bool {
				return len(f.files(t, reservationID)) == 1
			}, waitTimeout, 10*time.Millisecond)
			tt.lose(t, f)

			f.clock.Advance(plannedEnd.Add(-time.Second).Sub(f.clock.Now()))
			require.Eventually(t, func() bool {
				return f.gapsAndLost(t, reservationID).programLost
			}, waitTimeout, 10*time.Millisecond)
			got, _ := f.recording(t, reservationID)
			assert.Equal(t, string(domain.RecordingStateRecording), got.state)

			f.clock.Advance(time.Second)
			require.NoError(t, wait(t, done))
			got, _ = f.recording(t, reservationID)
			assert.Equal(t, string(domain.RecordingStateCompleted), got.state)
		})
	}
}

// TestRecorderCopiesProgramAudios は、録画を始めたときの番組の音声の構成 (#284) と映像の解像度 (#806) を録画に残し、
// 録画中に番組の構成が変わっても書き換えないことを確認する。
func TestRecorderCopiesProgramAudios(t *testing.T) {
	t.Parallel()

	const bilingual = `[{"componentType":3,"isMain":true,"samplingRate":48000,"langs":["jpn"]},` +
		`{"componentType":3,"isMain":false,"samplingRate":48000,"langs":["eng"]}]`
	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	_, err = f.pool.Exec(t.Context(), "UPDATE programs SET audios = $2, video_resolution = '2160p' WHERE service_id = $1 AND event_id = 6",
		grService(0), bilingual)
	require.NoError(t, err)
	reservationID := f.reserve(t, 0)
	recorder, _ := f.newRecorder(t, onceStream{data: data}, nil)
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		return len(f.files(t, reservationID)) == 1
	}, waitTimeout, 10*time.Millisecond)
	_, err = f.pool.Exec(t.Context(), "UPDATE programs SET audios = '[]', video_resolution = NULL WHERE service_id = $1 AND event_id = 6", grService(0))
	require.NoError(t, err)

	f.clock.Advance(programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second).Sub(f.clock.Now()))
	require.NoError(t, wait(t, done))
	var same bool
	var resolution *string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT audios = $2::jsonb, video_resolution FROM recordings WHERE reservation_id = $1",
		reservationID, bilingual).Scan(&same, &resolution))
	assert.True(t, same)
	// 解像度は、録画を始めたときに EPG からコピーした値 (2160p) を、セグメントを閉じたときに、映像から読んだ値で置き換える (#1310)。
	// テストの TS は、720x480 のプログレッシブの MPEG-2。
	assert.Equal(t, new("480p"), resolution)
	var video []byte
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT f.video FROM recording_files f JOIN recordings r ON r.id = f.recording_id
		WHERE r.reservation_id = $1`, reservationID).Scan(&video))
	assert.JSONEq(t, `{"codec":"mpeg2","width":720,"height":480,"interlaced":false,"frameRate":29.97002997002997}`, string(video))
}

// TestRecorderCopiesProgramLinks は、録画を始めたときに、番組とアニメの作品、番組と TMDB の作品の結びつきを録画にコピーし、
// 時刻予約の録画には、番組と同じ時刻に始まってもコピーしないことを確認する (設計書 3.8、3.9)。
func TestRecorderCopiesProgramLinks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// reserve は、番組 (eventId 6) と同じ時刻に始まる予約を作る。
		reserve func(t *testing.T, f *fixture) uuid.UUID
		want    bool
	}{
		{name: "番組予約", reserve: func(t *testing.T, f *fixture) uuid.UUID {
			t.Helper()

			return f.reserve(t, 0)
		}, want: true},
		{name: "番組と同じ時刻に始まる時刻予約", reserve: func(t *testing.T, f *fixture) uuid.UUID {
			t.Helper()

			return f.reserveTime(t)
		}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			for _, query := range []string{
				`INSERT INTO program_anime_matches (service_id, start_at, event_id, matched_at) VALUES ($1, $2, 6, now())`,
				`INSERT INTO program_anime_episodes (service_id, start_at, position, source, syobocal_tid, count_start, count_end, is_first, is_last)
					VALUES ($1, $2, 0, 'syobocal', 10, 1, 1, false, false)`,
				`INSERT INTO program_drama_matches (service_id, start_at, event_id, title_key, tmdb_series_id, series_source, matched_at)
					VALUES ($1, $2, 6, 'key', 100, 'search', now())`,
			} {
				_, err := f.pool.Exec(t.Context(), query, grService(0), programStart())
				require.NoError(t, err)
			}
			reservationID := tt.reserve(t, f)
			recorder, _ := f.newRecorder(t, f.tuner, nil)
			cancel, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			require.Eventually(t, func() bool {
				return len(f.files(t, reservationID)) == 1
			}, waitTimeout, 10*time.Millisecond)
			cancel(recording.ErrLeaseLost)
			require.ErrorIs(t, wait(t, done), recording.ErrLeaseLost)

			var animeCopied, dramaCopied bool
			require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT
				EXISTS (SELECT 1 FROM recording_anime_episodes e WHERE e.recording_id = r.id AND e.syobocal_tid = 10),
				EXISTS (SELECT 1 FROM recording_drama_matches m WHERE m.recording_id = r.id AND m.tmdb_series_id = 100)
				FROM recordings r WHERE r.reservation_id = $1`, reservationID).Scan(&animeCopied, &dramaCopied))
			assert.Equal(t, tt.want, animeCopied, "anime")
			assert.Equal(t, tt.want, dramaCopied, "drama")
		})
	}
}

// TestRecorderCopiesRuleAndGenres は、録画を始めたときに、予約のジャンルと番組の詳細と、一致したルールのうち最も古いものとその名前を、
// 録画に残すことを確認する (#468、#1646)。予約やルールを消しても、録画をルールとジャンルで絞り、番組の詳細を出せるようにするため。
func TestRecorderCopiesRuleAndGenres(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	_, err = f.pool.Exec(t.Context(), `UPDATE reservations SET genres = '[{"lv1":7,"lv2":0}]', extended = '{"出演者":"こたつ"}' WHERE id = $1`, reservationID)
	require.NoError(t, err)
	older, newer := id.New(), id.New()
	for _, r := range []struct {
		id        uuid.UUID
		name      string
		createdAt time.Time
	}{{newer, "新しいルール", testNow()}, {older, "古いルール", testNow().Add(-time.Hour)}} {
		_, err := f.pool.Exec(t.Context(), `INSERT INTO rules (id, name, memo, enabled, conditions, settings, avoid_duplicates, follow_event_relay, created_at, updated_at)
			VALUES ($1, $2, '', true, '{"version":1,"conditions":{}}', '{}', false, true, $3, $3)`, r.id, r.name, r.createdAt)
		require.NoError(t, err)
		_, err = f.pool.Exec(t.Context(), "INSERT INTO reservation_rules (reservation_id, rule_id) VALUES ($1, $2)", reservationID, r.id)
		require.NoError(t, err)
	}
	recorder, _ := f.newRecorder(t, onceStream{data: data}, nil)
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		return len(f.files(t, reservationID)) == 1
	}, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second).Sub(f.clock.Now()))
	require.NoError(t, wait(t, done))

	var ruleID *uuid.UUID
	var ruleName *string
	var genres, extended string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT rule_id, rule_name, genres::text, extended::text FROM recordings WHERE reservation_id = $1",
		reservationID).Scan(&ruleID, &ruleName, &genres, &extended))
	assert.Equal(t, &older, ruleID)
	assert.Equal(t, new("古いルール"), ruleName)
	assert.JSONEq(t, `[{"lv1":7,"lv2":0}]`, genres)
	assert.JSONEq(t, `{"出演者":"こたつ"}`, extended)
}

// TestRecorderKeepsRequesters は、録画を始めたときに、予約した人を録画に残し、予約を消しても残ることを確認する (#3274)。
// 手動予約なら予約したユーザー、ルール予約なら一致したルールを作ったユーザーの全員。
func TestRecorderKeepsRequesters(t *testing.T) {
	t.Parallel()

	const alice, bob = "alice", "bob"
	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	tests := []struct {
		name string
		kind domain.ReservationKind
		// createdBy は、予約したユーザー。空なら分からない。
		createdBy string
		// rules は、一致したルールを作ったユーザー。空の文字列なら分からない。
		rules []string
		want  []string
	}{
		{name: "手動予約", kind: domain.ReservationKindProgram, createdBy: alice, rules: []string{}, want: []string{alice}},
		{name: "予約した人が分からない", kind: domain.ReservationKindProgram, createdBy: "", rules: []string{}, want: []string{}},
		{name: "ルール予約", kind: domain.ReservationKindRule, createdBy: "", rules: []string{alice, bob, alice, ""}, want: []string{alice, bob}},
		{name: "ルールを作った人が分からない", kind: domain.ReservationKindRule, createdBy: "", rules: []string{""}, want: []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			users := map[string]*uuid.UUID{"": nil, alice: new(id.New()), bob: new(id.New())}
			for _, name := range []string{alice, bob} {
				_, err := f.pool.Exec(t.Context(), `INSERT INTO users (id, username, display_name, role, created_at, updated_at)
					VALUES ($1, $2, $2, 'member', $3, $3)`, users[name], name, testNow())
				require.NoError(t, err)
			}
			reservationID := f.reserve(t, 0)
			_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET kind = $2, created_by = $3 WHERE id = $1", reservationID, tt.kind, users[tt.createdBy])
			require.NoError(t, err)
			for _, creator := range tt.rules {
				ruleID := id.New()
				_, err := f.pool.Exec(t.Context(), `INSERT INTO rules (id, name, memo, enabled, conditions, settings, avoid_duplicates, follow_event_relay,
					created_at, created_by, updated_at) VALUES ($1, 'ルール', '', true, '{"version":1,"conditions":{}}', '{}', false, true, $2, $3, $2)`,
					ruleID, testNow(), users[creator])
				require.NoError(t, err)
				_, err = f.pool.Exec(t.Context(), "INSERT INTO reservation_rules (reservation_id, rule_id) VALUES ($1, $2)", reservationID, ruleID)
				require.NoError(t, err)
			}
			recorder, _ := f.newRecorder(t, onceStream{data: data}, nil)
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			require.Eventually(t, func() bool {
				return len(f.files(t, reservationID)) == 1
			}, waitTimeout, 10*time.Millisecond)
			f.clock.Advance(programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second).Sub(f.clock.Now()))
			require.NoError(t, wait(t, done))
			_, err = f.pool.Exec(t.Context(), "DELETE FROM reservations WHERE id = $1", reservationID)
			require.NoError(t, err)

			rows, err := f.pool.Query(t.Context(), "SELECT u.username FROM recording_requesters q JOIN users u ON u.id = q.user_id ORDER BY u.username")
			require.NoError(t, err)
			got, err := pgx.AppendRows([]string{}, rows, pgx.RowTo[string])
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestRecorderRecordsGapOnResume は、引き継ぎや再開で続きを録るとき、前のセグメントを書き終えてからの間を、途切れた区間として記録することを確認する。
func TestRecorderRecordsGapOnResume(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	stream := newDrainedStream(data)
	recorder, _ := f.newRecorder(t, stream, nil)
	stop, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	// 最初のセグメントに書き終えてから止める。何も書けていないセグメントは、録れた範囲に数えない。
	stream.wait(t)
	stop(recording.ErrLeaseLost)
	require.ErrorIs(t, wait(t, done), recording.ErrLeaseLost)

	// 1 分後に、別の mikan が続きを録る。
	f.clock.Advance(time.Minute)
	_, done = f.session(t, recorder, reservationID)
	require.Eventually(t, func() bool {
		return f.segments(t, reservationID) == 2
	}, waitTimeout, 10*time.Millisecond)
	// 続きのセグメントにも書き終えてから、予定の終わりを過ぎさせる。
	stream.wait(t)
	f.clock.Advance(time.Hour)
	require.NoError(t, wait(t, done))

	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStatePartial), got.state)
	// 続きを録るときは、録画の開始を通知し直さない。途切れありの録画は、録画履歴に記録しない。
	events := f.events(t)
	kinds := make([]string, 0, len(events))
	for _, e := range events {
		kinds = append(kinds, e.Kind)
	}
	assert.Equal(t, []string{string(domain.NotificationKindRecordingStarted), string(domain.NotificationKindRecordingCompleted)}, kinds)
	assert.Zero(t, f.historyCount(t))
	var gap struct {
		From time.Time `json:"from"`
		To   time.Time `json:"to"`
	}
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT gaps->0 FROM recordings WHERE reservation_id = $1", reservationID).Scan(&gap))
	assert.Equal(t, time.Minute, gap.To.Sub(gap.From))
}

// TestRecorderIgnoresEmptyEarlierSegments は、前の mikan が何も書けなかったセグメントを、録れたものに数えないことを確認する。
func TestRecorderIgnoresEmptyEarlierSegments(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	recordingID := id.New()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, protected, recorded_from, created_at, updated_at)
		SELECT $1, id, service_id, event_id, name, description, start_at, end_at, 'recording', false, $3, $3, $3
		FROM reservations WHERE id = $2`, recordingID, reservationID, f.clock.Now())
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'segment', 'main', 'empty.m2ts', 0, $3, $3, $3)`, id.New(), recordingID, f.clock.Now())
	require.NoError(t, err)

	stream := newAttemptedStream(failingStream{err: errors.New("connection refused")})
	recorder, _ := f.newRecorder(t, stream, nil)
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	stream.wait(t)
	f.clock.Advance(time.Hour)

	require.NoError(t, wait(t, done))
	got, _ := f.recording(t, reservationID)
	assert.Equal(t, recorded{state: string(domain.RecordingStateFailed), failureReason: new(string(domain.RecordingFailureReasonTunerServerUnreachable)), drops: 0}, got)
}

// TestRecorderCopiesEpisodeToHistory は、録り終えた録画の録画履歴に、エピソードを読むための概要と、番組のシリーズの記述子の話数と、
// 番組名から読んだシリーズ名をコピーすることを確認する (#1498、#1499)。
// 録画を消しても、同じエピソードを録ったことを、番組名だけでなく概要と話数から見分けられるようにするためである。
func TestRecorderCopiesEpisodeToHistory(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	_, err = f.pool.Exec(t.Context(), `UPDATE programs p SET series_episode = 7 FROM reservations r
		WHERE r.id = $1 AND p.service_id = r.service_id AND p.event_id = r.event_id`, reservationID)
	require.NoError(t, err)
	recorder, _ := f.newRecorder(t, onceStream{data: data}, nil)
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool { return len(f.files(t, reservationID)) == 1 }, waitTimeout, 10*time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	f.clock.Advance(time.Hour)
	require.NoError(t, wait(t, done))

	var (
		description, wantDescription string
		name                         string
		series                       *string
		seriesEpisode                *int32
		imported                     bool
	)
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT description FROM reservations WHERE id = $1", reservationID).Scan(&wantDescription))
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT name, series, description, series_episode, imported FROM recording_history").
		Scan(&name, &series, &description, &seriesEpisode, &imported))
	assert.Equal(t, wantDescription, description)
	// 前のエピソードを録らない (#1499) ときにシリーズ名で検索できるよう、番組名から読んだシリーズ名も書く。
	assert.Equal(t, new(episode.SeriesOf(name)), series)
	assert.NotEmpty(t, *series)
	assert.Equal(t, new(int32(7)), seriesEpisode)
	assert.False(t, imported)
}

func (f *fixture) historyCount(t *testing.T) int {
	t.Helper()

	var n int
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM recording_history").Scan(&n))

	return n
}

type event struct {
	Kind    string         `json:"kind"`
	Payload map[string]any `json:"payload"`
}

func (f *fixture) events(t *testing.T) []event {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT kind, payload FROM notification_events ORDER BY occurred_at, id")
	require.NoError(t, err)
	defer rows.Close()
	events := []event{}
	for rows.Next() {
		var e event
		require.NoError(t, rows.Scan(&e.Kind, &e.Payload))
		events = append(events, e)
	}
	require.NoError(t, rows.Err())

	return events
}

// TestRecorderEmitsEvents は、録画を始めたとき、終えたとき、失敗したときに、通知するイベントを記録し、
// 正常に終えた録画だけを録画履歴に記録することを確認する (設計書 4.4、6.2)。
func TestRecorderEmitsEvents(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	tests := []struct {
		name string
		// tuner は、ストリームと、録画がそのストリームを使い始めるまで待つ関数を返す。
		tuner       func() (recording.StreamOpener, func(t *testing.T))
		wantKinds   []string
		wantHistory int
	}{
		{
			name: "録画を終えた",
			tuner: func() (recording.StreamOpener, func(t *testing.T)) {
				stream := newDrainedStream(data)

				return stream, stream.wait
			},
			wantKinds: []string{string(domain.NotificationKindRecordingStarted), string(domain.NotificationKindRecordingCompleted)}, wantHistory: 1,
		},
		{
			name: "チューナーサーバーに接続できず失敗した",
			tuner: func() (recording.StreamOpener, func(t *testing.T)) {
				stream := newAttemptedStream(failingStream{err: errors.New("connection refused")})

				return stream, stream.wait
			},
			wantKinds: []string{string(domain.NotificationKindRecordingStarted), string(domain.NotificationKindRecordingFailed)}, wantHistory: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			stream, started := tt.tuner()
			recorder, _ := f.newRecorder(t, stream, nil)
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			// 録画がストリームを使い始めてから、予定の終わりの後まで進める (#329)。
			started(t)
			f.clock.Advance(time.Hour)
			require.NoError(t, wait(t, done))

			events := f.events(t)
			kinds := make([]string, 0, len(events))
			for _, e := range events {
				kinds = append(kinds, e.Kind)
				assert.Equal(t, reservationName(t, f, reservationID), e.Payload["name"], e.Kind)
				assert.NotEmpty(t, e.Payload["recordingId"], e.Kind)
				assert.NotEmpty(t, e.Payload["serviceName"], e.Kind)
			}
			assert.Equal(t, tt.wantKinds, kinds)
			last := events[len(events)-1].Payload
			switch last["state"] {
			case string(domain.RecordingStateFailed):
				assert.Equal(t, string(domain.RecordingFailureReasonTunerServerUnreachable), last["reason"])
			default:
				// Webhook で録画ファイルを示せるよう、完了の通知にはセグメントのプール内のパスを載せる。
				files, ok := last["files"].([]any)
				require.True(t, ok)
				require.Len(t, files, 1)
				file, ok := files[0].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, poolID, file["poolId"])
			}
			assert.Equal(t, tt.wantHistory, f.historyCount(t))

			// 録画を消しても、録画履歴は残す (設計書 4.4)。
			_, err := f.pool.Exec(t.Context(), "DELETE FROM recordings WHERE reservation_id = $1", reservationID)
			require.NoError(t, err)
			assert.Equal(t, tt.wantHistory, f.historyCount(t))
		})
	}
}

func reservationName(t *testing.T, f *fixture, reservationID uuid.UUID) string {
	t.Helper()

	var name string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT name FROM reservations WHERE id = $1", reservationID).Scan(&name))

	return name
}

// TestRecorderUsesPoolSettings は、録画を書くプールを、設定した優先順位と容量の閾値で選ぶことを確認する (設計書 5.6)。
func TestRecorderUsesPoolSettings(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	tests := []struct {
		name string
		// settings は、プール ID ごとの優先順位と容量の閾値。
		settings map[string][2]int64
		want     string
	}{
		{name: "設定がなければ ID の順", settings: map[string][2]int64{}, want: "a"},
		{name: "優先順位の高いプール", settings: map[string][2]int64{"b": {10, 0}}, want: "b"},
		{name: "書くと閾値を下回るプールは選ばない", settings: map[string][2]int64{"b": {10, 1 << 40}}, want: "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			for id, setting := range tt.settings {
				_, err := f.pool.Exec(t.Context(), "INSERT INTO storage_pools (id, priority, min_free_bytes, updated_at) VALUES ($1, $2, $3, $4)",
					id, setting[0], setting[1], f.clock.Now())
				require.NoError(t, err)
			}
			tokyo, err := time.LoadLocation("Asia/Tokyo")
			require.NoError(t, err)
			store := kago.New(map[string]string{"a": t.TempDir(), "b": t.TempDir()}, func(string) (uint64, error) { return 1 << 40, nil })
			recorder := recording.NewRecorder(f.pool, f.clock, onceStream{data: data}, store, nil, tokyo, slog.New(slog.DiscardHandler),
				&recording.RecorderOptions{TuningTime: 0, Tick: 10 * time.Millisecond, RetryInterval: 20 * time.Millisecond, SyncFile: noSync})
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			require.Eventually(t, func() bool {
				return len(f.files(t, reservationID)) == 1
			}, waitTimeout, 10*time.Millisecond)
			f.clock.Advance(time.Hour)
			require.NoError(t, wait(t, done))

			var got string
			require.NoError(t, f.pool.QueryRow(t.Context(),
				"SELECT pool_id FROM recording_files WHERE kind = 'segment' AND recording_id = (SELECT id FROM recordings WHERE reservation_id = $1)",
				reservationID).Scan(&got))
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestRecorderSkipsUnwritablePool は、空き容量を取得できても書けないプールを選んだら、そのプールを外して選び直すことを確認する (#2380)。
func TestRecorderSkipsUnwritablePool(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	tests := []struct {
		name string
		// freeA は、書けるプール a の空き容量。書けないプール b は、優先順位を高くし、十分に空いているとする。
		freeA uint64
		want  recorded
		// wantPool は、セグメントを書いたプール。作れなければ空。
		wantPool string
	}{
		{
			name: "書けないプールを外して、ほかのプールに書く", freeA: 1 << 40,
			want: recorded{state: string(domain.RecordingStateCompleted), failureReason: nil, drops: 0}, wantPool: "a",
		},
		{
			// 容量が足りないのではなく、書けないプールしか選べないので、理由は保存先に書けないこととする。
			name: "ほかのプールに入らなければ、保存先に書けないことで失敗にする", freeA: 0,
			want: recorded{
				state: string(domain.RecordingStateFailed), failureReason: new(string(domain.RecordingFailureReasonStorageUnavailable)), drops: 0,
			},
			wantPool: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			_, err := f.pool.Exec(t.Context(), "INSERT INTO storage_pools (id, priority, min_free_bytes, updated_at) VALUES ('b', 10, 0, $1)",
				f.clock.Now())
			require.NoError(t, err)
			// b のマウント先をディレクトリでなく普通のファイルにして、空き容量は取得できるが、ファイルを作れないようにする。
			// 権限を外すのと違い、root で動かしても書けない。
			unwritable := filepath.Join(t.TempDir(), "unwritable")
			require.NoError(t, os.WriteFile(unwritable, nil, 0o600))
			dirA := t.TempDir()
			store := kago.New(map[string]string{"a": dirA, "b": unwritable}, func(mount string) (uint64, error) {
				if mount == dirA {
					return tt.freeA, nil
				}

				return 1 << 40, nil
			})
			tokyo, err := time.LoadLocation("Asia/Tokyo")
			require.NoError(t, err)
			logs := newMessageRecorder()
			recorder := recording.NewRecorder(f.pool, f.clock, onceStream{data: data}, store, nil, tokyo, slog.New(logs),
				&recording.RecorderOptions{TuningTime: 0, Tick: 10 * time.Millisecond, RetryInterval: 20 * time.Millisecond, SyncFile: noSync})
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			if tt.wantPool != "" {
				require.Eventually(t, func() bool {
					return len(f.files(t, reservationID)) == 1
				}, waitTimeout, 10*time.Millisecond)
			} else {
				logs.waitForMessage(t, "failed to create a recording file"+retrying)
			}
			f.clock.Advance(time.Hour)
			require.NoError(t, wait(t, done))

			got, _ := f.recording(t, reservationID)
			assert.Equal(t, tt.want, got)
			var pools []string
			require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT coalesce(array_agg(pool_id), '{}') FROM recording_files
				WHERE kind = 'segment' AND recording_id = (SELECT id FROM recordings WHERE reservation_id = $1)`, reservationID).Scan(&pools))
			if tt.wantPool == "" {
				assert.Empty(t, pools)
			} else {
				assert.Equal(t, []string{tt.wantPool}, pools)
			}
		})
	}
}

// silentReopen は、1 回目は onceStream と同じストリームを開き、2 回目からは何も流さないストリームを開く。
// 2 回目に開くときは、reopening を閉じてから、release が閉じられるまで待つ。
type silentReopen struct {
	onceStream

	opens     atomic.Int32
	reopening chan struct{}
	release   chan struct{}
}

func (s *silentReopen) OpenServiceStream(ctx context.Context, serviceID int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	opens := s.opens.Add(1)
	if opens == 1 {
		return s.onceStream.OpenServiceStream(ctx, serviceID, opts)
	}
	if opens == 2 {
		close(s.reopening)
		<-s.release
	}

	return onceStream{data: []byte{}}.OpenServiceStream(ctx, serviceID, opts)
}

var _ recording.StreamOpener = new(silentReopen)

// TestRecorderKeepsStorageFailureReason は、保存先に書けずにやり直している間に予定の終わりが来たら、
// 番組が放送中かを確認する前でも、保存先に書けないことを失敗の理由に残すことを確認する (#2805)。
func TestRecorderKeepsStorageFailureReason(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	unwritable := filepath.Join(t.TempDir(), "unwritable")
	require.NoError(t, os.WriteFile(unwritable, nil, 0o600))
	store := kago.New(map[string]string{poolID: unwritable}, func(string) (uint64, error) { return 1 << 40, nil })
	stream := &silentReopen{data: data, reopening: make(chan struct{}), release: make(chan struct{})}
	recorder := recording.NewRecorder(f.pool, f.clock, stream, store, nil, time.UTC, slog.New(slog.DiscardHandler),
		&recording.RecorderOptions{TuningTime: 0, Tick: 10 * time.Millisecond, RetryInterval: 20 * time.Millisecond, SyncFile: noSync})
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))

	// 開き直している間に、予定の終わりを過ぎさせる。
	select {
	case <-stream.reopening:
	case <-time.After(waitTimeout):
		require.FailNow(t, "the recorder did not reopen the stream")
	}
	f.clock.Advance(time.Hour)
	close(stream.release)
	require.NoError(t, wait(t, done))

	got, _ := f.recording(t, reservationID)
	assert.Equal(t, recorded{
		state: string(domain.RecordingStateFailed), failureReason: new(string(domain.RecordingFailureReasonStorageUnavailable)), drops: 0,
	}, got)
}

// TestRecorderContinuesAfterHandover は、止まる mikan から引き継いだときは、古い mikan と重なって録るので、
// 途切れた区間を記録しないことを確認する (設計書 5.4)。
func TestRecorderContinuesAfterHandover(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	recorder, _ := f.newRecorder(t, onceStream{data: data}, nil)
	assignmentID := id.New()
	stopOld, oldDone := f.sessionWith(t, recorder, &recording.Assignment{
		ID: assignmentID, ReservationID: reservationID, Priority: recording.Priority, Generation: 1, HandedOver: false, PreviousLeaseExpiresAt: nil,
	})
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		return len(f.files(t, reservationID)) == 1
	}, waitTimeout, 10*time.Millisecond)

	// 古い mikan が書いている間に、新しい mikan が引き継いで、2 つ目のセグメントを書き始める。
	f.clock.Advance(time.Minute)
	_, newDone := f.sessionWith(t, recorder, &recording.Assignment{
		ID: assignmentID, ReservationID: reservationID, Priority: recording.Priority, Generation: 2, HandedOver: true, PreviousLeaseExpiresAt: nil,
	})
	require.Eventually(t, func() bool {
		return f.segments(t, reservationID) == 2
	}, waitTimeout, 10*time.Millisecond)
	stopOld(recording.ErrHandedOver)
	require.ErrorIs(t, wait(t, oldDone), recording.ErrHandedOver)

	f.clock.Advance(time.Hour)
	require.NoError(t, wait(t, newDone))
	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStateCompleted), got.state)
	assert.Equal(t, gapsAndLost{gaps: 0, programLost: false}, f.gapsAndLost(t, reservationID))
}

// TestRecorderTakesOverFromCrashedMikan は、落ちた mikan の代わりに取ったときは、書きかけのセグメントを、
// ファイルの大きさと、最後に書き込んだ時刻で閉じ、そこからを途切れた区間とすることを確認する (設計書 5.4)。
func TestRecorderTakesOverFromCrashedMikan(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	recorder, dir := f.newRecorder(t, onceStream{data: data}, nil)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))

	// 落ちた mikan が、1000 バイトを書いたところで止まり、セグメントを書きかけのまま残したことにする。
	recordingID := id.New()
	startedAt := f.clock.Now()
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, protected, recorded_from, created_at, updated_at)
		SELECT $1, id, service_id, event_id, name, description, start_at, end_at, 'recording', false, $3, $3, $3
		FROM reservations WHERE id = $2`, recordingID, reservationID, startedAt)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "crashed.m2ts"), make([]byte, 1000), 0o600))
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'segment', $3, 'crashed.m2ts', 0, $4, NULL, $4)`, id.New(), recordingID, poolID, startedAt)
	require.NoError(t, err)

	// 落ちた mikan は、録画を始めてから 1 分後に最後に書き込み、その後に落ちた。
	lastRenewal := startedAt.Add(time.Minute)
	require.NoError(t, os.Chtimes(filepath.Join(dir, "crashed.m2ts"), lastRenewal, lastRenewal))
	f.clock.Advance(5 * time.Minute)
	_, done := f.sessionWith(t, recorder, &recording.Assignment{
		ID: id.New(), ReservationID: reservationID, Priority: recording.Priority, Generation: 2,
		HandedOver: false, PreviousLeaseExpiresAt: new(lastRenewal.Add(recording.DefaultLeaseTTL)),
	})
	require.Eventually(t, func() bool {
		return f.segments(t, reservationID) == 2
	}, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(time.Hour)
	require.NoError(t, wait(t, done))

	var crashed struct {
		size    int64
		endedAt time.Time
	}
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT size, ended_at FROM recording_files WHERE path = 'crashed.m2ts'").Scan(&crashed.size, &crashed.endedAt))
	assert.Equal(t, int64(1000), crashed.size)
	assert.True(t, lastRenewal.Equal(crashed.endedAt), crashed.endedAt)
	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStatePartial), got.state)
	var gapFrom time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT (gaps->0->>'from')::timestamptz FROM recordings WHERE id = $1", recordingID).Scan(&gapFrom))
	assert.True(t, lastRenewal.Equal(gapFrom), gapFrom)
}

// failOnceStream は、最初に開くときだけ失敗し、2 回目からは TS を 1 回だけ流す。
type failOnceStream struct {
	data   []byte
	opened *atomic.Int32
}

func (s failOnceStream) OpenServiceStream(ctx context.Context, serviceID int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	if s.opened.Add(1) == 1 {
		return nil, errors.New("connection refused")
	}

	return onceStream{data: s.data}.OpenServiceStream(ctx, serviceID, opts)
}

// TestRecorderHandoverGap は、引き継いだ mikan がストリームをすぐに開けなくても、古い mikan が書いている間は途切れた区間にせず、
// 古い mikan がもう止まっていれば、そのセグメントの終わりからを途切れた区間にすることを確認する (設計書 5.4)。
func TestRecorderHandoverGap(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	tests := []struct {
		name string
		// oldEnded は、古い mikan のセグメントを、止まって閉じたことにするかどうか。
		oldEnded bool
		wantGaps int
	}{
		{name: "古い mikan がまだ書いている", oldEnded: false, wantGaps: 0},
		{name: "古い mikan がもう止まった", oldEnded: true, wantGaps: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			recorder, dir := f.newRecorder(t, failOnceStream{data: data, opened: new(atomic.Int32)}, nil)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))

			// 古い mikan が書いているセグメントを用意する。
			recordingID := id.New()
			startedAt := f.clock.Now()
			_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
				state, protected, recorded_from, created_at, updated_at)
				SELECT $1, id, service_id, event_id, name, description, start_at, end_at, 'recording', false, $3, $3, $3
				FROM reservations WHERE id = $2`, recordingID, reservationID, startedAt)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "old.m2ts"), make([]byte, 1000), 0o600))
			var endedAt *time.Time
			// 古い mikan が書いている間は、ファイルに書き込み続ける。
			touch := func() {
				require.NoError(t, os.Chtimes(filepath.Join(dir, "old.m2ts"), f.clock.Now(), f.clock.Now()))
			}
			if tt.oldEnded {
				endedAt = new(startedAt.Add(time.Minute))
			}
			_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
				VALUES ($1, $2, 'segment', $3, 'old.m2ts', 1000, $4, $5, $4)`, id.New(), recordingID, poolID, startedAt, endedAt)
			require.NoError(t, err)

			f.clock.Advance(2 * time.Minute)
			if !tt.oldEnded {
				touch()
			}
			_, done := f.sessionWith(t, recorder, &recording.Assignment{
				ID: id.New(), ReservationID: reservationID, Priority: recording.Priority, Generation: 2, HandedOver: true, PreviousLeaseExpiresAt: nil,
			})
			require.Eventually(t, func() bool {
				return f.segments(t, reservationID) == 2
			}, waitTimeout, 10*time.Millisecond)
			if !tt.oldEnded {
				// 古い mikan は、新しい mikan がストリームを開いたのを見て止まる。
				_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET ended_at = $1 WHERE path = 'old.m2ts'", f.clock.Now())
				require.NoError(t, err)
			}
			f.clock.Advance(time.Hour)
			require.NoError(t, wait(t, done))
			assert.Equal(t, gapsAndLost{gaps: tt.wantGaps, programLost: false}, f.gapsAndLost(t, reservationID))
		})
	}
}

// TestRecorderHandoverEdgeCases は、引き継いだのに録れなかったときや、古い mikan が引き継ぎの最中に落ちたときに、
// 途切れた区間と録画の状態を正しく記録することを確認する (設計書 5.4)。
func TestRecorderHandoverEdgeCases(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	tests := []struct {
		name string
		// oldFile は、古い mikan が書いたセグメントを用意するかどうか。
		oldFile bool
		// oldEnded は、古い mikan のセグメントを閉じたことにするかどうか。閉じていなければ、書き込みが 5 分前に止まった (落ちた) ことにする。
		oldEnded bool
		// tuner は、新しい mikan のストリームと、録画がそのストリームを使い始めるまで待つ関数を返す。
		tuner     func() (recording.StreamOpener, func(t *testing.T))
		wantState domain.RecordingState
		wantGaps  int
	}{
		{
			name: "古い mikan が止まった後、新しい mikan がストリームを開けないまま終わる", oldFile: true, oldEnded: true,
			tuner: func() (recording.StreamOpener, func(t *testing.T)) {
				stream := newAttemptedStream(failingStream{err: errors.New("connection refused")})

				return stream, stream.wait
			},
			wantState: domain.RecordingStatePartial, wantGaps: 1,
		},
		{
			name: "古い mikan がまだ何も書いていないときに引き継ぎ、開けないまま終わる", oldFile: false, oldEnded: false,
			tuner: func() (recording.StreamOpener, func(t *testing.T)) {
				stream := newAttemptedStream(failingStream{err: errors.New("connection refused")})

				return stream, stream.wait
			},
			wantState: domain.RecordingStateFailed, wantGaps: 0,
		},
		{
			name: "古い mikan が引き継ぎの最中に落ちた", oldFile: true, oldEnded: false,
			tuner: func() (recording.StreamOpener, func(t *testing.T)) {
				stream := newDrainedStream(data)

				return stream, stream.wait
			},
			wantState: domain.RecordingStatePartial, wantGaps: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			stream, started := tt.tuner()
			recorder, dir := f.newRecorder(t, stream, nil)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			startedAt := f.clock.Now()
			if tt.oldFile {
				recordingID := id.New()
				_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
					state, protected, recorded_from, created_at, updated_at)
					SELECT $1, id, service_id, event_id, name, description, start_at, end_at, 'recording', false, $3, $3, $3
					FROM reservations WHERE id = $2`, recordingID, reservationID, startedAt)
				require.NoError(t, err)
				path := filepath.Join(dir, "old.m2ts")
				require.NoError(t, os.WriteFile(path, make([]byte, 1000), 0o600))
				lastWrite := startedAt.Add(time.Minute)
				require.NoError(t, os.Chtimes(path, lastWrite, lastWrite))
				var endedAt *time.Time
				if tt.oldEnded {
					endedAt = &lastWrite
				}
				_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
					VALUES ($1, $2, 'segment', $3, 'old.m2ts', 1000, $4, $5, $4)`, id.New(), recordingID, poolID, startedAt, endedAt)
				require.NoError(t, err)
			}

			f.clock.Advance(6 * time.Minute)
			_, done := f.sessionWith(t, recorder, &recording.Assignment{
				ID: id.New(), ReservationID: reservationID, Priority: recording.Priority, Generation: 2, HandedOver: true, PreviousLeaseExpiresAt: nil,
			})
			// 録画がストリームを使い始めてから、予定の終わりの後まで進める。決まった時間だけ待つと、混んだ CI では、
			// 録画が始まる前に時計が進み、録画が予定の過ぎた予約として何もせずに戻ることがある (#329)。
			started(t)
			f.clock.Advance(time.Hour)
			require.NoError(t, wait(t, done))

			got, _ := f.recording(t, reservationID)
			assert.Equal(t, string(tt.wantState), got.state)
			assert.Equal(t, gapsAndLost{gaps: tt.wantGaps, programLost: false}, f.gapsAndLost(t, reservationID))
			if tt.oldFile {
				var closed bool
				require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT ended_at IS NOT NULL FROM recording_files WHERE path = 'old.m2ts'").Scan(&closed))
				assert.True(t, closed, "the abandoned segment is closed")
			}
		})
	}
}

// TestRecorderLeavesFinishingToCurrentGeneration は、ほかの mikan が担当を取った後に予定の終わりが来ても、
// 古い世代の mikan は録画を終えず、今の世代の mikan に任せることを確認する。
func TestRecorderLeavesFinishingToCurrentGeneration(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.assignOne(t)
	var assignmentID uuid.UUID
	require.NoError(t, f.pool.QueryRow(t.Context(), "UPDATE recording_assignments SET generation = 1 WHERE reservation_id = $1 RETURNING id",
		reservationID).Scan(&assignmentID))
	recorder, _ := f.newRecorder(t, onceStream{data: data}, nil)
	_, done := f.sessionWith(t, recorder, &recording.Assignment{
		ID: assignmentID, ReservationID: reservationID, Priority: recording.Priority, Generation: 1, HandedOver: false, PreviousLeaseExpiresAt: nil,
	})
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		return len(f.files(t, reservationID)) == 1
	}, waitTimeout, 10*time.Millisecond)

	// ほかの mikan が、世代 2 で取った。
	_, err = f.pool.Exec(t.Context(), "UPDATE recording_assignments SET generation = 2 WHERE id = $1", assignmentID)
	require.NoError(t, err)
	f.clock.Advance(time.Hour)
	require.NoError(t, wait(t, done))

	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStateRecording), got.state, domain.InvariantStaleGenerationRejected)
	assert.Empty(t, f.events(t)[1:], domain.InvariantStaleGenerationRejected)
}

// TestRecorderRecordsTrailingGap は、ストリームが切れたまま開き直せずに予定の終わりが来たら、
// 最後のセグメントの終わりから予定の終わりまでを、途切れた区間にすることを確認する。
func TestRecorderRecordsTrailingGap(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	opened := new(atomic.Int32)
	// 最初に開いたストリームは少しだけ流して切れ、その後は開けない。
	stream := flakyStream{head: data[:188*1000], data: nil, opened: opened, reopen: func() {}}
	recorder, _ := f.newRecorder(t, cutThenFail{flaky: stream}, nil)
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		return opened.Load() >= 2
	}, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(time.Hour)
	require.NoError(t, wait(t, done))

	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStatePartial), got.state)
	var gap struct {
		From time.Time `json:"from"`
		To   time.Time `json:"to"`
	}
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT gaps->0 FROM recordings WHERE reservation_id = $1", reservationID).Scan(&gap))
	assert.True(t, f.clock.Now().Equal(gap.To), "the gap lasts until the end")
}

// cutThenFail は、最初は flaky の最初のストリームを返し、2 回目からは開けない。
type cutThenFail struct{ flaky flakyStream }

func (s cutThenFail) OpenServiceStream(ctx context.Context, serviceID int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	if s.flaky.opened.Load() == 0 {
		return s.flaky.OpenServiceStream(ctx, serviceID, opts)
	}
	s.flaky.opened.Add(1)

	return nil, errors.New("connection refused")
}

// TestRecorderWaitsThroughDatabaseErrors は、録画を始めるのを待つ間に、予約を一時的に読めなくても、録画を諦めないことを確認する (#516)。
// 諦めると、担当が終わったことになり、録画されない。
func TestRecorderWaitsThroughDatabaseErrors(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	recorder, _ := f.newRecorder(t, f.tuner, nil)
	// 予約を読むクエリが失敗するよう、サービスのテーブルの名前を一時的に変える。
	_, err := f.pool.Exec(t.Context(), "ALTER TABLE services RENAME TO services_unavailable")
	require.NoError(t, err)
	_, done := f.session(t, recorder, reservationID)

	select {
	case err := <-done:
		t.Fatalf("the recording session gave up on a database error: %v", err)
	case <-time.After(200 * time.Millisecond):
	}

	_, err = f.pool.Exec(t.Context(), "ALTER TABLE services_unavailable RENAME TO services")
	require.NoError(t, err)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		_, started := f.recording(t, reservationID)

		return started
	}, waitTimeout, 10*time.Millisecond)
}

// TestRecorderRecordsLateStartAsGap は、録画を始めるのが予定の開始より 30 秒を超えて遅れたら、冒頭の欠けを途切れた区間にし、
// 途切れあり (partial) にすることを確認する (#517)。完了にすると録画履歴に載り、重複の回避で再放送も録らなくなる。
func TestRecorderRecordsLateStartAsGap(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	tests := []struct {
		name string
		// late は、予定の開始から、mikan が担当を取るまでの遅れ。
		late      time.Duration
		wantState domain.RecordingState
		wantGaps  int
	}{
		{name: "2 分遅れた", late: 2 * time.Minute, wantState: domain.RecordingStatePartial, wantGaps: 1},
		{name: "遅れが 30 秒以内", late: 20 * time.Second, wantState: domain.RecordingStateCompleted, wantGaps: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			recorder, _ := f.newRecorder(t, onceStream{data: data}, nil)
			f.clock.Advance(plannedStart().Add(tt.late).Sub(f.clock.Now()))
			_, done := f.session(t, recorder, reservationID)
			require.Eventually(t, func() bool {
				return len(f.files(t, reservationID)) == 1
			}, waitTimeout, 10*time.Millisecond)

			f.clock.Advance(programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second).Sub(f.clock.Now()))
			require.NoError(t, wait(t, done))
			got, _ := f.recording(t, reservationID)
			assert.Equal(t, string(tt.wantState), got.state)
			assert.Equal(t, gapsAndLost{gaps: tt.wantGaps, programLost: false}, f.gapsAndLost(t, reservationID))
		})
	}
}

// TestRecorderReselectsPoolForRemainingTime は、録画の途中で開き直すときに、保存先を、番組の全長ではなく残りの時間の
// 推定サイズで選び直すことを確認する (#519)。全長で選ぶと、終盤ほど選べるプールがなくなり、それまで録れていても失敗していた。
func TestRecorderReselectsPoolForRemainingTime(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	// 始めは十分に空いているが、終わりの 5 分前に切れて開き直すときには、残りの 5 分の分 (約 0.9 GB) しか空いていない。
	free := new(atomic.Uint64)
	free.Store(1 << 40)
	opened := new(atomic.Int32)
	stream := flakyStream{head: data[:188*1000], data: data, opened: opened, reopen: func() {
		free.Store(2 << 30)
		f.clock.Advance(programStart().Add(25 * time.Minute).Sub(f.clock.Now()))
	}}
	recorder, _ := f.newRecorder(t, stream, func(string) (uint64, error) { return free.Load(), nil })
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		return f.segments(t, reservationID) == 2
	}, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(time.Hour)

	require.NoError(t, wait(t, done))
	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStatePartial), got.state)
}

// TestRecorderRetriesSegmentAfterStorageError は、録画の途中で新しいセグメントを作れなくても、録画を失敗にせず、
// 作れるようになるまでやり直して続きを録り、途切れた区間を記録することを確認する (#519)。
func TestRecorderRetriesSegmentAfterStorageError(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	// 開き直すときに、一時的に空きがなくなる。
	free := new(atomic.Uint64)
	free.Store(1 << 40)
	opened := new(atomic.Int32)
	stream := flakyStream{head: data[:188*1000], data: data, opened: opened, reopen: func() {
		if opened.Load() == 2 {
			free.Store(0)
		}
		f.clock.Advance(time.Second)
	}}
	recorder, _ := f.newRecorder(t, stream, func(string) (uint64, error) { return free.Load(), nil })
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		return opened.Load() >= 2
	}, waitTimeout, 10*time.Millisecond)

	// 録画を失敗にせず、やり直している間に空きができる。
	time.Sleep(100 * time.Millisecond)
	got, _ := f.recording(t, reservationID)
	require.Equal(t, string(domain.RecordingStateRecording), got.state)
	free.Store(1 << 40)
	require.Eventually(t, func() bool {
		return f.segments(t, reservationID) == 2
	}, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(time.Hour)

	require.NoError(t, wait(t, done))
	got, _ = f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStatePartial), got.state)
}

// TestRecorderRetriesSegmentOnResume は、続きを録る mikan が、最初のセグメントを作れなくても、前の mikan が録った分があれば、
// 録画を失敗にせず、作れるようになるまでやり直すことを確認する (#519)。
func TestRecorderRetriesSegmentOnResume(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	free := new(atomic.Uint64)
	free.Store(1 << 40)
	stream := newDrainedStream(data)
	recorder, _ := f.newRecorder(t, stream, func(string) (uint64, error) { return free.Load(), nil })
	stop, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	stream.wait(t)
	stop(recording.ErrLeaseLost)
	require.ErrorIs(t, wait(t, done), recording.ErrLeaseLost)

	// 続きを録る mikan が始めるときに、保存先に空きがない。
	free.Store(0)
	f.clock.Advance(time.Minute)
	_, done = f.session(t, recorder, reservationID)
	time.Sleep(200 * time.Millisecond)
	got, _ := f.recording(t, reservationID)
	require.Equal(t, string(domain.RecordingStateRecording), got.state)

	free.Store(1 << 40)
	require.Eventually(t, func() bool {
		return f.segments(t, reservationID) == 2
	}, waitTimeout, 10*time.Millisecond)
	stream.wait(t)
	f.clock.Advance(time.Hour)
	require.NoError(t, wait(t, done))
	got, _ = f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStatePartial), got.state)
}

// TestRecorderReleasesWhenUnableToRecord は、録画できない理由がこの mikan にあり、ほかに mikan が動いていれば、
// 録画を失敗にせず、ErrRecorderUnavailable を返して担当を手放させることを確認する (#524)。
// 理由は、ほかの mikan も録れなかったときのために、録画の行に残す。ほかに mikan がいなければ、今までどおり自分で扱う。
func TestRecorderReleasesWhenUnableToRecord(t *testing.T) {
	t.Parallel()

	onePeer := func(context.Context) (int, error) { return 1, nil }
	tests := []struct {
		name string
		// prepare は、録画できない状態にし、Recorder と、録画が開こうとするのを待つストリームを作る。
		prepare func(t *testing.T, f *fixture, reservationID uuid.UUID) (*recording.Recorder, *attemptedStream)
		reason  domain.RecordingFailureReason
		// detail は、理由と一緒に残すエラーの本文に含まれるはずの文字列 (#1467)。
		detail string
		// attempts は、時計を進める前に待つ、開こうとする回数。advance は、その後に進める時間。0 なら、待たずに進めない。
		attempts int
		advance  time.Duration
	}{
		{name: "プールがマウントされていない", prepare: func(t *testing.T, f *fixture, reservationID uuid.UUID) (*recording.Recorder, *attemptedStream) {
			t.Helper()

			_, err := f.pool.Exec(t.Context(), `UPDATE reservations SET settings = '{"poolId": "elsewhere"}' WHERE id = $1`, reservationID)
			require.NoError(t, err)
			stream := newAttemptedStream(f.tuner)
			recorder, _ := f.newRecorderWithPeers(t, stream, nil, onePeer)

			return recorder, stream
		}, reason: domain.RecordingFailureReasonStorageUnavailable, detail: kago.ErrPoolNotMounted.Error(), attempts: 0, advance: 0},
		{name: "チューナーサーバーにつながらないまま 30 秒が過ぎた", prepare: func(t *testing.T, f *fixture, _ uuid.UUID) (*recording.Recorder, *attemptedStream) {
			t.Helper()

			stream := newAttemptedStream(failingStream{err: errors.New("connection refused")})
			recorder, _ := f.newRecorderWithPeers(t, stream, nil, onePeer)

			return recorder, stream
		}, reason: domain.RecordingFailureReasonTunerServerUnreachable, detail: connectionRefused, attempts: 2, advance: 31 * time.Second},
		{name: "何も届かないセグメントを消した後、チューナーサーバーにつながらないまま 30 秒が過ぎた", prepare: func(t *testing.T, f *fixture, _ uuid.UUID) (*recording.Recorder, *attemptedStream) {
			t.Helper()

			empty := flakyStream{head: []byte{}, data: nil, opened: new(atomic.Int32), reopen: func() {}}
			stream := newAttemptedStream(cutThenFail{flaky: empty})
			recorder, _ := f.newRecorderWithPeers(t, stream, nil, onePeer)

			return recorder, stream
		}, reason: domain.RecordingFailureReasonTunerServerUnreachable, detail: connectionRefused, attempts: 3, advance: 31 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			recorder, stream := tt.prepare(t, f, reservationID)
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			// つながらなくなった時刻を保存してから、時計を進める。開こうとした合図は、つながらなかったと分かる前に出るので、
			// つながらなくなってから 2 回目に開こうとするまで待つ。
			for range tt.attempts {
				stream.wait(t)
			}
			f.clock.Advance(tt.advance)

			require.ErrorIs(t, wait(t, done), recording.ErrRecorderUnavailable)
			got, _ := f.recording(t, reservationID)
			assert.Equal(t, recorded{state: string(domain.RecordingStateRecording), failureReason: new(string(tt.reason)), drops: 0}, got)
			detail := f.failureDetail(t, reservationID)
			require.NotNil(t, detail)
			assert.Contains(t, *detail, tt.detail)
		})
	}
}

// TestRecorderFlushesLowBitrateStreams は、ビットレートが低くても、書き込みのバッファを一定の時間ごとにフラッシュし、
// 録画ファイルの更新時刻を遅らせないことを確認する (#525)。遅れると、落ちた mikan のものとみなして早すぎる時刻で閉じ、
// 実際にはない途切れを記録していた。
func TestRecorderFlushesLowBitrateStreams(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	stream := &endingStream{data: data[:188*50], close: make(chan struct{}), opened: new(atomic.Int32)}
	recorder, dir := f.newRecorder(t, stream, nil)
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		return len(f.files(t, reservationID)) == 1
	}, waitTimeout, 10*time.Millisecond)

	// ストリームを閉じる前に、時計を進めると、書いた分がファイルに出る。
	segmentPath := f.files(t, reservationID)[0].path
	require.Eventually(t, func() bool {
		f.clock.Advance(time.Second)
		info, err := os.Stat(filepath.Join(dir, segmentPath))

		return err == nil && info.Size() == int64(188*50)
	}, waitTimeout, 10*time.Millisecond)

	close(stream.close)
	f.clock.Advance(time.Hour)
	require.NoError(t, wait(t, done))
}
