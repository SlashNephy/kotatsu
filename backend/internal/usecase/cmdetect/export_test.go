package cmdetect

import (
	"context"
	"io"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/ffprogress"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect/logo"
)

// NewDetectWorkerWith は、FFmpeg の代わりに newDetector の Detector を使う DetectWorker を返す。
func NewDetectWorkerWith(db Database, store *kago.Store, clk clock.Clock, newDetector func() (Detector, error)) *DetectWorker {
	return newDetectWorker(db, store, clk, nil, slog.New(slog.DiscardHandler), func(context.Context, string) (Detector, error) { return newDetector() })
}

// NewDetectWorkerWithHook は、NewDetectWorkerWith に、見分け終えたことを受け取る hook を足したもの。
func NewDetectWorkerWithHook(db Database, store *kago.Store, clk clock.Clock, hook DetectedHook, newDetector func() (Detector, error)) *DetectWorker {
	return newDetectWorker(db, store, clk, hook, slog.New(slog.DiscardHandler), func(context.Context, string) (Detector, error) { return newDetector() })
}

// NewLogoDetectorWith は、ロゴを使えないときの見分け方を fallback にした LogoDetector を返す。
func NewLogoDetectorWith(fallback Detector) (*LogoDetector, error) {
	d, err := NewLogoDetector(nil)
	if err != nil {
		return nil, err
	}
	d.fallback = fallback

	return d, nil
}

// ComplementSections は complementSections。
func ComplementSections(intervals []logo.Interval, times []float64, fps float64) []Section {
	return complementSections(intervals, times, fps)
}

// CMRatio は cmRatio。
func CMRatio(sections, missing []Section, duration time.Duration) float64 {
	return cmRatio(sections, missing, duration)
}

// MissingSections は missingSections。
func MissingSections(times []float64, fps float64) []Section {
	return missingSections(times, fps)
}

// MatchGaps は、matchGaps で対応付けた、飛んだ後の最初のフレームの番号と、録画の記録での途切れの長さ (秒) の組を返す。
func MatchGaps(times []float64, gaps []Section) ([][2]float64, bool) {
	jumps, ok := matchGaps(times, gaps)
	out := make([][2]float64, 0, len(jumps))
	for _, j := range jumps {
		out = append(out, [2]float64{float64(j.frame), j.recorded()})
	}

	return out, ok
}

// WithGaps は、録画の途切れた区間 gaps を、フレームの時刻の飛びに対応付けた m を返す。
func WithGaps(m *Material, gaps []Section) *Material {
	m.Gaps = gaps
	m.jumps, _ = matchGaps(m.Times, gaps)

	return m
}

// RecordedSections は、recordedSections に、秒の組の区間を渡し、秒の組で返す。
func RecordedSections(m *Material, sections [][2]float64) [][2]float64 {
	in := make([]Section, 0, len(sections))
	for _, s := range sections {
		in = append(in, Section{Start: seconds(s[0]), End: seconds(s[1])})
	}
	out := make([][2]float64, 0, len(sections))
	for _, s := range m.recordedSections(in) {
		out = append(out, [2]float64{s.Start.Seconds(), s.End.Seconds()})
	}

	return out
}

// LogoScale は logoScale。
func LogoScale(height int) int {
	return logoScale(height)
}

// MeasuredRate は measuredRate。
func MeasuredRate(times []float64, fallback float64) float64 {
	return measuredRate(times, fallback)
}

// FrameRate は frameRate。
func FrameRate(s string) float64 {
	return frameRate(s)
}

// Signals は、テストから組み立てる手掛かり。時刻は秒で、Silences は無音の区間の [始まり, 終わり] の並び。
type Signals struct {
	Silences     [][2]float64
	Scenes       []float64
	AudioChanges []float64
	Duration     float64
}

func spansOf(pairs [][2]float64) []span {
	spans := make([]span, 0, len(pairs))
	for _, p := range pairs {
		spans = append(spans, span{start: p[0], end: p[1]})
	}

	return spans
}

func pairsOf(spans []span) [][2]float64 {
	pairs := make([][2]float64, 0, len(spans))
	for _, s := range spans {
		pairs = append(pairs, [2]float64{s.start, s.end})
	}

	return pairs
}

// FindSections は、テストから findSections を呼ぶ。区間は [始まり, 終わり] の並び。
func FindSections(s *Signals) [][2]float64 {
	return pairsOf(findSections(&signals{silences: spansOf(s.Silences), scenes: s.Scenes, audioChanges: s.AudioChanges, duration: s.Duration}))
}

// ParseStdout は、テストから parseStdout を呼び、シーンが切り替わった時刻を返す。
func ParseStdout(r io.Reader) []float64 {
	return parseStdout(r).scenes
}

// ParseStderr は、テストから parseStderr を呼び、無音の区間と、残したログの行を返す。
func ParseStderr(r io.Reader) ([][2]float64, []string) {
	log := parseStderr(r, nil)

	return pairsOf(log.silences), log.tail
}

// NewSignals は、テストから newSignals を呼ぶ。
func NewSignals(cues *ts.Cues, scenes []float64, silences [][2]float64) (*Signals, error) {
	sig, err := newSignals(cues, scenes, spansOf(silences))
	if err != nil {
		return nil, err
	}

	return &Signals{Silences: pairsOf(sig.silences), Scenes: sig.scenes, AudioChanges: sig.audioChanges, Duration: sig.duration}, nil
}

// ParseFrameLog は、parseFrameLog で読んだフレームの時刻と、-progress のまとまりの数を返す。
func ParseFrameLog(stderr string) ([]float64, int) {
	blocks := 0
	log := parseFrameLog(strings.NewReader(stderr), func(*ffprogress.Block) { blocks++ })

	return log.times, blocks
}

// TrimMissing は trimMissing。
func TrimMissing(sections, missing []Section) []Section {
	return trimMissing(sections, missing)
}

// RedetectedDuration は、ロゴで決められない材料で、見分け直した結果の割合を割る長さを返す。
func RedetectedDuration(d *LogoDetector, material *Material) (time.Duration, error) {
	_, duration, err := d.decide(material, nil, &Report{Note: "", Missing: 0})

	return duration, err
}

// EdgeMissing は edgeMissing。
func EdgeMissing(times []float64, fps float64, duration time.Duration) time.Duration {
	return edgeMissing(times, &videoInfo{width: 0, height: 0, fps: fps, duration: duration, firstFrame: -1})
}

// LogoDetail は、ロゴの結果を破棄した理由の詳細を、既定のパラメーターで返す。
func LogoDetail(corner logo.Corner, box logo.Box, measures []logo.Measure, intervals []logo.Interval, times []float64, fps float64) string {
	r := &logoResult{
		sections: []Section{}, missing: []Section{}, duration: 0, edgeMissing: 0,
		corner: corner, box: box, measures: measures, intervals: intervals, times: times, fps: fps,
	}

	return r.detail(logo.DefaultParams())
}

// ProgramWindow は programWindow。
func ProgramWindow(intervals []logo.Interval, times []float64, fps float64, program *Program) (float64, float64, bool) {
	w, ok := programWindow(intervals, times, fps, program)

	return w.start, w.end, ok
}

// PlaceWindow は placeWindow。区間は始まりと終わりの秒の組で渡す。
func PlaceWindow(shown, files [][2]float64, length, expected float64) (float64, bool) {
	return placeWindow(spansOf(shown), spansOf(files), length, expected)
}

// SnapProgramWindow は、材料 m の snapProgramWindow。
func SnapProgramWindow(m *Material, start, end float64, fixed bool) (float64, float64) {
	w := m.snapProgramWindow(window{start: start, end: end}, fixed)

	return w.start, w.end
}

// ClipIntervals は clipIntervals。
func ClipIntervals(intervals []logo.Interval, times []float64, start, end float64) []logo.Interval {
	return clipIntervals(intervals, times, start, end)
}

// DropShortSections は dropShortSections。
func DropShortSections(sections []Section, duration time.Duration) []Section {
	return dropShortSections(sections, duration)
}

// CombineSections は、境目の候補の時刻 (秒) と、録画の長さ、ロゴの出ていた区間から、combineSections の CM の区間を秒の組で返す。
// 番組の始まりは分からないものとする。
func CombineSections(bounds []float64, duration float64, shown [][2]float64) [][2]float64 {
	return CombineSectionsWithHead(bounds, duration, shown, math.NaN())
}

// CombineSectionsWithGaps は、CombineSections に、録画の途切れた区間 gaps (秒の組) を渡す。
func CombineSectionsWithGaps(bounds []float64, duration float64, shown, gaps [][2]float64) [][2]float64 {
	return combineSectionPairs(bounds, duration, shown, gaps, math.NaN())
}

// CombineSectionsWithHead は、CombineSections に番組の始まりの時刻 head (秒) を渡す (#2168)。
func CombineSectionsWithHead(bounds []float64, duration float64, shown [][2]float64, head float64) [][2]float64 {
	return combineSectionPairs(bounds, duration, shown, [][2]float64{}, head)
}

func combineSectionPairs(bounds []float64, duration float64, shown, gaps [][2]float64, head float64) [][2]float64 {
	bs := make([]boundary, 0, len(bounds))
	for _, at := range bounds {
		bs = append(bs, boundary{at: at, cut: true})
	}

	return pairsOf(combineSections(bs, duration, spansOf(shown), spansOf(gaps), head))
}

// SetMaterialBounds は、材料に、今の見分け方の境目の候補 (切り替わりのあるもの) と、その基準での長さと、時刻の差を入れる。
func SetMaterialBounds(m *Material, ats []float64, duration, offset float64) {
	m.bounds = make([]boundary, 0, len(ats))
	for _, at := range ats {
		m.bounds = append(m.bounds, boundary{at: at, cut: true})
	}
	m.boundsDuration, m.offset = duration, offset
}

// MaterialBounds は、材料の境目の候補の時刻と、その基準での長さと、時刻の差を返す。候補がなければ nil。
func MaterialBounds(m *Material) ([]float64, float64, float64) {
	if m.bounds == nil {
		return nil, m.boundsDuration, m.offset
	}
	ats := make([]float64, 0, len(m.bounds))
	for _, b := range m.bounds {
		ats = append(ats, b.at)
	}

	return ats, m.boundsDuration, m.offset
}

// SignalOffset は signalOffset。
func SignalOffset(first, origin int64, firstTime float64) float64 {
	return signalOffset(first, origin, firstTime)
}

// LogoInCMChains は、境目の候補 (切り替わりのあるもの) とロゴの出ていた区間 (フレームの番号) から、logoInCMChains を返す。
// フレームは 1 秒ごとで、時刻の差は 0 とする。
func LogoInCMChains(bounds []float64, frames int, intervals []logo.Interval) (float64, bool) {
	m := &Material{Fps: 1, Duration: 0, Corner: logo.TopRight, Box: logo.Box{X: 0, Y: 0, W: 0, H: 0}, Times: make([]float64, frames), Measures: []logo.Measure{}}
	for i := range m.Times {
		m.Times[i] = float64(i)
	}
	SetMaterialBounds(m, bounds, float64(frames), 0)

	return m.logoInCMChains(intervals)
}

// ProgramEdges は、今の見分け方の区間 (秒の組) と境目の候補に、programEdges を掛けて、秒の組で返す。
func ProgramEdges(sections [][2]float64, bounds []float64, duration float64, program *Program, offset float64) [][2]float64 {
	in := make([]Section, 0, len(sections))
	for _, s := range sections {
		in = append(in, Section{Start: seconds(s[0]), End: seconds(s[1])})
	}
	bs := make([]boundary, 0, len(bounds))
	for _, at := range bounds {
		bs = append(bs, boundary{at: at, cut: true})
	}
	got := programEdges(in, bs, duration, program, offset)
	out := make([][2]float64, 0, len(got))
	for _, s := range got {
		out = append(out, [2]float64{s.Start.Seconds(), s.End.Seconds()})
	}

	return out
}

// ToPlayback は、最初のフレームが firstTime 秒の材料 (時刻の差 offset、今の見分け方の材料を読めたかは withBounds) で、
// 最初のフレームからの区間 (秒の組) を、再生の時間に直して返す。
func ToPlayback(firstTime, offset float64, withBounds bool, sections [][2]float64) [][2]float64 {
	m := &Material{Fps: 30, Duration: 0, Corner: logo.TopRight, Box: logo.Box{X: 0, Y: 0, W: 0, H: 0}, Times: []float64{firstTime}, Measures: []logo.Measure{}}
	if withBounds {
		SetMaterialBounds(m, []float64{}, 0, offset)
	}
	in := make([]Section, 0, len(sections))
	for _, s := range sections {
		in = append(in, Section{Start: seconds(s[0]), End: seconds(s[1])})
	}
	shifted := shiftSections(in, m.playbackShift())
	out := make([][2]float64, 0, len(shifted))
	for _, s := range shifted {
		out = append(out, [2]float64{s.Start.Seconds(), s.End.Seconds()})
	}

	return out
}

// ResolveDetector は、resolveDetector をテストから呼ぶ。
func ResolveDetector(requested string, global func() (string, error)) (string, error) {
	return resolveDetector(requested, global)
}

// SnapWindow は snapWindow。境目は、時刻と、切れ目があるかどうかの組で渡す。
func SnapWindow(start, end float64, bounds [][2]float64, duration, origin, offset float64) (float64, float64) {
	list := make([]boundary, 0, len(bounds))
	for _, b := range bounds {
		list = append(list, boundary{at: b[0], cut: b[1] != 0})
	}
	w := snapWindow(window{start: start, end: end}, list, duration, origin, offset)

	return w.start, w.end
}
