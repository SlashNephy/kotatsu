package assign

import (
	"slices"
	"time"
)

// waiting は、録画が始まった後に番組が繰り下がり、録画がチューナーを使ったまま新しい開始を待っている予約かどうかを返す (#3306)。
func (r *Reservation) waiting() bool {
	return r.Recording && !r.HeldSince.IsZero() && r.HeldSince.Before(r.fullStart())
}

// hold は、待っている録画がチューナーを使う時間帯 (使い始めてから、録画する予定の始まりまで) を、同じチャンネルの録画中の予約として返す。
func (r *Reservation) hold() *Reservation {
	return &Reservation{
		ID: r.ID, ChannelType: r.ChannelType, Channel: r.Channel, Service: r.Service,
		StartAt: r.HeldSince, EndAt: r.fullStart(), StartMargin: 0, EndMargin: 0,
		Priority: r.Priority, Recording: true, Tuner: r.Tuner, PlannedEnd: time.Time{}, HeldSince: time.Time{},
	}
}

// seedHolds は、待っている録画がチューナーを使う時間帯を、どの需要よりも先に置いた予約として、チューナーに置く (#3306)。
// 番組そのものの区間とは分けて置く。1 つの区間にすると、待つ間に EDCB の予約がチューナーをふさぐときに、録画する予定の終わりが
// 番組の開始より前まで削られ、mikan が番組の前に録画を終えてしまう。
// queue は、まだ置いていない需要。
func seedHolds(reservations []*Reservation, tuners []*Tuner, byTuner map[int][]*placed, queue []*demand) {
	holds := []*Reservation{}
	for _, r := range reservations {
		if r.waiting() {
			holds = append(holds, r.hold())
		}
	}
	// 渡された並び順で結果が変わらないようにする。
	slices.SortFunc(holds, compareReservations)
	for _, hold := range holds {
		d := &demand{channel: hold.channel(), reservations: []*Reservation{hold}, end: hold.EndAt, recording: true, tuner: hold.Tuner, extension: nil}
		tuner := keepRecording(d, tuners, byTuner, queue)
		// 移せるチューナーがなければ、EDCB の予約がふさぐ時間帯だけを空ける。その後は、待っている録画がつなぎ直す。
		others := slices.DeleteFunc(slices.Clone(byTuner[tuner]), func(p *placed) bool { return p.reservation.channel() == hold.channel() })
		for _, s := range gaps(hold.StartAt, hold.EndAt, union(others)) {
			piece := *hold
			piece.StartAt, piece.EndAt = s.start, s.end
			byTuner[tuner] = append(byTuner[tuner], newPlaced(&piece, seededRank))
		}
	}
}

// gaps は、区間 [start, end) から、重なりをまとめて並べた区間の並び spans を除いて残る区間を、前から順に返す。
func gaps(start, end time.Time, spans []span) []span {
	rest := []span{}
	for start.Before(end) {
		kept, ok := gapFrom(start, end, spans)
		if ok {
			rest = append(rest, kept)
		}
		next := slices.IndexFunc(spans, func(s span) bool { return s.end.After(kept.end) })
		if next < 0 || !spans[next].start.Before(end) {
			break
		}
		start = spans[next].end
	}

	return rest
}
