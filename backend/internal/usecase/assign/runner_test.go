package assign_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
	"github.com/SlashNephy/kotatsu/internal/usecase/tunerstate"
)

const grNetworkID = 0x7FE0

// grService は、偽チューナーサーバーの地上波の 3 つのチャンネルの、i 番目のサービスの ID を返す。
// 地上波のチューナーは 2 本ある。
func grService(i int) int64 {
	serviceIDs := []int{0x0400, 0x0408, 0x0410}

	return faketuner.ServiceItemID(grNetworkID+i, serviceIDs[i])
}

func testNow() time.Time {
	return time.Date(2026, 10, 10, 12, 10, 0, 0, time.UTC)
}

func noGuard(context.Context, pgx.Tx) error { return nil }

type fixture struct {
	pool         *pgxpool.Pool
	clock        *clocktest.Fake
	reservations *reserve.Reservations
	runner       *assign.Runner
}

// newFixture は、偽チューナーサーバーの EPG とチューナーの構成を、12:10 の時点で取り込んだ DB を用意する。
// 番組は 11:00 から 30 分ごとに並び、eventId 6 は 13:30 に始まる。
func newFixture(t *testing.T) *fixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.New(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))

	server := httptest.NewServer(faketuner.New(faketuner.DefaultOptions(testNow(), nil)))
	t.Cleanup(server.Close)
	client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
	require.NoError(t, err)
	clk := clocktest.NewFake(testNow())
	_, err = epg.NewReconciler(pool, client, clk, noGuard).SyncAll(t.Context())
	require.NoError(t, err)
	require.NoError(t, tunerstate.NewMonitor(pool, client, clk, noGuard, slog.New(slog.DiscardHandler), nil).Check(t.Context()))

	return &fixture{
		pool:         pool,
		clock:        clk,
		reservations: reserve.NewReservations(clk, audit.NewRecorder(clk)),
		runner:       assign.NewRunner(pool, clk, noGuard, slog.New(slog.DiscardHandler), assign.FixedDefaults(domain.DefaultRecordingSettings()), nil),
	}
}

// reserve は、地上波の i 番目のサービスの、13:30 に始まる番組 (eventId 6) を予約する。
func (f *fixture) reserve(t *testing.T, service int, overrides *domain.RecordingOverrides) uuid.UUID {
	t.Helper()

	reservation, _, err := f.reservations.CreateProgram(t.Context(), f.pool, audit.System("test"), &reserve.ProgramInput{
		ServiceID: grService(service), EventID: 6, FollowEventRelay: true, Overrides: overrides,
	})
	require.NoError(t, err)

	return reservation.ID
}

type stored struct {
	state        string
	tuner        *int64
	plannedStart *time.Time
}

func (f *fixture) stored(t *testing.T, reservationID uuid.UUID) stored {
	t.Helper()

	var s stored
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT assignment_state, assigned_tuner, planned_start_at FROM reservations WHERE id = $1", reservationID).
		Scan(&s.state, &s.tuner, &s.plannedStart))

	return s
}

func (f *fixture) peers(t *testing.T, reservationID uuid.UUID) []uuid.UUID {
	t.Helper()

	var peers []uuid.UUID
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT assignment_peers FROM reservations WHERE id = $1", reservationID).Scan(&peers))

	return peers
}

func (f *fixture) version(t *testing.T, channel string) int64 {
	t.Helper()

	var version int64
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT coalesce((SELECT version FROM change_versions WHERE channel = $1), 0)", channel).Scan(&version))

	return version
}

// notifiedConflicts は、競合を通知したイベントの、予約の ID を返す。
func (f *fixture) notifiedConflicts(t *testing.T) []uuid.UUID {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT (payload->>'reservationId')::uuid FROM notification_events WHERE kind = 'reservation_conflict'")
	require.NoError(t, err)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	require.NoError(t, err)

	return ids
}

func (f *fixture) runOnce(t *testing.T) *assign.Result {
	t.Helper()

	result, err := f.runner.RunOnce(t.Context())
	require.NoError(t, err)

	return result
}

// TestRunOnceStoresAssignments は、割り当ての結果を DB に書き、新たな競合だけを通知することを確認する。
func TestRunOnceStoresAssignments(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	// 地上波のチューナーは 2 本なので、同じ時刻の 3 つのチャンネルのうち、ID の最も大きい予約が競合する。
	ids := []uuid.UUID{f.reserve(t, 0, nil), f.reserve(t, 1, nil), f.reserve(t, 2, nil)}
	conflicted := ids[0]
	for _, id := range ids[1:] {
		if string(id[:]) > string(conflicted[:]) {
			conflicted = id
		}
	}

	result := f.runOnce(t)
	assert.Equal(t, 3, result.Changed)
	assert.Equal(t, []uuid.UUID{conflicted}, result.NewConflicts)
	assert.Equal(t, []uuid.UUID{conflicted}, f.notifiedConflicts(t))
	assert.Positive(t, f.version(t, assign.ConflictChannel))
	for _, id := range ids {
		want := string(domain.AssignmentStateOK)
		if id == conflicted {
			want = string(domain.AssignmentStateConflict)
		}
		assert.Equal(t, want, f.stored(t, id).state)
	}

	// 何も変わらなければ書かず、続いている競合は新たな競合として通知しない。
	conflicts := f.version(t, assign.ConflictChannel)
	assert.Equal(t, &assign.Result{Changed: 0, NewConflicts: []uuid.UUID{}}, f.runOnce(t))
	assert.Equal(t, conflicts, f.version(t, assign.ConflictChannel))
	assert.Equal(t, []uuid.UUID{conflicted}, f.notifiedConflicts(t))

	// 1 件を無効にすると、競合していた予約にチューナーが空く。無効にした予約の結果は消す。
	disabled := ids[0]
	if disabled == conflicted {
		disabled = ids[1]
	}
	_, err := f.reservations.Update(t.Context(), f.pool, audit.System("test"), disabled, &reserve.Update{Enabled: new(false)})
	require.NoError(t, err)
	f.runOnce(t)
	assert.Equal(t, string(domain.AssignmentStateOK), f.stored(t, conflicted).state)
	assert.Equal(t, stored{state: "pending", tuner: nil, plannedStart: nil}, f.stored(t, disabled))
}

// TestRunOnceStoresPeers は、競合した予約に、チューナーを取り合っている相手の予約を残し、
// 競合が解ければ空に戻すことを確認する (#1502)。
func TestRunOnceStoresPeers(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ids := []uuid.UUID{f.reserve(t, 0, nil), f.reserve(t, 1, nil), f.reserve(t, 2, nil)}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	// 地上波のチューナーは 2 本なので、ID の最も大きい予約が競合し、残りの 2 件が相手になる。
	conflicted := ids[2]
	f.runOnce(t)
	assert.Equal(t, ids[:2], f.peers(t, conflicted))
	assert.Equal(t, []uuid.UUID{}, f.peers(t, ids[0]))

	_, err := f.reservations.Update(t.Context(), f.pool, audit.System("test"), ids[0], &reserve.Update{Enabled: new(false)})
	require.NoError(t, err)
	result := f.runOnce(t)
	assert.Positive(t, result.Changed)
	assert.Equal(t, []uuid.UUID{}, f.peers(t, conflicted))
	assert.Equal(t, []uuid.UUID{}, f.peers(t, ids[0]))
}

// TestRunOnceNotifiesConflictOnce は、競合と競合でない状態を行き来しても、同じ予約の競合は 1 回だけ通知することを確認する (#430)。
// チューナーの一覧が一時的に変わると、ちょうど足りるかどうかの境目の予約が行き来し、そのたびに通知していた。
// 通知してから一定の時間 (conflictRenotifyAfter) が過ぎたか、予約を変えたら、また通知する。
func TestRunOnceNotifiesConflictOnce(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ids := []uuid.UUID{f.reserve(t, 0, nil), f.reserve(t, 1, nil), f.reserve(t, 2, nil)}
	f.runOnce(t)
	notified := f.notifiedConflicts(t)
	require.Len(t, notified, 1)
	conflicted := notified[0]
	other := ids[0]
	if other == conflicted {
		other = ids[1]
	}
	flap := func() []uuid.UUID {
		t.Helper()

		// 1 件を無効にして競合を解き、有効に戻してまた競合にする。
		for _, enabled := range []bool{false, true} {
			_, err := f.reservations.Update(t.Context(), f.pool, audit.System("test"), other, &reserve.Update{Enabled: new(enabled)})
			require.NoError(t, err)
			f.runOnce(t)
		}
		require.Equal(t, string(domain.AssignmentStateConflict), f.stored(t, conflicted).state)

		return f.notifiedConflicts(t)
	}

	assert.Len(t, flap(), 1, "the same conflict must not be notified again")

	// 通知してから時間が過ぎたことにする。時計を進めると、予約した番組が始まってしまうので、通知の時刻を戻す。
	_, err := f.pool.Exec(t.Context(), "UPDATE notification_events SET occurred_at = occurred_at - interval '25 hours' WHERE kind = 'reservation_conflict'")
	require.NoError(t, err)
	assert.Len(t, flap(), 2, "the conflict is notified again after a while")

	// 競合している予約を変えたら、また通知する。
	f.clock.Advance(time.Minute)
	_, err = f.reservations.Update(t.Context(), f.pool, audit.System("test"), conflicted,
		&reserve.Update{Overrides: &domain.RecordingOverrides{EndMarginSeconds: new(30)}})
	require.NoError(t, err)
	assert.Len(t, flap(), 3, "the conflict is notified again after the reservation changes")
}

// TestRunOnceUsesRecordingSettings は、録画設定のマージンを、全体の既定値に予約の上書きを重ねて使うことを確認する。
func TestRunOnceUsesRecordingSettings(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	withDefault := f.reserve(t, 0, nil)
	withOverride := f.reserve(t, 1, &domain.RecordingOverrides{StartMarginSeconds: new(60)})
	f.runOnce(t)

	start := time.Date(2026, 10, 10, 13, 30, 0, 0, time.UTC)
	assert.Equal(t, start.Add(-domain.DefaultMarginSeconds*time.Second), f.stored(t, withDefault).plannedStart.UTC())
	assert.Equal(t, start.Add(-time.Minute), f.stored(t, withOverride).plannedStart.UTC())
}

// TestRunOnceReadsDefaultsEachTime は、録画設定の全体の既定値を、割り当てのたびに引くことを確認する。
// 画面で既定値を変えたら、次の割り当てから反映する (設計書 11.2)。
func TestRunOnceReadsDefaultsEachTime(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	margin := domain.DefaultMarginSeconds
	var loadErr error
	f.runner = assign.NewRunner(f.pool, f.clock, noGuard, slog.New(slog.DiscardHandler), func(context.Context, sqlc.DBTX) (*domain.RecordingSettings, error) {
		if loadErr != nil {
			return nil, loadErr
		}
		settings := domain.DefaultRecordingSettings()
		settings.StartMarginSeconds = margin

		return settings, nil
	}, nil)
	reservationID := f.reserve(t, 0, nil)
	start := time.Date(2026, 10, 10, 13, 30, 0, 0, time.UTC)
	f.runOnce(t)
	assert.Equal(t, start.Add(-domain.DefaultMarginSeconds*time.Second), f.stored(t, reservationID).plannedStart.UTC())

	margin = 120
	f.runOnce(t)
	assert.Equal(t, start.Add(-2*time.Minute), f.stored(t, reservationID).plannedStart.UTC())

	// 既定値を引けなければ、割り当てを変えずにエラーを返す。
	loadErr = errors.New("load failed")
	_, err := f.runner.RunOnce(t.Context())
	require.ErrorIs(t, err, loadErr)
	assert.Equal(t, start.Add(-2*time.Minute), f.stored(t, reservationID).plannedStart.UTC())
}

// TestRunOnceKeepsRecordingReservations は、録画が始まった予約を、後から優先度の高い予約が来ても動かさないことを確認する。
func TestRunOnceKeepsRecordingReservations(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recording := f.reserve(t, 0, nil)
	f.runOnce(t)
	before := f.stored(t, recording)
	require.NotNil(t, before.tuner)

	// 録画が始まった後に、同じ時刻の優先度の高い予約が 2 件増える。
	f.clock.Advance(80 * time.Minute)
	high := &domain.RecordingOverrides{Priority: new(10)}
	others := []uuid.UUID{f.reserve(t, 1, high), f.reserve(t, 2, high)}
	result := f.runOnce(t)

	assert.Equal(t, before, f.stored(t, recording))
	assert.Len(t, result.NewConflicts, 1)
	assert.Contains(t, others, result.NewConflicts[0])
}

// TestRunOnceKeepsPartialRecordingPartial は、一部のみの予定で録り始めた予約が、優先度の高い予約から
// チューナーを取り返さないことを確認する (#2300)。地上波のチューナーは 2 本ある。
func TestRunOnceKeepsPartialRecordingPartial(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	// 低い予約は 13:30〜14:30 に延ばす。優先度の高い 2 件の 14:00 の番組 (eventId 7) が、14:00 からチューナーを 2 本とも使う。
	low := f.reserve(t, 0, nil)
	_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET end_at = end_at + interval '30 minutes' WHERE id = $1", low)
	require.NoError(t, err)
	high := make([]uuid.UUID, 0, 2)
	for _, service := range []int{1, 2} {
		reservation, _, err := f.reservations.CreateProgram(t.Context(), f.pool, audit.System("test"), &reserve.ProgramInput{
			ServiceID: grService(service), EventID: 7, FollowEventRelay: true, Overrides: &domain.RecordingOverrides{Priority: new(10)},
		})
		require.NoError(t, err)
		high = append(high, reservation.ID)
	}
	f.runOnce(t)
	planned := func(id uuid.UUID) [4]any {
		var state string
		var tuner *int64
		var start, end time.Time
		require.NoError(t, f.pool.QueryRow(t.Context(),
			"SELECT assignment_state, assigned_tuner, planned_start_at, planned_end_at FROM reservations WHERE id = $1", id).
			Scan(&state, &tuner, &start, &end))

		return [4]any{state, tuner, start.UTC(), end.UTC()}
	}
	before := planned(low)
	require.Equal(t, string(domain.AssignmentStatePartial), before[0])

	// 低い予約が録り始めた後も、14:00 までの一部のみのままで、優先度の高い予約は競合にならない。
	// 優先度の高い予約は、まだ録り始めていないので、チューナーを入れ替えることはある。
	f.clock.Advance(80 * time.Minute)
	result := f.runOnce(t)
	assert.Equal(t, before, planned(low))
	for _, id := range high {
		assert.Equal(t, string(domain.AssignmentStateOK), f.stored(t, id).state)
	}
	assert.Empty(t, result.NewConflicts)
}

// TestRunRecomputesOnReservationChanges は、予約が変わると、その通知を受けて計算し直すことを確認する。
func TestRunRecomputesOnReservationChanges(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	runner := assign.NewRunner(f.pool, f.clock, noGuard, slog.New(slog.DiscardHandler), assign.FixedDefaults(domain.DefaultRecordingSettings()),
		&assign.RunnerOptions{Debounce: 10 * time.Millisecond, Interval: time.Hour, PollOnly: false, PollInterval: 0, ShareByService: false})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- runner.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		assert.NoError(t, <-done)
	})

	// 最初の予約が割り当てられるのを待ち、始めたときの計算が終わったことを確認する。
	first := f.reserve(t, 0, nil)
	require.Eventually(t, func() bool {
		return f.stored(t, first).state == string(domain.AssignmentStateOK)
	}, 10*time.Second, 20*time.Millisecond)

	// 定期の計算は 1 時間後なので、次の予約が割り当てられるのは、予約の変更の通知を受けたときだけである。
	second := f.reserve(t, 1, nil)
	require.Eventually(t, func() bool {
		return f.stored(t, second).state == string(domain.AssignmentStateOK)
	}, 10*time.Second, 20*time.Millisecond)
}

// TestRunOnceEDCB は、EDCB の性質を渡した割り当てを、DB を通して確認する (#1536)。地上波のチューナーは 2 本ある。
//   - 相乗りの単位がサービスなら、同じチャンネルの別のサービス (こたつテスト1 とサブ) は別のチューナーになる。
//   - チューナーサーバー自身の予約がチューナーを使う時間帯 (tuner_occupancies) のチューナーは使わない。
func TestRunOnceEDCB(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		shareByService bool
		occupied       bool
		// conflicts は、競合になる予約の数。
		conflicts int
	}{
		{name: "mirakurun", shareByService: false, occupied: false, conflicts: 0},
		{name: "edcb shares by service", shareByService: true, occupied: false, conflicts: 1},
		{name: "a tuner occupied by an edcb reservation", shareByService: false, occupied: true, conflicts: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			if tt.occupied {
				var tuner int64
				require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT min(tuner_index) FROM tuners WHERE 'GR' = ANY(types)").Scan(&tuner))
				_, err := f.pool.Exec(t.Context(), "INSERT INTO tuner_occupancies (tuner_index, start_at, end_at) VALUES ($1, $2, $3)",
					tuner, testNow().Add(time.Hour), testNow().Add(3*time.Hour))
				require.NoError(t, err)
			}
			runner := assign.NewRunner(f.pool, f.clock, noGuard, slog.New(slog.DiscardHandler), assign.FixedDefaults(domain.DefaultRecordingSettings()),
				&assign.RunnerOptions{Debounce: 0, Interval: 0, PollOnly: false, PollInterval: 0, ShareByService: tt.shareByService})
			// こたつテスト1 (チャンネル 27) とこたつテスト2 (チャンネル 26) の 13:30 の番組。
			ids := []uuid.UUID{f.reserve(t, 0, nil), f.reserve(t, 1, nil)}
			if !tt.occupied {
				// こたつテスト1 のサブのサービスも、チャンネル 27 にある。
				reservation, _, err := f.reservations.CreateProgram(t.Context(), f.pool, audit.System("test"), &reserve.ProgramInput{
					ServiceID: faketuner.ServiceItemID(grNetworkID, 0x0401), EventID: 6, FollowEventRelay: true, Overrides: nil,
				})
				require.NoError(t, err)
				ids = append(ids, reservation.ID)
			}
			_, err := runner.RunOnce(t.Context())
			require.NoError(t, err)
			conflicts := 0
			for _, id := range ids {
				if f.stored(t, id).state == string(domain.AssignmentStateConflict) {
					conflicts++
				}
			}
			assert.Equal(t, tt.conflicts, conflicts)
		})
	}
}

// TestRunOnceEDCBKeepsOtherRecording は、EDCB の予約が録画中のチューナーをふさいでも、もう 1 本のチューナーで録画中の予約を
// 競合にしないことを、DB を通して確認する (#2991)。地上波のチューナーは 2 本ある。
func TestRunOnceEDCBKeepsOtherRecording(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	first, second := f.reserve(t, 0, nil), f.reserve(t, 1, nil)
	f.runOnce(t)
	before := f.stored(t, second)
	require.Equal(t, string(domain.AssignmentStateOK), before.state)

	// 2 件の 13:30 の番組を録画している 13:35 に、1 件目のチューナーを、EDCB の予約が 13:45 からふさぐ。
	f.clock.Advance(85 * time.Minute)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO tuner_occupancies (tuner_index, start_at, end_at)
		SELECT assigned_tuner, $2, $3 FROM reservations WHERE id = $1`, first, testNow().Add(95*time.Minute), testNow().Add(3*time.Hour))
	require.NoError(t, err)

	result := f.runOnce(t)
	assert.Empty(t, result.NewConflicts)
	assert.Equal(t, before, f.stored(t, second))
	assert.Equal(t, string(domain.AssignmentStatePartial), f.stored(t, first).state)
}
