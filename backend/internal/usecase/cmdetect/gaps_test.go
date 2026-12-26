package cmdetect_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect"
	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect/logo"
)

// gapsOf は、秒の組から、録画の途切れた区間を作る。
func gapsOf(gaps ...[2]float64) []cmdetect.Section {
	out := make([]cmdetect.Section, 0, len(gaps))
	for _, g := range gaps {
		out = append(out, cmdetect.Section{Start: time.Duration(g[0] * float64(time.Second)), End: time.Duration(g[1] * float64(time.Second))})
	}

	return out
}

// framesOf は、秒の組 [始まり, 終わり) の間だけ、1 秒に 1 枚ずつあるフレームの時刻を返す。
func framesOf(parts ...[2]int) []float64 {
	times := []float64{}
	for _, p := range parts {
		for at := p[0]; at < p[1]; at++ {
			times = append(times, float64(at))
		}
	}

	return times
}

// TestMatchGaps は、10 秒を超える時刻の飛びがすべて録画の途切れた区間に対応するときだけ、対応付けることを確認する。
func TestMatchGaps(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		times []float64
		gaps  []cmdetect.Section
		// want は、飛んだ後の最初のフレームの番号と、録画の記録での途切れの長さ (秒) の組。
		want [][2]float64
		ok   bool
	}{
		{name: "飛びがない", times: framesOf([2]int{0, 100}), gaps: gapsOf([2]float64{50, 51}), want: [][2]float64{}, ok: true},
		{name: "10 秒以下の飛びは対応付けない", times: framesOf([2]int{0, 50}, [2]int{57, 100}), gaps: gapsOf([2]float64{50, 57}), want: [][2]float64{}, ok: true},
		{name: "長さの同じ途切れ", times: framesOf([2]int{0, 50}, [2]int{80, 100}), gaps: gapsOf([2]float64{50, 80}), want: [][2]float64{{50, 30}}, ok: true},
		{name: "切れたとみなすまで 10 秒かかった途切れ", times: framesOf([2]int{0, 50}, [2]int{62, 100}), gaps: gapsOf([2]float64{60, 62}), want: [][2]float64{{50, 2}}, ok: true},
		{
			name: "複数の途切れ", times: framesOf([2]int{0, 50}, [2]int{80, 100}, [2]int{2500, 2600}),
			gaps: gapsOf([2]float64{50, 80}, [2]float64{100, 2500}), want: [][2]float64{{50, 30}, {70, 2400}}, ok: true,
		},
		{
			name: "映像のない短いセグメントを挟んだ途切れ", times: framesOf([2]int{0, 50}, [2]int{80, 100}),
			gaps: gapsOf([2]float64{50, 62}, [2]float64{64, 80}), want: [][2]float64{{50, 28}}, ok: true,
		},
		{
			// 3 秒の途切れは、10 秒以下の飛びとして時刻に残っている。すぐ後の長い飛びにも足すと、その後の区間が 3 秒遅れる。
			name: "長い途切れのすぐ前に短い途切れがある", times: framesOf([2]int{0, 50}, [2]int{53, 55}, [2]int{68, 100}),
			gaps: gapsOf([2]float64{50, 53}, [2]float64{65, 68}), want: [][2]float64{{52, 3}}, ok: true,
		},
		{name: "途切れの記録がない飛び", times: framesOf([2]int{0, 50}, [2]int{80, 100}), gaps: gapsOf(), want: [][2]float64{}, ok: false},
		{name: "離れた所の途切れ", times: framesOf([2]int{0, 50}, [2]int{80, 200}), gaps: gapsOf([2]float64{100, 130}), want: [][2]float64{}, ok: false},
		{name: "途切れの間に時計が先へ飛んだ", times: framesOf([2]int{0, 50}, [2]int{3680, 3700}), gaps: gapsOf([2]float64{50, 80}), want: [][2]float64{}, ok: false},
		{name: "途切れより飛びが短い", times: framesOf([2]int{0, 50}, [2]int{70, 100}), gaps: gapsOf([2]float64{50, 80}), want: [][2]float64{}, ok: false},
		{name: "途切れの間に時計が戻った", times: framesOf([2]int{0, 50}, [2]int{30, 100}), gaps: gapsOf([2]float64{50, 80}), want: [][2]float64{}, ok: false},
		{
			name: "対応する飛びの後で時刻が戻る", times: framesOf([2]int{0, 50}, [2]int{80, 100}, [2]int{60, 120}),
			gaps: gapsOf([2]float64{50, 80}), want: [][2]float64{}, ok: false,
		},
		{name: "フレームがない", times: []float64{}, gaps: gapsOf([2]float64{50, 80}), want: [][2]float64{}, ok: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := cmdetect.MatchGaps(tt.times, tt.gaps)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestRecordedSections は、途切れの後の区間の時刻を、時刻の飛びではなく、録画の記録の途切れの長さで数えることを確認する。
func TestRecordedSections(t *testing.T) {
	t.Parallel()

	// 映像は 50 秒から 62 秒まで (12 秒) と、100 秒から 130 秒まで (30 秒) ない。録画の記録の途切れは、2 秒と 31 秒。
	m := cmdetect.WithGaps(&cmdetect.Material{
		Fps: 1, Duration: 0, Corner: logo.TopRight, Box: logo.Box{X: 0, Y: 0, W: 0, H: 0},
		Times: framesOf([2]int{0, 50}, [2]int{62, 100}, [2]int{130, 200}), Measures: []logo.Measure{},
	}, gapsOf([2]float64{60, 62}, [2]float64{99, 130}))
	tests := []struct {
		name    string
		section [2]float64
		want    [2]float64
	}{
		{name: "途切れの前", section: [2]float64{10, 50}, want: [2]float64{10, 50}},
		{name: "途切れを含む", section: [2]float64{40, 75}, want: [2]float64{40, 65}},
		{name: "途切れの後", section: [2]float64{75, 92}, want: [2]float64{65, 82}},
		{name: "2 つの途切れの後", section: [2]float64{145, 160}, want: [2]float64{136, 151}},
		// 記録の途切れは、映像がなくなってから 10 秒後の 60 秒に始まる。画面は、記録の途切れより前の時刻からは何も差し引かないので、
		// 途切れの後の 10 秒間は、記録の途切れの長さも足さない。
		{name: "途切れの直後に始まる", section: [2]float64{62, 92}, want: [2]float64{50, 82}},
		{name: "途切れの直後に終わる", section: [2]float64{40, 65}, want: [2]float64{40, 53}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, [][2]float64{tt.want}, cmdetect.RecordedSections(m, [][2]float64{tt.section}))
		})
	}
}

// TestRecordedSectionsWithTwoGapsInJump は、1 つの時刻の飛びに途切れの記録が 2 つ対応するとき、始まりが過ぎた途切れの長さだけを足すことを確認する。
func TestRecordedSectionsWithTwoGapsInJump(t *testing.T) {
	t.Parallel()

	// 映像は 50 秒から 100 秒までない。60 秒に切れたとみなし、75 秒に開き直したが、映像が届かないまま、85 秒にまた切れたとみなした。
	// 画面は、1 つ目の途切れの始まりより前の時刻からは何も差し引かず、2 つ目の始まりより前の時刻からは 1 つ目の長さだけを差し引く。
	m := cmdetect.WithGaps(&cmdetect.Material{
		Fps: 1, Duration: 0, Corner: logo.TopRight, Box: logo.Box{X: 0, Y: 0, W: 0, H: 0},
		Times: framesOf([2]int{0, 50}, [2]int{100, 200}), Measures: []logo.Measure{},
	}, gapsOf([2]float64{60, 75}, [2]float64{85, 100}))
	tests := []struct {
		name    string
		section [2]float64
		want    [2]float64
	}{
		{name: "1 つ目の途切れの始まりより前から、2 つ目の始まりより前まで", section: [2]float64{105, 115}, want: [2]float64{55, 80}},
		{name: "2 つ目の途切れの始まりより前から、その後まで", section: [2]float64{115, 125}, want: [2]float64{80, 105}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, [][2]float64{tt.want}, cmdetect.RecordedSections(m, [][2]float64{tt.section}))
		})
	}
}

// TestCombineSectionsWithGaps は、録画の途切れた時間を本編としても CM としても数えず、途切れの前後で CM と本編を分けることを確認する。
func TestCombineSectionsWithGaps(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		bounds   []float64
		duration float64
		shown    [][2]float64
		gap      [2]float64
		want     [][2]float64
	}{
		{
			name: "録画の先頭に近い CM の中の長い途切れ", bounds: []float64{60, 75, 2250}, duration: 3400,
			shown: [][2]float64{{0, 60}, {2250, 3400}}, gap: [2]float64{80, 2240}, want: [][2]float64{{60, 2250}},
		},
		{
			name: "録画の終わりに近い CM の中の長い途切れ", bounds: []float64{960, 3150}, duration: 3230,
			shown: [][2]float64{{0, 960}, {3150, 3230}}, gap: [2]float64{975, 3135}, want: [][2]float64{{960, 3150}},
		},
		{
			name: "途切れの前だけが CM", bounds: []float64{300, 315}, duration: 1000,
			shown: [][2]float64{{0, 300}, {400, 1000}}, gap: [2]float64{330, 400}, want: [][2]float64{{300, 330}},
		},
		{
			name: "途切れの後の本編が 30 秒で CM になる", bounds: []float64{860, 890}, duration: 1200,
			shown: [][2]float64{{0, 860}, {890, 1200}}, gap: [2]float64{230, 830}, want: [][2]float64{{860, 890}},
		},
		{
			name: "本編の中の途切れ", bounds: []float64{300, 330}, duration: 1000,
			shown: [][2]float64{{0, 300}, {330, 1000}}, gap: [2]float64{500, 700}, want: [][2]float64{{300, 330}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, cmdetect.CombineSectionsWithGaps(tt.bounds, tt.duration, tt.shown, [][2]float64{tt.gap}))
		})
	}
}
