package rule_test

import (
	"context"
	"fmt"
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
	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
)

const (
	// grNetworkID と grServiceID は、faketuner.DefaultOptions の最初のサービス (こたつテスト1)。subServiceID は同じチャンネルのサブチャンネル。
	grNetworkID  = 0x7FE0
	grServiceID  = 0x0400
	subServiceID = 0x0401
)

func serviceID() int64 {
	return faketuner.ServiceItemID(grNetworkID, grServiceID)
}

type engineFixture struct {
	pool         *pgxpool.Pool
	fake         *faketuner.Server
	clock        *clocktest.Fake
	reconciler   *epg.Reconciler
	rules        *rule.Rules
	reservations *reserve.Reservations
	engine       *rule.Engine
	user         *audit.Actor
}

// newEngineFixture は、偽チューナーサーバーの EPG を 12:10 の時点で同期した DB を用意する。
// こたつテスト1 の番組は、eventId 1 が 11:00 に始まり、30 分ごとに並ぶ。eventId 4 以降が、これから放送される番組である。
func newEngineFixture(tb testing.TB, extra ...*faketuner.Program) *engineFixture {
	tb.Helper()

	pool := migratedPool(tb)
	options := faketuner.DefaultOptions(testNow(), nil)
	options.Programs = append(options.Programs, extra...)
	fake := faketuner.New(options)
	server := httptest.NewServer(fake)
	tb.Cleanup(server.Close)
	client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
	require.NoError(tb, err)

	clk := clocktest.NewFake(testNow())
	noGuard := func(context.Context, pgx.Tx) error { return nil }
	reconciler := epg.NewReconciler(pool, client, clk, noGuard)
	_, err = reconciler.SyncAll(tb.Context())
	require.NoError(tb, err)

	location, err := time.LoadLocation("Asia/Tokyo")
	require.NoError(tb, err)
	recorder := audit.NewRecorder(clk)
	reservations := reserve.NewReservations(clk, recorder)

	f := &engineFixture{
		pool:         pool,
		fake:         fake,
		clock:        clk,
		reconciler:   reconciler,
		rules:        rule.NewRules(clk, recorder),
		reservations: reservations,
		engine:       rule.NewEngine(pool, clk, location, func(context.Context, pgx.Tx) error { return nil }, reservations),
		user:         newUser(tb, pool),
	}

	return f
}

// createRule は、こたつテスト1 の番組名が pattern に一致する番組を予約するルールを作る。
func (f *engineFixture) createRule(tb testing.TB, pattern string, modify func(in *rule.Input)) *rule.Rule {
	tb.Helper()

	in := &rule.Input{
		Name:    pattern,
		Memo:    "",
		Enabled: true,
		Conditions: &match.Conditions{
			Keywords:   []*match.Keyword{{Text: pattern, Regexp: true, CaseSensitive: false, Fields: []match.Field{match.FieldName}}},
			ServiceIDs: []int64{serviceID()},
		},
		Overrides:           nil,
		ValidFrom:           nil,
		ValidUntil:          nil,
		AvoidDuplicates:     false,
		DuplicateWindowDays: nil,
		FollowEventRelay:    true,
	}
	if modify != nil {
		modify(in)
	}
	created, err := f.rules.Create(tb.Context(), f.pool, f.user, in)
	require.NoError(tb, err)

	return created
}

func (f *engineFixture) run(tb testing.TB) *rule.Result {
	tb.Helper()

	result, err := f.engine.Run(tb.Context())
	require.NoError(tb, err)

	return result
}

// reserved は、予約した番組の eventId と、予約が有効かどうかを返す。
func (f *engineFixture) reserved(t *testing.T) map[int64]bool {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT event_id, enabled FROM reservations WHERE service_id = $1", serviceID())
	require.NoError(t, err)
	defer rows.Close()
	reserved := map[int64]bool{}
	for rows.Next() {
		var (
			eventID int64
			enabled bool
		)
		require.NoError(t, rows.Scan(&eventID, &enabled))
		reserved[eventID] = enabled
	}
	require.NoError(t, rows.Err())

	return reserved
}

func (f *engineFixture) reservationOf(t *testing.T, eventID int64) *domain.Reservation {
	t.Helper()

	var reservationID uuid.UUID
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT id FROM reservations WHERE service_id = $1 AND event_id = $2", serviceID(), eventID).Scan(&reservationID))
	reservation, err := query.New(f.pool).GetReservation(t.Context(), reservationID)
	require.NoError(t, err)

	return reservation
}

func (f *engineFixture) linkedRules(t *testing.T, eventID int64) []uuid.UUID {
	t.Helper()

	rows, err := f.pool.Query(t.Context(),
		"SELECT rr.rule_id FROM reservation_rules rr JOIN reservations r ON r.id = rr.reservation_id WHERE r.service_id = $1 AND r.event_id = $2 ORDER BY rr.rule_id",
		serviceID(), eventID)
	require.NoError(t, err)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	require.NoError(t, err)

	return ids
}

func TestEngineIsIdempotent(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	f.createRule(t, `テスト番組 (5|6)$`, nil)

	assert.Equal(t, &rule.Result{Created: 2, Deleted: 0, Linked: 2, Unlinked: 0, Skipped: map[uuid.UUID]error{}, WatchCreated: 0, WatchDeleted: 0, WatchSkipped: map[uuid.UUID]error{}, DismissalsPruned: 0}, f.run(t))
	want := map[int64]bool{5: true, 6: true}
	assert.Equal(t, want, f.reserved(t))
	assert.Equal(t, domain.ReservationKindRule, f.reservationOf(t, 5).Kind)

	// 同じ EPG とルールで何度照合しても、予約の集合は変わらない。
	for range 3 {
		assert.Equal(t, &rule.Result{Created: 0, Deleted: 0, Linked: 0, Unlinked: 0, Skipped: map[uuid.UUID]error{}, WatchCreated: 0, WatchDeleted: 0, WatchSkipped: map[uuid.UUID]error{}, DismissalsPruned: 0}, f.run(t))
		assert.Equal(t, want, f.reserved(t))
	}
}

// TestEngineFollowsEventRelaySettingOfRules は、ルール予約のイベントリレーへの追従を、一致したルールに合わせることを確認する。
func TestEngineFollowsEventRelaySettingOfRules(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	f.createRule(t, `テスト番組 5$`, func(in *rule.Input) { in.FollowEventRelay = false })
	f.run(t)
	assert.False(t, f.reservationOf(t, 5).FollowEventRelay)

	// 追従するルールも一致すると、追従するようになる。
	f.createRule(t, `テスト番組 (5|6)$`, func(in *rule.Input) { in.FollowEventRelay = true })
	f.run(t)
	assert.True(t, f.reservationOf(t, 5).FollowEventRelay)
}

// unmatchedInput は、ルール r を、どの番組にも一致しない条件に変える入力を返す。
func unmatchedInput(r *rule.Rule) *rule.Input {
	return &rule.Input{
		Name: r.Name, Memo: "", Enabled: true,
		Conditions: &match.Conditions{Keywords: []*match.Keyword{{Text: "一致しない", Regexp: false, CaseSensitive: false, Fields: []match.Field{match.FieldName}}}},
		Overrides:  nil, ValidFrom: nil, ValidUntil: nil, AvoidDuplicates: false, DuplicateWindowDays: nil, FollowEventRelay: true,
	}
}

// TestEngineDeletesReservationsThatNoLongerMatch は、どのルールにも一致しなくなった録画前の予約を消し、
// 放送が始まった予約は残すことを確認する。
func TestEngineDeletesReservationsThatNoLongerMatch(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	r := f.createRule(t, `テスト番組 (5|6)$`, nil)
	f.run(t)

	// eventId 5 (13:00〜) の放送が始まった後に、ルールがどちらにも一致しなくなる。
	f.clock.Advance(time.Hour)
	in := unmatchedInput(r)
	_, err := f.rules.Update(t.Context(), f.pool, f.user, r.ID, in)
	require.NoError(t, err)

	assert.Equal(t, 1, f.run(t).Deleted)
	assert.Equal(t, map[int64]bool{5: true}, f.reserved(t))
}

// TestEngineKeepsReservationsWhoseRecordingStarted は、放送の前でも、録画が始まった予約は、ルールに一致しなくなっても消さないことを確認する (#304)。
// 録画は、放送の開始マージンとチューニングの時間だけ前に始まる。
func TestEngineKeepsReservationsWhoseRecordingStarted(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	r := f.createRule(t, `テスト番組 (5|6)$`, nil)
	f.run(t)

	// eventId 5 の放送の 20 秒前に、録画が始まっている。予定の録画の開始 (15 秒前) より、チューニングの時間だけ前である。
	reservation := f.reservationOf(t, 5)
	f.clock.Advance(reservation.StartAt.Add(-20 * time.Second).Sub(f.clock.Now()))
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, recorded_from, created_at, updated_at)
		VALUES ($1, $2, $3, 5, '', '', $4, $4, 'recording', $5, $5, $5)`, id.New(), reservation.ID, serviceID(), reservation.StartAt, f.clock.Now())
	require.NoError(t, err)
	// ルールに一致したままなら、何も変えない。録画中の予約を作り直そうとしない。
	assert.Equal(t, &rule.Result{Created: 0, Deleted: 0, Linked: 0, Unlinked: 0, Skipped: map[uuid.UUID]error{}, WatchCreated: 0, WatchDeleted: 0, WatchSkipped: map[uuid.UUID]error{}, DismissalsPruned: 0}, f.run(t))

	in := unmatchedInput(r)
	_, err = f.rules.Update(t.Context(), f.pool, f.user, r.ID, in)
	require.NoError(t, err)

	assert.Equal(t, 1, f.run(t).Deleted)
	assert.Equal(t, map[int64]bool{5: true}, f.reserved(t))
}

// TestEngineKeepsRecordingReservationsOfDeletedRules は、ルールを消しても、そのルールで録画中の予約は消さず、録画を最後まで録らせることを確認する (#471)。
func TestEngineKeepsRecordingReservationsOfDeletedRules(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	r := f.createRule(t, `テスト番組 (5|6)$`, nil)
	f.run(t)
	reservation := f.reservationOf(t, 5)
	f.clock.Advance(reservation.StartAt.Add(-20 * time.Second).Sub(f.clock.Now()))
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, recorded_from, created_at, updated_at)
		VALUES ($1, $2, $3, 5, '', '', $4, $4, 'recording', $5, $5, $5)`, id.New(), reservation.ID, serviceID(), reservation.StartAt, f.clock.Now())
	require.NoError(t, err)

	require.NoError(t, f.rules.Delete(t.Context(), f.pool, f.user, r.ID))

	// 録画していない予約 (eventId 6) だけを消す。
	assert.Equal(t, 1, f.run(t).Deleted)
	assert.Equal(t, map[int64]bool{5: true}, f.reserved(t))
}

// TestManualReservationOverridesRuleReservation は、ルール予約がある番組を手動で予約すると、手動の番組予約に切り替わり、
// 手動の設定が残ることと、ルールに一致しなくなっても消えないことを確認する (設計書 4.1、#306)。
func TestManualReservationOverridesRuleReservation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// disable は、手動で予約する前に、ユーザーがルール予約を消して (無効にして) おくかどうか。
		disable bool
	}{
		{name: "有効なルール予約", disable: false},
		{name: "ユーザーが消したルール予約", disable: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t)
			r := f.createRule(t, `テスト番組 5$`, nil)
			f.run(t)
			ruleReservation := f.reservationOf(t, 5)
			require.Equal(t, domain.ReservationKindRule, ruleReservation.Kind)
			if tt.disable {
				require.NoError(t, f.reservations.Delete(t.Context(), f.pool, f.user, ruleReservation.ID))
			}

			got, created, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user, &reserve.ProgramInput{
				ServiceID: serviceID(), EventID: 5, FollowEventRelay: false, Overrides: &domain.RecordingOverrides{EndMarginSeconds: new(120)},
			})
			require.NoError(t, err)
			assert.False(t, created)
			assert.Equal(t, ruleReservation.ID, got.ID)
			assert.Equal(t, domain.ReservationKindProgram, got.Kind)
			assert.True(t, got.Enabled)
			assert.False(t, got.FollowEventRelay)
			assert.Equal(t, &domain.RecordingOverrides{EndMarginSeconds: new(120)}, got.Overrides)

			// ルールに一致したまま照合しても、手動予約のまま変えない。
			assert.Equal(t, &rule.Result{Created: 0, Deleted: 0, Linked: 0, Unlinked: 0, Skipped: map[uuid.UUID]error{}, WatchCreated: 0, WatchDeleted: 0, WatchSkipped: map[uuid.UUID]error{}, DismissalsPruned: 0}, f.run(t))
			assert.Equal(t, domain.ReservationKindProgram, f.reservationOf(t, 5).Kind)

			// ルールに一致しなくなっても、手動予約は残る。
			in := unmatchedInput(r)
			_, err = f.rules.Update(t.Context(), f.pool, f.user, r.ID, in)
			require.NoError(t, err)
			assert.Equal(t, 0, f.run(t).Deleted)
			assert.Equal(t, map[int64]bool{5: true}, f.reserved(t))
		})
	}
}

// TestEngineDoesNotRecreateDisabledReservations は、ユーザーが削除したルール予約を無効にして残し、次の照合で作り直さないことを確認する。
func TestEngineDoesNotRecreateDisabledReservations(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	r := f.createRule(t, `テスト番組 5$`, nil)
	f.run(t)

	require.NoError(t, f.reservations.Delete(t.Context(), f.pool, f.user, f.reservationOf(t, 5).ID))
	assert.Equal(t, map[int64]bool{5: false}, f.reserved(t))

	assert.Equal(t, &rule.Result{Created: 0, Deleted: 0, Linked: 0, Unlinked: 0, Skipped: map[uuid.UUID]error{}, WatchCreated: 0, WatchDeleted: 0, WatchSkipped: map[uuid.UUID]error{}, DismissalsPruned: 0}, f.run(t))
	assert.Equal(t, map[int64]bool{5: false}, f.reserved(t))

	// ルールを消すと、無効にした予約も消える。
	require.NoError(t, f.rules.Delete(t.Context(), f.pool, f.user, r.ID))
	assert.Equal(t, 1, f.run(t).Deleted)
	assert.Empty(t, f.reserved(t))
}

// TestEngineDoesNotRecreateDeletedManualReservations は、ルールにも一致する手動予約をユーザーが消したら、無効にしたルール予約に戻し、
// 次の照合で予約し直さないことを確認する。
func TestEngineDoesNotRecreateDeletedManualReservations(t *testing.T) {
	t.Parallel()

	for name, ruleFirst := range map[string]bool{"ルール予約を手動で予約し直した": true, "手動で予約した後にルールを作った": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t)
			reserveProgram := func() {
				_, _, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user, &reserve.ProgramInput{
					ServiceID: serviceID(), EventID: 5, FollowEventRelay: false, Overrides: &domain.RecordingOverrides{EndMarginSeconds: new(120)},
				})
				require.NoError(t, err)
			}
			if !ruleFirst {
				reserveProgram()
			}
			r := f.createRule(t, `テスト番組 5$`, nil)
			f.run(t)
			if ruleFirst {
				reserveProgram()
			}

			require.NoError(t, f.reservations.Delete(t.Context(), f.pool, f.user, f.reservationOf(t, 5).ID))
			assert.Zero(t, f.run(t).Created)
			got := f.reservationOf(t, 5)
			assert.False(t, got.Enabled)
			assert.Equal(t, domain.ReservationKindRule, got.Kind)
			assert.Equal(t, new(domain.RecordingOverrides), got.Overrides)

			// ルールを消すと、無効にした予約も消える。
			require.NoError(t, f.rules.Delete(t.Context(), f.pool, f.user, r.ID))
			assert.Equal(t, 1, f.run(t).Deleted)
			assert.Empty(t, f.reserved(t))
		})
	}
}

// TestEngineKeepsReservationsPromotedWhileMatching は、照合がルール予約を消す前に、ユーザーが手動で予約し直したら、
// 手動予約を消さないことを確認する。
func TestEngineKeepsReservationsPromotedWhileMatching(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	r := f.createRule(t, `テスト番組 5$`, nil)
	f.run(t)
	_, err := f.rules.Update(t.Context(), f.pool, f.user, r.ID, unmatchedInput(r))
	require.NoError(t, err)

	// 手動の予約を確定する前に照合を始め、消そうとして行のロックを待つところまで進めてから確定する。
	tx, err := f.pool.Begin(t.Context())
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	_, _, err = f.reservations.CreateProgram(t.Context(), tx, f.user, &reserve.ProgramInput{
		ServiceID: serviceID(), EventID: 5, FollowEventRelay: false, Overrides: nil,
	})
	require.NoError(t, err)
	type outcome struct {
		result *rule.Result
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := f.engine.Run(t.Context())
		done <- outcome{result: result, err: err}
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		err := f.pool.QueryRow(t.Context(),
			"SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')").Scan(&waiting)

		return err == nil && waiting
	}, 10*time.Second, 10*time.Millisecond)
	require.NoError(t, tx.Commit(t.Context()))

	got := <-done
	require.NoError(t, got.err)
	assert.Zero(t, got.result.Deleted)
	assert.Equal(t, map[int64]bool{5: true}, f.reserved(t))

	// ルールにはもう一致しないので、ユーザーが消したら、無効にしたルール予約に戻さずに消す。
	require.NoError(t, f.reservations.Delete(t.Context(), f.pool, f.user, f.reservationOf(t, 5).ID))
	assert.Empty(t, f.reserved(t))
}

func TestEngineIgnoresProgramsWithUndecidedEnd(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t, &faketuner.Program{
		ID: faketuner.ProgramID(grNetworkID, grServiceID, 100), EventID: 100, ServiceID: grServiceID, NetworkID: grNetworkID,
		// 終了時刻が未定の番組は、Mirakurun が長さを 1 ミリ秒にして返す。
		StartAt: testNow().Add(3 * time.Hour).UnixMilli(), Duration: 1,
		IsFree: true, Name: "延長中の番組", Description: "", RelatedItems: nil,
	})
	f.createRule(t, `延長中の番組`, nil)

	assert.Zero(t, f.run(t).Created)
	assert.Empty(t, f.reserved(t))
}

// TestEngineAvoidsDuplicates は、同じ番組名を期間内に録画済みなら予約しないことを確認する (設計書 4.4)。
func TestEngineAvoidsDuplicates(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		avoid  bool
		window *int
		want   map[int64]bool
	}{
		{name: "recorded within the window", avoid: true, window: new(7), want: map[int64]bool{6: true}},
		{name: "recorded before the window", avoid: true, window: new(1), want: map[int64]bool{5: true, 6: true}},
		{name: "unlimited window", avoid: true, window: nil, want: map[int64]bool{6: true}},
		{name: "avoidance disabled", avoid: false, window: nil, want: map[int64]bool{5: true, 6: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t)
			// 2 日前に、表記の違う同じ番組名 (囲み文字と全角の数字) を録画した。
			_, err := f.pool.Exec(t.Context(),
				"INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at) VALUES ($1, $2, $3, $4, $5, $6, $6)",
				id.New(), serviceID(), rule.TitleKey("🈟こたつテスト1 テスト番組 ５"), "🈟こたつテスト1 テスト番組 ５",
				testNow().Add(-48*time.Hour), testNow().Add(-47*time.Hour))
			require.NoError(t, err)
			f.createRule(t, `テスト番組 (5|6)$`, func(in *rule.Input) {
				in.AvoidDuplicates = tt.avoid
				in.DuplicateWindowDays = tt.window
			})

			f.run(t)
			assert.Equal(t, tt.want, f.reserved(t))
		})
	}
}

// TestEngineKeepsOneReservationForMultipleRules は、複数のルールに一致した番組の予約を 1 件にまとめ、
// 一致したルールを reservation_rules に残すことを確認する。手動予約は、手動のまま関係だけを持つ。
func TestEngineKeepsOneReservationForMultipleRules(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	manual, _, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user, &reserve.ProgramInput{
		ServiceID: serviceID(), EventID: 6, FollowEventRelay: false, Overrides: &domain.RecordingOverrides{Priority: new(5)},
	})
	require.NoError(t, err)
	first := f.createRule(t, `テスト番組 (5|6)$`, nil)
	second := f.createRule(t, `テスト番組 5$`, nil)

	result := f.run(t)
	assert.Equal(t, 1, result.Created)
	assert.Equal(t, 3, result.Linked)
	assert.Len(t, f.reserved(t), 2)
	assert.ElementsMatch(t, []uuid.UUID{first.ID, second.ID}, f.linkedRules(t, 5))
	assert.Equal(t, []uuid.UUID{first.ID}, f.linkedRules(t, 6))
	// 手動予約は、手動の設定のまま残る。
	got := f.reservationOf(t, 6)
	assert.Equal(t, manual.ID, got.ID)
	assert.Equal(t, domain.ReservationKindProgram, got.Kind)
	assert.Equal(t, new(5), got.Overrides.Priority)

	// ルールが一致しなくなっても、手動予約は消さず、関係だけを除く。
	require.NoError(t, f.rules.Delete(t.Context(), f.pool, f.user, first.ID))
	result = f.run(t)
	assert.Equal(t, 0, result.Deleted)
	assert.Equal(t, map[int64]bool{5: true, 6: true}, f.reserved(t))
	assert.Equal(t, []uuid.UUID{second.ID}, f.linkedRules(t, 5))
	assert.Empty(t, f.linkedRules(t, 6))
}

// sharedEventName は、sharedEvent の番組の名前。
const sharedEventName = "共有イベント"

// sharedEvent は、こたつテスト1 のサービス serviceID で、otherServiceID と同じイベントを流している (イベント共有の) 番組を返す。
// 番組は 5 時間後に始まる。
func sharedEvent(serviceID, otherServiceID int) *faketuner.Program {
	return &faketuner.Program{
		ID: faketuner.ProgramID(grNetworkID, serviceID, 200), EventID: 200, ServiceID: serviceID, NetworkID: grNetworkID,
		StartAt: testNow().Add(5 * time.Hour).UnixMilli(), Duration: time.Hour.Milliseconds(), IsFree: true, Name: sharedEventName, Description: "",
		RelatedItems: []*faketuner.RelatedItem{{Type: "shared", NetworkID: 0, ServiceID: otherServiceID, EventID: 200}},
	}
}

// TestEnginePicksOneOfSharedEvents は、同じイベントを複数のサービスで放送している番組が一致したとき、1 つだけを予約することを確認する。
func TestEnginePicksOneOfSharedEvents(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t, sharedEvent(grServiceID, subServiceID), sharedEvent(subServiceID, grServiceID))
	f.createRule(t, sharedEventName, func(in *rule.Input) {
		in.Conditions.ServiceIDs = []int64{serviceID(), faketuner.ServiceItemID(grNetworkID, subServiceID)}
	})

	assert.Equal(t, 1, f.run(t).Created)
	var serviceIDs []int64
	rows, err := f.pool.Query(t.Context(), "SELECT service_id FROM reservations")
	require.NoError(t, err)
	serviceIDs, err = pgx.CollectRows(rows, pgx.RowTo[int64])
	require.NoError(t, err)
	assert.Equal(t, []int64{serviceID()}, serviceIDs)
}

// TestEngineAvoidsDuplicatesOfSharedEvents は、録画済みの番組の再放送を、同じイベントを流すサブチャンネルで録り直さないことと、
// 「重複でスキップ」の一覧に、同じ放送を 1 回だけ、録画済みの理由で載せることを確認する。
func TestEngineAvoidsDuplicatesOfSharedEvents(t *testing.T) {
	t.Parallel()

	const avoiding, plain = "avoiding", "plain"
	type ruleSpec struct {
		name     string
		avoid    bool
		services []int64
	}
	mainID, subID := serviceID(), faketuner.ServiceItemID(grNetworkID, subServiceID)
	both := []int64{mainID, subID}
	tests := []struct {
		name string
		// recordedOn は、同じ番組名を録画済みのサービス。0 なら、録画していない。
		recordedOn int64
		rules      []ruleSpec
		// wantReserved は、予約するサービスと、予約に結び付くルール。
		wantReserved map[int64][]string
		// wantSkipped は、一覧に載せるサービスと、外したルール。
		wantSkipped map[int64][]string
	}{
		{
			name: "録画していなければ、メインチャンネルで予約する", recordedOn: 0,
			rules:        []ruleSpec{{name: avoiding, avoid: true, services: both}},
			wantReserved: map[int64][]string{mainID: {avoiding}}, wantSkipped: map[int64][]string{},
		},
		{
			name: "メインチャンネルで録画済みなら、サブチャンネルでも予約しない", recordedOn: mainID,
			rules:        []ruleSpec{{name: avoiding, avoid: true, services: both}},
			wantReserved: map[int64][]string{}, wantSkipped: map[int64][]string{mainID: {avoiding}},
		},
		{
			name: "サブチャンネルで録画済みなら、メインチャンネルでも予約しない", recordedOn: subID,
			rules:        []ruleSpec{{name: avoiding, avoid: true, services: both}},
			wantReserved: map[int64][]string{}, wantSkipped: map[int64][]string{mainID: {avoiding}},
		},
		{
			name: "サブチャンネルだけのルールも、メインチャンネルの録画を見る", recordedOn: mainID,
			rules:        []ruleSpec{{name: avoiding, avoid: true, services: []int64{subID}}},
			wantReserved: map[int64][]string{}, wantSkipped: map[int64][]string{subID: {avoiding}},
		},
		{
			name: "重複の回避をしないルールがサブチャンネルに一致すれば、そのルールだけで予約する", recordedOn: mainID,
			rules: []ruleSpec{
				{name: avoiding, avoid: true, services: both},
				{name: plain, avoid: false, services: []int64{subID}},
			},
			wantReserved: map[int64][]string{subID: {plain}}, wantSkipped: map[int64][]string{mainID: {avoiding}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t, sharedEvent(grServiceID, subServiceID), sharedEvent(subServiceID, grServiceID))
			recordedEnd := testNow().Add(-47 * time.Hour)
			if tt.recordedOn != 0 {
				_, err := f.pool.Exec(t.Context(),
					"INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at) VALUES ($1, $2, $3, $4, $5, $6, $6)",
					id.New(), tt.recordedOn, rule.TitleKey(sharedEventName), sharedEventName, testNow().Add(-48*time.Hour), recordedEnd)
				require.NoError(t, err)
			}
			for _, r := range tt.rules {
				f.createRule(t, sharedEventName, func(in *rule.Input) {
					in.Name = r.name
					in.AvoidDuplicates = r.avoid
					in.Conditions.ServiceIDs = r.services
				})
			}
			f.run(t)

			rows, err := f.pool.Query(t.Context(), `SELECT r.service_id, array_agg(u.name ORDER BY u.name) AS rules
				FROM reservations r JOIN reservation_rules l ON l.reservation_id = r.id JOIN rules u ON u.id = l.rule_id GROUP BY r.service_id`)
			require.NoError(t, err)
			reserved := map[int64][]string{}
			var (
				service int64
				names   []string
			)
			_, err = pgx.ForEachRow(rows, []any{&service, &names}, func() error {
				reserved[service] = slices.Clone(names)

				return nil
			})
			require.NoError(t, err)
			assert.Equal(t, tt.wantReserved, reserved)

			skipped, err := rule.FindSkippedDuplicates(t.Context(), f.pool, f.clock, time.UTC)
			require.NoError(t, err)
			got := map[int64][]string{}
			for _, s := range skipped {
				assert.Equal(t, rule.SkipReasonDuplicateTitle, s.Reason)
				require.NotNil(t, s.LastRecordedAt)
				assert.WithinDuration(t, recordedEnd, *s.LastRecordedAt, time.Second)
				for _, r := range s.Rules {
					got[s.ServiceID] = append(got[s.ServiceID], r.Name)
				}
			}
			assert.Equal(t, tt.wantSkipped, got)
		})
	}
}

// TestEngineMatchesProgramsInParallel は、番組を並べて照合しても (#878)、どの番組も落とさず、一致したルールをすべて残すことを確認する。
// 番組の数は、照合を並べる数 (GOMAXPROCS) より多くする。
func TestEngineMatchesProgramsInParallel(t *testing.T) {
	t.Parallel()

	const programs = 200
	start := testNow().Add(5 * time.Hour)
	extra := make([]*faketuner.Program, 0, programs)
	for i := range programs {
		eventID := 1000 + i
		extra = append(extra, &faketuner.Program{
			ID: faketuner.ProgramID(grNetworkID, grServiceID, eventID), EventID: eventID, ServiceID: grServiceID, NetworkID: grNetworkID,
			StartAt: start.Add(time.Duration(i) * time.Minute).UnixMilli(), Duration: time.Minute.Milliseconds(), IsFree: true,
			Name: fmt.Sprintf("並列の番組 %d", i), Description: "",
		})
	}
	f := newEngineFixture(t, extra...)
	f.createRule(t, `^並列の番組`, nil)
	f.createRule(t, `^並列の番組 \d+$`, nil)

	result := f.run(t)
	assert.Equal(t, programs, result.Created)
	assert.Equal(t, 2*programs, result.Linked)
}

// TestEngineFailsOnUnreadablePrograms は、番組を並べて照合する途中で読めない番組があれば、照合を失敗にし、予約を作らないことを確認する。
func TestEngineFailsOnUnreadablePrograms(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	f.createRule(t, `テスト番組`, nil)
	_, err := f.pool.Exec(t.Context(), `UPDATE programs SET genres = '{}' WHERE event_id = 5`)
	require.NoError(t, err)

	_, err = f.engine.Run(t.Context())
	require.ErrorContains(t, err, "failed to decode the genres")
	assert.Empty(t, f.reserved(t))
}

// TestEngineExcludesSharedEventsOfExcludedServices は、除外するサービスと同じイベントを流しているサービスの番組を、
// 除外するサービスがイベント共有の元のときだけ除くことを確認する (#899)。
func TestEngineExcludesSharedEventsOfExcludedServices(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		excluded int64
		want     []int64
	}{
		{name: "元のサービスを除外すれば、サブチャンネルの番組も除く", excluded: serviceID(), want: []int64{}},
		{name: "サブチャンネルを除外しても、元のサービスの番組は予約する", excluded: faketuner.ServiceItemID(grNetworkID, subServiceID), want: []int64{serviceID()}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t, sharedEvent(grServiceID, subServiceID), sharedEvent(subServiceID, grServiceID))
			f.createRule(t, sharedEventName, func(in *rule.Input) {
				in.Conditions.ChannelTypes = []string{"GR"}
				in.Conditions.ExcludeServiceIDs = []int64{tt.excluded}
			})

			f.run(t)
			rows, err := f.pool.Query(t.Context(), "SELECT service_id FROM reservations")
			require.NoError(t, err)
			serviceIDs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
			require.NoError(t, err)
			assert.ElementsMatch(t, tt.want, serviceIDs)
		})
	}
}

// TestEngineKeepsReservationsWhileProgramIsUncertain は、番組の終了時刻が未定になったときや、番組が EPG から消えたときに、
// ルール予約を消さないことを確認する (#518)。どちらも一時的なことがあり、消すと録り逃す。
func TestEngineKeepsReservationsWhileProgramIsUncertain(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(t *testing.T, f *engineFixture)
	}{
		{name: "終了時刻が未定になった", change: func(t *testing.T, f *engineFixture) {
			t.Helper()

			program := f.reservationOf(t, 6)
			// 延長で終了時刻が未定になると、Mirakurun は長さを 1 ミリ秒にして返す。
			require.NoError(t, f.fake.RescheduleProgram(faketuner.ProgramID(grNetworkID, grServiceID, 6), program.StartAt, time.Millisecond))
		}},
		{name: "番組が EPG から消えた", change: func(t *testing.T, f *engineFixture) {
			t.Helper()

			require.NoError(t, f.fake.ForgetProgram(faketuner.ProgramID(grNetworkID, grServiceID, 6)))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t)
			f.createRule(t, `テスト番組 6$`, nil)
			f.run(t)
			reservation := f.reservationOf(t, 6)

			tt.change(t, f)
			_, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)

			assert.Zero(t, f.run(t).Deleted)
			got := f.reservationOf(t, 6)
			assert.Equal(t, reservation.ID, got.ID)
		})
	}
}

// TestEngineKeepsReservationsOfStartedPrograms は、番組の開始が今より前に繰り上がり、予約の追従より先に照合が走っても、
// 予約を消さず、ルールとの関係も外さないことを確認する (#2301)。放送が始まった番組は照合の対象にしないので、
// 消すと作り直されずに録り逃す。
func TestEngineKeepsReservationsOfStartedPrograms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		manual bool
	}{
		{name: "ルール予約", manual: false},
		{name: "ルールにも一致した手動予約", manual: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t)
			if tt.manual {
				_, _, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user, &reserve.ProgramInput{
					ServiceID: serviceID(), EventID: 6, FollowEventRelay: false, Overrides: nil,
				})
				require.NoError(t, err)
			}
			f.createRule(t, `テスト番組 6$`, nil)
			f.run(t)
			reservation := f.reservationOf(t, 6)
			links := f.linkedRules(t, 6)
			require.Len(t, links, 1)

			// 番組の開始を今 (12:10) より前に繰り上げる。予約の追従はまだ走らず、予約の開始は元のまま。
			require.NoError(t, f.fake.RescheduleProgram(faketuner.ProgramID(grNetworkID, grServiceID, 6), testNow().Add(-5*time.Minute), 30*time.Minute))
			_, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			require.True(t, f.reservationOf(t, 6).StartAt.After(testNow()))

			result := f.run(t)
			assert.Zero(t, result.Deleted)
			assert.Zero(t, result.Unlinked)
			assert.Equal(t, reservation.ID, f.reservationOf(t, 6).ID)
			assert.Equal(t, links, f.linkedRules(t, 6))
		})
	}
}

// TestEngineRechecksReservationsOfVanishedPrograms は、番組が EPG から消えたルール予約を、予約に残した番組の情報で
// ルールに照合し直し、外れていれば消すことを確認する。番組が消えても予約は残すが (#518)、人がルールを書き換えて外した予約まで
// 残すと、外したはずの番組を録るからである。
func TestEngineRechecksReservationsOfVanishedPrograms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// other は、同じ番組に一致する別のルールも作っておくかどうか。
		other  bool
		change func(t *testing.T, f *engineFixture, r *rule.Rule)
		kept   bool
	}{
		{name: "ルールを変えていない", change: func(*testing.T, *engineFixture, *rule.Rule) {}, kept: true},
		{name: "除外のジャンルを足した", change: func(t *testing.T, f *engineFixture, r *rule.Rule) {
			t.Helper()

			in := ruleInput(r)
			in.Conditions.ExcludeGenres = []*match.Genre{{Lv1: 2, Lv2: new(7)}}
			_, err := f.rules.Update(t.Context(), f.pool, f.user, r.ID, in)
			require.NoError(t, err)
		}},
		{name: "ほかのジャンルを除外した", change: func(t *testing.T, f *engineFixture, r *rule.Rule) {
			t.Helper()

			in := ruleInput(r)
			in.Conditions.ExcludeGenres = []*match.Genre{{Lv1: 2, Lv2: new(8)}}
			_, err := f.rules.Update(t.Context(), f.pool, f.user, r.ID, in)
			require.NoError(t, err)
		}, kept: true},
		{name: "除外のキーワードを足した", change: func(t *testing.T, f *engineFixture, r *rule.Rule) {
			t.Helper()

			in := ruleInput(r)
			in.Conditions.ExcludeKeywords = []*match.Keyword{{Text: "テスト番組", Regexp: false, CaseSensitive: false, Fields: []match.Field{match.FieldName}}}
			_, err := f.rules.Update(t.Context(), f.pool, f.user, r.ID, in)
			require.NoError(t, err)
		}},
		{name: "ルールを無効にした", change: func(t *testing.T, f *engineFixture, r *rule.Rule) {
			t.Helper()

			_, err := f.rules.SetEnabled(t.Context(), f.pool, f.user, r.ID, false)
			require.NoError(t, err)
		}},
		{name: "ほかに一致するルールがある", other: true, change: func(t *testing.T, f *engineFixture, r *rule.Rule) {
			t.Helper()

			_, err := f.rules.SetEnabled(t.Context(), f.pool, f.user, r.ID, false)
			require.NoError(t, err)
		}, kept: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t)
			r := f.createRule(t, `テスト番組 6$`, nil)
			if tt.other {
				f.createRule(t, `番組 6$`, nil)
			}
			f.run(t)
			reservation := f.reservationOf(t, 6)
			// 予約は、作ったときの番組のジャンル (番組紹介・お知らせ) を残している。
			_, err := f.pool.Exec(t.Context(), `UPDATE reservations SET genres = '[{"lv1": 2, "lv2": 7, "un1": 15, "un2": 15}]' WHERE id = $1`, reservation.ID)
			require.NoError(t, err)
			require.NoError(t, f.fake.ForgetProgram(faketuner.ProgramID(grNetworkID, grServiceID, 6)))
			_, err = f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)

			tt.change(t, f, r)
			f.run(t)

			if tt.kept {
				assert.Equal(t, reservation.ID, f.reservationOf(t, 6).ID)
			} else {
				assert.Empty(t, f.reserved(t))
			}
		})
	}
}

// ruleInput は、ルール r を、今の条件のまま書き換える入力を返す。
func ruleInput(r *rule.Rule) *rule.Input {
	return &rule.Input{
		Name: r.Name, Memo: r.Memo, Enabled: r.Enabled, Conditions: r.Conditions,
		Overrides: r.Overrides, ValidFrom: r.ValidFrom, ValidUntil: r.ValidUntil, AvoidDuplicates: r.AvoidDuplicates,
		DuplicateWindowDays: r.DuplicateWindowDays, FollowEventRelay: r.FollowEventRelay,
		BundleSameEpisodes: r.BundleSameEpisodes, SkipEarlierEpisodes: r.SkipEarlierEpisodes, GroupID: r.GroupID, KeepGroup: true,
	}
}

// TestEngineKeepsDisabledReservationsOfExistingRules は、ユーザーが無効にしたルール予約を、ルールがある間は、
// 一時的にルールに一致しなくなっても消さないことを確認する (#518)。消すと、また一致したときに、有効な予約として作り直してしまう。
func TestEngineKeepsDisabledReservationsOfExistingRules(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	r := f.createRule(t, `テスト番組 5$`, nil)
	f.run(t)
	require.NoError(t, f.reservations.Delete(t.Context(), f.pool, f.user, f.reservationOf(t, 5).ID))

	// ルールを変えて一致しなくなっても、無効にした予約は残す。
	_, err := f.rules.Update(t.Context(), f.pool, f.user, r.ID, unmatchedInput(r))
	require.NoError(t, err)
	assert.Zero(t, f.run(t).Deleted)
	assert.Equal(t, map[int64]bool{5: false}, f.reserved(t))

	// ルールを戻しても、無効のまま。
	in := unmatchedInput(r)
	in.Conditions.Keywords[0].Text = `テスト番組 5$`
	in.Conditions.Keywords[0].Regexp = true
	in.Conditions.ServiceIDs = []int64{serviceID()}
	_, err = f.rules.Update(t.Context(), f.pool, f.user, r.ID, in)
	require.NoError(t, err)
	assert.Zero(t, f.run(t).Created)
	assert.Equal(t, map[int64]bool{5: false}, f.reserved(t))
}

// TestEngineDeletesUncertainReservationsOfDeletedRules は、番組の終了時刻が未定でも、ルールを消したら、そのルール予約を消すことを確認する。
// 残すと、消したルールの予約で録画してしまう。
func TestEngineDeletesUncertainReservationsOfDeletedRules(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	r := f.createRule(t, `テスト番組 6$`, nil)
	f.run(t)
	program := f.reservationOf(t, 6)
	require.NoError(t, f.fake.RescheduleProgram(faketuner.ProgramID(grNetworkID, grServiceID, 6), program.StartAt, time.Millisecond))
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)

	require.NoError(t, f.rules.Delete(t.Context(), f.pool, f.user, r.ID))
	assert.Equal(t, 1, f.run(t).Deleted)
	assert.Empty(t, f.reserved(t))
}

// TestEngineSkipsUnreadableRules は、条件を読めないルールがあっても、ほかのルールの照合を続け、読めないルールの予約は
// 消さずに残すことを確認する (#529)。ローリング更新の途中で、新しいバージョンが足した条件を古いバージョンが読めなくても、照合が止まらないようにする。
func TestEngineSkipsUnreadableRules(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// update は、ルールの条件を読めないように書き換える SQL。$1 はルールの ID。
		update string
	}{
		{
			// 新しいバージョンが、古いバージョンの知らない条件を書いた。
			name:   "unknown condition",
			update: `UPDATE rules SET conditions = '{"version": 1, "conditions": {"unknownField": true}}' WHERE id = $1`,
		},
		{
			// 条件は読めるが、照合の準備ができない。
			name:   "invalid pattern",
			update: `UPDATE rules SET conditions = jsonb_set(conditions, '{conditions,keywords,0,text}', '"("') WHERE id = $1`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t)
			unreadable := f.createRule(t, `テスト番組 5$`, nil)
			f.run(t)
			require.Equal(t, map[int64]bool{5: true}, f.reserved(t))
			_, err := f.pool.Exec(t.Context(), tt.update, unreadable.ID)
			require.NoError(t, err)
			f.createRule(t, `テスト番組 6$`, nil)

			result := f.run(t)
			assert.Equal(t, 1, result.Created)
			assert.Zero(t, result.Deleted)
			assert.Equal(t, 1, result.Linked)
			assert.Zero(t, result.Unlinked)
			require.Len(t, result.Skipped, 1)
			require.Error(t, result.Skipped[unreadable.ID])
			assert.Equal(t, map[int64]bool{5: true, 6: true}, f.reserved(t))
			assert.Equal(t, []uuid.UUID{unreadable.ID}, f.linkedRules(t, 5))
		})
	}
}

// TestEngineMatchesNormalizedExtended は、詳細を、同期で正規化して持ったカラムで照合することを確認する (#530)。
// カラムを足す前に書いた番組 (NULL) は、上流の詳細から正規化し直して照合する。
func TestEngineMatchesNormalizedExtended(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// update は、eventId 5 の番組の詳細を書き換える SQL。$1 はサービスの ID。
		update string
	}{
		{
			name:   "normalized column",
			update: `UPDATE programs SET extended_normalized = '内容 ABC 特集' WHERE service_id = $1 AND event_id = 5`,
		},
		{
			name:   "written before the column",
			update: `UPDATE programs SET extended = '{"内容": "ＡＢＣ　特集"}', extended_normalized = NULL WHERE service_id = $1 AND event_id = 5`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t)
			_, err := f.pool.Exec(t.Context(), tt.update, serviceID())
			require.NoError(t, err)
			f.createRule(t, "ABC 特集", func(in *rule.Input) {
				in.Conditions.Keywords[0].Regexp = false
				in.Conditions.Keywords[0].Fields = []match.Field{match.FieldExtended}
			})

			f.run(t)
			assert.Equal(t, map[int64]bool{5: true}, f.reserved(t))
		})
	}
}

// TestEngineMatchesMarksFromRawName は、囲み文字を、正規化する前の番組名から取り出して照合することを確認する。
// 囲み文字を括弧の書き方にする前に正規化した番組名では、🈟 が「新」になり、番組名の文字と見分けられない。
func TestEngineMatchesMarksFromRawName(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	for _, update := range []string{
		`UPDATE programs SET name = '🈟番組', name_normalized = '新番組' WHERE service_id = $1 AND event_id = 5`,
		`UPDATE programs SET name = '新番組', name_normalized = '新番組' WHERE service_id = $1 AND event_id = 6`,
	} {
		_, err := f.pool.Exec(t.Context(), update, serviceID())
		require.NoError(t, err)
	}
	f.createRule(t, "番組", func(in *rule.Input) {
		in.Conditions.Marks = []string{"新"}
	})

	f.run(t)
	assert.Equal(t, map[int64]bool{5: true}, f.reserved(t))
}

// TestEngineDeletesUnmatchedReservationsBeforeBroadcast は、ルールを書き換えて外れた予約を、放送の直前でも消し、
// 条件に戻れば作り直すことを確認する。人が書き換えて外した予約を残すと、外したはずの番組を録るからである。
func TestEngineDeletesUnmatchedReservationsBeforeBroadcast(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	// eventId 5 は、12:10 から 50 分後の 13:00 に始まる。
	r := f.createRule(t, `テスト番組 (5|6)$`, nil)
	f.run(t)
	require.Equal(t, map[int64]bool{5: true, 6: true}, f.reserved(t))

	_, err := f.rules.Update(t.Context(), f.pool, f.user, r.ID, unmatchedInput(r))
	require.NoError(t, err)
	assert.Equal(t, 2, f.run(t).Deleted)
	assert.Empty(t, f.reserved(t))

	in := unmatchedInput(r)
	in.Conditions.Keywords[0].Text = `テスト番組 (5|6)$`
	in.Conditions.Keywords[0].Regexp = true
	in.Conditions.ServiceIDs = []int64{serviceID()}
	_, err = f.rules.Update(t.Context(), f.pool, f.user, r.ID, in)
	require.NoError(t, err)
	assert.Equal(t, 2, f.run(t).Created)
	assert.Equal(t, map[int64]bool{5: true, 6: true}, f.reserved(t))
}

// TestEngineDeletesReservationsOfStoppedRules は、人がルールを消したか無効にしたら、放送の直前でも、
// 番組名が空でも、そのルールの予約を消すことを確認する。
func TestEngineDeletesReservationsOfStoppedRules(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		stop func(t *testing.T, f *engineFixture, r *rule.Rule)
	}{
		{name: "ルールを無効にした", stop: func(t *testing.T, f *engineFixture, r *rule.Rule) {
			t.Helper()

			_, err := f.rules.SetEnabled(t.Context(), f.pool, f.user, r.ID, false)
			require.NoError(t, err)
		}},
		{name: "ルールを消した", stop: func(t *testing.T, f *engineFixture, r *rule.Rule) {
			t.Helper()

			require.NoError(t, f.rules.Delete(t.Context(), f.pool, f.user, r.ID))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t)
			r := f.createRule(t, `テスト番組 (5|6)$`, nil)
			f.run(t)
			// eventId 6 は番組名を空にし、まだ読めていない番組にする。
			require.NoError(t, f.fake.RenameProgram(faketuner.ProgramID(grNetworkID, grServiceID, 6), ""))
			_, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)

			tt.stop(t, f, r)
			assert.Equal(t, 2, f.run(t).Deleted)
			assert.Empty(t, f.reserved(t))
		})
	}
}

// TestEngineDeletesReservationsOfUnnamedPrograms は、番組表にある番組の名前が空になってルールから外れたら、予約を消し、
// 番組名が入って条件に戻れば作り直すことを確認する。名前が空の番組は、ほかの番組と同じく、条件で決める。
func TestEngineDeletesReservationsOfUnnamedPrograms(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	f.createRule(t, `テスト番組 6$`, nil)
	f.run(t)
	programID := faketuner.ProgramID(grNetworkID, grServiceID, 6)

	require.NoError(t, f.fake.RenameProgram(programID, ""))
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, f.run(t).Deleted)
	assert.Empty(t, f.reserved(t))

	require.NoError(t, f.fake.RenameProgram(programID, "こたつテスト1 テスト番組 6"))
	_, err = f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, f.run(t).Created)
	assert.Equal(t, map[int64]bool{6: true}, f.reserved(t))
}

// TestEngineDeletesDuplicateReservations は、予約した後に同じ番組名を録り終え、重複の回避で外れた予約を、
// 放送の直前でも消すことを確認する。
func TestEngineDeletesDuplicateReservations(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	f.createRule(t, `テスト番組 5$`, func(in *rule.Input) { in.AvoidDuplicates = true })
	f.run(t)
	require.Equal(t, map[int64]bool{5: true}, f.reserved(t))

	// 同じ局で、同じ番組名を録り終えた。
	_, err := f.pool.Exec(t.Context(),
		"INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at) VALUES ($1, $2, $3, $4, $5, $6, $6)",
		id.New(), serviceID(), rule.TitleKey("こたつテスト1 テスト番組 5"), "こたつテスト1 テスト番組 5",
		testNow().Add(-time.Hour), testNow().Add(-30*time.Minute))
	require.NoError(t, err)

	assert.Equal(t, 1, f.run(t).Deleted)
	assert.Empty(t, f.reserved(t))
}

// TestEngineSkipsUnconditionedRules は、番組を選ぶ条件のないルール (更新の前に保存した、時間帯と曜日だけのルール) を照合で当てず、
// そのルールで作り済みの予約は消さずに残すことを確認する (#1501)。当てると、その時間の全局を録ってディスクを埋める。
func TestEngineSkipsUnconditionedRules(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	r := f.createRule(t, `テスト番組 5$`, nil)
	f.run(t)
	require.Equal(t, map[int64]bool{5: true}, f.reserved(t))

	// 保存では拒否するので、DB を直接書き換え、これからの全番組を含む時間帯だけのルールにする。
	_, err := f.pool.Exec(t.Context(), `UPDATE rules SET conditions = '{"version": 1, "conditions": {"keywords": [], "excludeKeywords": [],
		"channelTypes": [], "serviceIds": [], "genres": [], "excludeGenres": [], "freeOnly": false,
		"timeRanges": [{"weekdays": [0, 1, 2, 3, 4, 5, 6], "startMinute": 0, "durationMinutes": 1440}]}}' WHERE id = $1`, r.ID)
	require.NoError(t, err)

	result := f.run(t)
	require.ErrorIs(t, result.Skipped[r.ID], rule.ErrUnconditioned)
	assert.Zero(t, result.Created, "no program is reserved by the unconditioned rule")
	assert.Zero(t, result.Deleted, "the reservation made before is kept")
	assert.Equal(t, map[int64]bool{5: true}, f.reserved(t))
}

const resentName = "送り直しテスト"

// resentProgram は、testNow から 5 時間と offset 後に始まる、serviceID のサービスの、送り直しテストの番組。
func resentProgram(serviceID, eventID int, offset time.Duration) *faketuner.Program {
	return &faketuner.Program{
		ID: faketuner.ProgramID(grNetworkID, serviceID, eventID), EventID: eventID, ServiceID: serviceID, NetworkID: grNetworkID,
		StartAt: testNow().Add(5*time.Hour + offset).UnixMilli(), Duration: time.Hour.Milliseconds(), IsFree: true, Name: resentName, Description: "",
		RelatedItems: []*faketuner.RelatedItem{},
	}
}

// TestEngineDoesNotReserveCancelledBroadcasts は、人が無効にした予約と同じ放送が、別のイベント ID で送り直されても、
// 予約し直さないことを確認する (#1504)。同じ放送とは、物理チャンネルが同じで、番組名が一致し、開始の差が許容幅の内の番組である。
func TestEngineDoesNotReserveCancelledBroadcasts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// resent は、予約を無効にした後に番組表に入る番組。
		resent       *faketuner.Program
		wantReserved bool
	}{
		{name: "局が別のイベント ID で送り直した", resent: resentProgram(grServiceID, 301, 0), wantReserved: false},
		// 枝番の局の同じ放送は、同期のときにイベント共有を補う (設計書 3.3) ので、この判定の前にまとめられる。
		{name: "枝番の局で同じ放送が届いた", resent: resentProgram(subServiceID, 301, 0), wantReserved: false},
		{name: "開始の差が許容幅ちょうど", resent: resentProgram(grServiceID, 301, rule.CancelledBroadcastTolerance), wantReserved: false},
		{name: "開始の差が許容幅を超える", resent: resentProgram(grServiceID, 301, rule.CancelledBroadcastTolerance+time.Minute), wantReserved: true},
		{name: "同じ日の再放送", resent: resentProgram(grServiceID, 301, 3*time.Hour), wantReserved: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t, resentProgram(grServiceID, 300, 0))
			f.createRule(t, resentName, func(in *rule.Input) {
				in.Conditions.ServiceIDs = []int64{serviceID(), faketuner.ServiceItemID(grNetworkID, subServiceID)}
			})
			f.run(t)
			require.NoError(t, f.reservations.Delete(t.Context(), f.pool, f.user, f.reservationOf(t, 300).ID))

			f.fake.AddProgram(tt.resent)
			_, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			f.run(t)

			var reserved bool
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT EXISTS (SELECT 1 FROM reservations WHERE service_id = $1 AND event_id = $2 AND enabled)",
				faketuner.ServiceItemID(grNetworkID, tt.resent.ServiceID), tt.resent.EventID).Scan(&reserved))
			assert.Equal(t, tt.wantReserved, reserved)
			// 無効にした予約は、無効のまま残る。
			assert.False(t, f.reservationOf(t, 300).Enabled)
		})
	}
}

const replacedName = "差し替えテスト"

// slotProgram は、testNow から 5 時間と offset 後に始まる、こたつテスト1 の 1 時間の番組。
func slotProgram(eventID int, name string, offset time.Duration) *faketuner.Program {
	return &faketuner.Program{
		ID: faketuner.ProgramID(grNetworkID, grServiceID, eventID), EventID: eventID, ServiceID: grServiceID, NetworkID: grNetworkID,
		StartAt: testNow().Add(5*time.Hour + offset).UnixMilli(), Duration: time.Hour.Milliseconds(), IsFree: true, Name: name, Description: "",
		RelatedItems: []*faketuner.RelatedItem{},
	}
}

// TestEngineDeletesReservationsOfReplacedPrograms は、局が番組を別のイベント ID で出し直して差し替えたら、EPG から消えた古い番組の
// ルール予約を消し、同じ放送を 2 本録らないことを確認する (#1875)。差し替え先が無いときは、一時的に消えただけかもしれないので残す (#518)。
func TestEngineDeletesReservationsOfReplacedPrograms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// replacement は、古い番組 (eventId 300) を EPG から消した後に入る番組。nil なら何も入らない。
		replacement *faketuner.Program
		// otherRule は、空でなければ、番組名がこれに一致する別のルールも作る。
		otherRule string
		// disableOld は、古い予約を人が無効にしておくかどうか。
		disableOld bool
		// recorded は、空でなければ、この番組名を録画済みにし、ルールに重複の回避を入れる。
		recorded string
		want     map[int64]bool
	}{
		{
			name:        "同じ枠に同じルールに一致する番組が出た",
			replacement: slotProgram(301, replacedName+" 総集編", 0),
			want:        map[int64]bool{301: true},
		},
		{
			name: "番組が一時的に消えただけ",
			want: map[int64]bool{300: true},
		},
		{
			name:        "開始が少しずれて差し替えられた",
			replacement: slotProgram(301, replacedName+" 総集編", 5*time.Minute),
			want:        map[int64]bool{301: true},
		},
		{
			name:        "同じ枠に別のルールに一致する番組が出た",
			replacement: slotProgram(301, "特番", 0),
			otherRule:   "特番",
			want:        map[int64]bool{301: true},
		},
		{
			name:        "同じ枠にどのルールにも一致しない番組が出た",
			replacement: slotProgram(301, "特番", 0),
			want:        map[int64]bool{300: true},
		},
		{
			name:        "すぐ後に次のエピソードがある",
			replacement: slotProgram(301, replacedName+" 次の回", time.Hour),
			want:        map[int64]bool{300: true, 301: true},
		},
		{
			name:        "次のエピソードが少しだけ重なる",
			replacement: slotProgram(301, replacedName+" 次の回", 50*time.Minute),
			want:        map[int64]bool{300: true, 301: true},
		},
		{
			// 差し替え先を重複の回避で予約しなくても、古い予約でその枠を録らない。
			name:        "差し替え先を録画済みで予約しない",
			replacement: slotProgram(301, replacedName+" 総集編", 0),
			recorded:    replacedName + " 総集編",
			want:        map[int64]bool{},
		},
		{
			// 無効にした予約は録らず、同じ放送を取り消した記録 (#1504) にもなるので、残す。
			name:        "古い予約を人が無効にしていた",
			replacement: slotProgram(301, replacedName+" 総集編", 0),
			disableOld:  true,
			want:        map[int64]bool{300: false, 301: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t, slotProgram(300, replacedName+" 第1話", 0))
			f.createRule(t, replacedName, func(in *rule.Input) { in.AvoidDuplicates = tt.recorded != "" })
			if tt.otherRule != "" {
				f.createRule(t, tt.otherRule, nil)
			}
			f.run(t)
			require.Equal(t, map[int64]bool{300: true}, f.reserved(t))
			if tt.disableOld {
				require.NoError(t, f.reservations.Delete(t.Context(), f.pool, f.user, f.reservationOf(t, 300).ID))
			}

			if tt.recorded != "" {
				_, err := f.pool.Exec(t.Context(),
					"INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at) VALUES ($1, $2, $3, $4, $5, $6, $6)",
					id.New(), serviceID(), rule.TitleKey(tt.recorded), tt.recorded, testNow().Add(-time.Hour), testNow().Add(-30*time.Minute))
				require.NoError(t, err)
			}

			require.NoError(t, f.fake.ForgetProgram(faketuner.ProgramID(grNetworkID, grServiceID, 300)))
			if tt.replacement != nil {
				f.fake.AddProgram(tt.replacement)
			}
			_, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)

			f.run(t)
			assert.Equal(t, tt.want, f.reserved(t))
			// 何度照合しても変わらない。
			result := f.run(t)
			assert.Zero(t, result.Created)
			assert.Zero(t, result.Deleted)
			assert.Equal(t, tt.want, f.reserved(t))
		})
	}
}

// TestEngineInheritsSettingsOfReissuedPrograms は、局が同じ番組を別のイベント ID で出し直しても、人がルールの予約に付けた設定を、
// 出し直した番組の予約に引き継ぐことを確認する (#3318、設計書 4.3)。同じ放送とみなす条件は、人が無効にした予約 (#1504) とそろえる。
func TestEngineInheritsSettingsOfReissuedPrograms(t *testing.T) {
	t.Parallel()

	const name = replacedName + " 第1話"
	custom := &domain.RecordingOverrides{Priority: new(9), PoolID: new("archive"), EndMarginSeconds: new(120)}
	none := new(domain.RecordingOverrides)

	tests := []struct {
		name        string
		replacement *faketuner.Program
		// before は、古い番組が EPG から消える前に、差し替え先が出て、ルールの予約ができているかどうか。
		before bool
		// own は、nil でなければ、差し替え先の予約に人が先に付けた設定。
		own  *domain.RecordingOverrides
		want *domain.RecordingOverrides
	}{
		{name: "同じ時刻に出し直した", replacement: slotProgram(301, name, 0), want: custom},
		{name: "開始が 10 分遅れた", replacement: slotProgram(301, name, 10*time.Minute), want: custom},
		{name: "開始が 10 分早まった", replacement: slotProgram(301, name, -10*time.Minute), want: custom},
		{name: "開始が 10 分より遅れた", replacement: slotProgram(301, name, 11*time.Minute), want: none},
		{name: "番組名も変わった", replacement: slotProgram(301, replacedName+" 総集編", 0), want: none},
		{name: "消える前に差し替え先が出ていた", replacement: slotProgram(301, name, 0), before: true, want: custom},
		{
			name: "差し替え先に人が設定を付けていた", replacement: slotProgram(301, name, 0), before: true,
			own: &domain.RecordingOverrides{Priority: new(3)}, want: &domain.RecordingOverrides{Priority: new(3)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t, slotProgram(300, name, 0))
			f.createRule(t, replacedName, nil)
			f.run(t)
			f.override(t, 300, custom)
			sync := func() {
				_, err := f.reconciler.SyncAll(t.Context())
				require.NoError(t, err)
				f.run(t)
			}
			if tt.before {
				f.fake.AddProgram(tt.replacement)
				sync()
				if tt.own != nil {
					f.override(t, 301, tt.own)
				}
			}

			require.NoError(t, f.fake.ForgetProgram(faketuner.ProgramID(grNetworkID, grServiceID, 300)))
			if !tt.before {
				f.fake.AddProgram(tt.replacement)
			}
			sync()
			require.Equal(t, map[int64]bool{301: true}, f.reserved(t))
			assert.Equal(t, tt.want, f.reservationOf(t, 301).Overrides)
			// 照合し直しても、引き継いだ設定は変わらない。
			f.run(t)
			assert.Equal(t, tt.want, f.reservationOf(t, 301).Overrides)
		})
	}
}

// TestEngineInheritsSettingsOnlyWithinTheBroadcast は、消えた番組の予約の設定を、手動の予約と、物理チャンネルの違う番組の予約には
// 引き継がないことを確認する。番組が EPG に残っていて、ルールに一致しなくなっただけのときも引き継がない (#3318、設計書 4.3)。
func TestEngineInheritsSettingsOnlyWithinTheBroadcast(t *testing.T) {
	t.Parallel()

	const name = replacedName + " 第1話"
	otherChannel := slotProgram(301, name, 0)
	otherChannel.ID, otherChannel.NetworkID, otherChannel.ServiceID = faketuner.ProgramID(bsNetworkID, bsServiceID, 301), bsNetworkID, bsServiceID

	tests := []struct {
		name string
		// replacement は、設定を引き継がない予約の番組。
		replacement *faketuner.Program
		// manual は、replacement を人が先に予約しているかどうか。
		manual bool
		// sameColumn は、空でなければ、replacement のサービスの値を、古い番組のサービスにそろえる services のカラム。
		sameColumn string
		// renamed は、古い番組を EPG から消さず、ルールに一致しない番組名に変えるかどうか。
		renamed bool
	}{
		{name: "人が先に予約していた", replacement: slotProgram(301, name, 0), manual: true},
		{name: "チャンネル種別も物理チャンネルも違う", replacement: otherChannel},
		{name: "チャンネル種別は同じで、物理チャンネルが違う", replacement: otherChannel, sameColumn: "channel_type"},
		{name: "物理チャンネルの番号は同じで、チャンネル種別が違う", replacement: otherChannel, sameColumn: "channel"},
		{name: "古い番組が EPG に残っている", replacement: slotProgram(301, name, 0), renamed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			target := faketuner.ServiceItemID(tt.replacement.NetworkID, tt.replacement.ServiceID)
			f := newEngineFixture(t, slotProgram(300, name, 0), tt.replacement)
			if tt.manual {
				_, _, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user, &reserve.ProgramInput{ServiceID: target, EventID: 301})
				require.NoError(t, err)
			}
			f.createRule(t, replacedName, func(in *rule.Input) { in.Conditions.ServiceIDs = []int64{serviceID(), target} })
			f.run(t)
			f.override(t, 300, &domain.RecordingOverrides{Priority: new(9)})

			// 同じ枠にルールに一致する番組が出ると、古い番組の予約は消える (#1875)。
			f.fake.AddProgram(slotProgram(302, replacedName+" 総集編", 0))
			if tt.renamed {
				f.fake.AddProgram(slotProgram(300, "別の番組", 0))
			} else {
				require.NoError(t, f.fake.ForgetProgram(faketuner.ProgramID(grNetworkID, grServiceID, 300)))
			}
			_, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			if tt.sameColumn != "" {
				column := pgx.Identifier{tt.sameColumn}.Sanitize()
				_, err := f.pool.Exec(t.Context(), "UPDATE services SET "+column+" = (SELECT "+column+" FROM services WHERE id = $1) WHERE id = $2", serviceID(), target)
				require.NoError(t, err)
			}
			f.run(t)

			require.NotContains(t, f.reserved(t), int64(300))
			var settings string
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT settings FROM reservations WHERE service_id = $1 AND event_id = 301", target).Scan(&settings))
			assert.JSONEq(t, "{}", settings)
		})
	}
}

// TestEngineInheritsSettingsOfEachReissuedProgram は、2 つの番組が同時に別のイベント ID で出し直されても、設定を付けたほうの予約だけが、
// それぞれの差し替え先に設定を引き継ぐことを確認する (#3318、設計書 4.3)。
func TestEngineInheritsSettingsOfEachReissuedProgram(t *testing.T) {
	t.Parallel()

	const plain, configured = replacedName + " 第1話", replacedName + " 第2話"
	custom := &domain.RecordingOverrides{Priority: new(9)}
	f := newEngineFixture(t, slotProgram(300, plain, 0), slotProgram(301, configured, 2*time.Hour))
	f.createRule(t, replacedName, nil)
	f.run(t)
	f.override(t, 301, custom)

	for eventID, replacement := range map[int]*faketuner.Program{
		300: slotProgram(310, plain, 0), 301: slotProgram(311, configured, 2*time.Hour),
	} {
		require.NoError(t, f.fake.ForgetProgram(faketuner.ProgramID(grNetworkID, grServiceID, eventID)))
		f.fake.AddProgram(replacement)
	}
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	f.run(t)

	require.Equal(t, map[int64]bool{310: true, 311: true}, f.reserved(t))
	assert.Equal(t, new(domain.RecordingOverrides), f.reservationOf(t, 310).Overrides)
	assert.Equal(t, custom, f.reservationOf(t, 311).Overrides)
}

// override は、番組 eventID の予約に、人が設定を付ける。
func (f *engineFixture) override(t *testing.T, eventID int64, overrides *domain.RecordingOverrides) {
	t.Helper()

	_, err := f.reservations.Update(t.Context(), f.pool, f.user, f.reservationOf(t, eventID).ID, &reserve.Update{Overrides: overrides})
	require.NoError(t, err)
}

// resized は、番組 p の長さを duration にして返す。
func resized(p *faketuner.Program, duration time.Duration) *faketuner.Program {
	p.Duration = duration.Milliseconds()

	return p
}

// TestEngineSkipsSlotsOfReplacedManualReservations は、局が番組を別のイベント ID で出し直して差し替えたとき、EPG から消えた古い番組の
// 手動予約の時刻 (マージンを含めない) に収まる番組には、ルール予約を作らず、同じ放送を 2 本録らないことを確認する (#1903)。
// はみ出す番組は、手動予約では録り逃すので、ルール予約を作る。手動予約は、手動を優先して消さない。
func TestEngineSkipsSlotsOfReplacedManualReservations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// replacement は、古い番組 (eventId 300) を EPG から消した後に入る番組。
		replacement *faketuner.Program
		// moveTo は、0 でなければ、差し替え先を一度照合した後に、testNow から moveTo 後に始まるよう動かす。
		moveTo time.Duration
		// disableReplacement は、動かす前に、差し替え先のルール予約を人が無効にしておくかどうか。
		disableReplacement bool
		// keepOld は、古い番組を EPG に残すかどうか。
		keepOld bool
		// disableManual は、手動予約を無効にしておくかどうか。
		disableManual bool
		// deleteManual は、照合の後に手動予約を消し、もう一度照合するかどうか。
		deleteManual bool
		// manualEndMargin は、0 でなければ、手動予約の終わりのマージンをこの秒数で上書きする。
		manualEndMargin int
		// advance は、0 でなければ、差し替え先を照合した後に時計をこれだけ進めて、もう一度照合する。
		advance time.Duration
		// vanishAfter は、0 でなければ、古い番組を EPG から消す前に、時計をこれだけ進める。古い番組の放送中に消える。
		vanishAfter time.Duration
		want        map[int64]bool
	}{
		{
			name:        "同じ枠に差し替えられた",
			replacement: slotProgram(301, replacedName+" 総集編", 0),
			want:        map[int64]bool{300: true},
		},
		{
			name:        "短くなって枠に収まる",
			replacement: resized(slotProgram(301, replacedName+" 総集編", 5*time.Minute), 50*time.Minute),
			want:        map[int64]bool{300: true},
		},
		{
			// マージンは割り当てで削られることがあるので、既定の終わりのマージン (15 秒) の内でも、はみ出したとみなす。
			name:        "終わりのマージンの内で延びる",
			replacement: resized(slotProgram(301, replacedName+" 総集編", 0), time.Hour+10*time.Second),
			want:        map[int64]bool{300: true, 301: true},
		},
		{
			// 手動予約のマージンを延ばしていても、予約の時刻で見る。
			name:            "手動予約の終わりのマージンの内で遅れる",
			replacement:     slotProgram(301, replacedName+" 総集編", 5*time.Minute),
			manualEndMargin: 10 * 60,
			want:            map[int64]bool{300: true, 301: true},
		},
		{
			// 手動予約では最後の 5 分を録り逃すので、2 本録るほうを選ぶ。
			name:        "遅れて枠からはみ出す",
			replacement: slotProgram(301, replacedName+" 総集編", 5*time.Minute),
			want:        map[int64]bool{300: true, 301: true},
		},
		{
			name:        "早まって枠からはみ出す",
			replacement: slotProgram(301, replacedName+" 総集編", -5*time.Minute),
			want:        map[int64]bool{300: true, 301: true},
		},
		{
			name:        "延びて枠からはみ出す",
			replacement: resized(slotProgram(301, replacedName+" 総集編", 0), 70*time.Minute),
			want:        map[int64]bool{300: true, 301: true},
		},
		{
			name:        "すぐ後に次のエピソードがある",
			replacement: slotProgram(301, replacedName+" 次の回", time.Hour),
			want:        map[int64]bool{300: true, 301: true},
		},
		{
			name:        "次のエピソードが少しだけ重なる",
			replacement: slotProgram(301, replacedName+" 次の回", 50*time.Minute),
			want:        map[int64]bool{300: true, 301: true},
		},
		{
			// 古い番組が EPG にあれば、差し替えではない。
			name:        "古い番組が EPG に残っている",
			replacement: slotProgram(301, replacedName+" 総集編", 0),
			keepOld:     true,
			want:        map[int64]bool{300: true, 301: true},
		},
		{
			// 無効の手動予約は録らないので、その枠はルール予約で録る。
			name:          "手動予約を無効にしていた",
			replacement:   slotProgram(301, replacedName+" 総集編", 0),
			disableManual: true,
			want:          map[int64]bool{300: false, 301: true},
		},
		{
			// 手動予約を消せば、その枠はルール予約で録る。
			name:         "手動予約を消した",
			replacement:  slotProgram(301, replacedName+" 総集編", 0),
			deleteManual: true,
			want:         map[int64]bool{301: true},
		},
		{
			// 重なりが半分以下のうちに作ったルール予約も、同じ枠に動いたら消す。
			name:        "差し替え先が後から同じ枠に動いた",
			replacement: slotProgram(301, replacedName+" 総集編", 31*time.Minute),
			moveTo:      5 * time.Hour,
			want:        map[int64]bool{300: true},
		},
		{
			// 無効にしたルール予約は録らず、無効にした記録 (#1504) にもなるので、残す。
			name:               "差し替え先のルール予約を人が無効にしていた",
			replacement:        slotProgram(301, replacedName+" 総集編", 31*time.Minute),
			moveTo:             5 * time.Hour,
			disableReplacement: true,
			want:               map[int64]bool{300: true, 301: false},
		},
		{
			// 手動予約は録り始めても予定の終わりまで録るので、差し替え先が始まる前でも、その枠はルール予約で録らない。
			name:        "手動予約が録り始めた後に照合する",
			replacement: resized(slotProgram(301, replacedName+" 総集編", 20*time.Minute), 40*time.Minute),
			advance:     5*time.Hour + 10*time.Minute,
			want:        map[int64]bool{300: true},
		},
		{
			// 放送中に消えた番組は、消えた時刻で終わらせて行を残すが (設計書 3.3)、手動予約は予定の終わりまで録るので、
			// 行の無い番組と同じく、その枠はルール予約で録らない。
			name:        "古い番組が放送中に消えた",
			replacement: resized(slotProgram(301, replacedName+" 総集編", 20*time.Minute), 40*time.Minute),
			vanishAfter: 5*time.Hour + 10*time.Minute,
			want:        map[int64]bool{300: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t, slotProgram(300, replacedName+" 第1話", 0))
			overrides := &domain.RecordingOverrides{}
			if tt.manualEndMargin != 0 {
				overrides.EndMarginSeconds = new(tt.manualEndMargin)
			}
			manual, _, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user, &reserve.ProgramInput{
				ServiceID: serviceID(), EventID: 300, FollowEventRelay: false, Overrides: overrides,
			})
			require.NoError(t, err)
			f.createRule(t, replacedName, nil)
			f.run(t)
			require.Equal(t, map[int64]bool{300: true}, f.reserved(t))
			if tt.disableManual {
				_, err := f.reservations.Update(t.Context(), f.pool, f.user, manual.ID, &reserve.Update{Enabled: new(false)})
				require.NoError(t, err)
			}

			if tt.vanishAfter != 0 {
				f.clock.Advance(tt.vanishAfter)
			}
			if !tt.keepOld {
				require.NoError(t, f.fake.ForgetProgram(faketuner.ProgramID(grNetworkID, grServiceID, 300)))
			}
			f.fake.AddProgram(tt.replacement)
			_, err = f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			f.run(t)

			if tt.moveTo != 0 {
				require.Equal(t, map[int64]bool{300: true, 301: true}, f.reserved(t))
				if tt.disableReplacement {
					require.NoError(t, f.reservations.Delete(t.Context(), f.pool, f.user, f.reservationOf(t, 301).ID))
				}
				require.NoError(t, f.fake.RescheduleProgram(tt.replacement.ID, testNow().Add(tt.moveTo), time.Hour))
				_, err = f.reconciler.SyncAll(t.Context())
				require.NoError(t, err)
				f.run(t)
			}
			if tt.deleteManual {
				require.NoError(t, f.reservations.Delete(t.Context(), f.pool, f.user, manual.ID))
				f.run(t)
			}
			if tt.advance != 0 {
				f.clock.Advance(tt.advance)
				f.run(t)
			}

			assert.Equal(t, tt.want, f.reserved(t))
			// 手動予約は、手動のまま残る。
			if _, ok := tt.want[300]; ok {
				assert.Equal(t, domain.ReservationKindProgram, f.reservationOf(t, 300).Kind)
			}
			// 何度照合しても変わらない。
			result := f.run(t)
			assert.Zero(t, result.Created)
			assert.Zero(t, result.Deleted)
			assert.Equal(t, tt.want, f.reserved(t))
		})
	}
}
