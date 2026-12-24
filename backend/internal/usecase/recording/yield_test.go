package recording_test

import (
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
	"github.com/SlashNephy/kotatsu/internal/usecase/tunerstate"
)

// singleTuner は、地上波のチューナーが 1 本だけで、パケット packets を流し続けるチューナーサーバーにつなぐ。
func (f *fixture) singleTuner(t *testing.T, packets []byte) *mirakurun.Client {
	t.Helper()

	opts := faketuner.DefaultOptions(testNow(), append(packets, nullPacket()...))
	opts.Tuners = []*faketuner.TunerConfig{{Name: "GR0", Types: []string{"GR"}}}
	server := httptest.NewServer(faketuner.New(opts))
	t.Cleanup(server.Close)
	client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
	require.NoError(t, err)
	require.NoError(t, tunerstate.NewMonitor(f.pool, client, f.clock, noGuard, slog.New(slog.DiscardHandler), nil).Check(t.Context()))

	return client
}

// lengthen は、予約と番組表の、eventId 6 の番組の終わりを 30 分延ばす。割り当ては計算し直さない。
func (f *fixture) lengthen(t *testing.T, reservationID uuid.UUID) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET end_at = end_at + interval '30 min' WHERE id = $1", reservationID)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE programs SET end_at = end_at + interval '30 min' WHERE service_id = $1 AND event_id = 6", grService(0))
	require.NoError(t, err)
}

// setPriority は、予約の優先度を変えて、割り当てを計算し直す。
func (f *fixture) setPriority(t *testing.T, reservationID uuid.UUID, priority int) {
	t.Helper()

	_, err := f.reservations.Update(t.Context(), f.pool, audit.System("test"), reservationID, &reserve.Update{
		Overrides: &domain.RecordingOverrides{Priority: &priority},
	})
	require.NoError(t, err)
	f.assign(t)
}

func (f *fixture) assign(t *testing.T) {
	t.Helper()

	_, err := f.assigner.RunOnce(t.Context())
	require.NoError(t, err)
}

// allocation は、予約の割り当ての状態と、録る予定の始まりと終わり。
type allocation struct {
	state      domain.AssignmentState
	start, end time.Time
}

func (f *fixture) allocation(t *testing.T, reservationID uuid.UUID) allocation {
	t.Helper()

	var a allocation
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT assignment_state, planned_start_at, planned_end_at FROM reservations WHERE id = $1", reservationID).
		Scan(&a.state, &a.start, &a.end))

	return a
}

// waitForSegment は、予約の録画のファイルができるまで待つ。
func (f *fixture) waitForSegment(t *testing.T, reservationID uuid.UUID) {
	t.Helper()

	require.Eventually(t, func() bool { return len(f.files(t, reservationID)) > 0 }, waitTimeout, 10*time.Millisecond)
}

// TestRecorderYieldsTunerToHigherPriority は、後ろの優先度の高い予約に本編の終わりを削られた「一部のみ」の録画が、
// 番組が放送中でも予定の終わりで止まり、後ろの予約を始まりから録れることを確認する (recording-first、設計書 5.1)。
func TestRecorderYieldsTunerToHigherPriority(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// present と following は、EIT[p/f] の放送中と次の番組。予約した番組は 6。
		present, following uint16
		wantNotBroadcast   bool
	}{
		{name: "番組が放送中", present: 6, following: 7, wantNotBroadcast: false},
		{name: "番組が繰り下げられて、まだ始まっていない", present: 5, following: 6, wantNotBroadcast: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			client := f.singleTuner(t, eitPFPackets(tt.present, tt.following))
			// 13:30 から 14:30 までの番組と、14:00 からの、優先度の高い別の局の番組。
			low := f.reserve(t, 0)
			f.lengthen(t, low)
			high := f.reserveEvent(t, 1, 7)
			f.setPriority(t, high, 10)
			cut := f.allocation(t, low)
			require.Equal(t, domain.AssignmentStatePartial, cut.state)
			require.Equal(t, domain.AssignmentStateOK, f.allocation(t, high).state)
			require.Equal(t, f.allocation(t, high).start, cut.end)

			lowRecorder, _ := f.newRecorder(t, client, nil)
			_, lowDone := f.session(t, lowRecorder, low)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			f.waitForSegment(t, low)
			// 予定の終わりより前に、予約を読み直させる。
			f.clock.Advance(cut.end.Add(-time.Minute).Sub(f.clock.Now()))
			time.Sleep(100 * time.Millisecond)
			f.clock.Advance(cut.end.Sub(f.clock.Now()))
			require.NoError(t, wait(t, lowDone))
			var notBroadcast bool
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT not_broadcast FROM recordings WHERE reservation_id = $1", low).Scan(&notBroadcast))
			assert.Equal(t, tt.wantNotBroadcast, notBroadcast)

			highRecorder, _ := f.newRecorder(t, client, nil)
			stop, highDone := f.session(t, highRecorder, high)
			f.waitForSegment(t, high)
			stop(errStopForTest)
			assert.ErrorIs(t, wait(t, highDone), errStopForTest)
		})
	}
}

// TestRecorderKeepsExtendingPartialRecording は、本編の終わりを削られていなければ、「一部のみ」の録画も、
// 番組が放送中なら予定の終わりを過ぎて録り続けることを確認する (設計書 5.1)。
func TestRecorderKeepsExtendingPartialRecording(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// setup は、予約の割り当てを決める。戻り値の予約を録る。
		setup func(t *testing.T, f *fixture) uuid.UUID
		// beforeEnd は、録り始めてから予定の終わりまでの間に起こること。
		beforeEnd func(t *testing.T, f *fixture, reservationID uuid.UUID)
	}{
		{
			name: "後ろの予約が取り消された",
			setup: func(t *testing.T, f *fixture) uuid.UUID {
				t.Helper()

				low := f.reserve(t, 0)
				f.lengthen(t, low)
				f.setPriority(t, f.reserveEvent(t, 1, 7), 10)

				return low
			},
			beforeEnd: func(t *testing.T, f *fixture, _ uuid.UUID) {
				t.Helper()

				_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET enabled = false WHERE event_id = 7")
				require.NoError(t, err)
				f.assign(t)
			},
		},
		{
			// 前の番組 (13:00 から 13:40) に始まりを削られる。終わりは、延長を番組表で知った後、まだ割り当てを計算し直していない。
			name: "始まりだけを削られ、終わりの直前に延長された",
			setup: func(t *testing.T, f *fixture) uuid.UUID {
				t.Helper()

				high := f.reserveEvent(t, 1, 5)
				_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET end_at = end_at + interval '10 min' WHERE id = $1", high)
				require.NoError(t, err)
				f.setPriority(t, high, 10)

				return f.reserve(t, 0)
			},
			beforeEnd: func(t *testing.T, f *fixture, reservationID uuid.UUID) {
				t.Helper()

				f.lengthen(t, reservationID)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			client := f.singleTuner(t, eitPFPackets(6, 7))
			reservationID := tt.setup(t, f)
			planned := f.allocation(t, reservationID)
			require.Equal(t, domain.AssignmentStatePartial, planned.state)

			recorder, _ := f.newRecorder(t, client, nil)
			stop, done := f.session(t, recorder, reservationID)
			f.clock.Advance(planned.start.Sub(f.clock.Now()))
			f.waitForSegment(t, reservationID)
			f.clock.Advance(planned.end.Add(-time.Minute).Sub(f.clock.Now()))
			time.Sleep(100 * time.Millisecond)
			tt.beforeEnd(t, f, reservationID)
			time.Sleep(100 * time.Millisecond)
			f.clock.Advance(planned.end.Add(time.Second).Sub(f.clock.Now()))
			select {
			case err := <-done:
				require.FailNow(t, "the recording stopped while the program was on air", "%v", err)
			case <-time.After(300 * time.Millisecond):
			}
			stop(errStopForTest)
			assert.ErrorIs(t, wait(t, done), errStopForTest)
		})
	}
}
