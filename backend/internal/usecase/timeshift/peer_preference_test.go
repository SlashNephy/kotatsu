package timeshift_test

import (
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
)

// plannedStart は、サービス service の予約の予定の開始を返す。
func (e *env) plannedStart(t *testing.T, service int) (uuid.UUID, time.Time) {
	t.Helper()

	var reservationID uuid.UUID
	var start time.Time
	require.NoError(t, e.pool.QueryRow(t.Context(),
		"SELECT id, coalesce(planned_start_at, start_at) FROM reservations WHERE service_id = $1", grService(service)).Scan(&reservationID, &start))

	return reservationID, start
}

// TestLeasesPreferPeerOfSameService は、まだ誰も取っていない割り振りを、同じサービスの録画かタイムシフトを録っている生きている
// ほかの mikan に、PeerPreferenceWait の間だけ任せることを確認する (設計書 5.7、#2664)。同じ mikan が 1 本のストリームを分け合うためである。
// 引き継ぎ待ちのタイムシフトの割り振りも同じく任せる。引き継ぎ待ちの録画の割り振りは、任せずに取る。
func TestLeasesPreferPeerOfSameService(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// timeshiftFirst が真なら、peer がタイムシフトを先に録っていて、録画の割り振りを取る。偽なら、録画を先に録っていて、タイムシフトを取る。
		timeshiftFirst bool
		// elapsed は、割り振りを書いてから、ほかの mikan が取りに行くまでの時間。
		elapsed time.Duration
		// peerExpired は、peer のリースが切れていること。落ちた mikan には任せない。
		peerExpired bool
		// startsIn は、録画の割り振りを取りに行く時刻から、予定の開始までの時間。
		startsIn time.Duration
		// wantOther は、ほかの mikan が取れること。
		wantOther bool
	}{
		{name: "録画している mikan に、タイムシフトを任せる", elapsed: 0, startsIn: time.Minute, wantOther: false},
		{name: "任せる時間が過ぎたら、ほかの mikan も取る", elapsed: recording.PeerPreferenceWait, startsIn: time.Minute, wantOther: true},
		{name: "録画している mikan が落ちていたら、任せない", elapsed: 0, peerExpired: true, startsIn: time.Minute, wantOther: true},
		{name: "タイムシフトを録っている mikan に、録画を任せる", timeshiftFirst: true, elapsed: 0, startsIn: time.Minute, wantOther: false},
		{name: "開始の間際の録画は、任せない", timeshiftFirst: true, elapsed: 0, startsIn: 2 * time.Second, wantOther: true},
		{
			name: "タイムシフトを録っている mikan が落ちていたら、録画を任せない", timeshiftFirst: true, elapsed: 0, peerExpired: true,
			startsIn: time.Minute, wantOther: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newEnv(t)
			e.reserve(t, 0)
			reservationID, start := e.plannedStart(t, 0)
			written := start.Add(-tt.startsIn).Add(-tt.elapsed)
			peer, other := id.New(), id.New()
			// peer のリースは、切れていなければ、ほかの mikan が取りに行く時刻より後まで続く。
			peerLease := written.Add(time.Hour)
			if tt.peerExpired {
				peerLease = written.Add(-time.Second)
			}
			recordingLeases, timeshiftLeases := recording.NewRecordingLeases(e.pool), timeshift.NewLeases(e.pool)
			insertRecording := func() {
				require.NoError(t, e.q.InsertRecordingAssignment(t.Context(), sqlc.InsertRecordingAssignmentParams{
					ID: id.New(), ReservationID: reservationID, Priority: 2, Now: written,
				}))
			}
			insertTimeshift := func() {
				require.NoError(t, e.q.InsertTimeshiftAssignment(t.Context(), sqlc.InsertTimeshiftAssignmentParams{
					ID: id.New(), ServiceID: grService(0), Priority: timeshift.Priority, Now: written,
				}))
			}
			// peer が先に録っている割り振りを取り、もう一方の割り振りを書く。
			peerLeases, wantedLeases := recordingLeases, timeshiftLeases
			first, second := insertRecording, insertTimeshift
			if tt.timeshiftFirst {
				peerLeases, wantedLeases = timeshiftLeases, recordingLeases
				first, second = insertTimeshift, insertRecording
			}
			first()
			_, ok, err := peerLeases.Acquire(t.Context(), peer, written.Add(-2*time.Hour), peerLease, []uuid.UUID{})
			require.NoError(t, err)
			require.True(t, ok)
			second()

			now := written.Add(tt.elapsed)
			_, ok, err = wantedLeases.Acquire(t.Context(), other, now, now.Add(10*time.Second), []uuid.UUID{})
			require.NoError(t, err)
			assert.Equal(t, tt.wantOther, ok, "whether another mikan acquired it")
			if !tt.wantOther {
				_, ok, err = wantedLeases.Acquire(t.Context(), peer, now, now.Add(10*time.Second), []uuid.UUID{})
				require.NoError(t, err)
				assert.True(t, ok, "the peer recording the same service should acquire it")
			}
		})
	}
}

// TestLeasesTimeshiftFollowsRecording は、同じサービスの録画の割り振りをまだ誰も取っていないか、引き継ぎ待ちなら、タイムシフトの割り振りを
// 取らずに待ち、録画を取った mikan が取ることを確認する (設計書 5.7、#2664)。引き継ぎでは、録画が先に移り、タイムシフトが後を追う。
func TestLeasesTimeshiftFollowsRecording(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// handover なら、録画とタイムシフトの割り振りを、古い mikan が引き継ぎ待ちにする。偽なら、どちらもまだ誰も取っていない。
		handover bool
	}{
		{name: "まだ誰も取っていない", handover: false},
		{name: "引き継ぎ待ち", handover: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newEnv(t)
			e.reserve(t, 0)
			reservationID, start := e.plannedStart(t, 0)
			written := start.Add(-time.Minute)
			require.NoError(t, e.q.InsertRecordingAssignment(t.Context(), sqlc.InsertRecordingAssignmentParams{
				ID: id.New(), ReservationID: reservationID, Priority: 2, Now: written,
			}))
			require.NoError(t, e.q.InsertTimeshiftAssignment(t.Context(), sqlc.InsertTimeshiftAssignmentParams{
				ID: id.New(), ServiceID: grService(0), Priority: timeshift.Priority, Now: written,
			}))
			recordingLeases, timeshiftLeases := recording.NewRecordingLeases(e.pool), timeshift.NewLeases(e.pool)
			if tt.handover {
				old := id.New()
				now := written.Add(-2 * time.Hour)
				rec, ok, err := recordingLeases.Acquire(t.Context(), old, now, now.Add(3*time.Hour), []uuid.UUID{})
				require.NoError(t, err)
				require.True(t, ok)
				shift, ok, err := timeshiftLeases.Acquire(t.Context(), old, now, now.Add(3*time.Hour), []uuid.UUID{})
				require.NoError(t, err)
				require.True(t, ok)
				for _, mark := range []struct {
					leases     recording.LeaseStore
					assignment *recording.Assignment
				}{{recordingLeases, rec}, {timeshiftLeases, shift}} {
					marked, err := mark.leases.MarkHandover(t.Context(), clocktest.NewFake(written), mark.assignment, old)
					require.NoError(t, err)
					require.True(t, marked)
				}
			}
			first, second := id.New(), id.New()

			_, ok, err := timeshiftLeases.Acquire(t.Context(), first, written, written.Add(10*time.Second), []uuid.UUID{})
			require.NoError(t, err)
			assert.False(t, ok, "acquired the timeshift before the recording of the same service was acquired")
			_, ok, err = recordingLeases.Acquire(t.Context(), second, written, written.Add(time.Hour), []uuid.UUID{})
			require.NoError(t, err)
			require.True(t, ok)
			_, ok, err = timeshiftLeases.Acquire(t.Context(), first, written, written.Add(10*time.Second), []uuid.UUID{})
			require.NoError(t, err)
			assert.False(t, ok, "another mikan acquired the timeshift while the one recording the same service was alive")
			_, ok, err = timeshiftLeases.Acquire(t.Context(), second, written, written.Add(10*time.Second), []uuid.UUID{})
			require.NoError(t, err)
			assert.True(t, ok, "the mikan recording the same service should acquire the timeshift")
		})
	}
}

// TestLeasesHandoverIgnoresRenewals は、止まる mikan が引き継ぎ待ちの割り振りのリースを延長し続けていても、引き継ぎ待ちにしてから
// PeerPreferenceWait が過ぎたら、同じサービスを録画していない mikan も取れることを確認する (設計書 5.7、#2664)。
func TestLeasesHandoverIgnoresRenewals(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	e.reserve(t, 0)
	reservationID, start := e.plannedStart(t, 0)
	marked := start.Add(-time.Minute)
	require.NoError(t, e.q.InsertRecordingAssignment(t.Context(), sqlc.InsertRecordingAssignmentParams{
		ID: id.New(), ReservationID: reservationID, Priority: 2, Now: marked,
	}))
	require.NoError(t, e.q.InsertTimeshiftAssignment(t.Context(), sqlc.InsertTimeshiftAssignmentParams{
		ID: id.New(), ServiceID: grService(0), Priority: timeshift.Priority, Now: marked.Add(-2 * time.Hour),
	}))
	recordingLeases, timeshiftLeases := recording.NewRecordingLeases(e.pool), timeshift.NewLeases(e.pool)
	old, peer, other := id.New(), id.New(), id.New()
	// 止まる mikan がタイムシフトを録っていて、引き継ぎ待ちにする。録画は、タイムシフトを取れない peer が録っている。
	shift, ok, err := timeshiftLeases.Acquire(t.Context(), old, marked.Add(-time.Hour), marked.Add(time.Hour), []uuid.UUID{})
	require.NoError(t, err)
	require.True(t, ok)
	handover, err := timeshiftLeases.MarkHandover(t.Context(), clocktest.NewFake(marked), shift, old)
	require.NoError(t, err)
	require.True(t, handover)
	_, ok, err = recordingLeases.Acquire(t.Context(), peer, marked, marked.Add(time.Hour), []uuid.UUID{})
	require.NoError(t, err)
	require.True(t, ok)

	for elapsed := time.Duration(0); elapsed < recording.PeerPreferenceWait; elapsed += recording.DefaultRenewInterval {
		now := marked.Add(elapsed)
		n, err := timeshiftLeases.Renew(t.Context(), shift, old, now, now.Add(time.Hour))
		require.NoError(t, err)
		require.EqualValues(t, 1, n)
		_, ok, err = timeshiftLeases.Acquire(t.Context(), other, now, now.Add(10*time.Second), []uuid.UUID{})
		require.NoError(t, err)
		require.False(t, ok, "acquired %s after the handover", elapsed)
	}
	now := marked.Add(recording.PeerPreferenceWait)
	_, ok, err = timeshiftLeases.Acquire(t.Context(), other, now, now.Add(10*time.Second), []uuid.UUID{})
	require.NoError(t, err)
	assert.True(t, ok, "another mikan should acquire the timeshift after the wait")
}

// TestLeasesAcquireUnrecordableAtOnce は、録画している mikan がチャンクを作れずに手放したタイムシフトの割り振りを、ほかの mikan が
// 待たずに取ることを確認する (設計書 5.7)。手放した割り振りは、まだ誰も取っていない割り振りと違って、録画している mikan に任せない。
func TestLeasesAcquireUnrecordableAtOnce(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	e.reserve(t, 0)
	reservationID, start := e.plannedStart(t, 0)
	now := start.Add(-time.Minute)
	require.NoError(t, e.q.InsertRecordingAssignment(t.Context(), sqlc.InsertRecordingAssignmentParams{
		ID: id.New(), ReservationID: reservationID, Priority: 2, Now: now,
	}))
	recordingLeases, timeshiftLeases := recording.NewRecordingLeases(e.pool), timeshift.NewLeases(e.pool)
	peer, other := id.New(), id.New()
	_, ok, err := recordingLeases.Acquire(t.Context(), peer, now, now.Add(time.Hour), []uuid.UUID{})
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, e.q.InsertTimeshiftAssignment(t.Context(), sqlc.InsertTimeshiftAssignmentParams{
		ID: id.New(), ServiceID: grService(0), Priority: timeshift.Priority, Now: now,
	}))
	shift, ok, err := timeshiftLeases.Acquire(t.Context(), peer, now, now.Add(10*time.Second), []uuid.UUID{})
	require.NoError(t, err)
	require.True(t, ok)

	require.NoError(t, timeshiftLeases.ReleaseUnrecordable(t.Context(), now, shift, peer))

	_, ok, err = timeshiftLeases.Acquire(t.Context(), other, now, now.Add(10*time.Second), []uuid.UUID{})
	require.NoError(t, err)
	assert.True(t, ok, "another mikan should acquire the released timeshift at once")
}
