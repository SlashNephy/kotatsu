package assign_test

import (
	"log/slog"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
)

// delayedStart は、fixture.reserve が予約する番組の、繰り下がる前の開始。番組は 30 分。
func delayedStart() time.Time {
	return time.Date(2026, 10, 10, 13, 30, 0, 0, time.UTC)
}

// allocation は、DB に書いた割り当ての結果。
type allocation struct {
	State      domain.AssignmentState
	Start, End time.Time
}

func (f *fixture) allocation(t *testing.T, reservationID uuid.UUID) allocation {
	t.Helper()

	var a allocation
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT assignment_state, planned_start_at, planned_end_at FROM reservations WHERE id = $1", reservationID).
		Scan(&a.State, &a.Start, &a.End))
	a.Start, a.End = a.Start.UTC(), a.End.UTC()

	return a
}

// allocated は、マージンを含めて start から end までを録る、正常な割り当て。
func allocated(start, end time.Time) allocation {
	return allocation{State: domain.AssignmentStateOK, Start: start.Add(-margin), End: end.Add(margin)}
}

// leaveOneTuner は、地上波のチューナーを 1 本だけ使えるようにする。
func (f *fixture) leaveOneTuner(t *testing.T) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), `UPDATE tuners SET is_available = false WHERE 'GR' = ANY(types) AND tuner_index NOT IN
		(SELECT tuner_index FROM tuners WHERE 'GR' = ANY(types) ORDER BY tuner_index LIMIT 1)`)
	require.NoError(t, err)
}

// reserveBetween は、地上波の i 番目のサービスに、優先度の高い時刻予約を作る。
func (f *fixture) reserveBetween(t *testing.T, service int, start, end time.Time) uuid.UUID {
	t.Helper()

	reservation, err := f.reservations.CreateTime(t.Context(), f.pool, audit.System("test"), &reserve.TimeInput{
		ServiceID: grService(service), StartAt: start, EndAt: end, Name: "待っている間の予約", Overrides: &domain.RecordingOverrides{Priority: new(10)},
	})
	require.NoError(t, err)

	return reservation.ID
}

// startRecording は、割り当てを計算してから予定の開始まで時刻を進め、mikan が担当を取って録画を始めたことにする。
func (f *fixture) startRecording(t *testing.T, reservationID uuid.UUID) {
	t.Helper()

	f.runOnce(t)
	f.clock.Advance(f.allocation(t, reservationID).Start.Sub(f.clock.Now()))
	f.insertRecording(t, reservationID)
	f.runOnce(t)
}

// insertRecording は、mikan が担当を取って、今、録画を始めたことにする。延長の上限は、今の予定の終わりから 3 時間にする (設計書 5.1)。
func (f *fixture) insertRecording(t *testing.T, reservationID uuid.UUID) {
	t.Helper()

	now := f.clock.Now()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at, extension_limit_at)
		SELECT $1, id, service_id, event_id, name, '', start_at, end_at, 'recording', $2, $2, $2, planned_end_at + interval '3 hours' FROM reservations WHERE id = $3`, id.New(), now, reservationID)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_assignments (id, reservation_id, priority, state, generation, holder, lease_expires_at, created_at, updated_at)
		VALUES ($1, $2, 2, 'recording', 1, $3, $4, $5, $5)`, id.New(), reservationID, id.New(), now.Add(10*time.Second), now)
	require.NoError(t, err)
}

// advance は、mikan が担当のリースを延長し続けたまま、時刻を at まで進めて、割り当てを計算し直す。
func (f *fixture) advance(t *testing.T, at time.Time) {
	t.Helper()

	f.clock.Advance(at.Sub(f.clock.Now()))
	_, err := f.pool.Exec(t.Context(), "UPDATE recording_assignments SET lease_expires_at = $1::timestamptz + interval '10 seconds', updated_at = $1 WHERE holder IS NOT NULL", at)
	require.NoError(t, err)
	f.runOnce(t)
}

// moveTo は、番組の変更に追従した予約の開始を start にする。長さは変えない。割り当ては計算し直さない。
func (f *fixture) moveTo(t *testing.T, reservationID uuid.UUID, start time.Time) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET start_at = $1, end_at = $1::timestamptz + (end_at - start_at) WHERE id = $2", start, reservationID)
	require.NoError(t, err)
}

// TestRunOnceKeepsTunerOfDelayedRecording は、録画が始まった後に番組が繰り下がったとき、mikan が担当を持って録画を続けている間だけ、
// 番組の終わりまでチューナーを使うものとして割り当てることを確認する (recording-first、設計書 4.5 の手順 5、#3306)。
// チューナーは 1 本で、別のチャンネルの優先度の高い予約が、待っている間の 13:50〜14:10 にある。
func TestRunOnceKeepsTunerOfDelayedRecording(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// change は、番組が 13:31 に 14:30 へ繰り下がった後に起こること。
		change func(t *testing.T, f *fixture, delayed uuid.UUID)
		// want は、待っている間の予約の状態。
		want domain.AssignmentState
	}{
		{name: "担当を持っている", change: func(*testing.T, *fixture, uuid.UUID) {}, want: domain.AssignmentStateConflict},
		{
			name: "ほかの mikan へ引き継いでいる", want: domain.AssignmentStateConflict,
			change: execute("UPDATE recording_assignments SET state = 'handover' WHERE reservation_id = $1"),
		},
		{
			// 再起動した mikan が続きを録るので、すぐには空けない。
			name: "mikan が止まり、担当を手放した直後", want: domain.AssignmentStateConflict,
			change: execute("UPDATE recording_assignments SET holder = NULL, lease_expires_at = NULL WHERE reservation_id = $1"),
		},
		{
			// 担当を手放してからも、落ちてからも、担当の行は更新されなくなる。
			name: "担当を取る mikan がいないまま、時間が過ぎた", want: domain.AssignmentStateOK,
			change: func(t *testing.T, f *fixture, _ uuid.UUID) {
				t.Helper()

				f.clock.Advance(2 * time.Minute)
			},
		},
		{
			name: "録画を終えた", want: domain.AssignmentStateOK,
			change: func(t *testing.T, f *fixture, delayed uuid.UUID) {
				t.Helper()

				execute("UPDATE recordings SET state = 'failed' WHERE reservation_id = $1")(t, f, delayed)
				execute("UPDATE recording_assignments SET state = 'finished', holder = NULL, lease_expires_at = NULL WHERE reservation_id = $1")(t, f, delayed)
			},
		},
		{
			name: "予約を無効にして録画を中止した", want: domain.AssignmentStateOK,
			change: func(t *testing.T, f *fixture, delayed uuid.UUID) {
				t.Helper()

				_, err := f.reservations.Update(t.Context(), f.pool, audit.System("test"), delayed, &reserve.Update{Enabled: new(false)})
				require.NoError(t, err)
			},
		},
		{
			name: "予約を消して録画を中止した", want: domain.AssignmentStateOK,
			change: func(t *testing.T, f *fixture, delayed uuid.UUID) {
				t.Helper()

				require.NoError(t, f.reservations.Delete(t.Context(), f.pool, audit.System("test"), delayed))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.leaveOneTuner(t)
			delayed := f.reserve(t, 0, nil)
			f.startRecording(t, delayed)
			waited := f.reserveBetween(t, 1, delayedStart().Add(20*time.Minute), delayedStart().Add(40*time.Minute))
			f.moveTo(t, delayed, delayedStart().Add(time.Hour))
			f.advance(t, delayedStart().Add(time.Minute))
			// 予定の時刻は、繰り下がった後の時刻にする。計算し直しても、チューナーを使うものとし続ける。
			want := allocated(delayedStart().Add(time.Hour), delayedStart().Add(90*time.Minute))
			require.Equal(t, want, f.allocation(t, delayed))
			require.Equal(t, []uuid.UUID{waited}, f.notifiedConflicts(t))
			require.Equal(t, []uuid.UUID{delayed}, f.peers(t, waited))
			require.Zero(t, f.runOnce(t).Changed)

			tt.change(t, f, delayed)
			f.runOnce(t)
			assert.Equal(t, tt.want, f.allocation(t, waited).State, domain.InvariantRecordingFirst)
		})
	}
}

// execute は、予約の ID を渡して SQL を実行する関数を返す。
func execute(sql string) func(t *testing.T, f *fixture, reservationID uuid.UUID) {
	return func(t *testing.T, f *fixture, reservationID uuid.UUID) {
		t.Helper()

		_, err := f.pool.Exec(t.Context(), sql, reservationID)
		require.NoError(t, err)
	}
}

// TestRunOnceFollowsMovesOfRecording は、録画が始まった後に番組が何度動いても、録画を番組の終わりまで守り、
// チューナーを使わない時間はほかの予約に空けることを確認する (recording-first、設計書 4.5 の手順 5、#3306)。
// チューナーは 1 本で、番組は 13:30〜14:00 から動く。ほかの予約は、別のチャンネルの優先度の高い予約である。
func TestRunOnceFollowsMovesOfRecording(t *testing.T) {
	t.Parallel()

	at := func(minute int) time.Time { return delayedStart().Add(time.Duration(minute) * time.Minute) }
	const day = 24 * 60
	// limit は、延長の上限。録画を始めたときの予定の終わりから 3 時間。
	limit := at(30).Add(margin + 3*time.Hour)
	tests := []struct {
		name string
		// moves は、13:31 から 1 分ごとに、番組の開始を 13:30 の何分後へ動かすか。
		moves []int
		// other は、ほかの予約の始まりと終わり (13:30 からの分)。
		otherStart, otherEnd int
		want, wantOther      allocation
	}{
		{
			name: "番組の長さより短く繰り下がる", moves: []int{10}, otherStart: 30, otherEnd: 60,
			want:      allocation{State: domain.AssignmentStateOK, Start: at(10).Add(-margin), End: at(40)},
			wantOther: allocation{State: domain.AssignmentStatePartial, Start: at(40), End: at(60).Add(margin)},
		},
		{
			name: "番組の長さと同じだけ繰り下がる", moves: []int{30}, otherStart: 30, otherEnd: 60,
			want:      allocated(at(30), at(60)),
			wantOther: allocation{State: domain.AssignmentStateConflict, Start: at(30).Add(-margin), End: at(60).Add(margin)},
		},
		{
			name: "2 回続けて繰り下がる", moves: []int{60, 80}, otherStart: 65, otherEnd: 75,
			want:      allocated(at(80), at(110)),
			wantOther: allocation{State: domain.AssignmentStateConflict, Start: at(65).Add(-margin), End: at(75).Add(margin)},
		},
		{
			name: "繰り下げが取り消される", moves: []int{60, 0}, otherStart: 35, otherEnd: 55,
			want: allocated(at(0), at(30)), wantOther: allocated(at(35), at(55)),
		},
		{
			// 取り消された直後の計算でも、録画中の予約として守る。
			name: "繰り下げが取り消されても、録画中の番組は守る", moves: []int{60, 0}, otherStart: 10, otherEnd: 20,
			want:      allocated(at(0), at(30)),
			wantOther: allocation{State: domain.AssignmentStateConflict, Start: at(10).Add(-margin), End: at(20).Add(margin)},
		},
		{
			// 録画は上限で止まるので、その後はほかの予約に空ける (#3317)。
			name: "翌日へ動く", moves: []int{day}, otherStart: day / 2, otherEnd: day/2 + 30,
			want:      allocation{State: domain.AssignmentStatePartial, Start: at(0).Add(-margin), End: limit},
			wantOther: allocated(at(day/2), at(day/2+30)),
		},
		{
			name: "翌日へ動き、上限の前に始まる予約がある", moves: []int{day}, otherStart: 150, otherEnd: 180,
			want:      allocation{State: domain.AssignmentStatePartial, Start: at(0).Add(-margin), End: limit},
			wantOther: allocation{State: domain.AssignmentStateConflict, Start: at(150).Add(-margin), End: at(180).Add(margin)},
		},
		{
			name: "翌日へ動き、動いた後の番組と重なる予約がある", moves: []int{day}, otherStart: day, otherEnd: day + 30,
			want:      allocation{State: domain.AssignmentStatePartial, Start: at(0).Add(-margin), End: limit},
			wantOther: allocated(at(day), at(day+30)),
		},
		{
			name: "上限をまたいで動く", moves: []int{200}, otherStart: 215, otherEnd: 240,
			want:      allocation{State: domain.AssignmentStatePartial, Start: at(200).Add(-margin), End: limit},
			wantOther: allocated(at(215), at(240)),
		},
		{
			name: "翌日へ動いてから、上限の前へ戻る", moves: []int{day, 60}, otherStart: 95, otherEnd: 115,
			want: allocated(at(60), at(90)), wantOther: allocated(at(95), at(115)),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.leaveOneTuner(t)
			moved := f.reserve(t, 0, nil)
			f.startRecording(t, moved)
			other := f.reserveBetween(t, 1, at(tt.otherStart), at(tt.otherEnd))
			for i, start := range tt.moves {
				f.moveTo(t, moved, at(start))
				f.advance(t, at(i+1))
			}
			assert.Equal(t, tt.want, f.allocation(t, moved), domain.InvariantRecordingFirst)
			assert.Equal(t, tt.wantOther, f.allocation(t, other))
			assert.Zero(t, f.runOnce(t).Changed, "the result settles")
		})
	}
}

// TestRunOnceReleasesMovedRecordingWithoutRecorder は、録画が始まった後に番組が翌日へ動き、続きを録る mikan がいないまま時間が過ぎたら、
// 予約を翌日の番組の、まだ始まっていない予約として割り当て、優先度の高い予約より先にチューナーを取らせないことを確認する
// (設計書 4.5 の手順 5、#3306、#3317)。
func TestRunOnceReleasesMovedRecordingWithoutRecorder(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.leaveOneTuner(t)
	moved := f.reserve(t, 0, nil)
	f.startRecording(t, moved)
	tomorrow := delayedStart().Add(24 * time.Hour)
	other := f.reserveBetween(t, 1, tomorrow, tomorrow.Add(30*time.Minute))
	f.moveTo(t, moved, tomorrow)
	f.advance(t, delayedStart().Add(time.Minute))
	require.Equal(t, domain.AssignmentStatePartial, f.allocation(t, moved).State)
	require.Equal(t, allocated(tomorrow, tomorrow.Add(30*time.Minute)), f.allocation(t, other))

	f.clock.Advance(2 * time.Minute)
	f.runOnce(t)
	assert.Equal(t, allocated(tomorrow, tomorrow.Add(30*time.Minute)), f.allocation(t, other))
	assert.Equal(t, allocation{State: domain.AssignmentStateConflict, Start: tomorrow.Add(-margin), End: tomorrow.Add(30*time.Minute + margin)}, f.allocation(t, moved))
}

// TestRunOnceKeepsTunerNumberOfDelayedRecording は、繰り下げを待つ間も、取り消された直後も、録画しているチューナーの番号を
// 変えないことを確認する (recording-first、#3306)。地上波のチューナーは 2 本ある。
func TestRunOnceKeepsTunerNumberOfDelayedRecording(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	delayed := f.reserve(t, 0, nil)
	f.startRecording(t, delayed)
	before := f.stored(t, delayed).tuner
	require.NotNil(t, before)
	// 待っている間と、元の時刻の両方に重なる、優先度の高い 2 件の予約。
	for _, service := range []int{1, 2} {
		f.reserveBetween(t, service, delayedStart().Add(5*time.Minute), delayedStart().Add(80*time.Minute))
	}
	for i, start := range []time.Time{delayedStart().Add(time.Hour), delayedStart()} {
		f.moveTo(t, delayed, start)
		f.advance(t, delayedStart().Add(time.Duration(i+1)*time.Minute))
		assert.Equal(t, before, f.stored(t, delayed).tuner, domain.InvariantRecordingFirst)
		assert.Equal(t, string(domain.AssignmentStateOK), f.stored(t, delayed).state)
	}
}

// TestRunOnceKeepsYieldingOfDelayedRecording は、一部のみの予定で録り始めた番組が短く繰り下がっても、前の計算で録る予定だった
// 終わりの後ろを、優先度の高い予約から取り返さないことを確認する (設計書 4.5 の手順 5、#2300)。チューナーは 1 本。
func TestRunOnceKeepsYieldingOfDelayedRecording(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.leaveOneTuner(t)
	low := f.reserve(t, 0, nil)
	high := f.reserveBetween(t, 1, delayedStart().Add(20*time.Minute), delayedStart().Add(50*time.Minute))
	f.startRecording(t, low)
	require.Equal(t, domain.AssignmentStatePartial, f.allocation(t, low).State)
	before := f.allocation(t, high)

	f.moveTo(t, low, delayedStart().Add(10*time.Minute))
	f.advance(t, delayedStart().Add(time.Minute))
	assert.Equal(t, before, f.allocation(t, high))
	assert.Equal(t, allocation{
		State: domain.AssignmentStatePartial, Start: delayedStart().Add(10*time.Minute - margin), End: before.Start,
	}, f.allocation(t, low))
}

// TestRunOnceKeepsDelayedRecordingWhole は、EDCB の構成で、番組を待つ間に EDCB の予約がチューナーをふさいでも、
// 録画の予定の終わりを番組の開始より前に削らず、待つ間のチューナーを別の予約に空けないことを確認する (#1536、#3306)。
func TestRunOnceKeepsDelayedRecordingWhole(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.leaveOneTuner(t)
	f.runner = assign.NewRunner(f.pool, f.clock, noGuard, slog.New(slog.DiscardHandler), assign.FixedDefaults(domain.DefaultRecordingSettings()),
		&assign.RunnerOptions{Debounce: 0, Interval: 0, PollOnly: false, PollInterval: 0, ShareByService: true})
	delayed := f.reserve(t, 0, nil)
	f.startRecording(t, delayed)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO tuner_occupancies (tuner_index, start_at, end_at)
		SELECT assigned_tuner, $2, $3 FROM reservations WHERE id = $1`, delayed, delayedStart().Add(10*time.Minute), delayedStart().Add(20*time.Minute))
	require.NoError(t, err)
	waited := f.reserveBetween(t, 1, delayedStart().Add(30*time.Minute), delayedStart().Add(50*time.Minute))
	f.moveTo(t, delayed, delayedStart().Add(time.Hour))
	f.advance(t, delayedStart().Add(time.Minute))
	assert.Equal(t, allocated(delayedStart().Add(time.Hour), delayedStart().Add(90*time.Minute)), f.allocation(t, delayed))
	assert.Equal(t, domain.AssignmentStateConflict, f.allocation(t, waited).State)
}

// TestCompareWithDelayedRecording は、比較の画面の試算が、繰り下げを待つ録画も neko の割り当てと同じ結果にすることを確認する
// (設計書 4.5、#2568、#3306)。
func TestCompareWithDelayedRecording(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.leaveOneTuner(t)
	delayed := f.reserve(t, 0, nil)
	f.startRecording(t, delayed)
	waited := f.reserveBetween(t, 1, delayedStart().Add(20*time.Minute), delayedStart().Add(40*time.Minute))
	f.moveTo(t, delayed, delayedStart().Add(time.Hour))
	f.advance(t, delayedStart().Add(time.Minute))

	in, err := assign.Load(t.Context(), f.pool, assign.FixedDefaults(domain.DefaultRecordingSettings()), f.clock.Now(), false)
	require.NoError(t, err)
	comparison := assign.Compare(in.Reservations, in.Tuners, waited, []assign.Change{})
	require.NotNil(t, comparison)
	assert.ElementsMatch(t, []uuid.UUID{delayed, waited}, comparison.Group)
	for _, got := range []map[uuid.UUID]*assign.Assignment{comparison.Current, comparison.Trial} {
		for _, reservationID := range []uuid.UUID{delayed, waited} {
			a := got[reservationID]
			want := f.allocation(t, reservationID)
			assert.Equal(t, want, allocation{State: a.State, Start: a.PlannedStart, End: a.PlannedEnd})
		}
	}
}

// TestRunOnceWaitsForPlannedStart は、チューニングのために予定の始まりより 5 秒早く録画を始めた予約が、その 5 秒の間に、
// 前の番組の録画からチューナーを取り返さないことを確認する (recording-first、設計書 4.5 の手順 5、5.1)。チューナーは 1 本。
func TestRunOnceWaitsForPlannedStart(t *testing.T) {
	t.Parallel()

	at := func(minute int) time.Time { return delayedStart().Add(time.Duration(minute) * time.Minute) }
	tests := []struct {
		name string
		// previousStart と previousEnd は、先に録っている、優先度の高い別のチャンネルの予約の始まりと終わり (13:30 からの分)。
		previousStart, previousEnd int
		want                       allocation
	}{
		{name: "番組が隣り合う", previousStart: -30, previousEnd: 0, want: allocation{State: domain.AssignmentStateOK, Start: at(0), End: at(30).Add(margin)}},
		{name: "番組の前半を削られている", previousStart: -30, previousEnd: 10, want: allocation{State: domain.AssignmentStatePartial, Start: at(10), End: at(30).Add(margin)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.leaveOneTuner(t)
			previous := f.reserveBetween(t, 1, at(tt.previousStart), at(tt.previousEnd))
			next := f.reserve(t, 0, nil)
			f.startRecording(t, previous)
			before := f.allocation(t, previous)
			require.Equal(t, tt.want, f.allocation(t, next))

			f.advance(t, tt.want.Start.Add(-5*time.Second))
			f.insertRecording(t, next)
			f.runOnce(t)
			assert.Equal(t, before, f.allocation(t, previous), domain.InvariantRecordingFirst)
			assert.Equal(t, tt.want, f.allocation(t, next))
		})
	}
}

// TestRunOnceWaitsForTrimmedStart は、番組の前半を優先度の高い予約に譲った予約を、番組が始まっても、予定の始まりが来るまでは
// 録画が始まったとみなさず、一部のみのままにすることを確認する (設計書 4.5 の手順 3 と 5)。チューナーは 1 本。
func TestRunOnceWaitsForTrimmedStart(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.leaveOneTuner(t)
	at := func(minute int) time.Time { return delayedStart().Add(time.Duration(minute) * time.Minute) }
	previous := f.reserveBetween(t, 1, at(-30), at(10))
	next := f.reserve(t, 0, nil)
	f.startRecording(t, previous)
	want := allocation{State: domain.AssignmentStatePartial, Start: at(10), End: at(30).Add(margin)}
	require.Equal(t, want, f.allocation(t, next))

	f.advance(t, at(5))
	assert.Equal(t, want, f.allocation(t, next))
}

// TestRunOnceWithoutExtensionLimit は、延長の上限を記録していない録画 (番組と対応しない時刻予約など) は、終わりがどれだけ後ろへ延びても
// 最後まで録る予定にすることを確認する (設計書 4.5、5.1、#3317)。
func TestRunOnceWithoutExtensionLimit(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recorded := f.reserve(t, 0, nil)
	f.startRecording(t, recorded)
	execute("UPDATE recordings SET extension_limit_at = NULL WHERE reservation_id = $1")(t, f, recorded)
	execute("UPDATE reservations SET end_at = end_at + interval '5 hours' WHERE id = $1")(t, f, recorded)
	f.advance(t, delayedStart().Add(time.Minute))
	assert.Equal(t, allocated(delayedStart(), delayedStart().Add(5*time.Hour+30*time.Minute)), f.allocation(t, recorded))
}

// TestRunOnceKeepsConflictOfMovedRecording は、競合したまま空いたチューナーで録っている予約の番組が、延長の上限より後ろへ動いても、
// 録画が始まった予約として扱わないので、上限までの時間帯に縮めず、動いた先の時刻で割り当て直すことを確認する (設計書 4.5、#3317)。
func TestRunOnceKeepsConflictOfMovedRecording(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.leaveOneTuner(t)
	other := f.reserveBetween(t, 1, delayedStart(), delayedStart().Add(30*time.Minute))
	conflicted := f.reserve(t, 0, nil)
	f.runOnce(t)
	require.Equal(t, domain.AssignmentStateConflict, f.allocation(t, conflicted).State)
	f.clock.Advance(f.allocation(t, other).Start.Sub(f.clock.Now()))
	f.insertRecording(t, conflicted)

	tomorrow := delayedStart().Add(24 * time.Hour)
	f.moveTo(t, conflicted, tomorrow)
	f.advance(t, delayedStart().Add(time.Minute))
	assert.Equal(t, allocated(tomorrow, tomorrow.Add(30*time.Minute)), f.allocation(t, conflicted))
}
