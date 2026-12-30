package stream

import (
	"context"
	"slices"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// segment は、録画のセグメントと、そのインデックス。
type segment struct {
	id uuid.UUID
	// poolID と path は、セグメントのファイルの、プール ID とプール内の相対パス。
	poolID string
	path   string
	// startedAt は、セグメントの始まり。
	startedAt time.Time
	// endedAt は、セグメントを書き終えた時刻。書いている途中なら nil。
	endedAt *time.Time
	// open は、セグメントを書いている途中かどうか。
	open bool
	// continues は、前のセグメントと同じストリームを、区切りだけ替えて書き続けたものかどうか。タイムシフトのチャンクは、
	// 一定の長さごとに TS パケットの区切りで替わるので、前のセグメントの最後の GOP の続きから始まる。バイトをそのままつなぐと続く。
	continues bool
	// continued は、次のセグメントが、このセグメントの続き (continues) かどうか。続きがなければ、終わりで途中で切れた PES を流さない。
	continued bool
	// index は、セグメントのインデックス。インデックスがなければ空で、そのセグメントには始まりからしか入れない。
	index []ts.IndexEntry
	// opener は、プールの外のファイル (ライブラリのファイル。#1734) を開く。nil なら、poolID と path でプールから開く。
	opener func(ctx context.Context) (File, error)
	// size は、書き終えたセグメントの、DB に記録した大きさ。0 以下なら分からない。セグメントをつないで、最初のセグメントの名前の
	// ファイルが、つないだ大きなファイルに置き換わっても、元のセグメントの範囲だけを流すのに使う (#2398)。
	size int64
}

// piece は、セグメントのうち、配信するバイトの範囲。
type piece struct {
	segment *segment
	// from は、配信を始めるバイトの位置。
	from int64
	// to は、配信を終えるバイトの位置 (含まない)。-1 なら、ファイルの終わりまで配信する。
	to int64
}

// plan は、始まりの順に並べた segments を、録画の始まりから start の位置から配信する範囲の並びにする。
//
// 引き継ぎで重なった区間は、後のセグメントで配信する (設計書 5.4)。
// 後のセグメントの最初の I フレームの PTS を P とすると、前のセグメントは、PTS が P 以上の最初の I フレームの手前で切り、
// 後のセグメントは、最初の I フレームから配信する。前のセグメントに P 以上の I フレームがなければ、前のセグメントは終わりまで配信する。
//
// start は、最も近い手前の I フレームに丸める。時間は、途切れた区間を含めない再生の時間 (walk) で表す。
// start より手前に I フレームがなければ、最初の I フレームから配信する。
func plan(segments []*segment, start time.Duration) ([]*piece, time.Duration) {
	pieces := trim(segments)
	if len(pieces) == 0 {
		return pieces, 0
	}
	first, from, at := seek(pieces, start)
	pieces = pieces[first:]
	pieces[0].from = from

	return pieces, at
}

// keyframes は、trim した範囲の I フレームの、録画の始まりからの再生の時間 (walk) を、順に返す。インデックスのないセグメントは、その始まりだけを含める。
func keyframes(segments []*segment) []time.Duration {
	times := []time.Duration{}
	walk(trim(segments), func(_ int, _ int64, at time.Duration, _ int64) {
		times = append(times, at)
	})

	return times
}

// Keyframe は、流す I フレームの、録画の始まりからの再生の時間と、PTS。
type Keyframe struct {
	At time.Duration
	// PTS は、放送局が付けた PTS (90 kHz)。インデックスのないセグメントの始まりでは、分からないので -1。
	PTS int64
}

// keyframePoints は、keyframes と同じ I フレームの、再生の時間と PTS を、順に返す。
func keyframePoints(segments []*segment) []Keyframe {
	points := []Keyframe{}
	walk(trim(segments), func(_ int, _ int64, at time.Duration, pts int64) {
		points = append(points, Keyframe{At: at, PTS: pts})
	})

	return points
}

// trim は、セグメントごとに配信する範囲を決め、引き継ぎで重なった区間を切り詰める。
// 前のセグメントの続き (continues) は、重なりがないので、切り詰めずに始まりから配信する。
func trim(segments []*segment) []*piece {
	pieces := make([]*piece, 0, len(segments))
	for i, seg := range segments {
		p := &piece{segment: seg, from: 0, to: -1}
		if i > 0 && !seg.continues && len(seg.index) > 0 && len(segments[i-1].index) > 0 {
			prev := pieces[i-1]
			first := seg.index[0]
			if offset, ok := overlap(prev, seg); ok {
				prev.to = offset
			}
			p.from = first.Offset
		}
		pieces = append(pieces, p)
	}

	return pieces
}

// maxClockSkew は、セグメントを書いた mikan どうしの時計のずれとして見込む上限。
const maxClockSkew = time.Minute

// maxHandoverOverlap は、録画の引き継ぎで重なる長さの上限。引き継ぎを待つ時間の既定 (設計書 5.4) に合わせる。
const maxHandoverOverlap = 20 * time.Second

// overlap は、prev のうち next と重なる区間の始まりの、バイトの位置を返す。重なりがなければ false を返す。
func overlap(prev *piece, next *segment) (int64, bool) {
	if !mayOverlap(prev.segment, next) {
		return 0, false
	}
	first := next.index[0].PTS
	index := prev.segment.index
	offset, found := int64(0), false
	for _, entry := range slices.Backward(index) {
		if entry.Offset < prev.from || ts.PTSDiff(first, entry.PTS) < 0 {
			break
		}
		offset, found = entry.Offset, true
	}

	return offset, found
}

// mayOverlap は、next の始まりが prev の終わりと重なりうるかどうかを、PTS とセグメントの時刻から返す。どちらにもインデックスがあるものとする。
// PTS は約 26.5 時間で一周するので、半周を超えて離れると前後が逆に見える。途切れた間に放送局の PTS が戻ることもある。
// そこで、重なりは prev の終わりから数え、セグメントの時刻から求めた長さに時計のずれを足したものより長ければ、重なっていないとみなす。
// 時計が戻るなどして、時刻では離れて見えることもあるので、maxHandoverOverlap までの重なりは、時刻が離れていても切り詰める。
// prev の終わりの時刻が分からなければ、重なりうるとみなす。
func mayOverlap(prev, next *segment) bool {
	if prev.endedAt == nil {
		return true
	}
	length := time.Duration(ts.PTSDiff(next.index[0].PTS, prev.index[len(prev.index)-1].PTS)) * time.Second / ts.PTSClock

	return length <= max(prev.endedAt.Sub(next.startedAt)+maxClockSkew, maxHandoverOverlap)
}

// seek は、再生の時間で start の位置に最も近い手前の I フレームを探し、その範囲の添え字と、バイト位置と、時間を返す。
// 配信しない範囲 (切り詰めた区間) の I フレームは使わない。インデックスのないセグメントには、始まりからしか入れない。
// start より手前に I フレームがなければ、最初の I フレームを返す。タイムシフトのチャンクは GOP の途中から始まることがあるので、
// ファイルの先頭から流すと、最初の I フレームまでを復号できない。
func seek(pieces []*piece, start time.Duration) (int, int64, time.Duration) {
	best, bestOffset := 0, pieces[0].from
	var bestAt time.Duration
	first := true
	walk(pieces, func(i int, offset int64, at time.Duration, _ int64) {
		// 時間は増えていくので、start までのうち最後のものが、最も近い手前の I フレーム。
		if first || at <= start {
			best, bestOffset, bestAt = i, offset, at
			first = false
		}
	})

	return best, bestOffset, bestAt
}

// chainedInterval は、PTS が prev の I フレームと next の I フレームの間隔と、つながっているとみなすかどうかを返す。
// 間隔が ts.MaxKeyframeInterval を超えるか、PTS が戻っていれば、途切れたとみなす。
func chainedInterval(prev, next int64) (time.Duration, bool) {
	d := time.Duration(ts.PTSDiff(prev, next)) * time.Second / ts.PTSClock

	return d, d > 0 && d <= ts.MaxKeyframeInterval
}

// walk は、配信する I フレームを順にたどり、範囲の添え字と、バイト位置と、録画の始まりからの再生の時間と、PTS を fn に渡す。
// インデックスのないセグメントの始まりは、PTS が分からないので -1 を渡す。
//
// 再生の時間は、途切れた区間を含めない (設計書 7.2)。録画の配信もトランスコードも、途切れた区間の前後をそのままつないで流すので、
// プレイヤーとエンコーダーの時間も、途切れた区間を含まないからである。
// 時間は、前の I フレームからの PTS の差を足して求める。差が ts.MaxKeyframeInterval を超えるか、PTS が戻ったら、間で途切れたので、
// 直前の I フレームの間隔だけ進める。セグメントをつないだファイルの中の途切れも、同じく詰める。
// インデックスのないセグメントは、PTS が分からないので、前の I フレームの次の位置から始まり、書いていた時間だけ続くものとする。
func walk(pieces []*piece, fn func(i int, offset int64, at time.Duration, pts int64)) {
	// next は、PTS でつながらないときに、次の I フレームに付ける時間。
	var at, next time.Duration
	interval := ts.DefaultKeyframeInterval
	var prev int64
	chained := false
	for i, p := range pieces {
		seg := p.segment
		if len(seg.index) == 0 {
			at = next
			fn(i, p.from, at, -1)
			chained = false
			next = at + interval
			if seg.endedAt != nil {
				next = at + max(seg.endedAt.Sub(seg.startedAt), interval)
			}

			continue
		}
		for _, entry := range seg.index {
			if entry.Offset < p.from || (p.to >= 0 && entry.Offset >= p.to) {
				continue
			}
			t := next
			if chained {
				if d, ok := chainedInterval(prev, entry.PTS); ok {
					interval, t = d, at+d
				}
			}
			at = t
			fn(i, entry.Offset, at, entry.PTS)
			prev, chained = entry.PTS, true
			next = at + interval
		}
	}
}
