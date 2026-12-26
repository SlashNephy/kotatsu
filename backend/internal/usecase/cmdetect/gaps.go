package cmdetect

import (
	"math"
	"slices"
	"time"
)

// 録画の途切れた区間と、フレームの時刻の飛びを対応付ける規則の値。
const (
	// gapThreshold は、途切れと対応付ける、先への時刻の飛びの下限 (秒)。FFmpeg は、10 秒 (-dts_delta_threshold の既定値) を超える先への飛びを
	// 詰めるので、それより短い飛びは、対応付けなくても時刻に残る。パケットの時刻とフレームの時刻の差の分だけ、短い側に余裕を取る。
	gapThreshold = 9.5
	// gapTolerance は、途切れた区間と時刻の飛びの、位置と長さのずれの上限 (秒)。ファイルを書き始めた日時は、
	// 最初の映像の時刻より少し早く、途切れの後の映像は、次の I フレームから始まる。
	gapTolerance = 5.0
	// gapDelay は、途切れた区間 1 つにつき、時刻の飛びがそれより長くてよい幅 (秒)。データが 10 秒届かないとストリームが切れたと
	// みなすので (設計書 5.4)、録画の記録の途切れは、映像がなくなってから最大 10 秒遅れて始まる。開き直した後に最初のデータを待つ分も含める。
	gapDelay = 20.0
)

// gapJump は、録画の途切れた区間に対応する、フレームの時刻の飛び。frame は、飛んだ後の最初のフレームの番号。
// from と recorded は、録画の記録での途切れの始まり (ファイルを書き始めてからの秒) と長さ (秒)。映像が届かなくなってから切れたとみなすまでの分だけ、
// 記録の途切れは、時刻の飛びより遅く始まり、短くなることがある。対応する途切れが 2 つ以上なら、from は最初の始まり、recorded は長さの合計。
type gapJump struct {
	frame    int
	from     float64
	recorded float64
}

// matchGaps は、ファイルの時刻のままのフレームの時刻 times (秒) の飛びを、録画の途切れた区間 gaps (ファイルを書き始めてからの時間) と
// 対応付ける。対応しない飛びか、時刻の戻りが 1 つでもあれば、false を返す。放送の時計が変わった録画や、時刻の壊れた録画では、
// 時刻の飛びが、録れていない時間なのかを決められないからである。
func matchGaps(times []float64, gaps []Section) ([]gapJump, bool) {
	jumps := []gapJump{}
	for i := 1; i < len(times); i++ {
		switch d := times[i] - times[i-1]; {
		case d < 0:
			return nil, false
		case d > gapThreshold:
			jumps = append(jumps, gapJump{frame: i, from: math.Inf(1), recorded: 0})
		}
	}
	matched := make([]int, len(jumps))
	for _, gap := range gaps {
		// 途切れた区間は、真ん中が最も近い飛びに対応付ける。
		middle := (gap.Start + gap.End).Seconds() / 2
		nearest, distance := -1, gapTolerance
		for k, j := range jumps {
			if d := max(times[j.frame-1]-middle, middle-times[j.frame], 0); d < distance {
				nearest, distance = k, d
			}
		}
		if nearest >= 0 {
			jumps[nearest].from = min(jumps[nearest].from, gap.Start.Seconds())
			jumps[nearest].recorded += (gap.End - gap.Start).Seconds()
			matched[nearest]++
		}
	}
	for k, j := range jumps {
		excess := times[j.frame] - times[j.frame-1] - j.recorded
		if matched[k] == 0 || excess < -gapTolerance || excess > gapTolerance+gapDelay*float64(matched[k]) {
			return nil, false
		}
	}

	return jumps, true
}

// gapSpans は、途切れた区間に対応する時刻の飛び (途切れの前の最後のフレームの終わりから、後の最初のフレームまで) を、
// フレームの時刻に shift を足した秒で返す。
func (m *Material) gapSpans(shift float64) []span {
	spans := make([]span, 0, len(m.jumps))
	for _, j := range m.jumps {
		spans = append(spans, span{start: m.Times[j.frame-1] + 1/m.Fps + shift, end: m.Times[j.frame] + shift})
	}

	return spans
}

// gapLength は、途切れた区間に対応する時刻の飛びの長さの合計を返す。
func (m *Material) gapLength() time.Duration {
	total := 0.0
	for _, s := range m.gapSpans(0) {
		total += s.end - s.start
	}

	return seconds(total)
}

// recordedSections は、フレームの時刻 (最初のフレームからの時間) で出した区間を、録画の記録の途切れを含めて数える時刻にする。
// 画面は、録画の記録の途切れだけを差し引いて再生の位置にするので (設計書 7.2)、時刻の飛びを除いて再生の位置にし、
// 記録の途切れの始まりより後の時刻にだけ、その長さを足す。記録の途切れは飛びより遅く始まるので、飛びの直後の時刻にも足すと、
// 画面での位置が最大で 10 秒ほど遅れるためである。
func (m *Material) recordedSections(sections []Section) []Section {
	if len(m.jumps) == 0 {
		return sections
	}
	spans := m.gapSpans(-m.Times[0])
	at := func(d time.Duration) time.Duration {
		t := d.Seconds()
		t -= overlapLength(spans, 0, t)
		for _, j := range m.jumps {
			if t >= j.from {
				t += j.recorded
			}
		}

		return seconds(t)
	}
	out := make([]Section, 0, len(sections))
	for _, s := range sections {
		out = append(out, Section{Start: at(s.Start), End: at(s.End)})
	}

	return out
}

// joinAcrossGaps は、途切れ gaps を挟んで続く区間を、1 つにつなぐ。
func joinAcrossGaps(sections, gaps []span) []span {
	out := make([]span, 0, len(sections))
	for _, s := range sections {
		if n := len(out); n > 0 && slices.ContainsFunc(gaps, func(g span) bool { return out[n-1].end >= g.start && s.start <= g.end }) {
			out[n-1].end = s.end

			continue
		}
		out = append(out, s)
	}

	return out
}

// overlapLength は、[a, b) のうち、spans に重なる秒を返す。
func overlapLength(spans []span, a, b float64) float64 {
	total := 0.0
	for _, s := range spans {
		total += max(0, min(s.end, b)-max(s.start, a))
	}

	return total
}
