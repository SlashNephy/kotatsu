package graph_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// GraphQL の変数の名前と、割り当ての状態。
	varChanges     = "changes"
	varReservation = "reservation"
	stateConflict  = "CONFLICT"
	stateOK        = "OK"
)

const reservationConflictQuery = `query($id: ID!, $changes: [ReservationConflictChange!]!) {
	reservationConflict(reservation: $id, changes: $changes) {
		entries { reservation { name } priority enabled recording current { state tuner } trial { state tuner } }
		worsened { reservation { name } }
		tuners { index types blocks { startAt endAt } overtimes { reservation { name } startAt endAt } }
	}
}`

type conflictAssignmentResult struct {
	State string `json:"state"`
	Tuner *int   `json:"tuner"`
}

type conflictEntryResult struct {
	Reservation struct {
		Name string `json:"name"`
	} `json:"reservation"`
	Priority  int                       `json:"priority"`
	Enabled   bool                      `json:"enabled"`
	Recording bool                      `json:"recording"`
	Current   conflictAssignmentResult  `json:"current"`
	Trial     *conflictAssignmentResult `json:"trial"`
}

type conflictOvertimeResult struct {
	Reservation struct {
		Name string `json:"name"`
	} `json:"reservation"`
	StartAt time.Time `json:"startAt"`
	EndAt   time.Time `json:"endAt"`
}

type reservationConflictResult struct {
	ReservationConflict *struct {
		Entries  []conflictEntryResult `json:"entries"`
		Worsened []struct {
			Reservation struct {
				Name string `json:"name"`
			} `json:"reservation"`
		} `json:"worsened"`
		Tuners []struct {
			Index  int      `json:"index"`
			Types  []string `json:"types"`
			Blocks []any    `json:"blocks"`

			Overtimes []conflictOvertimeResult `json:"overtimes"`
		} `json:"tuners"`
	} `json:"reservationConflict"`
}

// TestReservationConflict は、競合している予約の一群と、変更を重ねた試算を返し、DB の割り当てを変えないことを確認する (#2568)。
func TestReservationConflict(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	services := f.serviceIDs(t)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO tuners (tuner_index, name, types, is_available, is_remote, is_fault, updated_at)
		VALUES (0, 'GR0', '{GR}', $2, $3, $3, $1), (1, 'BS0', '{BS,CS}', $2, $3, $3, $1)`, testNow(), true, false)
	require.NoError(t, err)

	// 地上波のチューナー 1 本に、同じ時間帯の 3 件。優先度の高い「一」だけが録れ、「二」と「三」は競合する。
	create := func(service, name string, priority int) string {
		t.Helper()

		var got struct {
			CreateTimeReservation reservationResult `json:"createTimeReservation"`
		}
		require.Empty(t, f.query(t, createTimeReservation, map[string]any{varInput: map[string]any{
			varService: services[service], varStartAt: onePM, varEndAt: fourteen, varName: name, varSettings: map[string]any{varPriority: priority},
		}}, &got))

		return got.CreateTimeReservation.ID
	}
	first := create("こたつテスト1", "一", 2)
	create("こたつテスト2", "二", 1)
	third := create("こたつテスト3", "三", 0)
	// 時間の重ならない予約は、一群に入らない。
	apart := create("こたつテスト1", "離れた予約", 0)
	_, err = f.pool.Exec(t.Context(), `UPDATE reservations SET start_at = start_at + interval '3 hours', end_at = end_at + interval '3 hours'
		WHERE name = '離れた予約'`)
	require.NoError(t, err)

	// 試算は DB の割り当てを書かない。並べて流すサブテストがすべて終わった後も、予約は作ったときのまま、まだ割り当てていない。
	t.Cleanup(func() {
		var pending int
		require.NoError(t, f.pool.QueryRow(context.Background(), `SELECT count(*) FROM reservations WHERE assignment_state = 'pending'`).Scan(&pending))
		assert.Equal(t, 4, pending)
	})

	names := func(entries []conflictEntryResult) []string {
		out := make([]string, 0, len(entries))
		for _, e := range entries {
			out = append(out, e.Reservation.Name)
		}

		return out
	}
	states := func(entries []conflictEntryResult) map[string]string {
		out := map[string]string{}
		for _, e := range entries {
			if e.Trial == nil {
				out[e.Reservation.Name] = "DISABLED"
			} else {
				out[e.Reservation.Name] = e.Trial.State
			}
		}

		return out
	}

	t.Run("変更がなければ、今の割り当てと同じ試算を返す", func(t *testing.T) {
		t.Parallel()

		var got reservationConflictResult
		require.Empty(t, f.query(t, reservationConflictQuery, map[string]any{varID: third, varChanges: []any{}}, &got))
		require.NotNil(t, got.ReservationConflict)
		assert.ElementsMatch(t, []string{"一", "二", "三"}, names(got.ReservationConflict.Entries))
		assert.Equal(t, map[string]string{"一": stateOK, "二": stateConflict, "三": stateConflict}, states(got.ReservationConflict.Entries))
		for _, e := range got.ReservationConflict.Entries {
			assert.Equal(t, e.Current, *e.Trial, e.Reservation.Name)
		}
		// 地上波を受けられるチューナーだけを返す。
		require.Len(t, got.ReservationConflict.Tuners, 1)
		assert.Equal(t, 0, got.ReservationConflict.Tuners[0].Index)
		assert.Empty(t, got.ReservationConflict.Worsened)
	})

	t.Run("優先度を上げた予約が録れ、押し出された予約は競合する", func(t *testing.T) {
		t.Parallel()

		var got reservationConflictResult
		require.Empty(t, f.query(t, reservationConflictQuery, map[string]any{varID: third, varChanges: []any{
			map[string]any{varReservation: third, varPriority: 3},
		}}, &got))
		require.NotNil(t, got.ReservationConflict)
		assert.Equal(t, map[string]string{"一": stateConflict, "二": stateConflict, "三": stateOK}, states(got.ReservationConflict.Entries))
		for _, e := range got.ReservationConflict.Entries {
			if e.Reservation.Name == "三" {
				assert.Equal(t, 3, e.Priority)
				assert.Equal(t, stateConflict, e.Current.State, "今の割り当ては変更の前のまま")
			}
		}
	})

	t.Run("無効にした予約は試算から外れ、空いたチューナーを次の予約が使う", func(t *testing.T) {
		t.Parallel()

		var got reservationConflictResult
		require.Empty(t, f.query(t, reservationConflictQuery, map[string]any{varID: third, varChanges: []any{
			map[string]any{varReservation: first, varEnabled: false},
		}}, &got))
		require.NotNil(t, got.ReservationConflict)
		assert.Equal(t, map[string]string{"一": "DISABLED", "二": stateOK, "三": stateConflict}, states(got.ReservationConflict.Entries))
	})

	t.Run("競合していない予約では、一群を空にする", func(t *testing.T) {
		t.Parallel()

		var got reservationConflictResult
		require.Empty(t, f.query(t, reservationConflictQuery, map[string]any{varID: apart, varChanges: []any{}}, &got))
		require.NotNil(t, got.ReservationConflict)
		assert.Empty(t, got.ReservationConflict.Entries)
		assert.Empty(t, got.ReservationConflict.Tuners)
	})

	t.Run("範囲の外の優先度は受け付けない", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, []string{codeBadUserInput}, f.query(t, reservationConflictQuery, map[string]any{varID: third, varChanges: []any{
			map[string]any{varReservation: third, varPriority: 11},
		}}, nil))
	})

	t.Run("同じ予約を 2 度変えることは受け付けない", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, []string{codeBadUserInput}, f.query(t, reservationConflictQuery, map[string]any{varID: third, varChanges: []any{
			map[string]any{varReservation: third, varPriority: 1}, map[string]any{varReservation: third, varEnabled: false},
		}}, nil))
	})
}

// TestReservationConflictNotAssignable は、無効にした予約では null を返すことを確認する。
func TestReservationConflictNotAssignable(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	reservation := f.createProgramReservation(t, 6)
	require.Empty(t, f.query(t, updateReservation, map[string]any{varID: reservation.ID, varInput: map[string]any{varEnabled: false}}, nil))

	var got reservationConflictResult
	require.Empty(t, f.query(t, reservationConflictQuery, map[string]any{varID: reservation.ID, varChanges: []any{}}, &got))
	assert.Nil(t, got.ReservationConflict)
}

// TestReservationConflictWithOvertime は、延長して予定の終わりを過ぎた録画がチューナーを使っている間、後ろの予約の比較に、
// 後ろの予約だけを一部のみとして返し、延長した録画は、チューナーを使う時間帯と一緒に別に返すことを確認する (設計書 4.5、#3305)。
func TestReservationConflictWithOvertime(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	services := f.serviceIDs(t)
	now := testNow()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO tuners (tuner_index, name, types, is_available, is_remote, is_fault, updated_at)
		VALUES (0, 'GR0', '{GR}', $2, $3, $3, $1)`, now, true, false)
	require.NoError(t, err)

	create := func(service, name string) string {
		t.Helper()

		var got struct {
			CreateTimeReservation reservationResult `json:"createTimeReservation"`
		}
		require.Empty(t, f.query(t, createTimeReservation, map[string]any{varInput: map[string]any{
			varService: services[service], varStartAt: onePM, varEndAt: fourteen, varName: name, varSettings: map[string]any{varPriority: 1},
		}}, &got))

		return got.CreateTimeReservation.ID
	}
	create("こたつテスト1", "延長した録画")
	next := create("こたつテスト2", "後ろの予約")
	for _, statement := range []string{
		`UPDATE reservations SET start_at = $1::timestamptz - interval '32 minutes', end_at = $1::timestamptz - interval '2 minutes',
			planned_start_at = $1::timestamptz - interval '32 minutes', planned_end_at = $1::timestamptz - interval '2 minutes',
			assignment_state = 'ok', assigned_tuner = 0 WHERE name = '延長した録画'`,
		`UPDATE reservations SET start_at = $1::timestamptz - interval '2 minutes', end_at = $1::timestamptz + interval '28 minutes' WHERE name = '後ろの予約'`,
		`INSERT INTO recordings (id, reservation_id, service_id, name, description, recorded_from, state, start_at, end_at, created_at, updated_at, overtime_until)
			SELECT gen_random_uuid(), id, service_id, name, '', start_at, 'recording', start_at, end_at, start_at, $1::timestamptz, $1::timestamptz + interval '8 minutes'
			FROM reservations WHERE name = '延長した録画'`,
		`INSERT INTO recording_assignments (id, reservation_id, priority, state, generation, holder, lease_expires_at, created_at, updated_at)
			SELECT gen_random_uuid(), id, 1, 'recording', 1, gen_random_uuid(), $1::timestamptz + interval '10 seconds', $1::timestamptz, $1::timestamptz
			FROM reservations WHERE name = '延長した録画'`,
	} {
		_, err := f.pool.Exec(t.Context(), statement, now)
		require.NoError(t, err)
	}

	var got reservationConflictResult
	require.Empty(t, f.query(t, reservationConflictQuery, map[string]any{varID: next, varChanges: []any{}}, &got))
	require.NotNil(t, got.ReservationConflict)
	require.Len(t, got.ReservationConflict.Entries, 1)
	entry := got.ReservationConflict.Entries[0]
	assert.Equal(t, "後ろの予約", entry.Reservation.Name)
	assert.Equal(t, "PARTIAL", entry.Current.State)
	assert.Equal(t, entry.Current, *entry.Trial)
	require.Len(t, got.ReservationConflict.Tuners, 1)
	require.Len(t, got.ReservationConflict.Tuners[0].Overtimes, 1)
	overtime := got.ReservationConflict.Tuners[0].Overtimes[0]
	assert.Equal(t, "延長した録画", overtime.Reservation.Name)
	assert.Equal(t, now.Add(-2*time.Minute), overtime.StartAt.UTC())
	assert.Equal(t, now.Add(8*time.Minute), overtime.EndAt.UTC())
}
