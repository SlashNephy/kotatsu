package recording_test

import (
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
)

// delayProgram は、eventId 6 の番組と予約 reservationID とその録画の時刻を、番組の変更に追従したときと同じく delay だけ後ろへ動かす。
func (f *fixture) delayProgram(t *testing.T, reservationID uuid.UUID, delay time.Duration) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET start_at = start_at + $1::interval, end_at = end_at + $1::interval WHERE id = $2", delay, reservationID)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET start_at = start_at + $1::interval, end_at = end_at + $1::interval WHERE reservation_id = $2", delay, reservationID)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE programs SET start_at = start_at + $1::interval, end_at = end_at + $1::interval WHERE service_id = $2 AND event_id = 6", delay, grService(0))
	require.NoError(t, err)
}

// assignAt は、時刻を at まで進め、録っている mikan が予約 held の担当のリースを延長するのを待ってから、割り当てを計算し直す。
func (f *fixture) assignAt(t *testing.T, held uuid.UUID, at time.Time) {
	t.Helper()

	f.clock.Advance(at.Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		var renewed bool
		err := f.pool.QueryRow(t.Context(), "SELECT updated_at >= $1 FROM recording_assignments WHERE reservation_id = $2", at, held).Scan(&renewed)

		return err == nil && renewed
	}, waitTimeout, 10*time.Millisecond)
	f.assign(t)
}

// conflictNotifications は、予約の競合を通知した回数を返す。
func (f *fixture) conflictNotifications(t *testing.T, reservationID uuid.UUID) int {
	t.Helper()

	return f.count(t, "SELECT count(*) FROM notification_events WHERE kind = 'reservation_conflict' AND payload->>'reservationId' = $1", reservationID.String())
}

// waitForFinish は、mikan が予約の録画を終えて、担当を手放すまで待つ。
func (f *fixture) waitForFinish(t *testing.T, reservationID uuid.UUID) {
	t.Helper()

	require.Eventually(t, func() bool {
		return f.count(t, "SELECT count(*) FROM recording_assignments WHERE reservation_id = $1 AND state = 'finished'", reservationID) == 1
	}, waitTimeout, 10*time.Millisecond)
}

// TestRecorderRecordsDelayedProgramToEnd は、録り始めた後に 1 時間繰り下がった番組を待つ間、チューナーを使うものとして割り当て、
// 新しい開始から終わりまでを録れることを確認する (recording-first、設計書 4.5 の手順 5、5.1、#3306)。
func TestRecorderRecordsDelayedProgramToEnd(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.singleTuner(t, nil)
	delayed, other := f.reserve(t, 0), f.reserveEvent(t, 1, 7)
	f.prioritize(t, other)
	stream := newSteppedStream()
	recorder, _ := f.newRecorder(t, stream, nil)
	f.clock.Advance(programStart().Add(-time.Minute).Sub(f.clock.Now()))
	f.schedule(t)
	f.startWorker(t, id.New(), recorder.Session())
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	cc := byte(0)
	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 99, 6))
	require.Equal(t, domain.AssignmentStateOK, f.allocation(t, other).state)

	// 13:31 に、番組が 14:30 へ繰り下がる。
	f.delayProgram(t, delayed, time.Hour)
	start, end := programStart().Add(time.Hour), programStart().Add(90*time.Minute)
	for at := programStart().Add(time.Minute); at.Before(start); at = at.Add(time.Minute) {
		f.assignAt(t, delayed, at)
		stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 99, 6))
		got := f.allocation(t, delayed)
		require.Equal(t, domain.AssignmentStateOK, got.state)
		require.True(t, got.start.Equal(start.Add(-domain.DefaultMarginSeconds*time.Second)), "planned to start at %s", got.start)
		require.Equal(t, domain.AssignmentStateConflict, f.allocation(t, other).state, "%s at %s", domain.InvariantRecordingFirst, at)
	}
	assert.Equal(t, 1, f.conflictNotifications(t, other))
	assert.Empty(t, f.files(t, delayed), "nothing is written while waiting")

	for at := start; at.Before(end); at = at.Add(time.Minute) {
		f.assignAt(t, delayed, at)
		stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 6, 7))
		// 録画が放送の開始に気づく前に、時刻を進めない。
		require.Eventually(t, func() bool {
			started, _ := f.broadcastTimes(t, delayed)

			return started != nil
		}, waitTimeout, 10*time.Millisecond)
	}
	f.assignAt(t, delayed, end)
	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 7, 8))
	require.Eventually(t, func() bool {
		_, ended := f.broadcastTimes(t, delayed)

		return ended != nil
	}, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(domain.DefaultMarginSeconds * time.Second)
	f.waitForFinish(t, delayed)

	got, _ := f.recording(t, delayed)
	assert.Equal(t, string(domain.RecordingStateCompleted), got.state)
	assert.False(t, f.notBroadcast(t, delayed))
	assert.Len(t, f.files(t, delayed), 1)
	var from, until time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT recorded_from, recorded_until FROM recordings WHERE reservation_id = $1", delayed).Scan(&from, &until))
	assert.False(t, from.After(start), "recorded from %s", from)
	assert.True(t, until.Equal(end.Add(domain.DefaultMarginSeconds*time.Second)), "recorded until %s", until)
}

// TestStoppingDelayedRecordingFreesTuner は、繰り下がった番組を待つ録画を中止すると、待っている間に始まる別のチャンネルの予約が
// 始まりまでに正常へ戻り、1 本しかないチューナーで終わりまで録れることを確認する (設計書 4.5 の手順 5、5.5、#3306)。
func TestStoppingDelayedRecordingFreesTuner(t *testing.T) {
	t.Parallel()

	for _, tt := range stoppings() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			client := f.singleTuner(t, eitPFPacketsFrom(new(byte), 0x0400, 5, 6))
			delayed, other := f.reserve(t, 0), f.reserveEvent(t, 1, 7)
			recorder, _ := f.newRecorder(t, client, nil)
			f.clock.Advance(programStart().Add(-time.Minute).Sub(f.clock.Now()))
			f.schedule(t)
			f.startWorker(t, id.New(), recorder.Session())
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			f.waitForSegment(t, delayed)
			recordingID := f.recordingIDOf(t, delayed)
			f.delayProgram(t, delayed, time.Hour)
			f.assignAt(t, delayed, programStart().Add(time.Minute))
			require.Equal(t, domain.AssignmentStateConflict, f.allocation(t, other).state, domain.InvariantRecordingFirst)

			f.clock.Advance(10 * time.Minute)
			tt.stop(t, f, delayed)
			f.assign(t)
			want := f.allocation(t, other)
			require.Equal(t, domain.AssignmentStateOK, want.state)
			require.Eventually(t, func() bool {
				return f.count(t, "SELECT count(*) FROM recordings WHERE id = $1 AND state = 'stopped'", recordingID) == 1
			}, waitTimeout, 10*time.Millisecond)

			f.clock.Advance(programStart().Add(29 * time.Minute).Sub(f.clock.Now()))
			require.Equal(t, 1, f.schedule(t).Created)
			f.clock.Advance(want.start.Sub(f.clock.Now()))
			f.waitForSegment(t, other)
			f.assignAt(t, other, want.end.Add(-time.Minute))
			f.clock.Advance(want.end.Sub(f.clock.Now()))
			f.waitForFinish(t, other)
			got, _ := f.recording(t, other)
			assert.Nil(t, got.failureReason)
			var from, until time.Time
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT recorded_from, recorded_until FROM recordings WHERE reservation_id = $1", other).Scan(&from, &until))
			assert.False(t, from.After(want.start), "recorded from %s", from)
			assert.True(t, until.Equal(want.end), "recorded until %s", until)
		})
	}
}
