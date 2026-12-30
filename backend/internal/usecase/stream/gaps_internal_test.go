package stream

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// gapSegment は、録画の始まりから start 秒後に、映像の始まりから pts 秒の I フレームを 0.5 秒おきに length 秒分並べたセグメントを作る。
func gapSegment(origin time.Time, start, pts, length float64) *segment {
	seconds := func(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }
	index := make([]ts.IndexEntry, 0, int64(length*2))
	for k := range int64(length * 2) {
		index = append(index, ts.IndexEntry{Offset: k * 1000, PTS: int64(pts*ts.PTSClock) + k*ts.PTSClock/2})
	}

	return &segment{startedAt: origin.Add(seconds(start)), endedAt: new(origin.Add(seconds(start + length))), index: index}
}

// joinSegments は、segments を 1 つのファイルにつないだセグメントを作る。
func joinSegments(segments ...*segment) *segment {
	joined := &segment{startedAt: segments[0].startedAt, endedAt: segments[len(segments)-1].endedAt, index: []ts.IndexEntry{}}
	for _, seg := range segments {
		for _, entry := range seg.index {
			joined.index = append(joined.index, ts.IndexEntry{Offset: int64(len(joined.index)) * 1000, PTS: entry.PTS})
		}
	}

	return joined
}

// TestKeptGaps は、途切れた区間のうち、配信が再生の時間に残している長さを返すことを確認する (#3286)。
func TestKeptGaps(t *testing.T) {
	t.Parallel()

	origin := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	gap := func(from, to float64) Gap {
		return Gap{From: origin.Add(time.Duration(from * float64(time.Second))), To: origin.Add(time.Duration(to * float64(time.Second)))}
	}
	tests := []struct {
		name     string
		segments []*segment
		gaps     []Gap
		want     []time.Duration
	}{
		{name: "途切れがない", segments: []*segment{gapSegment(origin, 0, 0, 60)}, gaps: []Gap{}, want: []time.Duration{}},
		{
			name:     "3 秒の途切れは残す",
			segments: []*segment{gapSegment(origin, 0, 0, 60), gapSegment(origin, 63, 63, 60)},
			gaps:     []Gap{gap(60, 63)}, want: []time.Duration{3 * time.Second},
		},
		{
			name:     "つないだファイルの中の 3 秒の途切れも残す",
			segments: []*segment{joinSegments(gapSegment(origin, 0, 0, 60), gapSegment(origin, 63, 63, 60))},
			gaps:     []Gap{gap(60, 63)}, want: []time.Duration{3 * time.Second},
		},
		{
			name:     "30 秒の途切れは除く",
			segments: []*segment{gapSegment(origin, 0, 0, 60), gapSegment(origin, 90, 90, 60)},
			gaps:     []Gap{gap(60, 90)}, want: []time.Duration{0},
		},
		{
			// データが届かなくなってから切れたとみなすまで 9 秒かかり、記録の途切れは、映像の途切れの終わりの 3 秒だけになる。
			name:     "記録では 3 秒でも、映像が 12 秒途切れていれば除く",
			segments: []*segment{gapSegment(origin, 0, 0, 60), gapSegment(origin, 72, 72, 60)},
			gaps:     []Gap{gap(69, 72)}, want: []time.Duration{0},
		},
		{
			name:     "PTS が戻った 3 秒の途切れは除く",
			segments: []*segment{gapSegment(origin, 0, 1000, 60), gapSegment(origin, 63, 0, 60)},
			gaps:     []Gap{gap(60, 63)}, want: []time.Duration{0},
		},
		{
			name: "長い途切れの前と後の、短い途切れは残す",
			segments: []*segment{
				gapSegment(origin, 0, 0, 60), gapSegment(origin, 63, 63, 60), gapSegment(origin, 153, 153, 8), gapSegment(origin, 164, 164, 60),
			},
			gaps: []Gap{gap(60, 63), gap(123, 153), gap(161, 164)}, want: []time.Duration{3 * time.Second, 0, 3 * time.Second},
		},
		{
			// 1 つ目の途切れは、記録より 9 秒長く除かれる。ずれを持ち越すと、2 つ目の途切れを見つけられない。
			name: "記録より長く途切れた後の、短い途切れも除く",
			segments: []*segment{
				gapSegment(origin, 0, 0, 60), gapSegment(origin, 99, 99, 60), gapSegment(origin, 171, 171, 60),
			},
			gaps: []Gap{gap(69, 99), gap(168, 171)}, want: []time.Duration{0, 0},
		},
		{
			// 2 つ目の途切れは I フレームの間隔が 1 秒なので、途切れとみなせる所がない。1 つ目の途切れの所を、もう一度対応付けない。
			name: "長い途切れの直後の、ごく短い途切れは残す",
			segments: []*segment{
				gapSegment(origin, 0, 0, 60), gapSegment(origin, 90, 90, 8), gapSegment(origin, 98.5, 98.5, 60), gapSegment(origin, 161.5, 161.5, 60),
			},
			gaps: []Gap{gap(60, 90), gap(98, 98.5), gap(158.5, 161.5)}, want: []time.Duration{0, 500 * time.Millisecond, 3 * time.Second},
		},
		{
			// 映像は 60 秒から 72 秒まで途切れ、戻った 8 秒後に I フレームが 2 秒空く。空いた所は、除いた所より記録の位置に近い。
			name: "除いた途切れの後に I フレームの間隔が空いても、除いたとみなす",
			segments: []*segment{
				gapSegment(origin, 0, 0, 60), gapSegment(origin, 72, 72, 8.5), gapSegment(origin, 82, 82, 60),
			},
			gaps: []Gap{gap(69, 72)}, want: []time.Duration{0},
		},
		{
			name:     "録り始めるより前の欠けは、位置に関わらないので 0 にする",
			segments: []*segment{gapSegment(origin, 0, 0, 60)},
			gaps:     []Gap{gap(-3, 0)}, want: []time.Duration{0},
		},
		{
			name:     "録り始めをまたぐ途切れは、録り始めた後の分だけを残す",
			segments: []*segment{gapSegment(origin, 0, 0, 60)},
			gaps:     []Gap{gap(-2, 1)}, want: []time.Duration{time.Second},
		},
		{
			name:     "インデックスのないセグメントの後の途切れは除く",
			segments: []*segment{{startedAt: origin, endedAt: new(origin.Add(time.Minute)), index: []ts.IndexEntry{}}, gapSegment(origin, 63, 63, 60)},
			gaps:     []Gap{gap(60, 63)}, want: []time.Duration{0},
		},
		{name: "流せるセグメントがなければ、残っているとみなす", segments: []*segment{}, gaps: []Gap{gap(60, 63)}, want: []time.Duration{3 * time.Second}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, keptGaps(keyframePoints(tt.segments), origin, tt.gaps))
		})
	}
}
