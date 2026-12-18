package assign_test

import (
	"testing"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
)

func TestCompare(t *testing.T) {
	t.Parallel()

	// chain は、チューナー 1 本で、優先度の高い順に少しずつずれて重なる 3 件。1 は全編、2 は 1 に、3 は 2 に後ろを削られる。
	chain := func() []*assign.Reservation {
		return []*assign.Reservation{
			withPriority(program(1, "27", 0, 60), 2), withPriority(program(2, "26", 30, 60), 1), program(3, "25", 70, 60),
		}
	}
	// apart は、チューナー 1 本で、時間の離れた 2 組の競合。1 は 2 に負け、3 は 4 に負ける。
	apart := func() []*assign.Reservation {
		return []*assign.Reservation{
			program(1, "27", 0, 60), withPriority(program(2, "26", 0, 60), 1),
			program(3, "25", 120, 60), withPriority(program(4, "24", 120, 60), 1),
		}
	}
	priority := func(p int) *int { return &p }
	tests := []struct {
		name         string
		reservations []*assign.Reservation
		target       int
		changes      []assign.Change
		// wantGroup は、一群の予約の番号を、並べる順に書く。
		wantGroup []int
		// wantTrial は、試算の状態。無効にした予約は書かない。
		wantTrial    map[int]domain.AssignmentState
		wantDisabled []int
		wantWorsened []int
	}{
		{
			name:         "競合していなければ、一群は空にする",
			reservations: []*assign.Reservation{program(1, "27", 0, 60), program(2, "26", 120, 60)},
			target:       1,
			changes:      []assign.Change{},
			wantGroup:    []int{},
			wantTrial:    map[int]domain.AssignmentState{1: domain.AssignmentStateOK, 2: domain.AssignmentStateOK},
			wantDisabled: []int{},
			wantWorsened: []int{},
		},
		{
			name:         "正常な予約から開いても、相手の相手までたどる",
			reservations: chain(),
			target:       1,
			changes:      []assign.Change{},
			wantGroup:    []int{1, 2, 3},
			wantTrial: map[int]domain.AssignmentState{
				1: domain.AssignmentStateOK, 2: domain.AssignmentStatePartial, 3: domain.AssignmentStatePartial,
			},
			wantDisabled: []int{},
			wantWorsened: []int{},
		},
		{
			name:         "時間の離れた別の競合は、一群に入れない",
			reservations: apart(),
			target:       1,
			changes:      []assign.Change{},
			wantGroup:    []int{1, 2},
			wantTrial: map[int]domain.AssignmentState{
				1: domain.AssignmentStateConflict, 2: domain.AssignmentStateOK, 3: domain.AssignmentStateConflict, 4: domain.AssignmentStateOK,
			},
			wantDisabled: []int{},
			wantWorsened: []int{},
		},
		{
			name:         "優先度を上げると、試算では押し出す側と押し出される側が入れ替わる",
			reservations: chain(),
			target:       2,
			changes:      []assign.Change{{ReservationID: reservationID(3), Priority: priority(3), Disable: false}},
			wantGroup:    []int{1, 2, 3},
			wantTrial: map[int]domain.AssignmentState{
				1: domain.AssignmentStateOK, 2: domain.AssignmentStatePartial, 3: domain.AssignmentStateOK,
			},
			wantDisabled: []int{},
			wantWorsened: []int{},
		},
		{
			name:         "無効にした予約は、試算の割り当てから外し、空いたチューナーをほかの予約が使う",
			reservations: chain(),
			target:       2,
			changes:      []assign.Change{{ReservationID: reservationID(1), Priority: nil, Disable: true}},
			wantGroup:    []int{1, 2, 3},
			wantTrial:    map[int]domain.AssignmentState{2: domain.AssignmentStateOK, 3: domain.AssignmentStatePartial},
			wantDisabled: []int{1},
			wantWorsened: []int{},
		},
		{
			name:         "録画が始まった予約は、無効にする変更を受けても外さない",
			reservations: []*assign.Reservation{recordingOn(program(1, "27", 0, 60), 0), program(2, "26", 0, 60)},
			target:       2,
			changes:      []assign.Change{{ReservationID: reservationID(1), Priority: nil, Disable: true}},
			wantGroup:    []int{1, 2},
			wantTrial:    map[int]domain.AssignmentState{1: domain.AssignmentStateOK, 2: domain.AssignmentStateConflict},
			wantDisabled: []int{},
			wantWorsened: []int{},
		},
		{
			name:         "一群の外で状態が悪くなる予約を返す",
			reservations: apart(),
			target:       1,
			changes:      []assign.Change{{ReservationID: reservationID(3), Priority: priority(2), Disable: false}},
			wantGroup:    []int{1, 2},
			wantTrial: map[int]domain.AssignmentState{
				1: domain.AssignmentStateConflict, 2: domain.AssignmentStateOK, 3: domain.AssignmentStateOK, 4: domain.AssignmentStateConflict,
			},
			wantDisabled: []int{},
			wantWorsened: []int{4},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := assign.Compare(tt.reservations, grTuners(1), reservationID(tt.target), tt.changes)
			require.NotNil(t, got)
			assert.Equal(t, ids(tt.wantGroup), got.Group)
			trial := map[int]domain.AssignmentState{}
			for n := 1; n <= len(tt.reservations); n++ {
				if a, ok := got.Trial[reservationID(n)]; ok {
					trial[n] = a.State
				}
			}
			assert.Equal(t, tt.wantTrial, trial)
			disabled := []int{}
			for n := 1; n <= len(tt.reservations); n++ {
				if got.Disabled[reservationID(n)] {
					disabled = append(disabled, n)
				}
			}
			assert.Equal(t, tt.wantDisabled, disabled)
			assert.Equal(t, ids(tt.wantWorsened), got.Worsened)
		})
	}
}

// TestCompareKeepsCurrent は、変更を重ねても、今の割り当ては変更の前のまま返すことを確認する。
func TestCompareKeepsCurrent(t *testing.T) {
	t.Parallel()

	reservations := []*assign.Reservation{program(1, "27", 0, 60), withPriority(program(2, "26", 0, 60), 1)}
	priority := 2
	got := assign.Compare(reservations, grTuners(1), reservationID(1), []assign.Change{{ReservationID: reservationID(1), Priority: &priority, Disable: false}})
	require.NotNil(t, got)
	assert.Equal(t, domain.AssignmentStateConflict, got.Current[reservationID(1)].State)
	assert.Equal(t, domain.AssignmentStateOK, got.Trial[reservationID(1)].State)
	assert.Equal(t, 2, got.Priorities[reservationID(1)])
	assert.Equal(t, 0, reservations[0].Priority, "渡した予約は書き換えない")
}

// TestCompareUnknownTarget は、割り当ての対象にない予約では nil を返すことを確認する。
func TestCompareUnknownTarget(t *testing.T) {
	t.Parallel()

	assert.Nil(t, assign.Compare([]*assign.Reservation{program(1, "27", 0, 60)}, grTuners(1), reservationID(9), []assign.Change{}))
}

func ids(numbers []int) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(numbers))
	for _, n := range numbers {
		out = append(out, reservationID(n))
	}

	return out
}
