// Package assign は、予約をチューナーに割り当てる (設計書 4.5)。
//
// 割り当ては、予約の集合、チューナーの構成、現在時刻だけから決まる純粋な関数で、DB には依存しない。
// neko は、予約や EPG やチューナーの構成が変わるたびに、割り当てを毎回すべて計算し直す。
package assign

import (
	"cmp"
	"slices"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

// Reservation は、割り当てる予約。
type Reservation struct {
	ID uuid.UUID
	// ChannelType と Channel は、受信するチャンネル。同じチャンネルの予約どうしは 1 本のチューナーを共有する。
	ChannelType string
	Channel     string
	// Service は、相乗りの単位をサービスにするチューナーサーバー (EDCB) で、受信するサービスの ID。
	// 0 でなければ、同じチャンネルでも、同じサービスの予約どうしだけが 1 本のチューナーを共有する (#1536)。
	// EDCB の TS はサービスで絞られるので、同じチャンネルの別のサービスは別のチューナーになる (設計書 3.1)。
	Service int64
	// StartAt と EndAt は本編の時刻。本編は削らない。
	StartAt time.Time
	EndAt   time.Time
	// StartMargin と EndMargin は、本編の前後に足して録画する時間。隣の録画と重なるときは削る。
	StartMargin time.Duration
	EndMargin   time.Duration
	// Priority は予約の優先度。高い予約から順に割り当てる。
	Priority int
	// Recording は、録画がすでに始まっているかどうか。始まっている予約は、Tuner のチューナーから動かさない。
	Recording bool
	// Tuner は、録画が始まっている予約が使っているチューナー。始まっていなければ無視する。
	Tuner int
	// PlannedEnd は、録画が始まっている予約の、前の計算で録画する予定だった終わり。始まっていないか、ゼロ値なら無視する。
	// 本編の終わりより前 (一部のみ) なら、それより後ろは、自身の優先度の順番が来るまで譲れない区間にしない (#2300)。
	PlannedEnd time.Time
	// HeldSince は、録画が始まった後に番組が繰り下がった予約の、録画がチューナーを使い始めた時刻 (#3306)。繰り下がっていなければゼロ値。
	// ゼロ値でなければ、新しい開始を待つ間も、Tuner のチューナーを使っているものとする。
	HeldSince time.Time
	// CutOff は、番組が延長の上限より後ろへ動いたか延びた予約で、EndAt を上限までにしたかどうか (#3317)。
	// 番組の終わりまでは録れないので、本編を削られていなくても、一部のみにする。
	CutOff bool
}

func (r *Reservation) channel() channelKey {
	return channelKey{channelType: r.ChannelType, channel: r.Channel, service: r.Service}
}

func (r *Reservation) fullStart() time.Time { return r.StartAt.Add(-r.StartMargin) }
func (r *Reservation) fullEnd() time.Time   { return r.EndAt.Add(r.EndMargin) }

// partiallyRecording は、録画が始まった予約が、前の計算で本編の途中までを録る予定だったか (一部のみ) を返す (#2300)。
func (r *Reservation) partiallyRecording() bool {
	return r.Recording && r.PlannedEnd.After(r.StartAt) && r.PlannedEnd.Before(r.EndAt)
}

// Tuner は、割り当てに使えるチューナー。
type Tuner struct {
	Index int
	// Types は、受信できるチャンネル種別。
	Types []string
	// Blocks は、Kotatsu の外の予約 (EDCB の予約) がこのチューナーを使う時間帯 (#1536)。
	// この時間帯は、どの予約にも譲らない。録画が始まった予約も、この時間帯にかかる分は削る。
	Blocks []Block
	// Overtimes は、番組が延長し、録画の予定の終わりを過ぎてもこのチューナーを使っている録画 (#3305)。
	// 割り当ての対象の予約ではないので、結果には含めない。使っている間は、どの予約にも譲らない。
	Overtimes []*Overtime
}

// Overtime は、番組が延長し、予定の終わりを過ぎてもチューナーを使っている録画 (#3305)。
type Overtime struct {
	ReservationID uuid.UUID
	ChannelType   string
	Channel       string
	// Service は、Reservation.Service と同じ。
	Service int64
	// Start は録画の予定の終わり、End は延長で決まっている終わり。
	Start, End time.Time
}

// Block は、チューナーを Kotatsu の外の予約がふさぐ時間帯。
type Block struct {
	Start, End time.Time
}

// Assignment は、予約 1 件の割り当ての結果。
type Assignment struct {
	ReservationID uuid.UUID
	State         domain.AssignmentState
	// Tuner は、割り当てたチューナー。競合した予約では -1。
	Tuner int
	// PlannedStart と PlannedEnd は、隣の録画と重なるマージンを削った後の、録画する予定の時刻。
	// 競合した予約では、マージンを含めた元の時刻。
	PlannedStart time.Time
	PlannedEnd   time.Time
}

// NoTuner は、チューナーを割り当てられなかったことを表す Assignment.Tuner の値。
const NoTuner = -1

type channelKey struct {
	channelType string
	channel     string
	// service は、相乗りの単位がサービスのときのサービスの ID。チャンネルが単位なら 0。
	service int64
}

// blockChannelType は、Kotatsu の外の予約がふさぐ時間帯を、チューナーに置く予約として表すときのチャンネル種別。
// 実際のチャンネル種別と重ならず、どの予約ともチューナーを共有しない。
const blockChannelType = "\x00block"

// demand は、1 本のチューナーを共有する予約のまとまり。同じチャンネルで時間の重なる予約のうち、
// 録画が始まった予約はチューナーが同じものを、始まっていない予約は優先度が同じものをまとめる (#3307)。
type demand struct {
	channel      channelKey
	reservations []*Reservation
	end          time.Time
	// recording は、録画が始まった予約の需要かどうか。そうなら、tuner から動かさない。
	recording bool
	tuner     int
	// extension は、一部のみの予定で録り始めた予約を、チューナーに置いたもの。nil でなければ、この需要は、
	// その予約の優先度の順番で、前の予定の終わりから録画を延ばす手番で、新たにチューナーには置かない (#2300)。
	extension *placed
}

// key は、並べ替えのキーにする予約 (優先度が最も高く、開始が最も早く、ID が最も小さいもの)。
func (d *demand) key() *Reservation {
	return slices.MinFunc(d.reservations, compareReservations)
}

// compareDemands は、需要を置く順に並べる。録画が始まった需要を先に置き、ほかは並べ替えのキーにする予約の順にする。
func compareDemands(a, b *demand) int {
	if a.recording != b.recording {
		if a.recording {
			return -1
		}

		return 1
	}

	return compareReservations(a.key(), b.key())
}

// enqueue は、置く順に並べた需要の並び queue に、需要 d を順番どおりに差し込む。順番の同じ需要があれば、その後ろに差し込む。
func enqueue(queue []*demand, d *demand) []*demand {
	i, _ := slices.BinarySearchFunc(queue, d, func(e, target *demand) int {
		return cmp.Or(compareDemands(e, target), -1)
	})

	return slices.Insert(queue, i, d)
}

func compareReservations(a, b *Reservation) int {
	return cmp.Or(
		cmp.Compare(b.Priority, a.Priority),
		a.StartAt.Compare(b.StartAt),
		slices.Compare(a.ID[:], b.ID[:]),
	)
}

// placed は、チューナーに置いた予約。
type placed struct {
	reservation *Reservation
	// start と end は、録画する予定の時刻。マージンや本編を削ると縮む。
	start, end time.Time
	// coreStart と coreEnd は、他の予約に譲れない区間。本編を削ると、残した区間に縮む (#1718)。
	coreStart, coreEnd time.Time
	// rank は、置いた順。小さいほど優先度が高い。
	rank int
}

// seededRank は、どの需要 (0 から) よりも先に置いた時間帯の rank の最大。
const seededRank = -1

// newPlaced は、予約 r をチューナーに置いた placed を返す。
// 譲れない区間は、本編にする。録画が始まった予約は、すでに録った開始マージンを含めて、録画の始まりから本編の終わりまでにする。
// 終了マージンは、録画の前と同じく、後の録画に譲る。録画が始まったときに戻すと、後の録画の冒頭が欠ける (#520)。
// 一部のみの予定で録り始めた予約は、前の予定の終わりまでにする。その後ろは、優先度の高い予約に譲ったままにし、
// 自身の優先度の順番が来たら、空いているところまで延ばす (extend、#2300)。
func newPlaced(r *Reservation, rank int) *placed {
	p := &placed{reservation: r, start: r.fullStart(), end: r.fullEnd(), coreStart: r.StartAt, coreEnd: r.EndAt, rank: rank}
	if r.Recording {
		p.coreStart = r.fullStart()
	}
	if r.partiallyRecording() {
		p.coreEnd, p.end = r.PlannedEnd, r.PlannedEnd
	}

	return p
}

// hardStart と hardEnd は、他の予約に譲れない区間。本編を削った予約は、残した区間になり、破棄した側は他の予約が使える。
func (p *placed) hardStart() time.Time { return p.coreStart }
func (p *placed) hardEnd() time.Time   { return p.coreEnd }

// Assign は、予約をチューナーに割り当てる。同じ入力からは、常に同じ結果を返す。
//
//  1. 各予約を、マージンを含めた時間区間に展開し、同じチャンネルで重なる優先度の同じ予約を、1 本のチューナーを共有する需要にまとめる。
//     優先度の違う予約をまとめると、優先度の低い予約が、まとまった予約の優先度で、より優先度の高い予約に勝つからである (#3307)。
//  2. 需要を「優先度、開始時刻、予約 ID」の順に並べる。ただし、録画が始まった需要は、そのチューナーに先に置いて動かさない。
//     一部のみの予定で録り始めた予約は、前の予定の終わりまでを先に置き、その後ろは、自身の優先度の順番で、空いているところまで延ばす (#2300)。
//     録画が始まっていない予約は、録画が始まった予約とまとめず、自身の順番で置く。録画が始まった予約の手番で置くと、
//     録り始める前の予約が、優先度の高い予約からチューナーを取り返すからである (#2300)。
//  3. 先頭から順に、その種別を受信できるチューナーへ割り当てる。候補が複数あるときは、削られる録画時間が最も少ないチューナーを選ぶ。
//     削られる時間が同じなら、同じチャンネルで区間の重なる予約を置いたチューナーを選び、1 本のチューナーを共有する。
//     本編を削らずに済むチューナーがあればそれを選び、なければ本編の削られる時間が最も少ないものを選ぶ (一部のみ)。
//     どのチューナーでも、需要のすべての予約の本編をすべて削られるなら、競合とする。
//     需要の一部の予約だけが本編をすべて削られるなら、削られる予約と残りの予約をそれぞれまとめ直して、自身の順番で置き直す (#2299)。
//     削られる本編は、録画がひと続きの区間なので、本編の残る区間のうち最も長いものを除いた時間で見積もる (#1718)。
//  4. 同じチューナーで別のチャンネルの予約が隣り合い、マージンどうしが重なるときは、前の録画の終了マージンを先に削り、
//     次に後の録画の開始マージンを削る。マージンだけで重なるなら、本編は削らない。
//
// 録画が始まった後に番組が繰り下がった予約は、新しい開始を待つ時間帯も、どの需要よりも先に、録画しているチューナーに置く (#3306)。
//
// 番組が延長し、予定の終わりを過ぎた録画がチューナーを使う時間帯も、どの需要よりも先に置く (#3305)。
//
// 戻り値は、予約と同じ順に並べる。
func Assign(reservations []*Reservation, tuners []*Tuner) []*Assignment {
	// 候補のチューナーを番号の順に見て、渡された並び順で結果が変わらないようにする。
	tuners = slices.SortedFunc(slices.Values(tuners), func(a, b *Tuner) int { return cmp.Compare(a.Index, b.Index) })
	queue := group(reservations)
	slices.SortStableFunc(queue, compareDemands)

	byTuner := seedBlocks(tuners)
	seedOvertimes(tuners, byTuner)
	seedHolds(reservations, tuners, byTuner, queue)
	results := map[uuid.UUID]*Assignment{}
	for rank := 0; len(queue) > 0; rank++ {
		d := queue[0]
		queue = queue[1:]
		if d.extension != nil {
			extend(d.extension, byTuner[d.tuner])

			continue
		}
		tuner, lost, ok := choose(d, tuners, byTuner, queue)
		if !ok {
			for _, r := range d.reservations {
				results[r.ID] = conflictOf(r)
			}

			continue
		}
		if len(lost) > 0 {
			// 本編をすべて削られる予約と、残りの予約を分けて、それぞれ需要にまとめ直し、自身の順番で置き直す (#2299)。
			// 削られる予約は、ほかのチューナーで録れるかもしれず、残りの予約は、削られる予約の開始時刻の順番を引き継がないようにする。
			// どちらも元の需要より小さいので、いずれ置けるか、すべての予約の本編を削られて競合になる。
			rest := slices.DeleteFunc(slices.Clone(d.reservations), func(r *Reservation) bool { return slices.Contains(lost, r) })
			for _, next := range append(group(lost), group(rest)...) {
				queue = enqueue(queue, next)
			}

			continue
		}
		for _, r := range d.reservations {
			p := newPlaced(r, rank)
			byTuner[tuner] = append(byTuner[tuner], p)
			if r.partiallyRecording() {
				queue = enqueue(queue, &demand{
					channel: d.channel, reservations: []*Reservation{r}, end: r.fullEnd(), recording: false, tuner: tuner, extension: p,
				})
			}
		}
		// 置いたらすぐに本編を削り、次の需要を置くときに、破棄した側を空いているとみなせるようにする (#1718)。
		resolveCores(byTuner[tuner])
	}
	settle(byTuner, results)

	assignments := make([]*Assignment, 0, len(reservations))
	for _, r := range reservations {
		assignments = append(assignments, results[r.ID])
	}

	return assignments
}

// conflictOf は、予約 r を競合にした割り当ての結果を返す。予定の時刻は、マージンを含めた元の時刻にする。
func conflictOf(r *Reservation) *Assignment {
	return &Assignment{ReservationID: r.ID, State: domain.AssignmentStateConflict, Tuner: NoTuner, PlannedStart: r.fullStart(), PlannedEnd: r.fullEnd()}
}

// settle は、チューナーに置いた予約の区間を削り、割り当ての結果を results に書く。
func settle(byTuner map[int][]*placed, results map[uuid.UUID]*Assignment) {
	for tuner, list := range byTuner {
		trim(list)
		for _, p := range list {
			// Kotatsu の外の予約と、延長した録画と、繰り下がった番組を待つ時間帯は、予約の割り当てではない。
			if p.rank <= seededRank {
				continue
			}
			r := p.reservation
			state := domain.AssignmentStateOK
			switch {
			case !p.start.Before(p.end):
				// 先に置いた予約に、録画する時間をすべて取られた。
				results[r.ID] = conflictOf(r)

				continue
			case r.CutOff || p.start.After(r.StartAt) || p.end.Before(r.EndAt):
				state = domain.AssignmentStatePartial
			}
			results[r.ID] = &Assignment{ReservationID: r.ID, State: state, Tuner: tuner, PlannedStart: p.start, PlannedEnd: p.end}
		}
	}
}

// seedBlocks は、Kotatsu の外の予約がチューナーをふさぐ時間帯を、どの需要よりも先に置いた予約として、チューナーに置く (#1536)。
// 本編だけでマージンを持たないので、削られず、どの予約にも譲らない。ふさぐ時間帯はどれも同じチャンネルにして、
// 重なったり入れ子になったりしても、互いに削り合わせない (別のチャンネルどうしが本編とマージンを削り合う)。
func seedBlocks(tuners []*Tuner) map[int][]*placed {
	byTuner := map[int][]*placed{}
	for _, tuner := range tuners {
		for i, b := range tuner.Blocks {
			if !b.Start.Before(b.End) {
				continue
			}
			r := &Reservation{
				ID: uuid.Nil(), ChannelType: blockChannelType, Channel: "", Service: 0,
				StartAt: b.Start, EndAt: b.End, StartMargin: 0, EndMargin: 0, Priority: 0, Recording: false, Tuner: tuner.Index,
				PlannedEnd: time.Time{}, HeldSince: time.Time{}, CutOff: false,
			}
			// 録画が始まった需要 (rank 0 から) よりも先に置いたとみなす。
			byTuner[tuner.Index] = append(byTuner[tuner.Index], newPlaced(r, seededRank-i))
		}
	}

	return byTuner
}

// group は、同じチャンネルで時間の重なる予約を、需要にまとめる。まとめるのは、compareSharing で等しい予約だけにする。
func group(reservations []*Reservation) []*demand {
	sorted := slices.Clone(reservations)
	slices.SortFunc(sorted, func(a, b *Reservation) int {
		return cmp.Or(compareSharing(a, b), a.fullStart().Compare(b.fullStart()), slices.Compare(a.ID[:], b.ID[:]))
	})

	demands := []*demand{}
	var current *demand
	for _, r := range sorted {
		if current != nil && compareSharing(current.reservations[0], r) == 0 && r.fullStart().Before(current.end) {
			current.reservations = append(current.reservations, r)
			current.end = later(current.end, r.fullEnd())

			continue
		}
		current = &demand{channel: r.channel(), reservations: []*Reservation{r}, end: r.fullEnd(), recording: r.Recording, tuner: NoTuner, extension: nil}
		if r.Recording {
			current.tuner = r.Tuner
		}
		demands = append(demands, current)
	}

	return demands
}

// compareSharing は、時間が重なれば 1 つの需要にまとめる予約どうしを等しいとみなして、予約を並べる。
// 録画が始まった予約は、同じチャンネルを同じチューナーで録っているものをまとめる。別々のチューナーで始まった録画をまとめると、
// 片方の録画をもう片方のチューナーに動かしてしまう。始まっていない予約は、同じチャンネルで優先度の同じものをまとめる (#3307)。
func compareSharing(a, b *Reservation) int {
	if c := cmp.Or(
		cmp.Compare(a.ChannelType, b.ChannelType),
		cmp.Compare(a.Channel, b.Channel),
		cmp.Compare(a.Service, b.Service),
		compareBool(a.Recording, b.Recording),
	); c != 0 {
		return c
	}
	if a.Recording {
		return cmp.Compare(a.Tuner, b.Tuner)
	}

	return cmp.Compare(a.Priority, b.Priority)
}

// choose は、需要を置くチューナーと、そこで本編をすべて削られる予約を返す。置けるチューナーがなければ false を返す。
// queue は、まだ置いていない需要。
func choose(d *demand, tuners []*Tuner, byTuner map[int][]*placed, queue []*demand) (int, []*Reservation, bool) {
	if d.recording {
		return keepRecording(d, tuners, byTuner, queue), []*Reservation{}, true
	}

	type candidate struct {
		tuner            int
		coreCut, padding time.Duration
		lost             []*Reservation
		// apart は、同じチャンネルで区間の重なる予約を、そのチューナーに置いていないかどうか。
		// 削られる時間が同じなら、置いてあるチューナーを選び、1 本のチューナーを共有する。
		apart bool
	}
	var best *candidate
	for _, tuner := range tuners {
		if !slices.Contains(tuner.Types, d.channel.channelType) {
			continue
		}
		coreCut, padding, lost, ok := lossOn(d, byTuner[tuner.Index])
		if !ok {
			continue
		}
		c := &candidate{tuner: tuner.Index, coreCut: coreCut, padding: padding, lost: lost, apart: !sharing(d, byTuner[tuner.Index])}
		if best == nil || cmp.Or(
			cmp.Compare(c.coreCut, best.coreCut), cmp.Compare(c.padding, best.padding), compareBool(c.apart, best.apart), cmp.Compare(c.tuner, best.tuner),
		) < 0 {
			best = c
		}
	}
	if best == nil {
		return NoTuner, []*Reservation{}, false
	}

	return best.tuner, best.lost, true
}

// sharing は、需要と同じチャンネルで区間の重なる予約を、チューナーに置いてあるかを返す。
func sharing(d *demand, existing []*placed) bool {
	for _, p := range existing {
		if p.reservation.channel() != d.channel || !p.start.Before(p.end) {
			continue
		}
		for _, r := range d.reservations {
			if overlap(r.fullStart(), r.fullEnd(), p.start, p.end) > 0 {
				return true
			}
		}
	}

	return false
}

// compareBool は、false を true より前に並べる。
func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	default:
		return 1
	}
}

// keepRecording は、録画が始まった需要を置くチューナーを返す。ふつうは、録画しているチューナーから動かさない。
// ただし、Kotatsu の外の予約 (EDCB の予約) がそのチューナーをふさぎ、本編を削られるなら、本編を削られずに置ける別のチューナーへ移す (#1536)。
// EDCB では、NetworkTV がどのチューナーを使うかは EpgTimerSrv が選ぶので、割り当てたチューナーの番号は本数を見込むためのものである。
// ふさぐ時間帯は EDCB にしかないので、Mirakurun 互換のサーバーでは動かさない。
// 別の予約を録画しているチューナーには移さない。録画が始まった需要は順に置くので、まだ置いていない需要 (queue) の録画も見る (#2991)。
func keepRecording(d *demand, tuners []*Tuner, byTuner map[int][]*placed, queue []*demand) int {
	current := slices.IndexFunc(tuners, func(t *Tuner) bool { return t.Index == d.tuner })
	if current < 0 || !blocks(tuners[current], d) {
		return d.tuner
	}
	if !occupied(d.tuner, d, byTuner, queue) {
		return d.tuner
	}
	for _, tuner := range tuners {
		if tuner.Index == d.tuner || !slices.Contains(tuner.Types, d.channel.channelType) {
			continue
		}
		if !occupied(tuner.Index, d, byTuner, queue) {
			return tuner.Index
		}
	}

	return d.tuner
}

// occupied は、録画が始まった需要 d の、録画の始まりから本編の終わりまでが、チューナー tuner を使う別のチャンネルの予約の
// 譲れない区間と重なるかを返す。置いてある予約 (byTuner) と、まだ置いていない需要 (queue) のうち録画が始まった予約を見る。
func occupied(tuner int, d *demand, byTuner map[int][]*placed, queue []*demand) bool {
	others := slices.Clone(byTuner[tuner])
	for _, other := range queue {
		if !other.recording || other.tuner != tuner {
			continue
		}
		for _, r := range other.reservations {
			others = append(others, newPlaced(r, 0))
		}
	}

	return slices.ContainsFunc(others, func(p *placed) bool {
		return p.reservation.channel() != d.channel && slices.ContainsFunc(d.reservations, func(r *Reservation) bool {
			return overlap(r.fullStart(), r.EndAt, p.hardStart(), p.hardEnd()) > 0
		})
	})
}

// blocks は、Kotatsu の外の予約がチューナーをふさぐ時間帯が、需要の予約の区間 (マージン込み) と重なるかを返す。
func blocks(tuner *Tuner, d *demand) bool {
	for _, b := range tuner.Blocks {
		for _, r := range d.reservations {
			if overlap(r.fullStart(), r.fullEnd(), b.Start, b.End) > 0 {
				return true
			}
		}
	}

	return false
}

// lossOn は、需要をチューナーに置いたときに削られる本編の時間とマージンの時間と、本編をすべて削られる予約を返す。
// 先に置いた予約は優先度が同じか高いので、本編が重なれば、この需要の本編を削る。
// 本編をすべて削られる予約は、その本編のすべてを削られる時間に数える。すべての予約の本編がすべて削られるなら、置けないので false を返す。
func lossOn(d *demand, existing []*placed) (time.Duration, time.Duration, []*Reservation, bool) {
	// 別のチャンネルの予約が譲れない区間の和。同じ時間に同じチャンネルの予約がいくつあっても、二重には数えない。
	others := []*placed{}
	for _, p := range existing {
		// 同じチャンネルは、チューナーを共有するので削らない。
		if p.reservation.channel() != d.channel {
			others = append(others, p)
		}
	}
	hard := union(others)

	var coreCut, padding time.Duration
	lost := []*Reservation{}
	for _, r := range d.reservations {
		// 録画は 1 本のひと続きの区間なので、本編の残る区間のうち最も長いものだけを録る (resolveCores と同じ)。
		kept, ok := longestGap(r.StartAt, r.EndAt, hard)
		if !ok {
			lost = append(lost, r)
			coreCut += r.EndAt.Sub(r.StartAt)

			continue
		}
		coreCut += r.EndAt.Sub(r.StartAt) - kept.end.Sub(kept.start)
		for _, p := range others {
			padding += marginLoss(r, p)
		}
	}

	return coreCut, padding, lost, len(lost) < len(d.reservations)
}

// extend は、一部のみの予定で録り始めた予約 p の録画を、前の予定の終わりから、別のチャンネルの予約が譲れない区間に当たるまで延ばす (#2300)。
// 自身の優先度の順番で延ばすので、先に置いた優先度の高い予約の区間は奪わず、延ばした区間は、後から置く優先度の低い予約に譲らない。
// 本編の終わりまで延ばせたら、終了マージンも戻す。
func extend(p *placed, list []*placed) {
	if !p.start.Before(p.end) {
		return
	}
	others := []*placed{}
	for _, o := range list {
		if o.reservation.channel() != p.reservation.channel() {
			others = append(others, o)
		}
	}
	r := p.reservation
	kept, ok := gapFrom(p.coreEnd, r.EndAt, union(others))
	if !ok || !kept.end.After(p.coreEnd) {
		return
	}
	p.coreEnd, p.end = kept.end, kept.end
	if kept.end.Equal(r.EndAt) {
		p.end = r.fullEnd()
	}
}

type span struct {
	start, end time.Time
}

// union は、予約が譲れない区間を、重なりをまとめた区間の並びにする。
func union(list []*placed) []span {
	spans := make([]span, 0, len(list))
	for _, p := range list {
		// 本編をすべて削られた予約は、何もふさがない。
		if p.hardStart().Before(p.hardEnd()) {
			spans = append(spans, span{start: p.hardStart(), end: p.hardEnd()})
		}
	}
	slices.SortFunc(spans, func(a, b span) int { return a.start.Compare(b.start) })

	merged := make([]span, 0, len(spans))
	for _, s := range spans {
		if n := len(merged); n > 0 && !s.start.After(merged[n-1].end) {
			merged[n-1].end = later(merged[n-1].end, s.end)

			continue
		}
		merged = append(merged, s)
	}

	return merged
}

// longestGap は、区間 [start, end) から、重なりをまとめて並べた区間の並び spans を除いて残る区間のうち、最も長いものを返す。
// 同じ長さなら前のものを返す。何も残らなければ false を返す。
func longestGap(start, end time.Time, spans []span) (span, bool) {
	var best span
	found := false
	consider := func(s span) {
		if s.start.Before(s.end) && (!found || s.end.Sub(s.start) > best.end.Sub(best.start)) {
			best, found = s, true
		}
	}
	cursor := start
	for _, s := range spans {
		if !s.end.After(cursor) {
			continue
		}
		if !s.start.Before(end) {
			break
		}
		consider(span{start: cursor, end: earlier(s.start, end)})
		cursor = later(cursor, s.end)
	}
	consider(span{start: cursor, end: end})

	return best, found
}

// overlap は、2 つの区間の重なる長さを返す。
func overlap(aStart, aEnd, bStart, bEnd time.Time) time.Duration {
	return max(0, earlier(aEnd, bEnd).Sub(later(aStart, bStart)))
}

// marginLoss は、予約 r と、先に置いた予約 p のマージンが重なるとき、r のマージンから削られる時間を返す。
// 前の録画の終了マージンを先に削り、足りなければ後の録画の開始マージンを削る。
func marginLoss(r *Reservation, p *placed) time.Duration {
	if r.StartAt.Before(p.reservation.StartAt) {
		// r が前。r の終了マージンを先に削る。
		return min(max(0, r.fullEnd().Sub(p.start)), r.EndMargin)
	}
	// r が後。前の p の終了マージンを先に削り、残りを r の開始マージンから削る。
	// 録画が始まった予約も、終了マージンは譲る (#520)。
	pTrimmable := max(0, p.end.Sub(later(p.reservation.EndAt, r.fullStart())))

	return min(max(0, p.end.Sub(r.fullStart())-pTrimmable), r.StartMargin)
}

// trim は、同じチューナーに置いた別のチャンネルの予約の区間が重ならないように削る。録画が始まった予約は、終了マージンだけを削る (#520)。
//
//  1. 本編どうしが重なるときは、後から置いた方 (優先度の低い方) の録画する時間を、相手の本編の手前か後ろまで削る。
//  2. マージンが重なるときは、前の録画の終了マージンを先に削り、次に後の録画の開始マージンを削る。
func trim(list []*placed) {
	slices.SortFunc(list, func(a, b *placed) int {
		return cmp.Or(a.reservation.StartAt.Compare(b.reservation.StartAt), slices.Compare(a.reservation.ID[:], b.reservation.ID[:]))
	})
	resolveCores(list)
	trimMargins(list)
}

// conflicting は、同じチューナーに置いた別のチャンネルの予約の、録画する時間が重なるかどうかを返す。
// 録画する時間がなくなった予約は、競合になるので数えない。
func conflicting(a, b *placed) bool {
	return a.reservation.channel() != b.reservation.channel() &&
		a.start.Before(a.end) && b.start.Before(b.end) &&
		a.start.Before(b.end) && b.start.Before(a.end)
}

// resolveCores は、本編どうしが重なる予約のうち、後から置いた方の録画する時間を、相手の本編と重ならない区間まで削る。
// 録画は 1 本のひと続きの区間なので、本編の残る区間のうち最も長いものを残す。同じ長さなら前を残す (#1718)。
// 録画が始まった予約は、始まりを動かせないので、録画の始まりから続く区間を残す。
// 本編はマージンより優先するので、残った本編に重なる相手のマージンも削る。
func resolveCores(list []*placed) {
	// 置いた順に、勝った予約の区間を確認してから、負けた予約を削る。録画が始まった需要は先に置いてあるので、常に勝つ。
	order := slices.Clone(list)
	slices.SortStableFunc(order, func(a, b *placed) int { return cmp.Compare(a.rank, b.rank) })
	for i, l := range order {
		winners := []*placed{}
		for _, w := range order[:i] {
			if overlap(l.hardStart(), l.hardEnd(), w.hardStart(), w.hardEnd()) > 0 && w.start.Before(w.end) && w.hardStart().Before(w.hardEnd()) &&
				w.reservation.channel() != l.reservation.channel() {
				winners = append(winners, w)
			}
		}
		if len(winners) == 0 {
			continue
		}
		spans := union(winners)
		var kept span
		var ok bool
		if l.reservation.Recording {
			kept, ok = gapFrom(l.hardStart(), l.hardEnd(), spans)
		} else {
			kept, ok = longestGap(l.hardStart(), l.hardEnd(), spans)
		}
		if !ok {
			// 本編がすべて削られた。録画する時間をなくし、競合にする。
			l.end = l.start
			l.coreEnd = l.coreStart

			continue
		}
		if kept.start.After(l.hardStart()) {
			l.start = later(l.start, kept.start)
		}
		if kept.end.Before(l.hardEnd()) {
			l.end = earlier(l.end, kept.end)
		}
		l.coreStart, l.coreEnd = kept.start, kept.end
		for _, w := range winners {
			if !w.hardEnd().After(kept.start) {
				// 録画が始まった予約も、終了マージンは、残った相手の本編に譲る (#520)。
				w.end = earlier(w.end, later(l.start, w.hardEnd()))
			} else if !w.hardStart().Before(kept.end) && !w.reservation.Recording {
				w.start = later(w.start, earlier(l.end, w.hardStart()))
			}
		}
	}
}

// gapFrom は、区間 [start, end) の始まりから、spans に重なるまでの区間を返す。始まりが spans に重なれば false を返す。
func gapFrom(start, end time.Time, spans []span) (span, bool) {
	for _, s := range spans {
		if !s.end.After(start) {
			continue
		}
		if !s.start.After(start) {
			return span{start: start, end: start}, false
		}

		return span{start: start, end: earlier(s.start, end)}, true
	}

	return span{start: start, end: end}, true
}

// trimMargins は、マージンが重なる予約の、前の録画の終了マージンを先に削り、次に後の録画の開始マージンを削る。
func trimMargins(list []*placed) {
	// 前と後は、本編の順で決める。本編を削った予約は本編の始まりが後ろにずれるので、削った後の本編の始まりで並べ直す。
	coreStart := func(p *placed) time.Time { return later(p.reservation.StartAt, p.start) }
	slices.SortFunc(list, func(a, b *placed) int {
		return cmp.Or(coreStart(a).Compare(coreStart(b)), slices.Compare(a.reservation.ID[:], b.reservation.ID[:]))
	})
	for i, a := range list {
		for _, b := range list[i+1:] {
			if !conflicting(a, b) {
				continue
			}
			// 録画が始まった予約も、終了マージンは削る (#520)。
			a.end = later(earlier(a.reservation.EndAt, a.end), b.start)
			if b.start.Before(a.end) && !b.reservation.Recording {
				b.start = earlier(later(b.reservation.StartAt, b.start), a.end)
			}
		}
	}
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}

	return b
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}

	return b
}
