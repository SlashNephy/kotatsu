package reserve_test

import (
	"fmt"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
)

// 予約の名前。conflicting は割り当てが競合している予約、partial は一部のみ録画できる予約にするもの。
// disabled は、無効にした時刻予約。
const (
	first       = "event 5"
	conflicting = "event 6"
	partial     = "event 7"
	disabled    = "time"
)

// at は、テストの日の時刻を返す。
func at(hour, minute int) time.Time {
	return time.Date(2026, 10, 10, hour, minute, 0, 0, time.UTC)
}

// listFixture は、13:00、13:30、14:00 に始まる番組予約 (eventId 5、6、7) と、13:00〜13:30 の時刻予約を持つ。
// 13:30 の番組予約だけ、割り当てが競合している。時刻予約だけ、無効にしてある。
type listFixture struct {
	*fixture

	// names は、予約の ID から、確認しやすい名前を取得する。
	names map[uuid.UUID]string
	// ids は、名前から予約の ID を取得する。
	ids map[string]uuid.UUID
}

func newListFixture(t *testing.T) *listFixture {
	t.Helper()

	f := &listFixture{fixture: newFixture(t), names: map[uuid.UUID]string{}, ids: map[string]uuid.UUID{}}
	for _, event := range []int64{5, 6, 7} {
		reservation, _, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user,
			&reserve.ProgramInput{ServiceID: serviceID(), EventID: event, FollowEventRelay: true, Overrides: nil})
		require.NoError(t, err)
		f.add(reservation.ID, fmt.Sprintf("event %d", event))
	}
	reservation, err := f.reservations.CreateTime(t.Context(), f.pool, f.user,
		&reserve.TimeInput{ServiceID: serviceID(), StartAt: at(13, 0), EndAt: at(13, 30), Name: "時刻予約", Overrides: nil})
	require.NoError(t, err)
	f.add(reservation.ID, disabled)

	_, err = f.pool.Exec(t.Context(), `UPDATE reservations SET assignment_state = 'conflict' WHERE id = $1`, f.ids[conflicting])
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `UPDATE reservations SET enabled = false WHERE id = $1`, f.ids[disabled])
	require.NoError(t, err)

	return f
}

func (f *listFixture) add(reservationID uuid.UUID, name string) {
	f.names[reservationID] = name
	f.ids[name] = reservationID
}

func (f *listFixture) namesOf(reservations []*domain.Reservation) []string {
	names := make([]string, 0, len(reservations))
	for _, r := range reservations {
		names = append(names, f.names[r.ID])
	}

	return names
}

func TestList(t *testing.T) {
	t.Parallel()

	f := newListFixture(t)
	// 13:00 に始まる 2 件は ID の順に並ぶ。ID は作った順に大きくなる。
	all := []string{first, disabled, conflicting, partial}

	tests := []struct {
		name    string
		query   query.ReservationListQuery
		want    []string
		wantErr error
	}{
		{
			name:  "all reservations in the order of the start time",
			query: query.ReservationListQuery{From: at(0, 0), To: at(23, 0), States: nil, Enabled: nil, AfterStartAt: nil, AfterID: nil, Limit: 10},
			want:  all,
		},
		{
			name:  "reservations overlapping the range",
			query: query.ReservationListQuery{From: at(13, 30), To: at(14, 0), States: nil, AfterStartAt: nil, AfterID: nil, Limit: 10},
			want:  []string{conflicting},
		},
		{
			name: "reservations in the states",
			query: query.ReservationListQuery{
				From: at(0, 0), To: at(23, 0), States: []domain.AssignmentState{domain.AssignmentStateConflict}, AfterStartAt: nil, AfterID: nil, Limit: 10,
			},
			want: []string{conflicting},
		},
		{
			// 時刻予約だけを、期間の先まで並べる (#2558)。
			name: "reservations of the kinds",
			query: query.ReservationListQuery{
				From: at(0, 0), To: at(23, 0), States: nil, Kinds: []domain.ReservationKind{domain.ReservationKindTime},
				AfterStartAt: nil, AfterID: nil, Limit: 10,
			},
			want: []string{disabled},
		},
		{
			name: "reservations of several kinds",
			query: query.ReservationListQuery{
				From: at(0, 0), To: at(23, 0), States: nil,
				Kinds:        []domain.ReservationKind{domain.ReservationKindTime, domain.ReservationKindProgram},
				AfterStartAt: nil, AfterID: nil, Limit: 10,
			},
			want: all,
		},
		{
			name:  "enabled reservations only",
			query: query.ReservationListQuery{From: at(0, 0), To: at(23, 0), States: nil, Enabled: new(true), AfterStartAt: nil, AfterID: nil, Limit: 10},
			want:  []string{first, conflicting, partial},
		},
		{
			name:  "disabled reservations only",
			query: query.ReservationListQuery{From: at(0, 0), To: at(23, 0), States: nil, Enabled: new(false), AfterStartAt: nil, AfterID: nil, Limit: 10},
			want:  []string{disabled},
		},
		{
			name:  "limit",
			query: query.ReservationListQuery{From: at(0, 0), To: at(23, 0), States: nil, AfterStartAt: nil, AfterID: nil, Limit: 2},
			want:  all[:2],
		},
		{
			name:    "empty range",
			query:   query.ReservationListQuery{From: at(13, 0), To: at(13, 0), States: nil, AfterStartAt: nil, AfterID: nil, Limit: 10},
			wantErr: domain.ErrInvalidReservation,
		},
		{
			name:    "cursor without the ID",
			query:   query.ReservationListQuery{From: at(0, 0), To: at(23, 0), States: nil, AfterStartAt: new(at(13, 0)), AfterID: nil, Limit: 10},
			wantErr: domain.ErrInvalidReservation,
		},
		{
			name:    "zero limit",
			query:   query.ReservationListQuery{From: at(0, 0), To: at(23, 0), States: nil, AfterStartAt: nil, AfterID: nil, Limit: 0},
			wantErr: domain.ErrInvalidReservation,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := query.New(f.pool).ListReservations(t.Context(), &tt.query)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, f.namesOf(got))
		})
	}
}

// TestListPagesThroughAllReservations は、最後の予約の位置から続きを読むと、すべての予約を 1 回ずつ読めることを確認する。
func TestListPagesThroughAllReservations(t *testing.T) {
	t.Parallel()

	f := newListFixture(t)
	listQuery := query.ReservationListQuery{From: at(0, 0), To: at(23, 0), States: nil, AfterStartAt: nil, AfterID: nil, Limit: 1}
	got := []string{}
	for {
		page, err := query.New(f.pool).ListReservations(t.Context(), &listQuery)
		require.NoError(t, err)
		if len(page) == 0 {
			break
		}
		got = append(got, f.namesOf(page)...)
		last := page[len(page)-1]
		listQuery.AfterStartAt, listQuery.AfterID = &last.StartAt, &last.ID
	}
	assert.Equal(t, []string{first, disabled, conflicting, partial}, got)
}

func TestListCarriesAssignment(t *testing.T) {
	t.Parallel()

	f := newListFixture(t)
	_, err := f.pool.Exec(t.Context(), `UPDATE reservations SET assignment_state = 'partial', assigned_tuner = 2,
		planned_start_at = '2026-10-10T13:59:50Z', planned_end_at = '2026-10-10T14:30:00Z' WHERE id = $1`, f.ids[partial])
	require.NoError(t, err)

	listed, err := query.New(f.pool).ListReservations(t.Context(), &query.ReservationListQuery{
		From: at(14, 0), To: at(14, 30), States: nil, AfterStartAt: nil, AfterID: nil, Limit: 10,
	})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, &domain.Assignment{
		State:          domain.AssignmentStatePartial,
		Tuner:          new(int64(2)),
		PlannedStartAt: new(time.Date(2026, 10, 10, 13, 59, 50, 0, time.UTC)),
		PlannedEndAt:   new(at(14, 30)),
		Peers:          []uuid.UUID{},
	}, listed[0].Assignment)

	// まだ計算していない予約は、割り当てたチューナーと予定の時刻を持たない。
	got, err := query.New(f.pool).GetReservation(t.Context(), f.ids[first])
	require.NoError(t, err)
	assert.Equal(t, &domain.Assignment{State: domain.AssignmentStatePending, Tuner: nil, PlannedStartAt: nil, PlannedEndAt: nil, Peers: []uuid.UUID{}}, got.Assignment)
}

func TestListByPrograms(t *testing.T) {
	t.Parallel()

	f := newListFixture(t)
	empty, err := query.New(f.pool).ListReservationsByPrograms(t.Context(), []domain.ProgramKey{})
	require.NoError(t, err)
	assert.Empty(t, empty)

	got, err := query.New(f.pool).ListReservationsByPrograms(t.Context(), []domain.ProgramKey{
		{ServiceID: serviceID(), EventID: 6},
		{ServiceID: serviceID(), EventID: 7},
		// 予約のない番組は結果に含めない。
		{ServiceID: serviceID(), EventID: 8},
	})
	require.NoError(t, err)

	names := map[int64]string{}
	for key, reservation := range got {
		names[key.EventID] = f.names[reservation.ID]
	}
	assert.Equal(t, map[int64]string{6: conflicting, 7: partial}, names)
}

func TestRuleIDs(t *testing.T) {
	t.Parallel()

	f := newListFixture(t)
	// 後に作ったルールを先に関係づけても、ルールを作った順に返す。
	older, newer := id.New(), id.New()
	for i, ruleID := range []uuid.UUID{older, newer} {
		_, err := f.pool.Exec(t.Context(), `INSERT INTO rules (id, name, memo, enabled, conditions, settings, avoid_duplicates,
			follow_event_relay, created_at, updated_at) VALUES ($1, $3, '', true, '{}', '{}', false, true, $2, $2)`,
			ruleID, testNow().Add(time.Duration(i)*time.Minute), ruleID.String())
		require.NoError(t, err)
	}
	for _, ruleID := range []uuid.UUID{newer, older} {
		_, err := f.pool.Exec(t.Context(), `INSERT INTO reservation_rules (reservation_id, rule_id) VALUES ($1, $2)`, f.ids[conflicting], ruleID)
		require.NoError(t, err)
	}

	got, err := query.New(f.pool).ReservationRuleIDs(t.Context(), []uuid.UUID{f.ids[first], f.ids[conflicting]})
	require.NoError(t, err)
	assert.Equal(t, map[uuid.UUID][]uuid.UUID{f.ids[conflicting]: {older, newer}}, got)
}
