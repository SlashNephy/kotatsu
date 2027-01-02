package recording_test

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/episode"
	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
	"github.com/SlashNephy/kotatsu/internal/usecase/tunerstate"
)

const grNetworkID = 0x7FE0

// grService は、偽チューナーサーバーの地上波の 3 つのチャンネルの、i 番目のサービスの ID を返す。地上波のチューナーは 2 本ある。
func grService(i int) int64 {
	serviceIDs := []int{0x0400, 0x0408, 0x0410}

	return faketuner.ServiceItemID(grNetworkID+i, serviceIDs[i])
}

func testNow() time.Time {
	return time.Date(2026, 10, 10, 12, 10, 0, 0, time.UTC)
}

// programStart は、予約する番組 (eventId 6) の開始時刻。
func programStart() time.Time {
	return time.Date(2026, 10, 10, 13, 30, 0, 0, time.UTC)
}

func noGuard(context.Context, pgx.Tx) error { return nil }

type fixture struct {
	pool         *pgxpool.Pool
	tuner        *mirakurun.Client
	clock        *clocktest.Fake
	reservations *reserve.Reservations
	assigner     *assign.Runner
	scheduler    *recording.Scheduler
	// persistentErrorRetry は、作る Recorder が、DB のエラーをやり直す時間の上限。0 なら既定値にする。
	persistentErrorRetry time.Duration
	// retryInterval は、作る Recorder が、ストリームを開き直す間隔。
	retryInterval time.Duration
	// syncFile は、作る Recorder が、閉じるファイルをディスクに書き終えるまで待つ関数。
	syncFile func(file *os.File) error
}

// newFixture は、偽チューナーサーバーの EPG とチューナーの構成を、12:10 の時点で取り込んだ DB を用意する。
func newFixture(t *testing.T) *fixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	// 録画のテストのため、本物の TS を流す。
	stream, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	server := httptest.NewServer(faketuner.New(faketuner.DefaultOptions(testNow(), stream)))
	t.Cleanup(server.Close)
	client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
	require.NoError(t, err)
	clk := clocktest.NewFake(testNow())
	_, err = epg.NewReconciler(pool, client, clk, noGuard).SyncAll(t.Context())
	require.NoError(t, err)
	require.NoError(t, tunerstate.NewMonitor(pool, client, clk, noGuard, slog.New(slog.DiscardHandler), nil).Check(t.Context()))

	return &fixture{
		pool:                 pool,
		tuner:                client,
		clock:                clk,
		reservations:         reserve.NewReservations(clk, audit.NewRecorder(clk)),
		assigner:             assign.NewRunner(pool, clk, noGuard, slog.New(slog.DiscardHandler), nil, nil),
		scheduler:            recording.NewScheduler(pool, clk, noGuard, slog.New(slog.DiscardHandler), nil),
		persistentErrorRetry: 0,
		retryInterval:        20 * time.Millisecond,
		syncFile:             noSync,
	}
}

// streaming は、モックのチューナーサーバーのストリームを、誰かが開いているかどうかを返す。
func (f *fixture) streaming(t *testing.T) bool {
	t.Helper()

	tuners, err := f.tuner.Tuners(t.Context())
	require.NoError(t, err)

	return slices.ContainsFunc(tuners, func(tuner *tunerserver.Tuner) bool { return len(tuner.Users) > 0 })
}

// reserve は、地上波の i 番目のサービスの、13:30 に始まる番組を予約し、チューナーを割り当てる。
func (f *fixture) reserve(t *testing.T, service int) uuid.UUID {
	t.Helper()

	return f.reserveEvent(t, service, 6)
}

// reserveEvent は、地上波の i 番目のサービスの、eventId の番組を予約し、チューナーを割り当てる。番組は 30 分ごとに並び、eventId 6 が 13:30 に始まる。
func (f *fixture) reserveEvent(t *testing.T, service int, eventID int64) uuid.UUID {
	t.Helper()

	reservation, _, err := f.reservations.CreateProgram(t.Context(), f.pool, audit.System("test"), &reserve.ProgramInput{
		ServiceID: grService(service), EventID: eventID, FollowEventRelay: true, Overrides: nil,
	})
	require.NoError(t, err)
	_, err = f.assigner.RunOnce(t.Context())
	require.NoError(t, err)

	return reservation.ID
}

// reserveTime は、地上波の最初のサービス (grService(0)) の、13:30 から 9 分の時刻予約を作り、チューナーを割り当てる。番組に結びつかないので、
// 録画は EIT[p/f] で放送を確認しない。
func (f *fixture) reserveTime(t *testing.T) uuid.UUID {
	t.Helper()

	reservation, err := f.reservations.CreateTime(t.Context(), f.pool, audit.System("test"), &reserve.TimeInput{
		ServiceID: grService(0), StartAt: programStart(), EndAt: programStart().Add(9 * time.Minute), Name: "", Overrides: nil,
	})
	require.NoError(t, err)
	_, err = f.assigner.RunOnce(t.Context())
	require.NoError(t, err)

	return reservation.ID
}

func (f *fixture) schedule(t *testing.T) *recording.ScheduleResult {
	t.Helper()

	result, err := f.scheduler.RunOnce(t.Context())
	require.NoError(t, err)

	return result
}

// assigned は、担当の行のある予約と、その優先度を返す。
func (f *fixture) assigned(t *testing.T) map[uuid.UUID]int32 {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT reservation_id, priority FROM recording_assignments WHERE state = 'waiting' AND generation = 0 AND holder IS NULL")
	require.NoError(t, err)
	defer rows.Close()
	got := map[uuid.UUID]int32{}
	for rows.Next() {
		var (
			reservationID uuid.UUID
			priority      int32
		)
		require.NoError(t, rows.Scan(&reservationID, &priority))
		got[reservationID] = priority
	}
	require.NoError(t, rows.Err())

	return got
}

func (f *fixture) version(t *testing.T) int64 {
	t.Helper()

	var version int64
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT coalesce((SELECT version FROM change_versions WHERE channel = $1), 0)", recording.NotifyChannel).Scan(&version))

	return version
}

// recordingsVersion は、録画の変更の通知のバージョンを返す (#868)。
func (f *fixture) recordingsVersion(t *testing.T) int64 {
	t.Helper()

	var version int64
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT coalesce((SELECT version FROM change_versions WHERE channel = $1), 0)", notify.RecordingsChannel).Scan(&version))

	return version
}

// TestSchedulerWritesAssignmentsBeforeStart は、録画の予定の開始の 2 分前になった予約にだけ担当の行を書き、
// 競合した予約は優先度を下げ、書き直さないことを確認する (設計書 1.5、1.6)。
func TestSchedulerWritesAssignmentsBeforeStart(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	// 地上波のチューナーは 2 本なので、3 つの予約のうち 1 つが競合する。
	ids := []uuid.UUID{f.reserve(t, 0), f.reserve(t, 1), f.reserve(t, 2)}

	// 予定の開始 (13:30 からマージンを引いた時刻) の 2 分前より前には書かない。
	f.clock.Advance(programStart().Add(-domain.DefaultMarginSeconds*time.Second - recording.DefaultLead - time.Second).Sub(f.clock.Now()))
	assert.Equal(t, &recording.ScheduleResult{Created: 0, Deleted: 0}, f.schedule(t))
	assert.Zero(t, f.version(t))

	f.clock.Advance(time.Second)
	assert.Equal(t, &recording.ScheduleResult{Created: 3, Deleted: 0}, f.schedule(t))
	got := f.assigned(t)
	assert.Len(t, got, 3)
	priorities := map[int32]int{}
	for _, reservationID := range ids {
		priorities[got[reservationID]]++
	}
	assert.Equal(t, map[int32]int{recording.Priority: 2, recording.ConflictPriority: 1}, priorities)
	assert.Equal(t, int64(1), f.version(t), "mikan is notified")

	// 書いた担当の行は書き直さず、変わらなければ通知しない。
	assert.Equal(t, &recording.ScheduleResult{Created: 0, Deleted: 0}, f.schedule(t))
	assert.Equal(t, int64(1), f.version(t))
}

// TestSchedulerSkipsConflictsWithoutPreemption は、チューナーを奪えないチューナーサーバー (EDCB) では、競合した予約を録りに行かず、
// 割り当てた予約だけに担当の行を書き、録りに行かない予約は、予定の開始が過ぎたら、チューナーを確保できなかった録画の失敗として
// 1 度だけ記録して通知することを確認する (#1536、設計書 1.6)。
func TestSchedulerSkipsConflictsWithoutPreemption(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		skipConflicts bool
		want          map[int32]int
		// failed は、予定の開始が過ぎた後に、失敗として記録した録画の理由。
		failed []string
	}{
		{
			name: "mirakurun tries conflicts at priority 1", skipConflicts: false,
			want: map[int32]int{recording.Priority: 2, recording.ConflictPriority: 1}, failed: []string{},
		},
		{
			name: "edcb records skipped conflicts as failed", skipConflicts: true,
			want: map[int32]int{recording.Priority: 2}, failed: []string{string(domain.RecordingFailureReasonTunerUnavailable)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			scheduler := recording.NewScheduler(f.pool, f.clock, noGuard, slog.New(slog.DiscardHandler), &recording.SchedulerOptions{
				Lead: 0, Interval: 0, Debounce: 0, PollOnly: false, PollInterval: 0, SkipConflicts: tt.skipConflicts,
			})
			// 地上波のチューナーは 2 本なので、3 つの予約のうち 1 つが競合する。
			ids := []uuid.UUID{f.reserve(t, 0), f.reserve(t, 1), f.reserve(t, 2)}
			// 予定の開始の 2 分前。まだ失敗にしない。
			f.clock.Advance(programStart().Add(-domain.DefaultMarginSeconds*time.Second - recording.DefaultLead).Sub(f.clock.Now()))
			result, err := scheduler.RunOnce(t.Context())
			require.NoError(t, err)
			created := 0
			for _, n := range tt.want {
				created += n
			}
			assert.Equal(t, &recording.ScheduleResult{Created: created, Deleted: 0, Failed: 0, Missed: 0, Skipped: 0}, result)
			got := f.assigned(t)
			priorities := map[int32]int{}
			for _, reservationID := range ids {
				if priority, ok := got[reservationID]; ok {
					priorities[priority]++
				}
			}
			assert.Equal(t, tt.want, priorities)

			// 予定の開始が過ぎたら、録りに行かない予約を失敗として記録する。見直しを繰り返しても、記録と通知は 1 度だけ。
			f.clock.Advance(recording.DefaultLead + time.Second)
			for range 2 {
				_, err := scheduler.RunOnce(t.Context())
				require.NoError(t, err)
			}
			rows, err := f.pool.Query(t.Context(), "SELECT failure_reason FROM recordings WHERE state = 'failed' ORDER BY id")
			require.NoError(t, err)
			reasons, err := pgx.CollectRows(rows, pgx.RowTo[string])
			require.NoError(t, err)
			assert.Equal(t, tt.failed, reasons)
			var notified int
			require.NoError(t, f.pool.QueryRow(t.Context(),
				"SELECT count(*) FROM notification_events WHERE kind = $1 AND payload->>'reason' = $2",
				string(domain.NotificationKindRecordingFailed), string(domain.RecordingFailureReasonTunerUnavailable)).Scan(&notified))
			assert.Equal(t, len(tt.failed), notified)
		})
	}
}

// TestSchedulerDeletesStaleAssignments は、まだ mikan が取っていない担当の行のうち、録画しなくなった予約のものを消し、
// mikan が取った担当の行は消さないことを確認する。
func TestSchedulerDeletesStaleAssignments(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(t *testing.T, f *fixture, reservationID uuid.UUID)
		// wantMissed は、mikan が取らなかったので、失敗として記録する録画の数。
		wantMissed int
	}{
		{name: "予約を無効にした", wantMissed: 0, change: func(t *testing.T, f *fixture, reservationID uuid.UUID) {
			t.Helper()

			_, err := f.reservations.Update(t.Context(), f.pool, audit.System("test"), reservationID, &reserve.Update{Enabled: new(false)})
			require.NoError(t, err)
		}},
		{name: "予定の開始が後に動いた", wantMissed: 0, change: func(t *testing.T, f *fixture, reservationID uuid.UUID) {
			t.Helper()

			_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET planned_start_at = planned_start_at + interval '1 hour' WHERE id = $1", reservationID)
			require.NoError(t, err)
		}},
		{name: "mikan が取らないまま予定の終わりが過ぎた", wantMissed: 1, change: func(t *testing.T, f *fixture, _ uuid.UUID) {
			t.Helper()

			f.clock.Advance(time.Hour)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			waiting, taken := f.reserve(t, 0), f.reserve(t, 1)
			f.clock.Advance(programStart().Add(-time.Minute).Sub(f.clock.Now()))
			require.Equal(t, 2, f.schedule(t).Created)
			// 片方は、mikan が取ったものとして、録画中にする。
			_, err := f.pool.Exec(t.Context(), "UPDATE recording_assignments SET state = 'recording', generation = 1 WHERE reservation_id = $1", taken)
			require.NoError(t, err)

			tt.change(t, f, waiting)
			tt.change(t, f, taken)
			assert.Equal(t, &recording.ScheduleResult{Created: 0, Deleted: 1, Failed: 0, Missed: tt.wantMissed}, f.schedule(t))
			var left []uuid.UUID
			rows, err := f.pool.Query(t.Context(), "SELECT reservation_id FROM recording_assignments")
			require.NoError(t, err)
			left, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
			require.NoError(t, err)
			assert.Equal(t, []uuid.UUID{taken}, left, "the taken one is left to mikan")
		})
	}
}

// TestSchedulerSkipsFinishedReservations は、予定の終わりが過ぎた予約には担当の行を書かないことを確認する。
func TestSchedulerSkipsFinishedReservations(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.reserve(t, 0)
	f.clock.Advance(programStart().Add(2 * time.Hour).Sub(f.clock.Now()))
	assert.Equal(t, &recording.ScheduleResult{Created: 0, Deleted: 0, Failed: 0, Missed: 0}, f.schedule(t))
}

// TestSchedulerFailsStuckRecordings は、予定の終わりから 10 分が過ぎても「録画中」のままで、録画している担当もない録画を、
// 失敗にして通知することを確認する (#516)。録画している mikan がいなければ、ほかに録画を終える人がいない。
func TestSchedulerFailsStuckRecordings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// assignment は、録画の担当の状態。空なら担当の行がない (予約を消して CASCADE で消えたとき)。
		assignment string
		// elapsed は、番組の終わり (14:00) からの時間。
		elapsed time.Duration
		// promoting は、予約のない録画で、タイムシフトのバッファから昇格している途中かどうか (#1057)。nekonote のジョブが終える。
		promoting bool
		// moved は、録画を始めた後に番組が翌日へ動き、延長の上限が 14:00 かどうか (#3317)。
		moved    bool
		wantFail bool
	}{
		{name: "moved to the next day", assignment: "", elapsed: 11 * time.Minute, promoting: false, moved: true, wantFail: true},
		{name: "moved to the next day, within the grace", assignment: "", elapsed: 9 * time.Minute, promoting: false, moved: true, wantFail: false},
		{name: "no assignment", assignment: "", elapsed: 11 * time.Minute, promoting: false, moved: false, wantFail: true},
		{name: "finished assignment", assignment: "finished", elapsed: 11 * time.Minute, promoting: false, moved: false, wantFail: true},
		{name: "still recording", assignment: "recording", elapsed: 11 * time.Minute, promoting: false, moved: false, wantFail: false},
		{name: "waiting for a handover", assignment: "handover", elapsed: 11 * time.Minute, promoting: false, moved: false, wantFail: false},
		{name: "within the grace", assignment: "", elapsed: 9 * time.Minute, promoting: false, moved: false, wantFail: false},
		{name: "promoting from the timeshift buffer", assignment: "", elapsed: 11 * time.Minute, promoting: true, moved: false, wantFail: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			recordingID := id.New()
			start := programStart()
			end := start.Add(30 * time.Minute)
			_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
				state, recorded_from, protected, created_at, updated_at)
				VALUES ($1, $2, $3, 6, '録画', '', $4, $5, 'recording', $4, false, $4, $4)`, recordingID, reservationID, grService(0), start, end)
			require.NoError(t, err)
			if tt.moved {
				_, err = f.pool.Exec(t.Context(), `UPDATE recordings SET start_at = start_at + interval '1 day', end_at = end_at + interval '1 day',
					extension_limit_at = $2 WHERE id = $1`, recordingID, end)
				require.NoError(t, err)
			}
			if tt.promoting {
				_, err = f.pool.Exec(t.Context(), `UPDATE recordings SET reservation_id = NULL WHERE id = $1`, recordingID)
				require.NoError(t, err)
				_, err = f.pool.Exec(t.Context(), `INSERT INTO timeshift_promotions (recording_id, service_id, from_at, to_at, created_by, created_at)
					VALUES ($1, $2, $3, $4, NULL, $4)`, recordingID, grService(0), start, end)
				require.NoError(t, err)
			}
			if tt.assignment != "" {
				_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_assignments (id, reservation_id, priority, state, generation, created_at, updated_at)
					VALUES ($1, $2, 0, $3, 1, $4, $4)`, id.New(), reservationID, tt.assignment, start)
				require.NoError(t, err)
			}
			f.clock.Advance(end.Add(tt.elapsed).Sub(f.clock.Now()))

			f.schedule(t)

			var state string
			var reason *string
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT state, failure_reason FROM recordings WHERE id = $1", recordingID).Scan(&state, &reason))
			var events int
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM notification_events WHERE kind = 'recording_failed'").Scan(&events))
			if !tt.wantFail {
				assert.Equal(t, "recording", state)
				assert.Zero(t, events)
				assert.Zero(t, f.recordingsVersion(t))
				count, last := f.failures(t, domain.RecordingFailureReasonStreamInterrupted)
				assert.Zero(t, count)
				assert.Nil(t, last)

				return
			}
			assert.Equal(t, "failed", state)
			require.NotNil(t, reason)
			assert.Equal(t, "stream_interrupted", *reason)
			assert.Equal(t, 1, events)
			var notified string
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT payload->>'reason' FROM notification_events WHERE kind = 'recording_failed'").Scan(&notified))
			assert.Equal(t, "stream_interrupted", notified)
			assert.EqualValues(t, 1, f.recordingsVersion(t))

			failedAt := f.clock.Now()
			count, last := f.failures(t, domain.RecordingFailureReasonStreamInterrupted)
			assert.Equal(t, 1, count)
			require.NotNil(t, last)
			assert.True(t, last.Equal(failedAt))

			// 何度見直しても、通知と失敗の累計は 1 回だけ。
			f.clock.Advance(time.Minute)
			f.schedule(t)
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM notification_events WHERE kind = 'recording_failed'").Scan(&events))
			assert.Equal(t, 1, events)
			count, last = f.failures(t, domain.RecordingFailureReasonStreamInterrupted)
			assert.Equal(t, 1, count)
			require.NotNil(t, last)
			assert.True(t, last.Equal(failedAt))
		})
	}
}

// TestSchedulerRecordsMissedRecordings は、mikan が 1 台も取らないまま予定の終わりが過ぎた担当の行を、消す前に、
// 録画の失敗 (recorder_unavailable) として記録し、通知することを確認する (#517)。記録しないと、録り逃したことに気づけない。
func TestSchedulerRecordsMissedRecordings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// prepare は、予定の終わりが過ぎる前に、予約や録画の状態を変える。
		prepare    func(t *testing.T, f *fixture, reservationID uuid.UUID)
		wantMissed int
	}{
		{name: "mikan が取らなかった", prepare: func(*testing.T, *fixture, uuid.UUID) {}, wantMissed: 1},
		{name: "予約を無効にした", prepare: func(t *testing.T, f *fixture, reservationID uuid.UUID) {
			t.Helper()

			_, err := f.reservations.Update(t.Context(), f.pool, audit.System("test"), reservationID, &reserve.Update{Enabled: new(false)})
			require.NoError(t, err)
		}, wantMissed: 0},
		{name: "録画の行がすでにある", prepare: func(t *testing.T, f *fixture, reservationID uuid.UUID) {
			t.Helper()

			_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
				state, failure_reason, recorded_from, protected, created_at, updated_at)
				VALUES ($1, $2, $3, 6, '録画', '', $4, $4, 'failed', 'tuner_unavailable', $4, false, $4, $4)`, id.New(), reservationID, grService(0), programStart())
			require.NoError(t, err)
		}, wantMissed: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			f.clock.Advance(programStart().Add(-time.Minute).Sub(f.clock.Now()))
			require.Equal(t, 1, f.schedule(t).Created)
			tt.prepare(t, f, reservationID)

			f.clock.Advance(time.Hour)
			assert.Equal(t, tt.wantMissed, f.schedule(t).Missed)
			var events int
			require.NoError(t, f.pool.QueryRow(t.Context(),
				"SELECT count(*) FROM notification_events WHERE kind = 'recording_failed' AND payload->>'reason' = 'recorder_unavailable'").Scan(&events))
			assert.Equal(t, tt.wantMissed, events)
			assert.EqualValues(t, tt.wantMissed, f.recordingsVersion(t))
			// 録画の行がすでにあって記録しなかったときは、失敗の累計にも足さない (#960)。
			count, _ := f.failures(t, domain.RecordingFailureReasonRecorderUnavailable)
			assert.Equal(t, tt.wantMissed, count)
			if tt.wantMissed == 0 {
				return
			}
			var state, reason, recordingID string
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT state, failure_reason, id FROM recordings WHERE reservation_id = $1", reservationID).
				Scan(&state, &reason, &recordingID))
			assert.Equal(t, "failed", state)
			assert.Equal(t, "recorder_unavailable", reason)
			var name string
			var series *string
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT name, series FROM recordings WHERE id = $1", recordingID).Scan(&name, &series))
			assert.Equal(t, new(episode.SeriesOf(name)), series)
			var notified string
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT payload->>'recordingId' FROM notification_events WHERE kind = 'recording_failed'").Scan(&notified))
			assert.Equal(t, recordingID, notified)

			// 何度見直しても、記録、通知、失敗の累計は 1 回だけ。
			assert.Zero(t, f.schedule(t).Missed)
			count, _ = f.failures(t, domain.RecordingFailureReasonRecorderUnavailable)
			assert.Equal(t, 1, count)
		})
	}
}

// TestSchedulerFailsReleasedRecordingsWithTheirReason は、録画できずに手放されたまま予定の終わりが過ぎた録画を、
// 手放した mikan が残した理由で失敗にすることを確認する (#524)。
func TestSchedulerFailsReleasedRecordingsWithTheirReason(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	f.clock.Advance(programStart().Add(-time.Minute).Sub(f.clock.Now()))
	require.Equal(t, 1, f.schedule(t).Created)
	// mikan が録画の行を作り、プールがないので理由とエラーの本文 (#1467) を残して手放した。
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, failure_reason, failure_detail, recorded_from, protected, created_at, updated_at)
		VALUES ($1, $2, $3, 6, '録画', '', $4, $5, 'recording', 'storage_unavailable', 'the pool is not mounted', $4, false, $4, $4)`,
		id.New(), reservationID, grService(0), programStart(), programStart().Add(30*time.Minute))
	require.NoError(t, err)

	f.clock.Advance(time.Hour)
	f.schedule(t)
	assert.Zero(t, f.count(t, "SELECT count(*) FROM recording_assignments WHERE reservation_id = $1", reservationID))
	var state, reason, detail string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT state, failure_reason, failure_detail FROM recordings WHERE reservation_id = $1", reservationID).
		Scan(&state, &reason, &detail))
	assert.Equal(t, "failed", state)
	assert.Equal(t, "storage_unavailable", reason)
	assert.Equal(t, "the pool is not mounted", detail)
	// 失敗の通知も、手放した mikan が残した理由にする (#2312)。
	var notified string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT payload->>'reason' FROM notification_events WHERE kind = 'recording_failed'").Scan(&notified))
	assert.Equal(t, "storage_unavailable", notified)
	// 失敗の累計は、手放した mikan が残した理由で足す (#960)。
	count, _ := f.failures(t, domain.RecordingFailureReasonStorageUnavailable)
	assert.Equal(t, 1, count)
	count, _ = f.failures(t, domain.RecordingFailureReasonStreamInterrupted)
	assert.Zero(t, count)
}
