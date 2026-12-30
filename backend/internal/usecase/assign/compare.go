package assign

import (
	"cmp"
	"slices"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

// Change は、競合の試算 (#2568) で予約に重ねる変更。
type Change struct {
	ReservationID uuid.UUID
	// Priority は、nil でなければ、予約の優先度をこの値にする。
	Priority *int
	// Disable は、予約を無効にして、割り当てから外すかどうか。録画が始まった予約は外さない。
	Disable bool
}

// Comparison は、競合している予約の一群と、変更を重ねた試算の結果 (#2568、設計書 4.5)。
type Comparison struct {
	// Group は、一群の予約。今の割り当てで録画する予定の始まりの早い順に並べ、同じなら予約 ID の順にする。
	// 一群に競合も一部のみもなければ空。
	Group []uuid.UUID
	// Current は、変更を重ねる前の割り当て。
	Current map[uuid.UUID]*Assignment
	// Trial は、変更を重ねた割り当て。無効にした予約は含まない。
	Trial map[uuid.UUID]*Assignment
	// Disabled は、変更で無効にした予約。
	Disabled map[uuid.UUID]bool
	// Priorities は、試算に使った優先度。
	Priorities map[uuid.UUID]int
	// Worsened は、一群の外で、試算で状態が悪くなる予約。Group と同じ順に並べる。
	Worsened []uuid.UUID
}

// Compare は、予約 target と競合している予約の一群を求め、changes を重ねて割り当てを計算し直す。DB には依存しない。
//
// 一群は、今の割り当てでチューナーを取り合っている相手 (Peers) を両方向にたどり、target とつながる予約である。
// 優先度を変えると、相手の相手が押し出されることがあるので、直接の相手だけにしない。
// target が reservations になければ nil を返す。
func Compare(reservations []*Reservation, tuners []*Tuner, target uuid.UUID, changes []Change) *Comparison {
	if !slices.ContainsFunc(reservations, func(r *Reservation) bool { return r.ID == target }) {
		return nil
	}
	current := Assign(reservations, tuners)
	group := connected(reservations, Peers(reservations, tuners, current), target)
	byID := make(map[uuid.UUID]*Assignment, len(current))
	for _, a := range current {
		byID[a.ReservationID] = a
	}
	if !slices.ContainsFunc(group, func(id uuid.UUID) bool { return byID[id].State != domain.AssignmentStateOK }) {
		group = []uuid.UUID{}
	}
	slices.SortFunc(group, func(a, b uuid.UUID) int {
		return cmp.Or(byID[a].PlannedStart.Compare(byID[b].PlannedStart), slices.Compare(a[:], b[:]))
	})

	modified, disabled, priorities := apply(reservations, changes)
	trial := map[uuid.UUID]*Assignment{}
	for _, a := range Assign(modified, tuners) {
		trial[a.ReservationID] = a
	}

	worsened := []uuid.UUID{}
	for _, r := range reservations {
		if slices.Contains(group, r.ID) || disabled[r.ID] {
			continue
		}
		if severity(trial[r.ID].State) > severity(byID[r.ID].State) {
			worsened = append(worsened, r.ID)
		}
	}
	slices.SortFunc(worsened, func(a, b uuid.UUID) int {
		return cmp.Or(byID[a].PlannedStart.Compare(byID[b].PlannedStart), slices.Compare(a[:], b[:]))
	})

	return &Comparison{
		Group: group, Current: byID, Trial: trial, Disabled: disabled, Priorities: priorities, Worsened: worsened,
	}
}

// connected は、相手の関係を向きのない辺として、target とつながる予約の ID を返す。
func connected(reservations []*Reservation, peers [][]uuid.UUID, target uuid.UUID) []uuid.UUID {
	assignable := make(map[uuid.UUID]bool, len(reservations))
	for _, r := range reservations {
		assignable[r.ID] = true
	}
	edges := map[uuid.UUID][]uuid.UUID{}
	for i, r := range reservations {
		for _, peer := range peers[i] {
			// 延長した録画は割り当ての対象ではなく、優先度を変えても譲らないので、一群に入れない (#3305)。
			if !assignable[peer] {
				continue
			}
			edges[r.ID] = append(edges[r.ID], peer)
			edges[peer] = append(edges[peer], r.ID)
		}
	}
	seen := map[uuid.UUID]bool{target: true}
	group := []uuid.UUID{target}
	for i := 0; i < len(group); i++ {
		for _, next := range edges[group[i]] {
			if !seen[next] {
				seen[next] = true
				group = append(group, next)
			}
		}
	}

	return group
}

// apply は、予約に changes を重ねたコピーを返す。無効にした予約はコピーに含めない。
func apply(reservations []*Reservation, changes []Change) ([]*Reservation, map[uuid.UUID]bool, map[uuid.UUID]int) {
	byID := map[uuid.UUID]Change{}
	for _, c := range changes {
		byID[c.ReservationID] = c
	}
	modified := make([]*Reservation, 0, len(reservations))
	disabled := map[uuid.UUID]bool{}
	priorities := make(map[uuid.UUID]int, len(reservations))
	for _, r := range reservations {
		c, ok := byID[r.ID]
		if ok && c.Disable && !r.Recording {
			disabled[r.ID] = true
			priorities[r.ID] = r.Priority

			continue
		}
		copied := *r
		if ok && c.Priority != nil {
			copied.Priority = *c.Priority
		}
		priorities[r.ID] = copied.Priority
		modified = append(modified, &copied)
	}

	return modified, disabled, priorities
}

// severity は、割り当ての状態の悪さ。録画が欠ける見込みが大きいほど大きい。
func severity(state domain.AssignmentState) int {
	switch state {
	case domain.AssignmentStateConflict:
		return 2
	case domain.AssignmentStatePartial:
		return 1
	case domain.AssignmentStatePending, domain.AssignmentStateOK:
		return 0
	}

	return 0
}
