package recording_test

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
)

// overtimeEvent は、テストで予約する番組の eventId。
const overtimeEvent = 6

// overtimePlannedEnd は、予約の予定の終わり (終わりのマージンを含む)。
func overtimePlannedEnd() time.Time {
	return programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second)
}

// overtimeUntil は、録画に記録した、延長で決まっている終わりを返す。
func (f *fixture) overtimeUntil(t *testing.T, reservationID uuid.UUID) *time.Time {
	t.Helper()

	var until *time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT overtime_until FROM recordings WHERE reservation_id = $1", reservationID).Scan(&until))

	return until
}

// notBroadcast は、予約した番組が放送されなかったと記録したかどうかを返す。
func (f *fixture) notBroadcast(t *testing.T, reservationID uuid.UUID) bool {
	t.Helper()

	var notBroadcast bool
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT not_broadcast FROM recordings WHERE reservation_id = $1", reservationID).Scan(&notBroadcast))

	return notBroadcast
}

// overtimeGap は、録画に記録した途切れた区間。
type overtimeGap struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// gaps は、録画に記録した途切れた区間を返す。
func (f *fixture) gaps(t *testing.T, reservationID uuid.UUID) []overtimeGap {
	t.Helper()

	gaps := []overtimeGap{}
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT gaps FROM recordings WHERE reservation_id = $1", reservationID).Scan(&gaps))

	return gaps
}

// overtime は、予定の終わりを 1 分過ぎても録っている mikan と、その予約。
type overtime struct {
	f             *fixture
	reservationID uuid.UUID
	assignmentID  uuid.UUID
	dir           string
	// cc は、EIT[p/f] の continuity counter。
	cc     *byte
	stream *steppedStream
	stop   func(error)
	done   <-chan error
}

// section は、放送中が present、次が following の EIT[p/f] を返す。
func (o *overtime) section(present, following uint16) []byte {
	return eitPFPacketsFrom(o.cc, 0x0400, present, following)
}

// startOvertime は、番組が延長し、予定の終わりを 1 分過ぎても録っている mikan を作る。undecided なら、番組表で終了時刻が未定になる。
// そうでなければ、番組表の終わりは変わらず、EIT[p/f] だけで延長が分かる。
func startOvertime(t *testing.T, undecided bool) *overtime {
	t.Helper()

	return startOvertimeOn(t, newFixture(t), undecided)
}

// startOvertimeOn は、startOvertime と同じく、fixture f で延長中の録画を作る。
func startOvertimeOn(t *testing.T, f *fixture, undecided bool) *overtime {
	t.Helper()

	reservationID := f.reserve(t, 0)
	stream := newSteppedStream()
	recorder, dir := f.newRecorder(t, stream, nil)
	o := &overtime{f: f, reservationID: reservationID, assignmentID: id.New(), dir: dir, cc: new(byte), stream: stream, stop: nil, done: nil}
	stop, done := f.sessionWith(t, recorder, &recording.Assignment{
		ID: o.assignmentID, ReservationID: reservationID, Priority: recording.Priority, Generation: 1, HandedOver: false, PreviousLeaseExpiresAt: nil,
	})
	o.stop, o.done = stop, done

	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	stream.next(t, o.section(overtimeEvent, 7))
	require.Eventually(t, func() bool {
		started, _ := f.broadcastTimes(t, reservationID)

		return started != nil
	}, waitTimeout, 10*time.Millisecond)
	if undecided {
		_, err := f.pool.Exec(t.Context(), "UPDATE programs SET end_undecided = true WHERE service_id = $1 AND event_id = $2", grService(0), overtimeEvent)
		require.NoError(t, err)
	}

	f.clock.Advance(overtimePlannedEnd().Add(time.Minute).Sub(f.clock.Now()))
	stream.next(t, o.section(overtimeEvent, 7))
	require.Eventually(t, func() bool {
		return f.overtimeUntil(t, reservationID) != nil
	}, waitTimeout, 10*time.Millisecond, "the overtime is recorded")

	return o
}

// takeOver は、担当を別の mikan に取らせる。handedOver なら、止まる mikan からの引き継ぎとし、そうでなければ落ちた mikan の代わりとする。
func (o *overtime) takeOver(t *testing.T, handedOver bool) (*steppedStream, <-chan error) {
	t.Helper()

	stream, _, done := o.takeOverWith(t, handedOver, slog.New(slog.DiscardHandler))

	return stream, done
}

// takeOverWith は、takeOver と同じく担当を別の mikan に取らせ、その mikan のログを logger に書かせる。その mikan を止める関数も返す。
func (o *overtime) takeOverWith(t *testing.T, handedOver bool, logger *slog.Logger) (*steppedStream, func(error), <-chan error) {
	t.Helper()

	stream := newSteppedStream()
	recorder, _ := o.f.newRecorderIn(t, o.dir, o.f.pool, stream, nil, nil, logger, nil)
	stop, done := o.f.sessionWith(t, recorder, &recording.Assignment{
		ID: o.assignmentID, ReservationID: o.reservationID, Priority: recording.Priority, Generation: 2, HandedOver: handedOver, PreviousLeaseExpiresAt: nil,
	})

	return stream, stop, done
}

// messageHook は、message のログが初めて書かれたときに、書いた goroutine を待たせて hook を呼ぶ slog.Handler。
// 録画の途中の決まったところで、DB の内容を変えたり、録画を止めたりするのに使う。
type messageHook struct {
	message string
	once    sync.Once
	hook    func()
}

func (h *messageHook) Enabled(context.Context, slog.Level) bool { return true }

func (h *messageHook) Handle(_ context.Context, record slog.Record) error {
	if record.Message == h.message {
		h.once.Do(h.hook)
	}

	return nil
}

func (h *messageHook) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *messageHook) WithGroup(string) slog.Handler { return h }

var _ slog.Handler = new(messageHook)

// TestRecorderResumesOvertime は、延長で予定の終わりを過ぎて録っている録画を、ほかの mikan が取ったとき、残された録画として終えずに、
// 番組が終わるまで続きを録ることを確認する (設計書 5.1、5.4)。
func TestRecorderResumesOvertime(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// undecided は、番組表で終了時刻が未定になったかどうか。false なら、EIT[p/f] だけで延長が分かる。
		undecided  bool
		handedOver bool
		want       domain.RecordingState
	}{
		{name: "終了時刻が未定の番組を、止まる mikan から引き継ぐ", undecided: true, handedOver: true, want: domain.RecordingStateCompleted},
		{name: "終了時刻が未定の番組を、落ちた mikan の代わりに録る", undecided: true, handedOver: false, want: domain.RecordingStatePartial},
		{name: "EIT[p/f] だけで延長が分かる番組を、止まる mikan から引き継ぐ", undecided: false, handedOver: true, want: domain.RecordingStateCompleted},
		{name: "EIT[p/f] だけで延長が分かる番組を、落ちた mikan の代わりに録る", undecided: false, handedOver: false, want: domain.RecordingStatePartial},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			o := startOvertime(t, tt.undecided)
			f := o.f
			if !tt.handedOver {
				o.stop(recording.ErrLeaseLost)
				require.ErrorIs(t, wait(t, o.done), recording.ErrLeaseLost)
				f.clock.Advance(20 * time.Second)
			}
			stream, done := o.takeOver(t, tt.handedOver)
			stream.next(t, o.section(overtimeEvent, 7))
			if tt.handedOver {
				o.stop(recording.ErrHandedOver)
				require.ErrorIs(t, wait(t, o.done), recording.ErrHandedOver)
			}
			require.Eventually(t, func() bool {
				return f.segments(t, o.reservationID) == 2
			}, waitTimeout, 10*time.Millisecond, "the new mikan continues the recording")

			// 引き継いだ後も、放送中のあいだは録り続ける。
			f.clock.Advance(4 * time.Minute)
			stream.next(t, o.section(overtimeEvent, 7))
			f.clock.Advance(4 * time.Minute)
			stream.next(t, o.section(overtimeEvent, 7))
			got, _ := f.recording(t, o.reservationID)
			require.Equal(t, string(domain.RecordingStateRecording), got.state)

			// 放送が終わったら、後ろのマージンを録って止める。
			leftAt := f.clock.Now()
			stream.next(t, o.section(7, 8))
			require.Eventually(t, func() bool {
				_, ended := f.broadcastTimes(t, o.reservationID)

				return ended != nil
			}, waitTimeout, 10*time.Millisecond)
			f.clock.Advance(domain.DefaultMarginSeconds * time.Second)
			require.NoError(t, wait(t, done))
			got, _ = f.recording(t, o.reservationID)
			assert.Equal(t, string(tt.want), got.state)
			assert.False(t, f.notBroadcast(t, o.reservationID))
			// 録れなかった 20 秒だけが、途切れた区間になる。
			assert.Len(t, f.gaps(t, o.reservationID), map[bool]int{true: 0, false: 1}[tt.handedOver])
			until := f.overtimeUntil(t, o.reservationID)
			require.NotNil(t, until)
			assert.True(t, leftAt.Add(domain.DefaultMarginSeconds*time.Second).Equal(*until), "overtime until %s", until)
		})
	}
}

// TestRecorderResumesOvertimeWithDecidedEnd は、延長中に決まった番組の終わりを、引き継いだ mikan も守ることを確認する (#512)。
// 予約の予定の終わりは、過ぎると更新されないので、番組表の番組の終わりから決める。
func TestRecorderResumesOvertimeWithDecidedEnd(t *testing.T) {
	t.Parallel()

	o := startOvertime(t, true)
	f := o.f
	programEnd := overtimePlannedEnd().Add(20 * time.Minute)
	_, err := f.pool.Exec(t.Context(), "UPDATE programs SET end_undecided = false, end_at = $3 WHERE service_id = $1 AND event_id = $2",
		grService(0), overtimeEvent, programEnd)
	require.NoError(t, err)
	want := programEnd.Add(domain.DefaultMarginSeconds * time.Second)
	require.Eventually(t, func() bool {
		return want.Equal(*f.overtimeUntil(t, o.reservationID))
	}, waitTimeout, 10*time.Millisecond, "the decided end is recorded")
	o.stop(recording.ErrLeaseLost)
	require.ErrorIs(t, wait(t, o.done), recording.ErrLeaseLost)

	// 5 分の延長を過ぎてから取っても、決まった終わりの前なら続きを録る。EIT[p/f] は読めないままにし、番組表の終わりだけで決めさせる。
	f.clock.Advance(10 * time.Minute)
	stream, done := o.takeOver(t, false)
	stream.next(t, nullPacket())
	require.Eventually(t, func() bool {
		return f.segments(t, o.reservationID) == 2
	}, waitTimeout, 10*time.Millisecond, "the new mikan continues the recording")
	f.clock.Advance(want.Add(-time.Second).Sub(f.clock.Now()))
	stream.next(t, nullPacket())
	got, _ := f.recording(t, o.reservationID)
	require.Equal(t, string(domain.RecordingStateRecording), got.state)
	f.clock.Advance(time.Second)
	require.NoError(t, wait(t, done))
	got, _ = f.recording(t, o.reservationID)
	assert.Equal(t, string(domain.RecordingStatePartial), got.state)
}

// TestRecorderStopsOvertimeEndedDuringTakeOver は、延長中の録画を取るまでの間に番組が終わっていたら、放送されなかったとはせず、
// 後ろのマージンまでで録画を終えることを確認する。
func TestRecorderStopsOvertimeEndedDuringTakeOver(t *testing.T) {
	t.Parallel()

	o := startOvertime(t, false)
	f := o.f
	o.stop(recording.ErrLeaseLost)
	require.ErrorIs(t, wait(t, o.done), recording.ErrLeaseLost)
	f.clock.Advance(time.Minute)
	stream, done := o.takeOver(t, false)
	stream.next(t, o.section(7, 8))
	require.Eventually(t, func() bool {
		_, ended := f.broadcastTimes(t, o.reservationID)

		return ended != nil
	}, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(domain.DefaultMarginSeconds * time.Second)
	require.NoError(t, wait(t, done))
	got, _ := f.recording(t, o.reservationID)
	assert.Equal(t, string(domain.RecordingStatePartial), got.state)
	assert.False(t, f.notBroadcast(t, o.reservationID))
}

// TestRecorderFinishesOvertimeLeftOver は、延長で決まっていた終わりを過ぎてから担当を取ったら、続きを録らずに、延長した終わりで録画を終え、
// 録れなかった分を途切れた区間にすることを確認する。予定の終わりで終えると、録れていない延長の分が、録れたことになる。
func TestRecorderFinishesOvertimeLeftOver(t *testing.T) {
	t.Parallel()

	o := startOvertime(t, false)
	f := o.f
	o.stop(recording.ErrLeaseLost)
	require.ErrorIs(t, wait(t, o.done), recording.ErrLeaseLost)
	until := f.overtimeUntil(t, o.reservationID)
	require.NotNil(t, until)
	f.clock.Advance(until.Add(time.Minute).Sub(f.clock.Now()))
	_, done := o.takeOver(t, false)
	require.NoError(t, wait(t, done))
	got, _ := f.recording(t, o.reservationID)
	assert.Equal(t, string(domain.RecordingStatePartial), got.state)
	assert.Equal(t, 1, f.segments(t, o.reservationID))
	gaps := f.gaps(t, o.reservationID)
	require.Len(t, gaps, 1)
	assert.True(t, until.Equal(gaps[0].To), "gap to %s", gaps[0].To)
}

// TestRecorderStopsDisabledOvertime は、延長中の録画の予約を無効にされていたら、ほかの mikan が取っても続きを録らずに中止にすることを確認する。
func TestRecorderStopsDisabledOvertime(t *testing.T) {
	t.Parallel()

	o := startOvertime(t, true)
	f := o.f
	o.stop(recording.ErrLeaseLost)
	require.ErrorIs(t, wait(t, o.done), recording.ErrLeaseLost)
	_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET enabled = false WHERE id = $1", o.reservationID)
	require.NoError(t, err)
	_, done := o.takeOver(t, false)
	require.NoError(t, wait(t, done))
	got, _ := f.recording(t, o.reservationID)
	assert.Equal(t, string(domain.RecordingStateStopped), got.state)
	assert.Equal(t, 1, f.segments(t, o.reservationID))
}

// TestRecorderHandsOverOvertimeWhenFinishKeepsFailing は、延長で予定の終わりから ResumeAfterEndLimit を過ぎて録り終えた録画でも、
// 延長した終わりから ResumeAfterEndLimit までは、DB のエラーで終えられなければ、担当を手放してほかの mikan に終えさせることを確認する (#2195)。
// 担当を取った mikan は、続きを録らずに録画を終える。
func TestRecorderHandsOverOvertimeWhenFinishKeepsFailing(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.persistentErrorRetry = 200 * time.Millisecond
	o := startOvertimeOn(t, f, true)
	// 予定の終わりから ResumeAfterEndLimit を過ぎるまで、延長を続ける。
	for f.clock.Now().Before(overtimePlannedEnd().Add(recording.ResumeAfterEndLimit + 10*time.Minute)) {
		o.keepOnAir(t)
	}
	f.renameColumn(t, recordingsTable, gapsColumn, gapsColumn+"_renamed")
	o.stream.next(t, o.section(7, 8))
	require.Eventually(t, func() bool {
		_, ended := f.broadcastTimes(t, o.reservationID)

		return ended != nil
	}, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(domain.DefaultMarginSeconds * time.Second)
	o.assertFinishedByAnother(t, o.done, 1)
}

// TestRecorderDoesNotResumeStoppedOvertime は、延ばした終わりより前の終了時刻に決まって録り終えたが、DB のエラーで終えられなかった録画を、
// 担当を取った mikan が、延ばした終わりまで録り直さずに終えることを確認する。
func TestRecorderDoesNotResumeStoppedOvertime(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.persistentErrorRetry = 200 * time.Millisecond
	o := startOvertimeOn(t, f, true)
	first := f.overtimeUntil(t, o.reservationID)
	// EIT[p/f] を読めない TS にして、番組表の終わりだけで延ばさせる。
	stream, done := o.takeOver(t, true)
	stream.next(t, nullPacket())
	o.stop(recording.ErrHandedOver)
	require.ErrorIs(t, wait(t, o.done), recording.ErrHandedOver)
	f.clock.Advance(first.Sub(f.clock.Now()))
	require.Eventually(t, func() bool {
		return f.overtimeUntil(t, o.reservationID).After(f.clock.Now().Add(time.Minute))
	}, waitTimeout, 10*time.Millisecond, "the new mikan extends the recording")

	f.renameColumn(t, recordingsTable, gapsColumn, gapsColumn+"_renamed")
	_, err := f.pool.Exec(t.Context(), "UPDATE programs SET end_undecided = false, end_at = $3 WHERE service_id = $1 AND event_id = $2",
		grService(0), overtimeEvent, f.clock.Now().Add(-time.Minute))
	require.NoError(t, err)
	o.assertFinishedByAnother(t, done, 2)
}

// TestRecorderStopsResumedOvertimeAtDecidedEnd は、続きを録り始めた mikan が EIT[p/f] を読めなくても、番組表で終了時刻が決まったら、
// 前の mikan が延ばした終わりまで待たずに、決まった終わりと後ろのマージンで止めることを確認する (設計書 5.1)。
func TestRecorderStopsResumedOvertimeAtDecidedEnd(t *testing.T) {
	t.Parallel()

	o := startOvertime(t, true)
	f := o.f
	stream, done := o.takeOver(t, true)
	stream.next(t, nullPacket())
	o.stop(recording.ErrHandedOver)
	require.ErrorIs(t, wait(t, o.done), recording.ErrHandedOver)

	endAt := f.clock.Now().Add(time.Minute)
	wantEnd := endAt.Add(domain.DefaultMarginSeconds * time.Second)
	require.True(t, wantEnd.Before(*f.overtimeUntil(t, o.reservationID)), "the program ends before the extended end")
	_, err := f.pool.Exec(t.Context(), "UPDATE programs SET end_undecided = false, end_at = $3 WHERE service_id = $1 AND event_id = $2",
		grService(0), overtimeEvent, endAt)
	require.NoError(t, err)
	f.clock.Advance(wantEnd.Sub(f.clock.Now()))
	require.NoError(t, wait(t, done))

	got, _ := f.recording(t, o.reservationID)
	assert.Equal(t, string(domain.RecordingStateCompleted), got.state)
	assert.WithinDuration(t, wantEnd, *f.overtimeUntil(t, o.reservationID), 0)
}

// keepOnAir は、番組が放送中のまま、時計を 4 分進め、終わりが延びるまで待つ。
func (o *overtime) keepOnAir(t *testing.T) {
	t.Helper()

	o.f.clock.Advance(4 * time.Minute)
	now := o.f.clock.Now()
	o.stream.next(t, o.section(overtimeEvent, 7))
	require.Eventually(t, func() bool {
		return o.f.overtimeUntil(t, o.reservationID).After(now)
	}, waitTimeout, 10*time.Millisecond)
}

// assertFinishedByAnother は、録画を終える記録が DB のエラーで書けない (途切れた区間のカラムを改名した) Session が担当を手放し、
// 書けるようになってから担当を取った mikan が、セグメントを segments から増やさずに録画を完了にすることを確認する。
func (o *overtime) assertFinishedByAnother(t *testing.T, done <-chan error, segments int) {
	t.Helper()

	stopAdvancing := o.f.keepAdvancing(50 * time.Millisecond)
	err := wait(t, done)
	stopAdvancing()
	require.ErrorIs(t, err, recording.ErrResumeLater)
	got, _ := o.f.recording(t, o.reservationID)
	require.Equal(t, string(domain.RecordingStateRecording), got.state)

	o.f.renameColumn(t, recordingsTable, gapsColumn+"_renamed", gapsColumn)
	_, next := o.takeOver(t, false)
	require.NoError(t, wait(t, next))
	got, _ = o.f.recording(t, o.reservationID)
	assert.Equal(t, string(domain.RecordingStateCompleted), got.state)
	assert.Equal(t, segments, o.f.segments(t, o.reservationID))
}

// TestRecorderRecordsEndMarginAfterTakeOver は、番組が終わり、後ろのマージンを録っている間に担当を取った mikan が、EIT[p/f] を読む前でも、
// マージンの終わりまで続きを録ることを確認する。番組表の終わりは決まっていて、予約の予定の終わりより後にある。
func TestRecorderRecordsEndMarginAfterTakeOver(t *testing.T) {
	t.Parallel()

	o := startOvertime(t, true)
	f := o.f
	_, err := f.pool.Exec(t.Context(), "UPDATE programs SET end_undecided = false, end_at = $3 WHERE service_id = $1 AND event_id = $2",
		grService(0), overtimeEvent, f.clock.Now())
	require.NoError(t, err)
	want := f.clock.Now().Add(domain.DefaultMarginSeconds * time.Second)
	o.stream.next(t, o.section(7, 8))
	require.Eventually(t, func() bool {
		return want.Equal(*f.overtimeUntil(t, o.reservationID))
	}, waitTimeout, 10*time.Millisecond, "the end margin is recorded")
	o.stop(recording.ErrLeaseLost)
	require.ErrorIs(t, wait(t, o.done), recording.ErrLeaseLost)

	f.clock.Advance(time.Second)
	stream, done := o.takeOver(t, false)
	stream.next(t, nullPacket())
	select {
	case err := <-done:
		require.FailNow(t, "the recording stopped before the end margin passed", "%v", err)
	case <-time.After(200 * time.Millisecond):
	}
	f.clock.Advance(want.Sub(f.clock.Now()))
	require.NoError(t, wait(t, done))
	assert.Equal(t, 2, f.segments(t, o.reservationID))
	assert.WithinDuration(t, want, *f.overtimeUntil(t, o.reservationID), 0)
}

// TestRecorderResumesOvertimeRecordedWhileWaiting は、延長を記録していない録画を終える前に待つ間に、前の mikan が延長の終わりを書いたら、
// 録画を終えずに続きを録ることを確認する。延長の終わりで終えると、まだ来ていない時刻まで録画したことになる。
func TestRecorderResumesOvertimeRecordedWhileWaiting(t *testing.T) {
	t.Parallel()

	o := startOvertime(t, false)
	f := o.f
	o.stop(recording.ErrLeaseLost)
	require.ErrorIs(t, wait(t, o.done), recording.ErrLeaseLost)
	until := *f.overtimeUntil(t, o.reservationID)
	setUntil := func(value *time.Time) {
		_, err := f.pool.Exec(t.Context(), "UPDATE recordings SET overtime_until = $2 WHERE reservation_id = $1", o.reservationID, value)
		assert.NoError(t, err)
	}
	setUntil(nil)
	hook := &messageHook{message: "finishing the recording left in progress", once: sync.Once{}, hook: func() { setUntil(&until) }}
	stream, _, done := o.takeOverWith(t, false, slog.New(hook))
	stream.next(t, o.section(overtimeEvent, 7))
	require.Eventually(t, func() bool {
		return f.segments(t, o.reservationID) == 2
	}, waitTimeout, 10*time.Millisecond, "the new mikan continues the recording")

	stream.next(t, o.section(7, 8))
	require.Eventually(t, func() bool {
		_, ended := f.broadcastTimes(t, o.reservationID)

		return ended != nil
	}, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(domain.DefaultMarginSeconds * time.Second)
	require.NoError(t, wait(t, done))
	got, _ := f.recording(t, o.reservationID)
	// 時計を進めずに担当を取っているので、途切れた区間はない。
	assert.Equal(t, string(domain.RecordingStateCompleted), got.state)
}

// TestRecorderRecordsOvertimeWhenLeavingRecording は、延長の終わりを DB に書けないまま担当を失った mikan が、録画をやめるときに、
// もう 1 度書くことを確認する。書かないと、担当を取った mikan は、延長していないものとして録画を終える。
func TestRecorderRecordsOvertimeWhenLeavingRecording(t *testing.T) {
	t.Parallel()

	const column = "overtime_until"
	o := startOvertime(t, false)
	f := o.f
	before := *f.overtimeUntil(t, o.reservationID)
	var stop func(error)
	var renameErr error
	hook := &messageHook{message: "failed to record the overtime", once: sync.Once{}, hook: func() {
		// 書けるようになるのと同時に担当を失う。
		_, renameErr = f.pool.Exec(t.Context(), "ALTER TABLE recordings RENAME COLUMN overtime_until_renamed TO overtime_until")
		stop(recording.ErrLeaseLost)
	}}
	stream, stopNext, done := o.takeOverWith(t, true, slog.New(hook))
	stop = stopNext
	stream.next(t, o.section(overtimeEvent, 7))
	o.stop(recording.ErrHandedOver)
	require.ErrorIs(t, wait(t, o.done), recording.ErrHandedOver)

	f.renameColumn(t, recordingsTable, column, column+"_renamed")
	f.clock.Advance(4 * time.Minute)
	stream.next(t, o.section(overtimeEvent, 7))
	require.ErrorIs(t, wait(t, done), recording.ErrLeaseLost)
	require.NoError(t, renameErr)
	assert.True(t, f.overtimeUntil(t, o.reservationID).After(before.Add(time.Minute)), "the overtime is recorded when leaving the recording")
}

// TestRecorderKeepsEndMarginGapWhenTakenOverWithoutStream は、放送中の番組の録画を予定の終わりの前に取った mikan が、一度もストリームを
// 読めなかったら、後ろのマージンも含む予定の終わりまでを途切れた区間にすることを確認する。
func TestRecorderKeepsEndMarginGapWhenTakenOverWithoutStream(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	stream := newSteppedStream()
	recorder, dir := f.newRecorder(t, stream, nil)
	assignment := recording.Assignment{
		ID: id.New(), ReservationID: reservationID, Priority: recording.Priority, Generation: 1, HandedOver: false, PreviousLeaseExpiresAt: nil,
	}
	stop, done := f.sessionWith(t, recorder, &assignment)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	stream.next(t, eitPFPacketsFrom(new(byte), 0x0400, overtimeEvent, 7))
	require.Eventually(t, func() bool {
		started, _ := f.broadcastTimes(t, reservationID)

		return started != nil
	}, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(overtimePlannedEnd().Add(-time.Minute).Sub(f.clock.Now()))
	stop(recording.ErrLeaseLost)
	require.ErrorIs(t, wait(t, done), recording.ErrLeaseLost)

	// 開いても、何も送らずにすぐ閉じるストリームだけを渡す。
	empty := newStalledStream(nil)
	empty.opened.Store(1)
	next, _ := f.newRecorderIn(t, dir, f.pool, empty, nil, nil, slog.New(slog.DiscardHandler), nil)
	assignment.Generation = 2
	_, done = f.sessionWith(t, next, &assignment)
	require.Eventually(t, func() bool { return empty.opened.Load() >= 3 }, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(overtimePlannedEnd().Add(time.Second).Sub(f.clock.Now()))
	require.NoError(t, wait(t, done))
	gaps := f.gaps(t, reservationID)
	require.Len(t, gaps, 1)
	assert.False(t, gaps[0].To.Before(overtimePlannedEnd()), "gap to %s", gaps[0].To)
}
