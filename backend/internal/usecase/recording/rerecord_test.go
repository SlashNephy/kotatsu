package recording_test

import (
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
)

// stoppedBeforeAir は、番組が放送中になる前に翌日へ動き、上限で失敗にした録画の、予約と録画の ID を返す。担当は終わっている。
func stoppedBeforeAir(t *testing.T, f *fixture) (uuid.UUID, uuid.UUID) {
	t.Helper()

	tt := movedCases()[1]
	o := movedRecording(t, f, &tt)
	recordingID := f.recordingIDOf(t, o.reservationID)
	o.reassign(t)
	o.stream.next(t, o.section(tt.after[0], tt.after[1]))
	f.clock.Advance(extensionLimit().Sub(f.clock.Now()))
	require.NoError(t, wait(t, o.done))
	o.assertStoppedAtLimit(t, &tt)
	// 録画を終えた担当は、Worker が終わったことにする。
	_, err := f.pool.Exec(t.Context(), "UPDATE recording_assignments SET state = 'finished', holder = NULL, lease_expires_at = NULL WHERE id = $1", o.assignmentID)
	require.NoError(t, err)

	return o.reservationID, recordingID
}

// TestMovedProgramIsRecordedAgainWhenNotAired は、放送中にならないまま翌日へ動いた番組の録画を上限で失敗にした後、失敗の記録を残したまま、
// 同じ予約で動いた先の放送の担当を書くことと、mikan が取らなければ録り逃したと記録することを確認する (設計書 5.1、#3396)。
func TestMovedProgramIsRecordedAgainWhenNotAired(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID, recordingID := stoppedBeforeAir(t, f)

	f.clock.Advance(time.Minute)
	assert.Equal(t, &recording.ScheduleResult{Rearmed: 1}, f.schedule(t))
	f.assign(t)
	day := 24 * time.Hour
	assert.Equal(t, allocation{state: domain.AssignmentStateOK, start: plannedStart().Add(day), end: overtimePlannedEnd().Add(day)}, f.allocation(t, reservationID))
	assert.Equal(t, &recording.ScheduleResult{}, f.schedule(t), "nothing changes until the program is about to start")
	assert.Empty(t, f.assigned(t))

	f.clock.Advance(plannedStart().Add(day - time.Minute).Sub(f.clock.Now()))
	assert.Equal(t, &recording.ScheduleResult{Created: 1}, f.schedule(t))
	assert.Equal(t, map[uuid.UUID]int32{reservationID: recording.Priority}, f.assigned(t))

	f.clock.Advance(overtimePlannedEnd().Add(day + time.Minute).Sub(f.clock.Now()))
	assert.Equal(t, 1, f.schedule(t).Missed)
	missed, found := f.recording(t, reservationID)
	require.True(t, found)
	assert.Equal(t, new(string(domain.RecordingFailureReasonRecorderUnavailable)), missed.failureReason)

	var reason string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT failure_reason FROM recordings WHERE id = $1 AND reservation_id IS NULL", recordingID).Scan(&reason))
	assert.Equal(t, string(domain.RecordingFailureReasonProgramNotFound), reason, "the first recording is kept")
}

// TestSchedulerRearmsOnlyUnairedMovedPrograms は、動いた先の放送を録り直す条件を確認する (設計書 5.1、#3396)。
func TestSchedulerRearmsOnlyUnairedMovedPrograms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// change は、録り直す場面から変えるところ。
		change string
		// after は、上限から見直しまでの時間。0 なら 1 分。
		after time.Duration
		want  int
	}{
		{name: "担当が終わっていない", change: "UPDATE recording_assignments SET state = 'recording'"},
		{name: "放送中になっていた", change: "UPDATE recordings SET broadcast_started_at = recorded_from"},
		{name: "EIT[p/f] を読めなかった", change: "UPDATE recordings SET state = 'partial', failure_reason = NULL, not_broadcast = false, waited_for_broadcast = false"},
		{name: "録れずに失敗し、放送中になったかも分からない", change: "UPDATE recordings SET not_broadcast = false, waited_for_broadcast = false"},
		{name: "録画を中止した", change: "UPDATE recordings SET state = 'stopped', failure_reason = NULL"},
		{name: "まだ録画中", change: "UPDATE recordings SET state = 'recording', failure_reason = NULL, recorded_until = NULL"},
		{name: "予約が無効になっている", change: "UPDATE reservations SET enabled = false"},
		{name: "番組の始まりが上限より後ろへ動いていない", change: "UPDATE reservations SET start_at = start_at - interval '1 day'"},
		{name: "動いた先の放送も終わっている", change: "UPDATE reservations r SET start_at = rec.extension_limit_at + interval '10 seconds', end_at = rec.extension_limit_at + interval '30 seconds' FROM recordings rec WHERE rec.reservation_id = r.id"},
		{name: "上限を記録していない", change: "UPDATE recordings SET extension_limit_at = NULL"},
		{name: "番組の始まりがちょうど上限", change: "UPDATE reservations r SET start_at = rec.extension_limit_at FROM recordings rec WHERE rec.reservation_id = r.id"},
		{name: "古い mikan が、中止した録画を失敗として書いた", change: "UPDATE recordings SET failure_reason = 'cancelled'"},
		{name: "放送されなかったことだけを記録した", change: "UPDATE recordings SET not_broadcast = true, waited_for_broadcast = false", want: 1},
		{name: "放送を待ったことだけを記録した", change: "UPDATE recordings SET not_broadcast = false, waited_for_broadcast = true", want: 1},
		{
			name:   "mikan がいなくなり、neko が同じ見直しで失敗にする",
			change: "UPDATE recordings SET state = 'recording', failure_reason = NULL, recorded_until = NULL",
			after:  recording.StuckGrace + time.Minute, want: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID, _ := stoppedBeforeAir(t, f)
			f.clock.Advance(max(tt.after, time.Minute))
			_, err := f.pool.Exec(t.Context(), tt.change)
			require.NoError(t, err)

			assert.Equal(t, tt.want, f.schedule(t).Rearmed)
			_, found := f.recording(t, reservationID)
			assert.Equal(t, tt.want == 0, found, "the recording stays linked to the reservation unless rearmed")
		})
	}
}
