package recording_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
)

// TestReservationAfterOvertimeIsRecorded は、1 本しかないチューナーで番組が延長し、後ろの別のチャンネルの予約が「一部のみ」になっても、
// 延長した録画が見込みより早く終われば、すぐに後ろの予約を録り始めることを確認する (recording-first、設計書 4.5、#3305)。
func TestReservationAfterOvertimeIsRecorded(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	client := f.singleTuner(t, eitPFPacketsFrom(new(byte), 0x0400, 6, 7))
	extended, next := f.reserve(t, 0), f.reserveEvent(t, 1, 7)
	f.prioritize(t, next)
	recorder, _ := f.newRecorder(t, client, nil)
	f.clock.Advance(programStart().Add(-time.Minute).Sub(f.clock.Now()))
	f.schedule(t)
	f.startWorker(t, id.New(), recorder.Session())
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	f.waitForSegment(t, extended)
	_, err := f.pool.Exec(t.Context(), "UPDATE programs SET end_undecided = true WHERE service_id = $1 AND event_id = 6", grService(0))
	require.NoError(t, err)

	// 13:59 に次の予約の担当を書いてから、14:01 まで延長する。
	end := overtimePlannedEnd()
	f.assignAt(t, extended, programStart().Add(29*time.Minute))
	f.schedule(t)
	f.assignAt(t, extended, end.Add(time.Minute))
	require.Eventually(t, func() bool { return f.overtimeUntil(t, extended) != nil }, waitTimeout, 10*time.Millisecond)
	f.assign(t)
	got := f.allocation(t, next)
	require.Equal(t, domain.AssignmentStatePartial, got.state)
	require.True(t, got.start.After(f.clock.Now()), "planned to start at %s", got.start)
	assert.Equal(t, 1, f.conflictNotifications(t, next))
	f.schedule(t)
	require.Empty(t, f.files(t, next))

	// 延長した録画を終える。録画の変更通知を受けて neko が計算し直す。時刻は進めない。
	_, err = f.pool.Exec(t.Context(), "UPDATE reservations SET enabled = false WHERE id = $1", extended)
	require.NoError(t, err)
	f.waitForFinish(t, extended)
	f.assign(t)
	assert.Equal(t, domain.AssignmentStateOK, f.allocation(t, next).state)
	f.schedule(t)
	require.Eventually(t, func() bool {
		return f.count(t, "SELECT count(*) FROM recording_assignments WHERE reservation_id = $1 AND stream_generation > 0", next) == 1
	}, waitTimeout, 10*time.Millisecond, "the next reservation opens the stream as soon as the tuner is released")
}
