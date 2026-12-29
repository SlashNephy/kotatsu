package assign

import (
	"cmp"
	"slices"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// reservation は、延長した録画がチューナーを使う時間帯を、同じチャンネルの録画中の予約として返す。
func (o *Overtime) reservation(tuner int) *Reservation {
	return &Reservation{
		ID: o.ReservationID, ChannelType: o.ChannelType, Channel: o.Channel, Service: o.Service,
		StartAt: o.Start, EndAt: o.End, StartMargin: 0, EndMargin: 0, Priority: 0, Recording: true, Tuner: tuner,
		PlannedEnd: time.Time{}, HeldSince: time.Time{}, CutOff: false,
	}
}

// seedOvertimes は、延長した録画がチューナーを使う時間帯を、どの需要よりも先に置いた予約として、チューナーに置く (#3305)。
func seedOvertimes(tuners []*Tuner, byTuner map[int][]*placed) {
	for _, tuner := range tuners {
		for _, o := range tuner.Overtimes {
			byTuner[tuner.Index] = append(byTuner[tuner.Index], newPlaced(o.reservation(tuner.Index), seededRank))
		}
	}
}

// overtimeUse は、延長した録画がチューナーを使う時間帯を、割り当ての結果の形にしたもの。
type overtimeUse struct {
	channel    channelKey
	assignment *Assignment
}

// overtimeUses は、延長した録画がチューナーを使う時間帯を、始まりの早い順に返す。
func overtimeUses(tuners []*Tuner) []overtimeUse {
	uses := []overtimeUse{}
	for _, tuner := range tuners {
		for _, o := range tuner.Overtimes {
			uses = append(uses, overtimeUse{channel: o.reservation(tuner.Index).channel(), assignment: &Assignment{
				ReservationID: o.ReservationID, State: domain.AssignmentStateOK, Tuner: tuner.Index, PlannedStart: o.Start, PlannedEnd: o.End,
			}})
		}
	}
	slices.SortFunc(uses, func(a, b overtimeUse) int {
		return cmp.Or(
			a.assignment.PlannedStart.Compare(b.assignment.PlannedStart),
			slices.Compare(a.assignment.ReservationID[:], b.assignment.ReservationID[:]),
		)
	})

	return uses
}

// withoutOvertimes は、延長した録画を除いたチューナーを返す。
func withoutOvertimes(tuners []*Tuner) []*Tuner {
	stripped := make([]*Tuner, 0, len(tuners))
	for _, tuner := range tuners {
		copied := *tuner
		copied.Overtimes = []*Overtime{}
		stripped = append(stripped, &copied)
	}

	return stripped
}

// shortenedByOvertime は、一部のみの予約のうち、延長した録画がなければ正常になる予約を返す (#3305)。
func shortenedByOvertime(reservations []*Reservation, tuners []*Tuner, assignments []*Assignment) map[uuid.UUID]bool {
	shortened := map[uuid.UUID]bool{}
	if !slices.ContainsFunc(tuners, func(t *Tuner) bool { return len(t.Overtimes) > 0 }) {
		return shortened
	}
	for i, a := range Assign(reservations, withoutOvertimes(tuners)) {
		if a.State == domain.AssignmentStateOK && assignments[i].State == domain.AssignmentStatePartial {
			shortened[a.ReservationID] = true
		}
	}

	return shortened
}

// addOvertimes は、延長した録画 rows を、それを録っているチューナーに足す。
//
// 録画が始まったとみなす予約のうち、延長した録画を足すチューナーに割り当てた別のチャンネルのものは、まだストリームを開けていなければ、
// 延長した録画がチューナーを使っていて録れていないので、録画が始まっていないものに戻す (設計書 4.5)。
func (in *Inputs) addOvertimes(rows []sqlc.ListOvertimeRecordingsRow, now time.Time) {
	for _, row := range rows {
		// 延長した終わりは、終わりが来てから次を記録するので、録っている間は、次に計算し直すまで使うものとする。
		o := &Overtime{
			ReservationID: row.ReservationID, ChannelType: row.ChannelType, Channel: row.Channel, Service: 0,
			Start: row.PlannedEndAt.UTC(), End: now.Add(DefaultInterval).UTC(),
		}
		if row.OvertimeUntil != nil && row.OvertimeUntil.After(now) {
			o.End = row.OvertimeUntil.UTC()
		}
		if row.ExtensionLimitAt != nil {
			o.End = earlier(o.End, row.ExtensionLimitAt.UTC())
		}
		if !o.End.After(now) {
			continue
		}
		tuner := in.overtimeTuner(o, int(row.AssignedTuner))
		if tuner == nil {
			continue
		}
		for _, j := range in.recordingOthers(tuner, o) {
			r := in.Reservations[j]
			r.Recording, r.Tuner, r.PlannedEnd = false, 0, time.Time{}
		}
		tuner.Overtimes = append(tuner.Overtimes, o)
	}
}

// overtimeTuner は、延長した録画 o を足すチューナーを返す。割り当てた番号 assigned のチューナーで、別のチャンネルの録画がすでに
// ストリームを開けていれば、2 つの録画は別々のチューナーを使っている。チューナーサーバーがどのチューナーを使うかは分からないので、
// ほかの空いているチューナー、なければ、まだストリームを開けていない予約だけのチューナーを使っているものとする。
// どのチューナーでも別のチャンネルを録れていれば nil を返す。
func (in *Inputs) overtimeTuner(o *Overtime, assigned int) *Tuner {
	var fallback *Tuner
	for _, tuner := range in.Tuners {
		if !slices.Contains(tuner.Types, o.ChannelType) || in.occupied(tuner, o) {
			continue
		}
		switch {
		case tuner.Index == assigned:
			return tuner
		case fallback == nil || len(in.recordingOthers(tuner, o)) < len(in.recordingOthers(fallback, o)):
			fallback = tuner
		}
	}

	return fallback
}

// occupied は、延長した録画 o とは別のチャンネルの録画が、チューナーを使っているかどうかを返す。
func (in *Inputs) occupied(tuner *Tuner, o *Overtime) bool {
	return slices.ContainsFunc(tuner.Overtimes, func(other *Overtime) bool {
		return other.reservation(tuner.Index).channel() != o.reservation(tuner.Index).channel()
	}) || slices.ContainsFunc(in.recordingOthers(tuner, o), func(j int) bool {
		return in.Rows[j].StreamOpened || in.Reservations[j].waiting()
	})
}

// recordingOthers は、チューナーに割り当てた、録画が始まったとみなす予約のうち、延長した録画 o とは別のチャンネルのものの番号を返す。
func (in *Inputs) recordingOthers(tuner *Tuner, o *Overtime) []int {
	others := []int{}
	for j, r := range in.Reservations {
		if r.Recording && r.Tuner == tuner.Index && r.channel() != o.reservation(tuner.Index).channel() {
			others = append(others, j)
		}
	}

	return others
}
