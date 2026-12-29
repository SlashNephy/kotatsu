package ts

import (
	"slices"
	"sort"
	"time"
)

const (
	// maxVideoDisorder は、映像の PES の PTS が飛んだとみなさない差の上限 (ティック)。PES は表示の順に並ばないので、PTS は少し戻る。
	// 並べ替えは I フレームの間隔 (0.5 秒ほど) に収まるので、それより長くとる。
	maxVideoDisorder = PTSClock
	// stableVideoPES は、飛んだ先の PTS を壊れたものとみなさなくなるまでに、続く映像の PES の数。
	// 受信の乱れで壊れた PTS は、いくつか続いても値がそろわないので、途切れて飛んだ PTS と見分けられる。
	stableVideoPES = 10
	// maxTOTJitter は、PTS が続く並びの中で、TOT の時刻と PTS の対応がばらつく幅の上限。
	// TOT の時刻は秒単位で切り捨てられ、直前の映像の PTS も並べ替えで前後するので、合わせて 1 秒と少しずれうる。
	maxTOTJitter = 2 * time.Second
	// maxPTSDistance は、同じ頃に届いた映像とほかの PES の PTS の差の上限 (ティック)。これより離れた PTS は、映像と違う時計のものとみなす。
	// 映像と字幕の PTS の差は 1 秒に満たず、映像の PTS は 1 秒ごとに保持するので、それより長くとる。
	maxPTSDistance = 5 * PTSClock
)

// Timeline は、TS の中の位置を、放送の時刻 (TDT と TOT) を使って、最初の I フレームからの時間に変換する。
// 途切れた録画をつないだファイル (設計書 5.4) では、途切れた間に放送局の PTS が別の値に変わることがあり、PTS の差では時間が分からない。
//
// 映像の PES を、PTS が続く並びに分け、並びごとに、最初の PES の放送の時刻を求める。ほかの並びには頼らないので、
// 1 つの並びの時刻を求められなくても、ほかの並びはずれない。
type Timeline struct {
	runs []*videoRun
}

// videoRun は、PTS が続く映像の PES の並び。
type videoRun struct {
	// last は、最後の PES。count は PES の数。
	last  videoMark
	count int
	// closed は、最後の PES の後に映像のパケットが欠けたので、この並びに PES を足さないこと。
	closed bool
	// marks は、最初の PES と、そこから 1 秒ごとの PES。
	marks []videoMark
	// clocks は、前後の映像の PES がどちらもこの並びに入った、放送の時刻。pending は、次の映像の PES を待っているもの。なければ nil。
	clocks  []videoClock
	pending *videoClock
	// startedAt は、最初の PES の放送の時刻。求められなければゼロ値。
	startedAt time.Time
}

// videoMark は、映像の PES の位置。packet は TS の先頭から数えたパケットの番号、ticks は並びの最初の PES からのティックの数。
type videoMark struct {
	packet, pts, ticks int64
}

// videoClock は、放送の時刻 at と、その直前の映像の PES の ticks。
type videoClock struct {
	at    time.Time
	ticks int64
}

// startedAt は、並びの最初の PES の放送の時刻を返す。
func (c *videoClock) startedAt() time.Time {
	return c.at.Add(-ticksToDuration(c.ticks))
}

// ptsDistance は、2 つの PTS の差の大きさを返す。
func ptsDistance(a, b int64) int64 {
	d := PTSDiff(a, b)

	return max(d, -d)
}

// ticksToDuration は、ティックの数を時間に変換する。28 時間を超えると、掛けてから割る計算ではあふれるので、秒と端数に分ける。
func ticksToDuration(ticks int64) time.Duration {
	return time.Duration(ticks/PTSClock)*time.Second + time.Duration(ticks%PTSClock)*time.Second/PTSClock
}

func newVideoRun(packet, pts int64) *videoRun {
	first := videoMark{packet: packet, pts: pts, ticks: 0}

	return &videoRun{last: first, count: 1, closed: false, marks: []videoMark{first}, clocks: []videoClock{}, pending: nil, startedAt: time.Time{}}
}

// Elapsed は、packet 番目のパケットから始まる、PTS が pts の PES の、最初の I フレームからの時間を返す。
// PTS が最初の I フレームから続いていれば、PTS の差と同じになる。途中で変わっていれば、放送の時刻の差で求める。
// 放送の時刻を読めないか、pts が同じ頃の映像の PTS から離れていれば、false を返す。
func (t *Timeline) Elapsed(packet, pts int64) (time.Duration, bool) {
	if len(t.runs) == 0 {
		return 0, false
	}
	first, run := t.runs[0], t.runAt(packet)
	if run == nil || first.startedAt.IsZero() || run.startedAt.IsZero() {
		return 0, false
	}
	mark := run.markBefore(packet)
	if ptsDistance(mark.pts, pts) > maxPTSDistance {
		return 0, false
	}

	return run.startedAt.Sub(first.startedAt) + ticksToDuration(mark.ticks+PTSDiff(mark.pts, pts)), true
}

// begin は、最初の I フレームから数え始める。packet は I フレームのパケットの番号、pts はその PTS。
func (t *Timeline) begin(packet, pts int64) {
	t.runs = append(t.runs, newVideoRun(packet, pts))
}

// interrupt は、映像のパケットが欠けたことを記録し、次の映像の PES から新しい並びを始めさせる。
// 途切れた間に変わった PTS が、偶然続いて見えることがあるため。
func (t *Timeline) interrupt() {
	// 最後の並びは、PTS が壊れていただけとみなして破棄することがあるので、その前の並びも終わらせる。
	for _, run := range t.runs[max(len(t.runs)-2, 0):] {
		run.closed = true
	}
}

// addVideo は、映像の PES を並びに足す。PTS が飛んだら、新しい並びを始める。stableVideoPES 個続かなかった並びは、
// PTS が壊れていただけとみなして破棄し、元の並びに戻っていれば、その続きにする。
func (t *Timeline) addVideo(packet, pts int64) {
	n := len(t.runs)
	if n == 0 {
		return
	}
	unstable := n > 1 && t.runs[n-1].count < stableVideoPES
	switch {
	case unstable && t.runs[n-2].continues(pts):
		t.runs = t.runs[:n-1]
		t.runs[n-2].add(packet, pts)
	case t.runs[n-1].continues(pts):
		t.runs[n-1].add(packet, pts)
	case unstable:
		t.runs[n-1] = newVideoRun(packet, pts)
	default:
		t.runs = append(t.runs, newVideoRun(packet, pts))
	}
}

// addClock は、放送の時刻 at が届いたことを、最後の並びに記録する。
// つなぎ目の直後に届いた時刻を前の並びのものとしないよう、次の映像の PES が同じ並びに入るまでは使わない。
func (t *Timeline) addClock(at time.Time) {
	if n := len(t.runs); n > 0 {
		run := t.runs[n-1]
		run.pending = &videoClock{at: at, ticks: run.last.ticks}
	}
}

// resolve は、並びごとに、最初の PES の放送の時刻を求める。
func (t *Timeline) resolve() {
	for _, run := range t.runs {
		run.resolve()
	}
}

// runAt は、packet 番目のパケットから始まる PES が属する並びを返す。並びの間に届いた PES は、どちらのものか分からないので nil を返す。
func (t *Timeline) runAt(packet int64) *videoRun {
	next := sort.Search(len(t.runs), func(i int) bool { return t.runs[i].marks[0].packet > packet })
	switch {
	case next == 0:
		return t.runs[0]
	case next < len(t.runs) && packet > t.runs[next-1].last.packet:
		return nil
	default:
		return t.runs[next-1]
	}
}

// continues は、PTS が pts の PES が、並びの続きかどうかを返す。
func (r *videoRun) continues(pts int64) bool {
	return !r.closed && ptsDistance(r.last.pts, pts) <= maxVideoDisorder
}

func (r *videoRun) add(packet, pts int64) {
	r.last = videoMark{packet: packet, pts: pts, ticks: r.last.ticks + PTSDiff(r.last.pts, pts)}
	r.count++
	if r.last.ticks-r.marks[len(r.marks)-1].ticks >= PTSClock {
		r.marks = append(r.marks, r.last)
	}
	if r.pending != nil {
		r.clocks = append(r.clocks, *r.pending)
		r.pending = nil
	}
}

// markBefore は、marks のうち、packet 番目のパケットの直前のものを返す。なければ、最初のものを返す。
func (r *videoRun) markBefore(packet int64) videoMark {
	next := sort.Search(len(r.marks), func(i int) bool { return r.marks[i].packet > packet })

	return r.marks[max(next-1, 0)]
}

// resolve は、並びの放送の時刻の中央値から、最初の PES の放送の時刻を求める。
// 壊れた時刻で誤らないよう、中央値に合う時刻がほかになければ求めない。合わない時刻は、前後が合う 1 つだけなら、壊れた時刻として無視する。
// 2 つ以上あるか、最初か最後の時刻が合わなければ、PTS が偶然続いて見える所で途切れたか、時計が動いたかもしれないので、やはり求めない。
func (r *videoRun) resolve() {
	r.startedAt = time.Time{}
	n := len(r.clocks)
	if n == 0 {
		return
	}
	starts := make([]time.Time, 0, n)
	for i := range r.clocks {
		starts = append(starts, r.clocks[i].startedAt())
	}
	median := slices.SortedFunc(slices.Values(starts), time.Time.Compare)[n/2]
	agrees := func(start time.Time) bool { return start.Sub(median).Abs() <= maxTOTJitter }
	disagreed := 0
	for _, start := range starts {
		if !agrees(start) {
			disagreed++
		}
	}
	if n-disagreed >= 2 && disagreed < 2 && agrees(starts[0]) && agrees(starts[n-1]) {
		r.startedAt = median
	}
}
