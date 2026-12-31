package recording_test

import (
	"context"
	"log/slog"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
)

// extensionLimit は、13:30〜14:00 の番組の延長の上限。録画を始めたときの予定の終わりから数える (設計書 5.1)。
func extensionLimit() time.Time {
	return overtimePlannedEnd().Add(recording.MaxExtension)
}

// finishedAt は、録画を終えた時刻を返す。まだ終えていなければ nil。
func (f *fixture) finishedAt(t *testing.T, reservationID uuid.UUID) *time.Time {
	t.Helper()

	var until *time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT recorded_until FROM recordings WHERE reservation_id = $1", reservationID).Scan(&until))

	return until
}

// assertRunning は、録画の Session がまだ終わっていないことを確認する。
func assertRunning(t *testing.T, done <-chan error, message string) {
	t.Helper()

	select {
	case err := <-done:
		require.FailNow(t, message, "%v", err)
	case <-time.After(200 * time.Millisecond):
	}
}

// updateBeforeReload は、録画中の Recorder が予約を読み直すのを待たせ、その間に query で予約を書き換える。
// 書き換える前の予約を読んだ Recorder が、判定する前にテストが時計を進めると、前の予定の終わりで録画を止めてしまう。
// 読み直すのを待たせてから書き換えれば、前の判定は終わっていて、次の判定は書き換えた後の予約を読む。
func (f *fixture) updateBeforeReload(t *testing.T, query string, args ...any) {
	t.Helper()

	tx, err := f.pool.Begin(t.Context())
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	_, err = tx.Exec(t.Context(), "LOCK TABLE reservations IN ACCESS EXCLUSIVE MODE")
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return f.count(t, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%GetReservationForRecording %'`) > 0
	}, waitTimeout, 10*time.Millisecond)
	_, err = tx.Exec(t.Context(), query, args...)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(t.Context()))
}

// movedCase は、録り始めた後に番組が上限より後ろへ動くか延びる場面。
type movedCase struct {
	name string
	// aired は、動く前に、予約した番組が放送中になっていたかどうか。
	aired bool
	// move は、番組の時刻を変える。
	move func(t *testing.T, f *fixture, reservationID uuid.UUID)
	// after は、動いた後の EIT[p/f] の、放送中と次の番組の eventId。
	after      [2]uint16
	want       domain.RecordingState
	wantReason *string
}

func moveByDay(t *testing.T, f *fixture, reservationID uuid.UUID) {
	t.Helper()

	f.delayProgram(t, reservationID, 24*time.Hour)
}

func movedCases() []movedCase {
	notFound := new(string(domain.RecordingFailureReasonProgramNotFound))

	return []movedCase{
		{name: "放送中になった後に翌日へ動く", aired: true, move: moveByDay, after: [2]uint16{7, 8}, want: domain.RecordingStatePartial},
		{name: "放送中になる前に翌日へ動く", aired: false, move: moveByDay, after: [2]uint16{7, 8}, want: domain.RecordingStateFailed, wantReason: notFound},
		{
			name: "開始は動かず、終わりだけが上限を超えて延びる", aired: true, after: [2]uint16{overtimeEvent, 7}, want: domain.RecordingStatePartial,
			move: func(t *testing.T, f *fixture, reservationID uuid.UUID) {
				t.Helper()

				_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET end_at = end_at + interval '5 hours' WHERE id = $1", reservationID)
				require.NoError(t, err)
				_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET end_at = end_at + interval '5 hours' WHERE reservation_id = $1", reservationID)
				require.NoError(t, err)
				_, err = f.pool.Exec(t.Context(), "UPDATE programs SET end_at = end_at + interval '5 hours' WHERE service_id = $1 AND event_id = $2", grService(0), overtimeEvent)
				require.NoError(t, err)
			},
		},
	}
}

// movedRecording は、13:30 に録り始め、13:40 に番組が上限より後ろへ動いた録画。
func movedRecording(t *testing.T, f *fixture, tt *movedCase) *overtime {
	t.Helper()

	reservationID := f.reserve(t, 0)
	f.assign(t)
	stream := newSteppedStream()
	logs := newMessageRecorder()
	dir := t.TempDir()
	recorder, _ := f.newRecorderIn(t, dir, f.pool, stream, nil, nil, slog.New(logs), nil)
	o := &overtime{f: f, reservationID: reservationID, assignmentID: id.New(), dir: dir, cc: new(byte), stream: stream, stop: nil, done: nil}
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_assignments (id, reservation_id, priority, state, generation, holder, lease_expires_at, created_at, updated_at)
		VALUES ($1, $2, 2, 'recording', 1, $3, $4, $4, $4)`, o.assignmentID, reservationID, id.New(), f.clock.Now())
	require.NoError(t, err)
	o.stop, o.done = f.sessionWith(t, recorder, &recording.Assignment{
		ID: o.assignmentID, ReservationID: reservationID, Priority: recording.Priority, Generation: 1, HandedOver: false, PreviousLeaseExpiresAt: nil,
	})
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	if tt.aired {
		stream.next(t, o.section(overtimeEvent, 7))
		require.Eventually(t, func() bool {
			started, _ := f.broadcastTimes(t, reservationID)

			return started != nil
		}, waitTimeout, 10*time.Millisecond)
	} else {
		stream.next(t, o.section(99, overtimeEvent))
		logs.waitForMessage(t, "the program is following on EIT[p/f]")
	}
	f.clock.Advance(programStart().Add(10 * time.Minute).Sub(f.clock.Now()))
	if !tt.aired {
		require.Eventually(t, func() bool { return len(f.files(t, reservationID)) == 0 }, waitTimeout, 10*time.Millisecond, "the previous program is discarded")
	}
	tt.move(t, f, reservationID)

	return o
}

// reassign は、録っている mikan が担当を持ち続けたまま、割り当てを計算し直す。
func (o *overtime) reassign(t *testing.T) {
	t.Helper()

	_, err := o.f.pool.Exec(t.Context(), "UPDATE recording_assignments SET updated_at = $2 WHERE reservation_id = $1", o.reservationID, o.f.clock.Now())
	require.NoError(t, err)
	o.f.assign(t)
}

// waitForLeftAir は、放送中だった番組が放送中でなくなる場面なら、録画がそれを EIT[p/f] から読んで記録するまで待つ。
// 読む前にテストが上限まで時計を進めると、録画は上限で放送が終わったとみなし、後ろのマージンの分だけ待つ。時計は進まないので、終わらなくなる。
func (o *overtime) waitForLeftAir(t *testing.T, tt *movedCase) {
	t.Helper()

	if !tt.aired || tt.after[0] == overtimeEvent {
		return
	}
	require.Eventually(t, func() bool {
		_, ended := o.f.broadcastTimes(t, o.reservationID)

		return ended != nil
	}, waitTimeout, 10*time.Millisecond)
}

// assertStoppedAtLimit は、録画が上限で終わり、tt のとおりの状態になったことを確認する。
func (o *overtime) assertStoppedAtLimit(t *testing.T, tt *movedCase) {
	t.Helper()

	got, _ := o.f.recording(t, o.reservationID)
	assert.Equal(t, string(tt.want), got.state)
	assert.Equal(t, tt.wantReason, got.failureReason)
	assert.WithinDuration(t, extensionLimit(), *o.f.finishedAt(t, o.reservationID), time.Second)
	// 途切れありにした録画では、画面に理由を出せるよう、終えた後の記録からも、上限で止めたと分かる (#3397)。
	var recordingID uuid.UUID
	require.NoError(t, o.f.pool.QueryRow(t.Context(), "SELECT id FROM recordings WHERE reservation_id = $1", o.reservationID).Scan(&recordingID))
	row, err := sqlc.New(o.f.pool).GetRecording(t.Context(), recordingID)
	require.NoError(t, err)
	recorded := domain.Recording(row)
	if tt.want == domain.RecordingStatePartial {
		require.NotNil(t, recorded.CutOffAt())
		assert.WithinDuration(t, extensionLimit(), *recorded.CutOffAt(), 0)
	} else {
		assert.Nil(t, recorded.CutOffAt())
	}
}

// TestRecorderStopsMovedProgramAtLimit は、録り始めた後に番組が翌日へ動くなどして、終わりが上限を超えたとき、録画を始めたときの
// 予定の終わりから 3 時間で止め、放送中になっていれば途切れあり、一度もならなければ失敗にすることを確認する (設計書 5.1、5.5、#3317)。
func TestRecorderStopsMovedProgramAtLimit(t *testing.T) {
	t.Parallel()

	for _, tt := range movedCases() {
		for _, assigned := range []bool{true, false} {
			// 割り当てを計算し直した後でも、neko が止まっていて、予定の終わりが動いた後のままでも、上限で止める。
			name := tt.name + "、割り当てを計算し直した"
			if !assigned {
				name = tt.name + "、予定の終わりが上限で切られていない"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				f := newFixture(t)
				o := movedRecording(t, f, &tt)
				if assigned {
					o.reassign(t)
				} else {
					_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET planned_start_at = start_at, planned_end_at = end_at WHERE id = $1", o.reservationID)
					require.NoError(t, err)
				}
				o.stream.next(t, o.section(tt.after[0], tt.after[1]))
				o.waitForLeftAir(t, &tt)
				f.clock.Advance(extensionLimit().Add(-time.Minute).Sub(f.clock.Now()))
				o.stream.next(t, o.section(tt.after[0], tt.after[1]))
				assertRunning(t, o.done, "the recording stopped before the limit")

				f.clock.Advance(time.Minute)
				require.NoError(t, wait(t, o.done))
				o.assertStoppedAtLimit(t, &tt)
				assert.Empty(t, f.gaps(t, o.reservationID))
			})
		}
	}
}

// TestRecorderStopsMovedProgramAtLimitAfterTakeOver は、番組が翌日へ動いた後に録画を取った mikan も、録画を始めたときの上限で止め、
// 録画を録画中のまま残さないことを確認する (設計書 5.1、5.4、#3317)。
func TestRecorderStopsMovedProgramAtLimitAfterTakeOver(t *testing.T) {
	t.Parallel()

	for _, tt := range movedCases() {
		for _, at := range []struct {
			name string
			// past は、上限を過ぎてから担当を取るかどうか。
			past bool
			// planned は、割り当てが、予定の時刻を動いた後の番組に合わせているかどうか。録っている mikan が 1 分より長くいないと、
			// neko は録画がチューナーを使っているとみなさないので、予定の始まりも翌日になる。
			planned bool
		}{
			{name: "上限の前に取る", past: false, planned: false},
			{name: "上限の後に取る", past: true, planned: false},
			{name: "予定が翌日のまま、上限の前に取る", past: false, planned: true},
			{name: "予定が翌日のまま、上限の後に取る", past: true, planned: true},
		} {
			t.Run(tt.name+"、"+at.name, func(t *testing.T) {
				t.Parallel()

				f := newFixture(t)
				o := movedRecording(t, f, &tt)
				o.reassign(t)
				o.stream.next(t, o.section(tt.after[0], tt.after[1]))
				o.stop(recording.ErrLeaseLost)
				require.ErrorIs(t, wait(t, o.done), recording.ErrLeaseLost)
				_, err := f.pool.Exec(t.Context(), "UPDATE recording_assignments SET generation = 2 WHERE id = $1", o.assignmentID)
				require.NoError(t, err)
				if at.planned {
					_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET planned_start_at = start_at, planned_end_at = end_at WHERE id = $1", o.reservationID)
					require.NoError(t, err)
				}

				if at.past {
					f.clock.Advance(extensionLimit().Add(time.Minute).Sub(f.clock.Now()))
					_, done := o.takeOver(t, false)
					require.NoError(t, wait(t, done))
				} else {
					f.clock.Advance(time.Minute)
					stream, done := o.takeOver(t, false)
					stream.next(t, o.section(tt.after[0], tt.after[1]))
					o.waitForLeftAir(t, &tt)
					f.clock.Advance(extensionLimit().Add(-time.Minute).Sub(f.clock.Now()))
					stream.next(t, o.section(tt.after[0], tt.after[1]))
					assertRunning(t, done, "the recording stopped before the limit")
					f.clock.Advance(time.Minute)
					require.NoError(t, wait(t, done))
				}
				o.assertStoppedAtLimit(t, &tt)
			})
		}
	}
}

// TestRecorderKeepsProgramDelayedWithinLimit は、番組が上限より前に終わる繰り下げなら、番組の終わりまで録り、完了にすることを確認する
// (設計書 5.1、#3317)。
func TestRecorderKeepsProgramDelayedWithinLimit(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	o := movedRecording(t, f, &movedCase{aired: false, move: func(t *testing.T, f *fixture, reservationID uuid.UUID) {
		t.Helper()

		f.delayProgram(t, reservationID, 2*time.Hour+30*time.Minute)
	}})
	o.reassign(t)
	start := programStart().Add(2*time.Hour + 30*time.Minute)
	o.stream.next(t, o.section(99, overtimeEvent))
	f.clock.Advance(start.Sub(f.clock.Now()))
	o.stream.next(t, o.section(overtimeEvent, 7))
	require.Eventually(t, func() bool {
		started, _ := f.broadcastTimes(t, o.reservationID)

		return started != nil
	}, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(30 * time.Minute)
	o.stream.next(t, o.section(7, 8))
	require.Eventually(t, func() bool {
		_, ended := f.broadcastTimes(t, o.reservationID)

		return ended != nil
	}, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(domain.DefaultMarginSeconds * time.Second)
	require.NoError(t, wait(t, o.done))
	got, _ := f.recording(t, o.reservationID)
	assert.Equal(t, string(domain.RecordingStateCompleted), got.state)
}

// TestRecorderFollowsTimeReservationPastLimit は、番組と対応しない時刻予約の録画では、録画中にユーザーが終わりを上限より後ろへ延ばしても、
// その終わりまで録ることを確認する。上限は、番組の延長と繰り下げにだけかける (設計書 5.1、#3317)。
func TestRecorderFollowsTimeReservationPastLimit(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET kind = 'time', event_id = NULL WHERE id = $1", reservationID)
	require.NoError(t, err)
	f.assign(t)
	stream := newSteppedStream()
	recorder, _ := f.newRecorder(t, stream, nil)
	_, done := f.session(t, recorder, reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	stream.next(t, nullPacket())
	f.updateBeforeReload(t, "UPDATE reservations SET end_at = end_at + interval '5 hours', planned_end_at = planned_end_at + interval '5 hours' WHERE id = $1", reservationID)

	f.clock.Advance(extensionLimit().Add(time.Hour).Sub(f.clock.Now()))
	stream.next(t, nullPacket())
	assertRunning(t, done, "the time reservation stopped at the limit")
	f.clock.Advance(overtimePlannedEnd().Add(5 * time.Hour).Sub(f.clock.Now()))
	require.NoError(t, wait(t, done))
	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStateCompleted), got.state)
}

// TestMovedProgramIsNotRecordedAgain は、番組が放送中になった後に翌日へ動いて録画を上限で終えた後、予約は上限までの一部のみのまま残り、
// 翌日になっても同じ予約では録り直さず、録り逃したともしないことを確認する (設計書 5.1、#3317)。
func TestMovedProgramIsNotRecordedAgain(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	tt := movedCases()[0]
	o := movedRecording(t, f, &tt)
	o.reassign(t)
	o.stream.next(t, o.section(tt.after[0], tt.after[1]))
	o.waitForLeftAir(t, &tt)
	f.clock.Advance(extensionLimit().Add(-time.Minute).Sub(f.clock.Now()))
	o.stream.next(t, o.section(tt.after[0], tt.after[1]))
	assertRunning(t, o.done, "the recording stopped before the limit")
	f.clock.Advance(time.Minute)
	require.NoError(t, wait(t, o.done))
	// 録画を終えた担当は、Worker が終わったことにする。
	_, err := f.pool.Exec(t.Context(), "UPDATE recording_assignments SET state = 'finished', holder = NULL, lease_expires_at = NULL WHERE id = $1", o.assignmentID)
	require.NoError(t, err)

	want := allocation{state: domain.AssignmentStatePartial, start: plannedStart(), end: extensionLimit()}
	for _, at := range []time.Time{extensionLimit().Add(time.Minute), programStart().Add(24*time.Hour - time.Minute), programStart().Add(26 * time.Hour)} {
		f.clock.Advance(at.Sub(f.clock.Now()))
		f.assign(t)
		assert.Equal(t, want, f.allocation(t, o.reservationID))
		assert.Equal(t, &recording.ScheduleResult{Created: 0, Deleted: 0, Failed: 0, Missed: 0}, f.schedule(t))
	}
	o.assertStoppedAtLimit(t, &tt)
}

// TestRecorderJudgesCutOffByStopTime は、番組の終わりで録画を止めた後、DB に届かずに終えられないまま上限を過ぎ、その間に番組表の番組が
// 翌日へ動いても、上限で止めた録画とはせず、完了にすることを確認する (設計書 5.5、#1073、#3317)。
func TestRecorderJudgesCutOffByStopTime(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	o := movedRecording(t, f, &movedCase{aired: true, move: func(*testing.T, *fixture, uuid.UUID) {}})
	// 録画を終える記録だけを、DB に届かないときのエラーで失敗させる。
	_, err := f.pool.Exec(t.Context(), `CREATE FUNCTION refuse_finish() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'the database is starting up' USING ERRCODE = '57P03'; END $$`)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `CREATE TRIGGER refuse_finish BEFORE UPDATE ON recordings FOR EACH ROW
		WHEN (OLD.state = 'recording' AND NEW.state <> 'recording') EXECUTE FUNCTION refuse_finish()`)
	require.NoError(t, err)
	f.clock.Advance(programStart().Add(30 * time.Minute).Sub(f.clock.Now()))
	o.stream.next(t, o.section(7, 8))
	require.Eventually(t, func() bool {
		_, ended := f.broadcastTimes(t, o.reservationID)

		return ended != nil
	}, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(domain.DefaultMarginSeconds * time.Second)
	assertRunning(t, o.done, "the recording finished without the database")

	moveByDay(t, f, o.reservationID)
	f.clock.Advance(extensionLimit().Add(time.Minute).Sub(f.clock.Now()))
	_, err = f.pool.Exec(t.Context(), "DROP TRIGGER refuse_finish ON recordings")
	require.NoError(t, err)
	require.NoError(t, wait(t, o.done))
	got, _ := f.recording(t, o.reservationID)
	assert.Equal(t, string(domain.RecordingStateCompleted), got.state)
	assert.WithinDuration(t, overtimePlannedEnd(), *f.finishedAt(t, o.reservationID), time.Second)
}
