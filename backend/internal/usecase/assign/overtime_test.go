package assign_test

import (
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
)

// overtimeEnd は、fixture.reserve が予約する番組の終わり。
func overtimeEnd() time.Time { return delayedStart().Add(30 * time.Minute) }

// newOvertimeFixture は、1 本しかないチューナーで、13:30〜14:00 の番組を録っている状態を作り、その予約を返す。
func newOvertimeFixture(t *testing.T) (*fixture, uuid.UUID) {
	t.Helper()

	f := newFixture(t)
	f.leaveOneTuner(t)
	recorded := f.reserve(t, 0, nil)
	f.startRecording(t, recorded)

	return f, recorded
}

// extendTo は、予約の録画の、延長で決まっている終わりを until にする。
func (f *fixture) extendTo(t *testing.T, reservationID uuid.UUID, until time.Time) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), "UPDATE recordings SET overtime_until = $1 WHERE reservation_id = $2", until, reservationID)
	require.NoError(t, err)
}

// writeSegment は、予約の録画に、書いている途中のセグメントを足す。
func (f *fixture) writeSegment(t *testing.T, reservationID uuid.UUID) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, created_at)
		SELECT $1, id, 'segment', 'default', 'segment.ts', 0, $2, $2 FROM recordings WHERE reservation_id = $3`, id.New(), f.clock.Now(), reservationID)
	require.NoError(t, err)
}

// useSameTuner は、予約を、予約 other と同じ番号のチューナーに割り当てたことにする。
func (f *fixture) useSameTuner(t *testing.T, reservationID, other uuid.UUID) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET assigned_tuner = (SELECT assigned_tuner FROM reservations WHERE id = $2) WHERE id = $1", reservationID, other)
	require.NoError(t, err)
}

// TestRunOnceKeepsTunerOfOvertime は、番組が延長して予定の終わりを過ぎた録画がチューナーを使っている間、後ろの別のチャンネルの予約を、
// 延長した終わりまで録れないものとして割り当て、欠ける見込みになった時点と、すべて録れなくなった時点で 1 回ずつ通知することを確認する
// (設計書 4.5、6.2、#3305)。後ろの予約の優先度は、延長した録画より高い。
func TestRunOnceKeepsTunerOfOvertime(t *testing.T) {
	t.Parallel()

	f, recorded := newOvertimeFixture(t)
	end := overtimeEnd()
	next := f.reserveBetween(t, 1, end, end.Add(30*time.Minute))
	f.advance(t, end.Add(-time.Minute))
	require.Equal(t, domain.AssignmentStateOK, f.allocation(t, next).State)
	before := f.allocation(t, recorded)

	f.extendTo(t, recorded, end.Add(6*time.Minute))
	f.advance(t, end.Add(time.Minute))
	assert.Equal(t, allocation{State: domain.AssignmentStatePartial, Start: end.Add(6 * time.Minute), End: end.Add(30*time.Minute + margin)}, f.allocation(t, next))
	assert.Equal(t, []uuid.UUID{recorded}, f.peers(t, next))
	assert.Equal(t, []uuid.UUID{next}, f.notifiedConflicts(t))
	assert.Equal(t, before, f.allocation(t, recorded), "the planned end of the overtime recording is kept")

	// 同じ状態が続くか、一時的に正常へ戻っても、もう一度は通知しない。
	execute("UPDATE recordings SET state = 'completed' WHERE reservation_id = $1")(t, f, recorded)
	f.advance(t, end.Add(2*time.Minute))
	require.Equal(t, domain.AssignmentStateOK, f.allocation(t, next).State)
	execute("UPDATE recordings SET state = 'recording' WHERE reservation_id = $1")(t, f, recorded)
	f.extendTo(t, recorded, end.Add(11*time.Minute))
	f.advance(t, end.Add(6*time.Minute))
	require.Equal(t, domain.AssignmentStatePartial, f.allocation(t, next).State)
	assert.Equal(t, []uuid.UUID{next}, f.notifiedConflicts(t))

	f.extendTo(t, recorded, end.Add(31*time.Minute))
	f.advance(t, end.Add(26*time.Minute))
	assert.Equal(t, domain.AssignmentStateConflict, f.allocation(t, next).State)
	assert.Equal(t, []uuid.UUID{next, next}, f.notifiedConflicts(t))
	f.advance(t, end.Add(27*time.Minute))
	assert.Equal(t, []uuid.UUID{next, next}, f.notifiedConflicts(t))
}

// TestRunOnceOvertime は、延長した録画がチューナーを使っているとみなす条件を確認する (設計書 4.5、5.1、#3305)。
// 14:00 に終わる予定だった録画の後ろに、別のチャンネルの 14:00〜14:30 の予約があり、14:03 に割り当てを計算し直す。
func TestRunOnceOvertime(t *testing.T) {
	t.Parallel()

	end := overtimeEnd()
	whole := allocated(end, end.Add(30*time.Minute))
	from := func(start time.Time) allocation {
		return allocation{State: domain.AssignmentStatePartial, Start: start, End: whole.End}
	}
	tests := []struct {
		name  string
		setup func(t *testing.T, f *fixture, recorded uuid.UUID)
		want  allocation
	}{
		{
			name:  "延長しておらず、録画を終えるところ",
			setup: func(*testing.T, *fixture, uuid.UUID) {},
			want:  whole,
		},
		{
			name: "延長した終わりがまだ来ていない",
			setup: func(t *testing.T, f *fixture, recorded uuid.UUID) {
				t.Helper()
				f.extendTo(t, recorded, end.Add(8*time.Minute))
			},
			want: from(end.Add(8 * time.Minute)),
		},
		{
			name: "延長した終わりは過ぎたが、次の終わりを記録する前",
			setup: func(t *testing.T, f *fixture, recorded uuid.UUID) {
				t.Helper()
				f.extendTo(t, recorded, end.Add(2*time.Minute))
			},
			want: from(end.Add(3*time.Minute + assign.DefaultInterval)),
		},
		{
			name: "終了時刻が未定で、延長した終わりを記録する前",
			setup: execute(`UPDATE programs SET end_undecided = true
				WHERE (service_id, event_id) = (SELECT service_id, event_id FROM reservations WHERE id = $1)`),
			want: from(end.Add(3*time.Minute + assign.DefaultInterval)),
		},
		{
			name: "放送が終わり、延長した終わりも過ぎた",
			setup: func(t *testing.T, f *fixture, recorded uuid.UUID) {
				t.Helper()
				f.extendTo(t, recorded, end.Add(2*time.Minute))
				execute("UPDATE recordings SET broadcast_ended_at = recorded_from WHERE reservation_id = $1")(t, f, recorded)
			},
			want: whole,
		},
		{
			name: "延長の上限を過ぎた",
			setup: func(t *testing.T, f *fixture, recorded uuid.UUID) {
				t.Helper()
				f.extendTo(t, recorded, end.Add(8*time.Minute))
				_, err := f.pool.Exec(t.Context(), "UPDATE recordings SET extension_limit_at = $1 WHERE reservation_id = $2", end.Add(2*time.Minute), recorded)
				require.NoError(t, err)
			},
			want: whole,
		},
		{
			name: "録画を終えた",
			setup: func(t *testing.T, f *fixture, recorded uuid.UUID) {
				t.Helper()
				f.extendTo(t, recorded, end.Add(8*time.Minute))
				execute("UPDATE recordings SET state = 'completed' WHERE reservation_id = $1")(t, f, recorded)
			},
			want: whole,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f, recorded := newOvertimeFixture(t)
			next := f.reserveBetween(t, 1, end, end.Add(30*time.Minute))
			f.advance(t, end.Add(-time.Minute))
			tt.setup(t, f, recorded)
			f.advance(t, end.Add(3*time.Minute))
			assert.Equal(t, tt.want, f.allocation(t, next))
			if tt.want == whole {
				assert.Empty(t, f.notifiedConflicts(t))
			}
		})
	}
}

// TestRunOnceSharesTunerWithOvertime は、延長した録画と同じチャンネルの後ろの予約は、1 本のチューナーを共有して正常のままになり、
// 通知しないことを確認する (設計書 4.5、#3305)。
func TestRunOnceSharesTunerWithOvertime(t *testing.T) {
	t.Parallel()

	f, recorded := newOvertimeFixture(t)
	end := overtimeEnd()
	next := f.reserveBetween(t, 0, end, end.Add(30*time.Minute))
	f.extendTo(t, recorded, end.Add(8*time.Minute))
	f.advance(t, end.Add(3*time.Minute))
	assert.Equal(t, allocated(end, end.Add(30*time.Minute)), f.allocation(t, next))
	assert.Empty(t, f.notifiedConflicts(t))
}

// TestRunOnceKeepsWrittenRecordingOverOvertime は、延長した録画と同じ番号のチューナーに割り当てた別のチャンネルの予約が、すでに
// ファイルを書いていれば、別のチューナーで録れているので、割り当てを変えないことを確認する (recording-first、設計書 4.5、#3305)。
func TestRunOnceKeepsWrittenRecordingOverOvertime(t *testing.T) {
	t.Parallel()

	f, recorded := newOvertimeFixture(t)
	end := overtimeEnd()
	next := f.reserveBetween(t, 1, end, end.Add(30*time.Minute))
	f.advance(t, end)
	f.insertRecording(t, next)
	f.writeSegment(t, next)
	f.extendTo(t, recorded, end.Add(8*time.Minute))
	f.advance(t, end.Add(3*time.Minute))
	assert.Equal(t, domain.AssignmentStateOK, f.allocation(t, next).State, domain.InvariantRecordingFirst)
	assert.Empty(t, f.notifiedConflicts(t))
}

// TestRunOnceMovesFromTunerOfOvertime は、延長した録画のチューナーに割り当てた、まだ録れていない後ろの予約を、空いているほかの
// チューナーに移して正常のままにし、通知しないことを確認する (設計書 4.5、#3305)。チューナーは 2 本。
func TestRunOnceMovesFromTunerOfOvertime(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	end := overtimeEnd()
	recorded := f.reserve(t, 0, nil)
	f.startRecording(t, recorded)
	next := f.reserveBetween(t, 1, end, end.Add(30*time.Minute))
	f.advance(t, end)
	f.useSameTuner(t, next, recorded)

	f.extendTo(t, recorded, end.Add(8*time.Minute))
	f.advance(t, end.Add(3*time.Minute))
	assert.Equal(t, allocated(end, end.Add(30*time.Minute)), f.allocation(t, next))
	assert.NotEqual(t, f.stored(t, recorded).tuner, f.stored(t, next).tuner, domain.InvariantOneChannelPerTuner)
	assert.Empty(t, f.notifiedConflicts(t))
}

// TestRunOnceCountsOvertimeOnAnotherTuner は、延長した録画と同じ番号のチューナーに割り当てた別のチャンネルの予約をすでに録れていれば、
// 延長した録画がほかのチューナーを使っているとみなし、チューナーが足りなくなる 3 つ目のチャンネルの予約を一部のみにして通知することを
// 確認する (設計書 4.5、#3305)。チューナーは 2 本。14:03 に割り当てを計算し直す。
func TestRunOnceCountsOvertimeOnAnotherTuner(t *testing.T) {
	t.Parallel()

	end := overtimeEnd()
	tests := []struct {
		name  string
		start time.Time
	}{
		{name: "予定の始まりが来たが、まだ録れていない", start: end.Add(2 * time.Minute)},
		{name: "予定の始まりが来ていない", start: end.Add(5 * time.Minute)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recorded := f.reserve(t, 0, nil)
			f.startRecording(t, recorded)
			written := f.reserveBetween(t, 1, end, end.Add(30*time.Minute))
			f.advance(t, end)
			f.useSameTuner(t, written, recorded)
			f.insertRecording(t, written)
			f.writeSegment(t, written)
			third := f.reserveBetween(t, 2, tt.start, end.Add(30*time.Minute))
			f.runOnce(t)
			before := f.allocation(t, written)
			require.Equal(t, domain.AssignmentStateOK, f.allocation(t, third).State)

			f.extendTo(t, recorded, end.Add(8*time.Minute))
			f.advance(t, end.Add(3*time.Minute))
			assert.Equal(t, allocation{State: domain.AssignmentStatePartial, Start: end.Add(8 * time.Minute), End: end.Add(30*time.Minute + margin)}, f.allocation(t, third))
			assert.Equal(t, before, f.allocation(t, written), domain.InvariantRecordingFirst)
			assert.Equal(t, []uuid.UUID{third}, f.notifiedConflicts(t))
		})
	}
}

// TestRunOnceYieldingRecordingIsNotOvertime は、番組の終わりを後ろの予約に譲る録画は、終了時刻が未定でも延長しないので、
// 予定の終わりに録画を終えるところを、延長しているとみなさないことを確認する (recording-first、設計書 4.5、5.1、#3305)。チューナーは 1 本。
func TestRunOnceYieldingRecordingIsNotOvertime(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.leaveOneTuner(t)
	start := overtimeEnd().Add(-10 * time.Minute)
	recorded := f.reserve(t, 0, nil)
	next := f.reserveBetween(t, 1, start, start.Add(30*time.Minute))
	f.startRecording(t, recorded)
	require.Equal(t, allocation{State: domain.AssignmentStatePartial, Start: delayedStart().Add(-margin), End: start}, f.allocation(t, recorded))
	require.Equal(t, domain.AssignmentStateOK, f.allocation(t, next).State)

	execute(`UPDATE programs SET end_undecided = true
		WHERE (service_id, event_id) = (SELECT service_id, event_id FROM reservations WHERE id = $1)`)(t, f, recorded)
	f.advance(t, start.Add(10*time.Second))
	assert.Equal(t, allocated(start, start.Add(30*time.Minute)), f.allocation(t, next))
	assert.Empty(t, f.notifiedConflicts(t))
}

// withOvertimes は、チューナー tuner を、延長した録画 overtimes が使っていることにする。
func withOvertimes(tuner *assign.Tuner, overtimes ...*assign.Overtime) {
	tuner.Overtimes = overtimes
}

// overtime は、予約 n の、チャンネル channel を基準の時刻の start 分後から end 分後まで延長している録画。
func overtime(n int, channel string, start, end int) *assign.Overtime {
	return &assign.Overtime{
		ReservationID: reservationID(n), ChannelType: typeGR, Channel: channel, Service: 0,
		Start: base().Add(time.Duration(start) * time.Minute), End: base().Add(time.Duration(end) * time.Minute),
	}
}

// TestPeersWithOvertimes は、延長した録画を、チューナーを渡す順に左右されず、延長の始まりの早い順に相手の先頭へ並べ、
// チューナーを共有できる同じチャンネルの録画は相手にしないことを確認する (設計書 4.5、#3305)。
func TestPeersWithOvertimes(t *testing.T) {
	t.Parallel()

	reservations := []*assign.Reservation{program(1, "27", 0, 30), withPriority(program(2, "25", 0, 30), 10)}
	early, late := overtime(4, "24", -10, 40), overtime(3, "26", -5, 40)
	tuners := grTuners(3)
	withOvertimes(tuners[0], late)
	withOvertimes(tuners[1], early)
	want := map[int][]int{1: {4, 3, 2}}
	assert.Equal(t, want, peersByNumber(reservations, tuners))
	slices.Reverse(tuners)
	assert.Equal(t, want, peersByNumber(reservations, tuners))

	shared := grTuners(2)
	withOvertimes(shared[0], overtime(4, "27", -10, 15))
	withOvertimes(shared[1], overtime(3, "26", -5, 40))
	other := []*assign.Reservation{program(1, "27", 0, 30), withPriority(program(2, "25", 0, 30), 10)}
	for n, peers := range peersByNumber(other, shared) {
		if n == 1 {
			assert.NotContains(t, peers, 4)
		}
	}
}

// TestPeersIgnoresOvertimeBeforeStart は、予約の区間が始まるところで終わる延長した録画を、相手にしないことを確認する (設計書 4.5、#3305)。
func TestPeersIgnoresOvertimeBeforeStart(t *testing.T) {
	t.Parallel()

	reservations := []*assign.Reservation{program(1, "27", 0, 30), withPriority(program(2, "25", 0, 30), 10)}
	start := reservations[0].StartAt.Add(-reservations[0].StartMargin)
	ended := overtime(3, "26", -10, 0)
	ended.End = start
	tuners := grTuners(1)
	withOvertimes(tuners[0], ended)
	assert.Equal(t, map[int][]int{1: {2}}, peersByNumber(reservations, tuners))
}

// TestCompareGroupsBeyondOvertime は、延長した録画が相手にあっても、その後ろに並ぶ相手を一群に入れることを確認する (設計書 4.5、#3305)。
func TestCompareGroupsBeyondOvertime(t *testing.T) {
	t.Parallel()

	reservations := []*assign.Reservation{program(1, "27", 0, 30), withPriority(program(2, "25", 0, 30), 10)}
	tuners := grTuners(2)
	withOvertimes(tuners[0], overtime(3, "26", -5, 60))
	comparison := assign.Compare(reservations, tuners, reservationID(1), []assign.Change{})
	require.NotNil(t, comparison)
	assert.ElementsMatch(t, []uuid.UUID{reservationID(1), reservationID(2)}, comparison.Group)
}

// TestViolationsWithOvertime は、延長した録画のチューナーで別のチャンネルを同じ時間に録る割り当てを違反とし、
// 同じチャンネルは違反としないことを確認する (one-channel-per-tuner、設計書 0.7、4.5、#3305)。
func TestViolationsWithOvertime(t *testing.T) {
	t.Parallel()

	assignments := []*assign.Assignment{{
		ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: base(), PlannedEnd: base().Add(30 * time.Minute),
	}}
	reservations := []*assign.Reservation{program(1, "27", 0, 30)}
	tuners := grTuners(1)
	withOvertimes(tuners[0], overtime(2, "26", -5, 10))
	assert.Equal(t, []*assign.Violation{{
		Invariant: domain.InvariantOneChannelPerTuner, ReservationID: reservationID(2), OtherID: reservationID(1), Tuner: 0,
	}}, assign.Violations(reservations, tuners, assignments))

	withOvertimes(tuners[0], overtime(2, "27", -5, 10))
	assert.Empty(t, assign.Violations(reservations, tuners, assignments))
}

// TestLoadIgnoresOvertimeOnEDCB は、相乗りの単位がサービスのチューナーサーバー (EDCB) では、延長した録画を数えないことを確認する。
// 数えると、競合した予約を録りに行かないので、延長がすぐに終わる場合も録れなくなる (設計書 1.6、4.5、#3305)。
func TestLoadIgnoresOvertimeOnEDCB(t *testing.T) {
	t.Parallel()

	f, recorded := newOvertimeFixture(t)
	f.extendTo(t, recorded, overtimeEnd().Add(8*time.Minute))
	f.advance(t, overtimeEnd().Add(3*time.Minute))
	for _, edcb := range []bool{false, true} {
		in, err := assign.Load(t.Context(), f.pool, assign.FixedDefaults(domain.DefaultRecordingSettings()), f.clock.Now(), edcb)
		require.NoError(t, err)
		found := 0
		for _, tuner := range in.Tuners {
			found += len(tuner.Overtimes)
		}
		assert.Equal(t, !edcb, found == 1, "edcb=%t", edcb)
	}
}

// TestCompareWithOvertime は、競合の試算が、延長した録画を neko の割り当てと同じく数え、一群には割り当ての対象の予約だけを並べることを
// 確認する (設計書 4.5、#2568、#3305)。
func TestCompareWithOvertime(t *testing.T) {
	t.Parallel()

	f, recorded := newOvertimeFixture(t)
	end := overtimeEnd()
	next := f.reserveBetween(t, 1, end, end.Add(30*time.Minute))
	f.extendTo(t, recorded, end.Add(8*time.Minute))
	f.advance(t, end.Add(3*time.Minute))

	in, err := assign.Load(t.Context(), f.pool, assign.FixedDefaults(domain.DefaultRecordingSettings()), f.clock.Now(), false)
	require.NoError(t, err)
	comparison := assign.Compare(in.Reservations, in.Tuners, next, []assign.Change{})
	require.NotNil(t, comparison)
	assert.Equal(t, []uuid.UUID{next}, comparison.Group)
	assert.Equal(t, domain.AssignmentStatePartial, comparison.Trial[next].State)
}
