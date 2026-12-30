package assign

import (
	"cmp"
	"slices"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

// Violation は、守る条件 (設計書 0.7) に反した割り当て。
type Violation struct {
	Invariant     domain.Invariant
	ReservationID uuid.UUID
	// OtherID は、チューナーを同じ時間に使う別の予約。「録画中の予約の優先」の違反では Nil。
	OtherID uuid.UUID
	// Tuner は、違反のあったチューナー。「録画中の予約の優先」の違反では、録画しているチューナー。
	Tuner int
}

// Violations は、割り当ての結果のうち、「1チューナー1チャンネル」と「録画中の予約の優先」に反するものを返す。なければ空を返す。
// assignments は、Assign の戻り値と同じく、reservations と同じ順に並べる。
func Violations(reservations []*Reservation, tuners []*Tuner, assignments []*Assignment) []*Violation {
	return append(overlaps(reservations, tuners, assignments), disturbances(reservations, tuners, assignments)...)
}

// overlaps は、1 本のチューナーで、別のチャンネルを同じ時間に録る予約の組を返す。繰り下がった番組を待つ録画は、待つ時間帯も
// チューナーを使っているものとする (#3306)。EDCB の予約がふさぐチューナーで待つ録画は、別のチューナーにつなぎ直すので、待つ時間帯を見ない。
func overlaps(reservations []*Reservation, tuners []*Tuner, assignments []*Assignment) []*Violation {
	type use struct {
		channel    channelKey
		assignment *Assignment
	}
	uses := make([]use, 0, len(assignments))
	for i, a := range assignments {
		if a.Tuner != NoTuner {
			uses = append(uses, use{channel: reservations[i].channel(), assignment: a})
		}
		if r := reservations[i]; r.waiting() && !blocked(tuners, r.Tuner) {
			uses = append(uses, use{channel: r.channel(), assignment: &Assignment{
				ReservationID: r.ID, State: a.State, Tuner: r.Tuner, PlannedStart: r.HeldSince, PlannedEnd: r.fullStart(),
			}})
		}
	}
	for _, o := range overtimeUses(tuners) {
		uses = append(uses, use(o))
	}
	slices.SortFunc(uses, func(a, b use) int {
		return cmp.Or(
			cmp.Compare(a.assignment.Tuner, b.assignment.Tuner),
			a.assignment.PlannedStart.Compare(b.assignment.PlannedStart),
			slices.Compare(a.assignment.ReservationID[:], b.assignment.ReservationID[:]),
		)
	})

	violations := []*Violation{}
	for i, a := range uses {
		for _, b := range uses[i+1:] {
			// 始まりの順に並べたので、a の終わりより後に始まる予約から先は、a と重ならない。
			if b.assignment.Tuner != a.assignment.Tuner || !b.assignment.PlannedStart.Before(a.assignment.PlannedEnd) {
				break
			}
			if a.channel != b.channel {
				violations = append(violations, &Violation{
					Invariant:     domain.InvariantOneChannelPerTuner,
					ReservationID: a.assignment.ReservationID,
					OtherID:       b.assignment.ReservationID,
					Tuner:         a.assignment.Tuner,
				})
			}
		}
	}

	return violations
}

// blocked は、チューナー index を、EDCB の予約がふさぐ時間帯があるかどうかを返す。
func blocked(tuners []*Tuner, index int) bool {
	return slices.ContainsFunc(tuners, func(t *Tuner) bool { return t.Index == index && len(t.Blocks) > 0 })
}

// disturbances は、録画が始まった予約のうち、チューナーを動かしたか、録る予定だった本編を削ったものを返す。
// EDCB の予約がふさぐチューナーで録っている予約は、EDCB の予約に譲るので見ない。
func disturbances(reservations []*Reservation, tuners []*Tuner, assignments []*Assignment) []*Violation {
	violations := []*Violation{}
	for i, r := range reservations {
		if !r.Recording || blocked(tuners, r.Tuner) {
			continue
		}
		// 一部のみで録り始めた予約は、前の予定の終わりまでを守る。
		end := r.EndAt
		if r.partiallyRecording() {
			end = r.PlannedEnd
		}
		a := assignments[i]
		if a.Tuner == r.Tuner && !a.PlannedStart.After(r.StartAt) && !a.PlannedEnd.Before(end) {
			continue
		}
		violations = append(violations, &Violation{
			Invariant:     domain.InvariantRecordingFirst,
			ReservationID: r.ID,
			OtherID:       uuid.Nil(),
			Tuner:         r.Tuner,
		})
	}

	return violations
}
