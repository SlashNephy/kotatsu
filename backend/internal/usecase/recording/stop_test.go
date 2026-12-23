package recording_test

import (
	"fmt"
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

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
)

// stopping は、録画中の予約を、ユーザーが中止する操作。
type stopping struct {
	name string
	stop func(t *testing.T, f *fixture, reservationID uuid.UUID)
}

// stoppings は、手動の予約を消す操作と、予約を無効にする操作 (ルール予約の削除も、無効にする) を返す。
func stoppings() []stopping {
	return []stopping{
		{name: "予約を消す", stop: func(t *testing.T, f *fixture, reservationID uuid.UUID) {
			t.Helper()

			require.NoError(t, f.reservations.Delete(t.Context(), f.pool, audit.System("test"), reservationID))
		}},
		{name: "予約を無効にする", stop: func(t *testing.T, f *fixture, reservationID uuid.UUID) {
			t.Helper()

			_, err := f.reservations.Update(t.Context(), f.pool, audit.System("test"), reservationID, &reserve.Update{Enabled: new(false)})
			require.NoError(t, err)
		}},
	}
}

// assertStopped は、録画 recordingID が中止になり、確定した名前のファイルが n 個残り、中止だけを通知し、失敗に数えていないことを確認する。
func (f *fixture) assertStopped(t *testing.T, dir string, recordingID uuid.UUID, n int) {
	t.Helper()

	var state string
	var reason *string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT state, failure_reason FROM recordings WHERE id = $1", recordingID).Scan(&state, &reason))
	assert.Equal(t, string(domain.RecordingStateStopped), state)
	assert.Nil(t, reason)
	rows, err := f.pool.Query(t.Context(), "SELECT path, size, ended_at IS NOT NULL FROM recording_files WHERE recording_id = $1", recordingID)
	require.NoError(t, err)
	defer rows.Close()
	files := 0
	for rows.Next() {
		var path string
		var size int64
		var closed bool
		require.NoError(t, rows.Scan(&path, &size, &closed))
		assert.True(t, closed, "the file is still open")
		assert.False(t, strings.HasSuffix(path, ".part"), "the name is not settled: %s", path)
		assert.FileExists(t, filepath.Join(dir, path))
		assert.Positive(t, size)
		files++
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, n, files)

	kinds := []string{}
	for _, e := range f.events(t) {
		if e.Kind != string(domain.NotificationKindRecordingStarted) {
			kinds = append(kinds, e.Kind)
		}
	}
	// neko が中止にした後で mikan も終えると、後処理をやり直すので、中止を 2 回通知する。
	assert.Equal(t, []string{string(domain.NotificationKindRecordingStopped)}, slices.Compact(kinds))
	for _, reason := range domain.RecordingFailureReasonValues() {
		count, _ := f.failures(t, reason)
		assert.Zero(t, count, reason)
	}
	assert.Zero(t, f.historyCount(t), "a stopped recording is not treated as recorded")
}

// recordingIDOf は、予約の録画の ID を返す。予約を消すと、録画の reservation_id は NULL になるので、中止する前に読む。
func (f *fixture) recordingIDOf(t *testing.T, reservationID uuid.UUID) uuid.UUID {
	t.Helper()

	var recordingID uuid.UUID
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT id FROM recordings WHERE reservation_id = $1", reservationID).Scan(&recordingID))

	return recordingID
}

// TestRecorderStopsWhenReservationIsRemoved は、録画中に中止すると、予定の終わりを待たずにその時点で止まり、録れたファイルが残ることを確認する。
func TestRecorderStopsWhenReservationIsRemoved(t *testing.T) {
	t.Parallel()

	for _, tt := range stoppings() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			data, err := os.ReadFile("../../../testdata/ts/test.ts")
			require.NoError(t, err)
			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			stream := newDrainedStream(data)
			recorder, dir := f.newRecorder(t, stream, nil)
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			stream.wait(t)
			recordingID := f.recordingIDOf(t, reservationID)
			f.clock.Advance(5 * time.Minute)
			stoppedAt := f.clock.Now()

			tt.stop(t, f, reservationID)
			// 時計を進めなくても止まる。
			require.NoError(t, wait(t, done))

			f.assertStopped(t, dir, recordingID, 1)
			var until time.Time
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT recorded_until FROM recordings WHERE id = $1", recordingID).Scan(&until))
			assert.True(t, until.Equal(stoppedAt), "recorded until %s, stopped at %s", until, stoppedAt)
		})
	}
}

// TestRecorderStopsWhenReservationIsRemovedOffline は、録画している mikan が DB に届かない間に中止されたら、予定の終わりまで録っても、
// 完了にせず中止にすることを確認する (#2968)。
// mikan が DB に届くようになる前に、neko が録画を終えていても、同じく中止になる。
func TestRecorderStopsWhenReservationIsRemovedOffline(t *testing.T) {
	t.Parallel()

	type test struct {
		stopping

		// finishedByNeko なら、mikan が DB に届く前に、neko が録画を終える。
		finishedByNeko bool
	}
	tests := make([]test, 0, 4)
	for _, s := range stoppings() {
		tests = append(tests, test{stopping: s, finishedByNeko: false}, test{stopping: s, finishedByNeko: true})
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s/neko=%t", tt.name, tt.finishedByNeko), func(t *testing.T) {
			t.Parallel()

			data, err := os.ReadFile("../../../testdata/ts/test.ts")
			require.NoError(t, err)
			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			stream := newDrainedStream(data)
			logs := newMessageRecorder()
			db := databasetest.NewSwitch(t, f.pool)
			recorder, dir := f.newRecorderOn(t, db.Pool, stream, nil, nil, slog.New(logs))
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			stream.wait(t)
			recordingID := f.recordingIDOf(t, reservationID)

			db.Down()
			logs.waitForMessage(t, "failed to reload the reservation")
			tt.stop(t, f, reservationID)
			f.clock.Advance(time.Hour)
			logs.waitForMessage(t, "the database operation failed; retrying")
			if tt.finishedByNeko {
				require.Equal(t, 1, f.schedule(t).Failed)
			}
			db.Up()
			require.NoError(t, wait(t, done))

			f.assertStopped(t, dir, recordingID, 1)
		})
	}
}

// TestRecorderKeepsFileWhenStoppedBeforeSaving は、DB に届かずに録り始めて、録画を記録する前に予約を消されても、
// 録れたファイルを、中止した録画として残すことを確認する。
func TestRecorderKeepsFileWhenStoppedBeforeSaving(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	stream := newDrainedStream(data)
	logs := newMessageRecorder()
	db := databasetest.NewSwitch(t, f.pool)
	recorder, dir := f.newRecorderOn(t, db.Pool, stream, nil, nil, slog.New(logs))
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Add(-time.Minute).Sub(f.clock.Now()))
	time.Sleep(100 * time.Millisecond)
	db.Down()
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	stream.wait(t)
	stoppings()[0].stop(t, f, reservationID)
	f.clock.Advance(time.Hour)
	logs.waitForMessage(t, "the database operation failed; retrying")
	db.Up()
	require.NoError(t, wait(t, done))

	var recordingID uuid.UUID
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT id FROM recordings").Scan(&recordingID))
	f.assertStopped(t, dir, recordingID, 1)
	// 予約がないので届ける相手が分からない。開始を通知すると、全員に届く。
	for _, e := range f.events(t) {
		assert.NotEqual(t, string(domain.NotificationKindRecordingStarted), e.Kind)
	}
}

// TestRecorderStopsRecordingLeftByCrashedMikan は、録っていた mikan が落ちて、予約を無効にされた後に割り振りを取った mikan が、
// 予定の終わりを待たずに、残った書きかけのファイルを閉じて中止にすることを確認する。
func TestRecorderStopsRecordingLeftByCrashedMikan(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	f.insertRecording(t.Context(), t, reservationID)
	recordingID := f.recordingIDOf(t, reservationID)
	start, end := programStart(), programStart().Add(30*time.Minute)
	_, err := f.pool.Exec(t.Context(), `UPDATE recordings SET state = 'recording', recorded_until = NULL, recorded_from = $2, start_at = $2, end_at = $3
		WHERE id = $1`, recordingID, start, end)
	require.NoError(t, err)
	recorder, dir := f.newRecorder(t, f.tuner, nil)
	lastWrite := start.Add(5 * time.Minute)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "left.m2ts.part"), make([]byte, 5000), 0o600))
	require.NoError(t, os.Chtimes(filepath.Join(dir, "left.m2ts.part"), lastWrite, lastWrite))
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'segment', $3, 'left.m2ts.part', 188, $4, NULL, $4)`, id.New(), recordingID, poolID, start)
	require.NoError(t, err)
	stoppings()[1].stop(t, f, reservationID)
	takenAt := start.Add(6 * time.Minute)
	f.clock.Advance(takenAt.Sub(f.clock.Now()))

	_, done := f.session(t, recorder, reservationID)
	require.NoError(t, wait(t, done))

	f.assertStopped(t, dir, recordingID, 1)
	var until time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT recorded_until FROM recordings WHERE id = $1", recordingID).Scan(&until))
	assert.True(t, until.Equal(takenAt), "recorded until %s", until)
}

// TestSchedulerStopsStuckRecordings は、録画していた mikan がいなくなったまま、予約を消したか無効にした録画を、
// 失敗ではなく中止にすることを確認する。
func TestSchedulerStopsStuckRecordings(t *testing.T) {
	t.Parallel()

	for _, tt := range stoppings() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			f.insertRecording(t.Context(), t, reservationID)
			recordingID := f.recordingIDOf(t, reservationID)
			// 手放した mikan が残した理由があっても、中止なら残さない。
			_, err := f.pool.Exec(t.Context(), `UPDATE recordings SET state = 'recording', recorded_until = NULL, failure_reason = 'tuner_unavailable', failure_detail = 'busy' WHERE id = $1`, recordingID)
			require.NoError(t, err)
			tt.stop(t, f, reservationID)
			f.clock.Advance(programStart().Add(2 * time.Hour).Sub(f.clock.Now()))

			for range 2 {
				f.schedule(t)
			}

			f.assertStopped(t, "", recordingID, 0)
			var detail *string
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT failure_detail FROM recordings WHERE id = $1", recordingID).Scan(&detail))
			assert.Nil(t, detail)
			// 予約を消した録画でも、もとになったルールを空の配列で載せる。
			events := f.events(t)
			require.NotEmpty(t, events)
			assert.Equal(t, []any{}, events[len(events)-1].Payload["rules"])
		})
	}
}

// TestSchedulerTurnsCancelledRecordingsIntoStopped は、「中止」を足す前のバイナリが失敗 (cancelled) として書いた録画だけを、中止に直すことを確認する。
func TestSchedulerTurnsCancelledRecordingsIntoStopped(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	insert := func(reason domain.RecordingFailureReason) uuid.UUID {
		recordingID := id.New()
		_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, name, description, start_at, end_at,
			state, failure_reason, recorded_from, recorded_until, created_at, updated_at)
			VALUES ($1, NULL, $2, '録画', '', $3, $3, 'failed', $4, $3, $3, $3, $3)`, recordingID, grService(0), programStart(), string(reason))
		require.NoError(t, err)

		return recordingID
	}
	cancelled, interrupted := insert(domain.RecordingFailureReasonCancelled), insert(domain.RecordingFailureReasonStreamInterrupted)

	f.schedule(t)

	state := func(recordingID uuid.UUID) (string, *string) {
		var state string
		var reason *string
		require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT state, failure_reason FROM recordings WHERE id = $1", recordingID).Scan(&state, &reason))

		return state, reason
	}
	got, reason := state(cancelled)
	assert.Equal(t, string(domain.RecordingStateStopped), got)
	assert.Nil(t, reason)
	got, reason = state(interrupted)
	assert.Equal(t, string(domain.RecordingStateFailed), got)
	assert.Equal(t, new(string(domain.RecordingFailureReasonStreamInterrupted)), reason)
	assert.Empty(t, f.events(t))
}
