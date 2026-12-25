package cmdetect

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SlashNephy/kotatsu/internal/lib/ffprogress"
	"github.com/SlashNephy/kotatsu/internal/lib/procprio"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect/logo"
)

const (
	// LogoDetectorName と logoDetectorVersion は、LogoDetector の名前とバージョン。規則や値を変えたらバージョンを上げる。
	// バージョン 3 で、縦が 1080 ラインより大きい映像 (BS4K、8K) も、縮めてロゴで見分けるようにした (#1505)。
	// バージョン 4 で、隅を横切る帯 (番組の話題の帯) の端のアイコンを、局ロゴとして学習しないようにした (#1883)。
	// バージョン 5 で、録画の途中の 60 秒を超える CM (通販の CM など) を CM にし、録画の端の近くの CM を端まで延ばした (#1958)。
	// バージョン 6 で、番組のウィンドウの端を、近くの無音の境目に寄せるようにした (#1506)。
	// バージョン 7 で、セグメントが分かれた録画にも、録画全体で番組のウィンドウを置くようにした (#1506)。
	// バージョン 8 で、ロゴを出したままの番宣、CM のあいだの提供、録画の先頭の CM と番組の始まりの規則を足した (#2168)。
	// バージョン 9 で、ファイルの途中の 10 秒を超える時刻の空きを、詰めずに区間の時刻に含めるようにした。
	LogoDetectorName    = "logo"
	logoDetectorVersion = 9
	// ffprobeCommand は、PATH から探す ffprobe のコマンドの名前。FFmpeg に付いてくる。
	ffprobeCommand = "ffprobe"
	// rawReadBuffer は、FFmpeg が出す生のフレームを読むバッファの大きさ。
	rawReadBuffer = 1 << 20
	// skipFrameOption は、デコードするフレームを選ぶ FFmpeg の入力の引数。
	skipFrameOption = "-skip_frame"
	// maxCMRatio は、CM の割合の上限 (#1508)。これ以上を CM とした結果は使わない。ロゴでない縁を学習したときや、
	// 型が番組のロゴと合わないときは、「先頭の数秒だけ本編」のような結果が出る。CM の自動スキップがそれを信じると本編を飛ばすので、
	// CM が残るほうを選ぶ。普通の番組の CM は 2〜3 割ほどなので、それより上に置く (仮の値)。
	maxCMRatio = 0.5
	// missingGap は、映像の欠けとみなすフレームの時刻の空き (#1508)。放送では静止した場面でもフレームは途切れないので、
	// これだけ空いた所は、元の TS で映像をデコードできなかった所である。
	missingGap = time.Second
	// maxTimeGap は、時刻が先へ飛んだとみなす空きの上限 (秒)。PTS の一周 (33 ビット) の半分で、ts.PTSDiff が先へ進んだとみなす差と同じ。
	// 時刻が戻ると、FFmpeg は一周したとみなして一周の分を足すことがあり、そのときの空きはこれより長く見える。
	maxTimeGap = float64(1<<32) / ts.PTSClock
	// maxTimeDisorder は、時刻が戻ったとみなさない差の上限 (秒)。FFmpeg 9.1 が時刻の戻りを詰め始める差に合わせる。
	maxTimeDisorder = 0.1
	// maxTimeDetour は、一時だけ飛んだ時刻が元に戻るのを探す長さの上限。時刻が何度も飛ぶ壊れたファイルでも、探すのに時間を掛けすぎないようにする。
	maxTimeDetour = 10 * time.Minute
	// lostPerDetour と maxTimeLost は、一時だけ飛んだ時刻が元に戻るまでに、フレームが欠けたとみなす時間の上限を決める。上限は、飛んだ幅の
	// lostPerDetour 倍で、missingGap から maxTimeLost までに収める。広げすぎると、録画が途切れた後で時刻が戻った所を、一時だけの乱れと取り違える。
	lostPerDetour = 0.1
	maxTimeLost   = 10 * time.Second
)

// errLogoUnusable は、その録画ではロゴを使えないことを表す。今の見分け方 (FFmpegDetector) で見分け直す。
var errLogoUnusable = errors.New("the logo cannot be used for this recording")

// LogoDetector は、映像の隅の局ロゴが出ているかどうかで、CM の区間を見分ける (#1505、設計書 6.1)。今の見分け方より精度が高い代わりに、全フレームを読むので、時間と CPU を多く使う。
//
// 録画のキーフレームの上下の帯から、ロゴの枠と型を学習し (logo.Learn、logo.NewTemplate)、全フレームのロゴの枠を切り出して、
// ロゴの出ていた区間を出す (logo.Intervals)。ロゴの出ていない所を CM とみなす。型は保存せず、録画ごとに学習する。
// ロゴを学習できない録画 (局ロゴのない通販の枠など) と、ロゴの出ていた区間が 1 つもない録画では、今の見分け方 (FFmpegDetector) で見分ける。
// ロゴで決めた CM の割合が上限 (maxCMRatio) 以上の録画も、今の見分け方で見分け直し、それも上限以上なら CM なしにする (#1508)。
// FFmpeg は、子プロセスとして、OS の最低の優先度で動かす (#1511)。
type LogoDetector struct {
	lowerer  *procprio.Lowerer
	fallback Detector
	params   *logo.Params
	// signalsOf は、今の見分け方の材料 (無音などの境目の候補) を読む (#1506)。nil なら読まず、ロゴの区間の外を CM にする。
	signalsOf func(ctx context.Context, input *Input) (*signals, error)
}

var (
	_ Detector         = new(LogoDetector)
	_ Reporter         = new(LogoDetector)
	_ MaterialDetector = new(LogoDetector)
	_ WindowDetector   = new(LogoDetector)
)

// NewLogoDetector は、PATH にある FFmpeg と ffprobe を使う LogoDetector を返す。見つからなければ ErrFFmpegNotFound を返す。
func NewLogoDetector(lowerer *procprio.Lowerer) (*LogoDetector, error) {
	fallback, err := NewFFmpegDetector(lowerer)
	if err != nil {
		return nil, err
	}
	if _, err := exec.LookPath(ffprobeCommand); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFFmpegNotFound, err)
	}

	return &LogoDetector{lowerer: lowerer, fallback: fallback, params: logo.DefaultParams(), signalsOf: fallback.signals}, nil
}

func (*LogoDetector) Name() string { return LogoDetectorName }

func (*LogoDetector) Version() int32 { return logoDetectorVersion }

// Detect は、ロゴで見分ける。ロゴを使えないか、ロゴで決めた CM の割合が上限以上なら、今の見分け方で見分け直す (#1508)。
// 見分け直した結果も上限以上なら、CM なしにする。
func (d *LogoDetector) Detect(ctx context.Context, input *Input) ([]Section, error) {
	sections, _, err := d.DetectWithReport(ctx, input)

	return sections, err
}

// DetectWithReport は、Detect と同じ区間と、ロゴで決められなかった理由と映像の欠けの長さを返す (#1508)。
func (d *LogoDetector) DetectWithReport(ctx context.Context, input *Input) ([]Section, *Report, error) {
	sections, report, _, err := d.DetectWithMaterial(ctx, input)

	return sections, report, err
}

// maxLogoHeight は、局ロゴを縮めずに学習する映像の縦の上限 (ライン)。これより大きい映像は、縮めてから学習し計測する (#1505)。
// パラメーター (膨らませる半径、括る距離、ずらす量など) を画素で持ち、地上波の 1440×1080 に合わせてあるためである。
// 2026 年 11 月に BS4K の録画で試したとき、4K のままでは、常に出ている局ロゴも学習できなかった。
const maxLogoHeight = 1080

// logoScale は、局ロゴを学習し計測するときに、映像を縮める倍率を返す (#1505)。縦が maxLogoHeight 以下なら 1 (縮めない) で、
// 4K (2160 ライン) なら 2、8K (4320 ライン) なら 4。整数にするのは、縮めたフレームの枠を、元のフレームの枠に倍率を掛けるだけで移せるようにして、
// 学習 (縮めてから帯を切り出す) と全フレームの読み出し (枠を切り出してから縮める) で、同じ画素になるようにするためである。
func logoScale(height int) int {
	return max(1, (height+maxLogoHeight-1)/maxLogoHeight)
}

// DetectWithMaterial は、DetectWithReport と同じ結果と、読み直さずに判定し直すための材料を返す (#1507)。
// ロゴを学習できなかったか、フレームと時刻の数が合わなかった回は、材料を返さない (nil)。読み直したほうがよいからである。
func (d *LogoDetector) DetectWithMaterial(ctx context.Context, input *Input) ([]Section, *Report, *Material, error) {
	video, err := probeVideo(ctx, input)
	if err != nil {
		return nil, nil, nil, err
	}
	// 全フレームを読み終えても、ロゴで決められなければ、下の見分け直しでもう一度読む。それまで 100% にしないよう、終わりのまとまりを渡さずにおく。
	hold := &endHold{progress: input.Progress, end: nil, read: 0}
	material, err := d.measure(ctx, hold.input(input), video)
	if err != nil && !errors.Is(err, errLogoUnusable) {
		return nil, nil, nil, err
	}
	report := &Report{Note: "", Missing: 0}
	// 見分け直した結果の割合は、録画の長さで割る。長さは、ロゴで測れたならフレームの時刻から、測れなければ ffprobe から求める。
	// 映像の欠けは外さない。今の見分け方の区間とは時刻の基準が違い、重なりを求められないためである。
	duration := video.duration
	if err == nil {
		var sections []Section
		sections, duration, err = d.decide(material, input.Program, report)
		if err == nil {
			hold.release()

			return sections, report, material, nil
		}
	}
	report.Note = err.Error()
	sections, err := d.fallback.Detect(ctx, input)
	if err != nil {
		return nil, nil, nil, err
	}
	// 今の見分け方は、CM が 2 本以上続かないと CM にしないので、録画の前後のマージンに入った前後の番組を落とす。
	// ロゴを学習できて材料を読めていれば、番組の時刻に近い無音の境目で、前後を CM にする (#1506)。
	if material != nil && material.bounds != nil && input.Program != nil {
		sections = programEdges(sections, material.bounds, material.boundsDuration, input.Program, material.offset)
	}
	// 長さが分からなければ (ffprobe が長さを返さない TS)、割合を確認できないので、今の見分け方の結果をそのまま使う。
	// 今の見分け方を選んだときと同じ結果になる。
	if duration > 0 {
		if ratio := cmRatio(sections, []Section{}, duration); ratio >= maxCMRatio {
			report.Note += fmt.Sprintf("; the redetected result was dropped: %.0f%% of the recording was detected as CM", ratio*100)

			return []Section{}, report, material, nil
		}
	}

	return sections, report, material, nil
}

// endHold は、進み具合のうち、FFmpeg が終わったときのまとまり (progress=end) を、release を呼ぶまで渡さずにおく。
// 終わりのまとまりを渡すと、割合が 1 になり、見分け直しで読み直す間も下がらないので、100% のまま止まって見える。
// 見分け直すときは release を呼ばず、見分け直しの FFmpeg のまとまりで終わりにする。
type endHold struct {
	// progress は、まとまりを渡す先。nil なら渡さない。
	progress func(b *ffprogress.Block, read int64)
	// end と read は、渡さずにおいたまとまりと、そのときまでに流したバイト数。まだ届いていなければ、end は nil。
	end  *ffprogress.Block
	read int64
}

// input は、進み具合を h で受け取るようにした、in のコピーを返す。
func (h *endHold) input(in *Input) *Input {
	held := *in
	if h.progress != nil {
		held.Progress = h.observe
	}

	return &held
}

func (h *endHold) observe(b *ffprogress.Block, read int64) {
	if b.End {
		h.end, h.read = new(*b), read

		return
	}
	h.progress(b, read)
}

// release は、渡さずにおいた終わりのまとまりを渡す。FFmpeg が終わってから呼ぶ。
func (h *endHold) release() {
	if h.end != nil {
		h.progress(h.end, h.read)
		h.end = nil
	}
}

// Redetect は、材料から、読み直さずに判定し直す (#1507)。ロゴで決められなければ (ロゴの出ていた区間がないか、
// CM の割合が上限以上なら)、今の見分け方で読み直す必要があるので、ok を false にする。
func (d *LogoDetector) Redetect(material *Material, program *Program) ([]Section, *Report, bool) {
	report := &Report{Note: "", Missing: 0}
	sections, _, err := d.decide(material, program, report)
	if err != nil {
		return nil, nil, false
	}

	return sections, report, true
}

// ProgramWindows は、セグメントが分かれた録画に、録画全体で番組の尺のウィンドウを置き、セグメントごとに渡す番組の時刻を返す (#1506 の手順 1)。
// materials はセグメントごとの材料、starts はセグメントのファイルの始まりの時刻、program は番組の時刻で、starts と program.Start は
// 同じ基準 (録画を始めた日時からの時間) にする。セグメントを書き始めた日時は、映像の時刻と少しずれうるが、ウィンドウの端は、
// セグメントごとに無音の境目に寄せる。ウィンドウの置き方は、セグメントが 1 つの録画と同じで、ロゴの区間は、セグメントが重なれば
// 重なりを 1 回だけ数える。材料のないセグメントがあるか、ウィンドウを置けなければ、ok を false にする。
func (d *LogoDetector) ProgramWindows(materials []*Material, starts []time.Duration, program *Program) ([]*Program, bool) {
	if program == nil || program.Duration <= 0 || len(materials) == 0 || len(materials) != len(starts) {
		return nil, false
	}
	shown := []span{}
	files := make([]span, 0, len(materials))
	for i, m := range materials {
		if m == nil || len(m.Times) == 0 {
			return nil, false
		}
		// 時刻は、ファイルの始まりからの秒 (フレームの時刻) にファイルの始まりの時刻を足したもの。
		base := starts[i].Seconds() + m.Times[0]
		files = append(files, span{start: base, end: base + frameTime(m.Times, m.Fps, len(m.Times))})
		for _, iv := range logo.Intervals(m.Measures, m.Fps, d.params) {
			shown = append(shown, span{start: base + frameTime(m.Times, m.Fps, iv.Start), end: base + frameTime(m.Times, m.Fps, iv.End)})
		}
	}
	slices.SortFunc(shown, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	slices.SortFunc(files, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	pos, ok := placeWindow(mergeAdjacent(shown), files, program.Duration.Seconds(), program.Start.Seconds())
	if !ok {
		return nil, false
	}
	programs := make([]*Program, 0, len(materials))
	for i := range materials {
		programs = append(programs, &Program{Start: seconds(pos) - starts[i], Duration: program.Duration, Fixed: true, Scheduled: program.Start - starts[i]})
	}

	return programs, true
}

// decide は、材料からロゴで決める。決められれば、区間を返し、report に映像の欠けの長さを書く。
// 決められなければ、errLogoUnusable を包んだ理由と、見分け直した結果の割合を割る長さ (フレームの時刻から求めたもの) を返す。
func (d *LogoDetector) decide(material *Material, program *Program, report *Report) ([]Section, time.Duration, error) {
	result, err := d.evaluate(material, program)
	if err != nil {
		return nil, material.Duration, err
	}
	report.Missing = totalLength(result.missing) + result.edgeMissing
	ratio := cmRatio(clipSections(result.sections, result.scope), clipSections(result.missing, result.scope), result.scope.End-result.scope.Start)
	if ratio < maxCMRatio {
		return shiftSections(result.sections, material.playbackShift()), result.duration, nil
	}

	return nil, result.duration, fmt.Errorf("%w: %.0f%% of the recording was detected as CM (%s)", errLogoUnusable, ratio*100, result.detail(d.params))
}

// playbackShift は、最初のフレームからの時間に足すと、再生の時間 (録画のインデックスの最初の I フレームを 0 にした時間) になる量 (秒) を返す (#1811)。
// 今の見分け方の基準 (sig.origin) は、インデックスと同じ探し方の最初の I フレームなので、最初のフレームの、今の見分け方の基準での時刻になる。
// 録画の先頭の I フレームの前で PMT が届いた録画では、FFmpeg がデコードする最初のフレーム (ffprobe でも同じ) は、インデックスの最初の I フレームより
// 前にある (本番の録画で 0.5 秒)。今の見分け方の材料を読めなかった回は、基準が分からないので 0 にする。
func (m *Material) playbackShift() float64 {
	if m.bounds == nil {
		return 0
	}

	return m.Times[0] + m.offset
}

// shiftSections は、区間を shift 秒ずらす。0 より前は切り、長さがなくなった区間は破棄する。
func shiftSections(sections []Section, shift float64) []Section {
	out := make([]Section, 0, len(sections))
	d := seconds(shift)
	for _, s := range sections {
		if start, end := max(s.Start+d, 0), s.End+d; end > start {
			out = append(out, Section{Start: start, End: end})
		}
	}

	return out
}

// totalLength は、区間の長さの合計を返す。
func totalLength(sections []Section) time.Duration {
	var total time.Duration
	for _, s := range sections {
		total += s.End - s.Start
	}

	return total
}

// trimMissing は、CM の端にかかった映像の欠けを、CM から切り落とす (#1508)。始まりが欠けの中なら欠けの終わりまで、
// 終わりが欠けの中なら欠けの始まりまでずらし、長さが 0 以下になった区間は破棄する。CM の内側の欠けは、CM のまま残す。
// 外すと、映像が何度も途切れる所で、CM が細かく分かれてしまうためである。
func trimMissing(sections, missing []Section) []Section {
	out := make([]Section, 0, len(sections))
	for _, s := range sections {
		for _, m := range missing {
			if s.Start >= m.Start && s.Start < m.End {
				s.Start = m.End
			}
			if s.End > m.Start && s.End <= m.End {
				s.End = m.Start
			}
		}
		if s.End > s.Start {
			out = append(out, s)
		}
	}

	return out
}

// logoResult は、ロゴで決めた結果。
type logoResult struct {
	sections []Section
	// missing は、映像の欠け (フレームの時刻が missingGap 以上空いた所)。
	missing []Section
	// duration は、最初のフレームから最後のフレームの終わりまでの長さ。
	duration time.Duration
	// scope は、CM の割合を数える範囲 (最初のフレームからの時間)。番組のウィンドウを置いたらウィンドウ、置かなければ録画全体 (#1506)。
	// ウィンドウの外は前後の番組なので、CM にするのは当然で、割合に数えると、遅れて始まった放送で上限を超えてしまう。
	scope Section
	// edgeMissing は、ファイルの始まりから最初のフレームまでと、最後のフレームの終わりからファイルの終わりまでの欠けの長さ (#1508)。
	// それぞれ missingGap 以上のときだけ数える。区間の時刻は最初のフレームから数えるので、missing には入れない。
	edgeMissing time.Duration
	// 以下は、ロゴの結果を破棄したときに、理由の詳細に書くもの (#1508)。
	corner    logo.Corner
	box       logo.Box
	measures  []logo.Measure
	intervals []logo.Interval
	times     []float64
	fps       float64
}

// maxDetailSections は、理由の詳細に書く CM の区間の数の上限。理由の文が長くなりすぎないようにする。
const maxDetailSections = 10

// detail は、ロゴの結果を破棄した理由の詳細を返す (#1508)。当てた型の在り処と大きさ、ロゴが出ていたとしたフレームの割合、
// 点数の分布、ロゴで CM とした区間とその中の点数の中央値。本編なのに CM とした区間の点数が、続いているとみなす点数に近ければ、
// ロゴは写っていたのに届かなかったことが、0 に近ければ、型と番組のロゴが合っていないことが分かる。
func (r *logoResult) detail(p *logo.Params) string {
	n := len(r.measures)
	if n == 0 {
		return "no frame was measured"
	}
	shown := 0
	for _, iv := range r.intervals {
		shown += iv.End - iv.Start
	}
	var appear, between, below int
	for _, m := range r.measures {
		switch {
		case m.Score >= p.AppearScore:
			appear++
		case m.Score >= p.ContinueScore:
			between++
		default:
			below++
		}
	}
	percent := func(count int) float64 { return float64(count) * 100 / float64(n) }
	var b strings.Builder
	fmt.Fprintf(&b, "logo at %s x=%d y=%d w=%d h=%d; logo shown in %.0f%% of the frames; scores >=%.2f: %.0f%%, %.2f-%.2f: %.0f%%, <%.2f: %.0f%%",
		r.corner, r.box.X, r.box.Y, r.box.W, r.box.H, percent(shown),
		p.AppearScore, percent(appear), p.ContinueScore, p.AppearScore, percent(between), p.ContinueScore, percent(below))
	b.WriteString("; CM by the logo (median score):")
	cursor := 0
	written := 0
	for i := 0; i <= len(r.intervals); i++ {
		end := n
		next := n
		if i < len(r.intervals) {
			end, next = r.intervals[i].Start, r.intervals[i].End
		}
		if end > cursor {
			if written == maxDetailSections {
				b.WriteString(" ...")

				break
			}
			fmt.Fprintf(&b, " %.1f-%.1fs (%.2f)", r.at(cursor), r.at(end), medianScore(r.measures[cursor:end]))
			written++
		}
		cursor = next
	}

	return b.String()
}

// at は、frame 番目のフレームの始まりの時刻を、最初のフレームからの秒で返す。最後のフレームの後なら、最後のフレームの終わりにする。
func (r *logoResult) at(frame int) float64 {
	if frame < len(r.times) {
		return r.times[frame] - r.times[0]
	}

	return r.times[len(r.times)-1] - r.times[0] + 1/r.fps
}

// medianScore は、measures の点数の中央値を返す。
func medianScore(measures []logo.Measure) float64 {
	scores := make([]float64, 0, len(measures))
	for _, m := range measures {
		scores = append(scores, m.Score)
	}
	slices.Sort(scores)
	if len(scores) == 0 {
		return 0
	}

	return scores[len(scores)/2]
}

// cmRatio は、CM の割合を返す (#1508)。映像の欠けは、分母からも分子からも外す。分母が 0 以下なら 0 にする。
func cmRatio(sections, missing []Section, duration time.Duration) float64 {
	total := duration
	for _, m := range missing {
		total -= m.End - m.Start
	}
	if total <= 0 {
		return 0
	}
	var cm time.Duration
	for _, s := range sections {
		cm += s.End - s.Start
		for _, m := range missing {
			cm -= max(min(s.End, m.End)-max(s.Start, m.Start), 0)
		}
	}

	return float64(cm) / float64(total)
}

// clipSections は、区間を scope に収める。scope の外の部分は切り、長さがなくなった区間は破棄する。
func clipSections(sections []Section, scope Section) []Section {
	out := make([]Section, 0, len(sections))
	for _, s := range sections {
		if start, end := max(s.Start, scope.Start), min(s.End, scope.End); end > start {
			out = append(out, Section{Start: start, End: end})
		}
	}

	return out
}

// missingSections は、フレームごとの時刻 times (秒) から、映像の欠けを、最初のフレームからの時間で返す。
func missingSections(times []float64, fps float64) []Section {
	out := []Section{}
	at := func(t float64) time.Duration { return time.Duration((t - times[0]) * float64(time.Second)) }
	for i := 1; i < len(times); i++ {
		if time.Duration((times[i]-times[i-1])*float64(time.Second)) >= missingGap {
			out = append(out, Section{Start: at(times[i-1] + 1/fps), End: at(times[i])})
		}
	}

	return out
}

// alignTimes は、ファイルの時刻のままのフレームの時刻 raw (秒) から、区間を出すのに使う時刻を返す。fps は、raw のフレームレート。
// 先への空きは、録画が途切れた時間なので、そのまま残す (CM の区間は、途切れた時間も含めて数える。設計書 6.1)。
// 時刻が戻った所は、前のフレームの続きとみなして詰める。時刻が一時だけ飛んで元に戻る所は、その間のフレームだけを続きとみなす。
// 壊れた時刻が少しあるだけで、その後の時刻がすべてずれるのを防ぐためである。
func alignTimes(raw []float64, fps float64) []float64 {
	out := make([]float64, 0, len(raw))
	// shift は、ファイルの時刻に足して、区間を出すのに使う時刻にする量。previous は、前のフレームのファイルの時刻 (壊れていれば、前のフレームの続きとみなした時刻)。
	shift, previous := 0.0, 0.0
	// broken は、時刻が壊れているとみなすフレームの終わり。
	broken := 0
	for i, t := range raw {
		if i > 0 && i >= broken {
			gap := t - previous
			if gap < -maxTimeDisorder || gap > 1/fps+maxTimeDisorder {
				broken = brokenUntil(raw, i, previous, fps)
			}
			if i >= broken && (gap < -maxTimeDisorder || gap > maxTimeGap) {
				shift = out[i-1] + 1/fps - t
			}
		}
		if i < broken {
			t = previous + 1/fps
		}
		out = append(out, t+shift)
		previous = t
	}

	return out
}

// brokenUntil は、i 番目のフレームで previous から飛んだ時刻が、maxTimeDetour のうちに previous の続きへ戻るなら、戻ったフレームの番号を返す。
// 戻らなければ i を返す。戻った時刻は、間のフレームの数から見込む時刻と比較する。間のフレームが欠けることもあるので、
// 上限 lost より短い遅れは、フレームが欠けた時間とみなす。
func brokenUntil(raw []float64, i int, previous, fps float64) int {
	limit := min(len(raw), i+int(maxTimeDetour.Seconds()*fps))
	lost := min(max(math.Abs(raw[i]-previous)*lostPerDetour, missingGap.Seconds()), maxTimeLost.Seconds())
	for j := i + 1; j < limit; j++ {
		elapsed := float64(j-i+1) / fps
		since := raw[j] - previous
		step := raw[j] - raw[j-1]
		// 先へ飛んだときは、時刻が前のフレームより戻った所だけを、戻ったとみなす。前へ戻ったときは、時刻がもう一度飛んだ所だけを、
		// 戻ったとみなす。フレームの間が一定でない映像では、戻ったままの時刻が、見込む時刻に少しずつ追いつくことがある。
		returned := step < -maxTimeDisorder || (raw[i] < previous && step > 1/fps+maxTimeDisorder)
		if returned && since >= elapsed-maxTimeDisorder && since < elapsed+lost {
			return j
		}
	}

	return i
}

// Material は、1 つのファイルをロゴで見分けた材料 (#1507)。数値だけなので、DB に残して、読み直さずに判定し直せる。
type Material struct {
	// Fps は、フレームレート。Duration は、ffprobe で読んだファイルの長さ (分からなければ 0)。
	Fps      float64
	Duration time.Duration
	// Corner と Box は、当てた型の隅と枠。理由の詳細に書く。
	Corner logo.Corner
	Box    logo.Box
	// Times は、フレームごとの時刻 (秒)。Measures は、フレームごとの計測値。同じ数だけある。
	Times    []float64
	Measures []logo.Measure
	// bounds は、今の見分け方の材料から作った境目の候補 (#1506)。boundsDuration は、その基準での録画の長さ。
	// offset は、フレームの時刻に足すと、今の見分け方の基準 (ファイルの最初の映像からの秒) になる量。材料を読めなかった回は、bounds が nil。
	bounds         []boundary
	boundsDuration float64
	offset         float64
}

// measure は、ロゴを学習し、全フレームを計測して、材料を返す。ロゴを学習できなければ、errLogoUnusable を包んで返す。
// 縦が maxLogoHeight より大きい映像は、logoScale の倍率で縮めて学習し計測する (#1505)。枠や型は、縮めたフレームの座標で持つ。
func (d *LogoDetector) measure(ctx context.Context, input *Input, video *videoInfo) (*Material, error) {
	p := d.params
	scale := logoScale(video.height)
	width, height := video.width/scale, video.height/scale
	top, bottom, err := d.learnBands(ctx, input, video, scale)
	if err != nil {
		return nil, err
	}
	learned, err := logo.Learn(top, bottom, width, height, p)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLogoUnusable, err)
	}
	bandHeight := logo.Band(height, p)
	model, box := top, learned.Box
	if learned.Corner == logo.BottomRight || learned.Corner == logo.BottomLeft {
		model = bottom
		box.Y -= height - bandHeight
	}
	template, err := logo.NewTemplate(model.Crop(box), learned.Box, width, height, p)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLogoUnusable, err)
	}

	// 今の見分け方の材料は、全フレームを読む間に、別の FFmpeg で並べて読む (#1505)。材料を読む FFmpeg は 1 スレッドなので、
	// 続けて読むと、4K では、その分 (録画の長さの 0.2 倍ほど) がまるごと足される。
	// 読めなければ (音声のない録画など)、ロゴの区間の外を CM にする。ファイルの始まりが分からなければ、時刻をそろえられないので読まない。
	// 進み具合は、全フレームを読む間だけ出すので、材料を読む FFmpeg からは出さない。
	signalsCtx, cancelSignals := context.WithCancel(ctx)
	defer cancelSignals()
	var wg sync.WaitGroup
	var sig *signals
	var sigErr error
	if d.signalsOf != nil && video.firstFrame >= 0 {
		wg.Go(func() {
			quiet := *input
			quiet.Progress = nil
			sig, sigErr = d.signalsOf(signalsCtx, &quiet)
		})
	}
	// 全フレームのロゴの枠を切り出して計測する。切り出しは exact=1 にする。付けないと、yuv420p で奇数の位置が丸められ、細い縁の一致が崩れる。
	pre, filter := cropFilter(template.Crop, scale)
	c := template.Crop
	measures := []logo.Measure{}
	// FFmpeg は、既定では 10 秒を超える時刻の空きを詰める。無音の境目は -copyts で読むので、詰めるとロゴの時刻と食い違う。
	// ファイルの時刻のまま読み (-copyts)、始まりだけを 0 に寄せて (-start_at_zero)、詰めるかどうかは alignTimes で決める。
	// 学習 (learnBands) には付けない。学習は時刻を使わず、空きを残すと、fps フィルターが空きを直前のフレームの複製で埋めて、学習が偏る。
	pre = append(pre, "-copyts", "-start_at_zero")
	raw, err := d.frames(ctx, input, pre, filter, c.W*c.H, input.Progress, func(buf []byte) {
		measures = append(measures, template.Measure(&logo.Gray{Width: c.W, Height: c.H, Pix: buf}))
	})
	if err != nil {
		cancelSignals()
		wg.Wait()

		return nil, err
	}
	wg.Wait()
	// フレームと時刻は順番で照合するので、数が合わなければ、対応がずれている (#1505 の H)。
	if len(raw) != len(measures) {
		return nil, fmt.Errorf("%w: %d frames but %d timestamps", errLogoUnusable, len(measures), len(raw))
	}
	if len(raw) == 0 {
		return nil, ErrNoVideo
	}
	// 縮める映像では、参照されないフレームをデコードしないので、計測したフレームレートは映像のフレームレートと違う。区間を出すときのウィンドウやならしは、
	// フレームの数で数えるので、計測したフレームレートを使う。
	fps := video.fps
	if scale > 1 {
		fps = measuredRate(raw, video.fps)
	}
	times := alignTimes(raw, fps)

	material := &Material{
		Fps: fps, Duration: video.duration, Corner: learned.Corner, Box: learned.Box, Times: times, Measures: measures,
		bounds: nil, boundsDuration: 0, offset: 0,
	}
	// 止められたときだけは、止める。
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if sig != nil && sigErr == nil {
		material.bounds, material.boundsDuration = boundaries(sig), sig.duration
		// 今の見分け方の基準 (sig.origin) と、最初のフレームの PTS の差でそろえる。
		material.offset = signalOffset(video.firstFrame, sig.origin, times[0])
	}

	return material, nil
}

// learnBands は、学習のキーフレームの上下の帯を読み、縁の向きを積算して返す。scale が 1 より大きければ、フレームを scale 分の 1 に縮めてから帯を切り出す。
// キーフレームは、録画の長さを LearnFrames で割った間隔 (LearnMinInterval より詰めない) で取り出す。
func (d *LogoDetector) learnBands(ctx context.Context, input *Input, video *videoInfo, scale int) (*logo.Accumulator, *logo.Accumulator, error) {
	p := d.params
	width, height := video.width/scale, video.height/scale
	bandHeight := logo.Band(height, p)
	// 縦の小さな映像では、帯の高さが 0 ラインになり、1 フレームの大きさも 0 バイトになるので、ロゴを使えない (#2369)。
	if width <= 0 || bandHeight <= 0 {
		return nil, nil, fmt.Errorf("%w: the video is too small to learn the logo (%dx%d)", errLogoUnusable, video.width, video.height)
	}
	interval := max(p.LearnMinInterval.Seconds(), video.duration.Seconds()/float64(p.LearnFrames))
	bands := fmt.Sprintf("split[a][b];[a]crop=%d:%d:0:0:exact=1[t];[b]crop=%d:%d:0:%d:exact=1[u];[t][u]vstack",
		width, bandHeight, width, bandHeight, height-bandHeight)
	read := func(pre []string, filter string) (*logo.Accumulator, *logo.Accumulator, error) {
		top, bottom := logo.NewAccumulator(width, bandHeight), logo.NewAccumulator(width, bandHeight)
		half := width * bandHeight
		_, err := d.frames(ctx, input, pre, filter, 2*half, nil, func(buf []byte) {
			top.Add(&logo.Gray{Width: width, Height: bandHeight, Pix: buf[:half]}, p.EdgeStrength)
			bottom.Add(&logo.Gray{Width: width, Height: bandHeight, Pix: buf[half:]}, p.EdgeStrength)
		})

		return top, bottom, err
	}
	keyframes := []string{skipFrameOption, "nokey"}
	if scale == 1 {
		return read(keyframes, fmt.Sprintf("fps=1/%f,%s,format=gray", interval, bands))
	}
	// 縮める映像 (4K の HEVC) では、キーフレームを全部デコードすると、それだけで録画の長さの 0.2 倍ほどかかる。
	// デコードの前に、使う間隔のキーフレームだけを残す (keyframeThinning)。
	shrink := fmt.Sprintf("format=gray,scale=%d:%d:flags=area", width, height)
	top, bottom, err := read(slices.Concat(keyframes, []string{"-bsf:v", keyframeThinning(interval)}), shrink+","+bands)
	if err == nil || ctx.Err() != nil {
		return top, bottom, err
	}
	// 入力にビットストリームフィルターを掛けられない FFmpeg では、キーフレームを全部デコードして fps で間引く。
	return read(keyframes, fmt.Sprintf("fps=1/%f,%s,%s", interval, shrink, bands))
}

// keyframeThinning は、キーフレームを、前に残したものから interval 秒以上空いたものだけ残し、ほかのパケットを破棄する
// FFmpeg のビットストリームフィルター (noise の drop) を返す (#1505)。破棄したパケットはデコードしない。
// PTS が戻ったら (33 ビットの一周など)、そこから数え直す。PTS のないパケット (式では NaN) は、保存した PTS を壊さないよう破棄する。
// 式の中の「,」は、フィルターの並びの区切りと見分けるため「\,」と書く。
func keyframeThinning(interval float64) string {
	return fmt.Sprintf(`noise=drop=if(key*not(isnan(pts))*(eq(ld(1)\,0)+gte((pts-ld(0))*tb\,%f)+lt(pts\,ld(0)))\,0*st(1\,1)*st(0\,pts)\,1)`, interval)
}

// cropFilter は、全フレームから、ロゴの枠 c (縮めたフレームの座標) を切り出す FFmpeg の入力の前の引数とフィルターを返す。
// scale が 1 より大きければ、元のフレームから枠に倍率を掛けた範囲を切り出してから、枠の大きさに縮める。倍率が整数で、
// 縮め方 (area) は画素を平均するだけなので、学習で縮めてから切り出したフレームと、同じ画素になる。
// 縮める映像では、参照されないフレーム (4K の HEVC では半分) をデコードしない (-skip_frame noref)。計測するフレームレートは 30 fps ほどになり、
// 地上波の 1080i とそろう。
func cropFilter(c logo.Box, scale int) ([]string, string) {
	if scale == 1 {
		return []string{}, fmt.Sprintf("crop=%d:%d:%d:%d:exact=1,format=gray", c.W, c.H, c.X, c.Y)
	}

	return []string{skipFrameOption, "noref"}, fmt.Sprintf("crop=%d:%d:%d:%d:exact=1,format=gray,scale=%d:%d:flags=area",
		c.W*scale, c.H*scale, c.X*scale, c.Y*scale, c.W, c.H)
}

// measuredRate は、フレームごとの時刻 times (秒) から、計測したフレームレート (fps) を返す。映像の欠け (missingGap 以上の空き) は数えない。
// 求められなければ fallback を返す。
func measuredRate(times []float64, fallback float64) float64 {
	var span float64
	n := 0
	for i := 1; i < len(times); i++ {
		if gap := times[i] - times[i-1]; gap > 0 && gap < missingGap.Seconds() {
			span += gap
			n++
		}
	}
	if n == 0 {
		return fallback
	}

	return float64(n) / span
}

// evaluate は、材料から、ロゴの出ていた区間を出し、その外を CM にする。ロゴの出ていた区間が 1 つもなければ、errLogoUnusable を包んで返す。
// 番組の時刻 program が分かれば、番組の尺のウィンドウを置き、ウィンドウの外のロゴを前後の番組のものとして破棄する (#1506 の手順 1)。
func (d *LogoDetector) evaluate(m *Material, program *Program) (*logoResult, error) {
	intervals := logo.Intervals(m.Measures, m.Fps, d.params)
	missing := missingSections(m.Times, m.Fps)
	duration := time.Duration((m.Times[len(m.Times)-1] - m.Times[0] + 1/m.Fps) * float64(time.Second))
	scope := Section{Start: 0, End: duration}
	// head は、番組の始まりの、ファイルの始まりからの秒 (分からなければ NaN)。録画の先頭の CM を、番組の始まりで終えるのに使う (#2168)。
	// 番組の時刻の始まりと、ウィンドウを置いた回はウィンドウの始まりの、遅いほうにする。ウィンドウは番組の終わりのロゴに合わせて
	// 置くことがあり、遅れて始まった放送の録画では、前の番組の終わりのロゴを含めて、ウィンドウの始まりが番組の始まりより
	// 90 秒ほど前に来た。そこで録画の先頭の CM を終えると、前の番組 (45 分) を本編にしてしまう。
	// どちらも、ファイルの中にあるときだけ使う。番組がファイルより前に始まったセグメントには、録画の先頭の CM がない。
	head := math.NaN()
	if program != nil {
		scheduled := program.Start
		if program.Fixed {
			scheduled = program.Scheduled
		}
		if scheduled >= 0 {
			head = scheduled.Seconds()
		}
	}
	if w, ok := programWindow(intervals, m.Times, m.Fps, program); ok {
		w = m.snapProgramWindow(w, program.Fixed)
		if at := w.start + m.Times[0]; w.start >= 0 && (math.IsNaN(head) || at > head) {
			head = at
		}
		intervals = clipIntervals(intervals, m.Times, w.start, w.end)
		scope = Section{Start: seconds(max(w.start, 0)), End: seconds(min(w.end, frameTime(m.Times, m.Fps, len(m.Times))))}
		if len(intervals) == 0 {
			// 録画全体で置いたウィンドウの外にあるセグメントは、前後の番組だけなので、まるごと CM にする。
			if program.Fixed && scope.End <= scope.Start {
				return outsideWindow(m, duration, missing), nil
			}

			return nil, fmt.Errorf("%w: no frame shows the logo in the program window", errLogoUnusable)
		}
	}
	// ロゴの区間がなくても、録画全体で置いたウィンドウの外にあるセグメントは、上でまるごと CM にしている。
	if len(intervals) == 0 {
		return nil, fmt.Errorf("%w: no frame shows the logo", errLogoUnusable)
	}
	sections := dropShortSections(trimMissing(complementSections(intervals, m.Times, m.Fps), missing), duration)
	if m.bounds != nil {
		if shown, ok := m.logoInCMChains(intervals); ok {
			return nil, fmt.Errorf("%w: the logo stays in %.0f%% of the CMs found by the silences", errLogoUnusable, shown*100)
		}
		sections = trimMissing(m.combine(intervals, head), missing)
	}

	return &logoResult{
		sections:    sections,
		missing:     missing,
		duration:    duration,
		scope:       scope,
		edgeMissing: edgeMissing(m.Times, &videoInfo{width: 0, height: 0, fps: m.Fps, duration: m.Duration, firstFrame: -1}),
		corner:      m.Corner, box: m.Box, measures: m.Measures, intervals: intervals, times: m.Times, fps: m.Fps,
	}, nil
}

// snapProgramWindow は、無音の材料を読めた回に、ウィンドウ w の端を無音の境目に寄せる (#1506 の手順 1)。番組の切り替わりは、ふつう無音を挟むからである。
// 録画全体で置いたウィンドウ (fixed) は、ファイルの中にある端だけを寄せる。ファイルの外の端は、それを含むほかのセグメントの側で寄せる。
// ファイルの外の端を寄せると、隣のセグメントの境目に引かれて、ウィンドウの外のセグメントにウィンドウがかかってしまう。
func (m *Material) snapProgramWindow(w window, fixed bool) window {
	if m.bounds == nil {
		return w
	}
	if !fixed {
		return snapWindow(w, m.bounds, m.boundsDuration, m.Times[0], m.offset)
	}
	total := frameTime(m.Times, m.Fps, len(m.Times))
	inside := func(at float64) bool { return at > 0 && at < total }
	start, end := w.start, w.end
	if inside(w.start) {
		start = snapEdge(w.start, m.bounds, m.boundsDuration, m.Times[0], m.offset, func(at float64) bool { return at >= 0 && at < w.end })
	}
	if inside(w.end) {
		end = snapEdge(w.end, m.bounds, m.boundsDuration, m.Times[0], m.offset, func(at float64) bool { return at > start })
	}

	return window{start: start, end: end}
}

// outsideWindow は、録画全体で置いた番組のウィンドウの外にあるセグメントの結果として、ファイルの全体を CM にしたものを返す (#1506)。
// ウィンドウの内の時間がないので、CM の割合は数えない (scope を空にする)。
func outsideWindow(m *Material, duration time.Duration, missing []Section) *logoResult {
	return &logoResult{
		sections:    trimMissing([]Section{{Start: 0, End: duration}}, missing),
		missing:     missing,
		duration:    duration,
		scope:       Section{Start: 0, End: 0},
		edgeMissing: edgeMissing(m.Times, &videoInfo{width: 0, height: 0, fps: m.Fps, duration: m.Duration, firstFrame: -1}),
		corner:      m.Corner, box: m.Box, measures: m.Measures, intervals: []logo.Interval{}, times: m.Times, fps: m.Fps,
	}
}

// edgeMissing は、ファイルの始まりから最初のフレームまでと、最後のフレームの終わりからファイルの終わり (ffprobe の長さ) までのうち、
// missingGap 以上空いたものの長さの合計を返す (#1508)。フレームの時刻は、FFmpeg がファイルの始まりを 0 に寄せたものなので、
// 最初のフレームの時刻が、そのまま始まりの空きになる。長さが分からなければ (ffprobe が長さを返さない TS)、終わりの空きは数えない。
func edgeMissing(times []float64, video *videoInfo) time.Duration {
	if len(times) == 0 {
		return 0
	}
	var total time.Duration
	if head := time.Duration(times[0] * float64(time.Second)); head >= missingGap {
		total += head
	}
	if video.duration > 0 {
		end := time.Duration((times[len(times)-1] + 1/video.fps) * float64(time.Second))
		if tail := video.duration - end; tail >= missingGap {
			total += tail
		}
	}

	return total
}

// signalOffset は、局ロゴの見分け方のフレームの時刻に足すと、今の見分け方の基準 (origin の PTS を 0 にした秒) になる量を返す。
// first は最初のフレームの PTS、origin は今の見分け方の時刻の 0 の PTS (どちらも PTS の単位)、firstTime は最初のフレームの、フレームの時刻 (秒)。
// どちらも最初の I フレームなので、ふつうは差がないが、I フレームの探し方を知らない映像では、origin は最初の映像の PES になる。
// フレームの時刻の 0 (FFmpeg がパイプの入力の始まりとしたもの) は、ffprobe で読むファイルの始まりと 0.3 秒ほどずれることがあるので、
// 最初のフレームの PTS どうしでそろえる。PTS は 33 ビットで一周するので、差は一周を考えて求める。
func signalOffset(first, origin int64, firstTime float64) float64 {
	return float64(ts.PTSDiff(origin, first))/ts.PTSClock - firstTime
}

// maxLogoInCMChains は、無音の境目が 15 秒の倍数で続く並び (今の見分け方が CM とするもの) のうち、ロゴが出ていた秒の割合の上限。
// これを超えれば、局ロゴでないもの (CM の間も出し続ける時刻の表示など) を学習したとみなし、ロゴを使わずに見分け直す (#1506、#1508)。
// CM の割合の上限 (maxCMRatio) は、CM が多すぎる結果を破棄するが、ロゴが CM の間も出続けて CM を見落とす結果は破棄されない。
const maxLogoInCMChains = 0.8

// logoInCMChains は、無音の境目が 15 秒の倍数で続く並びのうち、ロゴが出ていた秒の割合を返す。並びの長さの合計が、
// 15 秒の CM 2 本分に満たなければ、確認できないので ok を false にする。割合が上限を超えたときだけ ok を true にする。
func (m *Material) logoInCMChains(intervals []logo.Interval) (float64, bool) {
	shown := m.signalSpans(intervals)
	var total, covered float64
	for _, c := range findChains(m.bounds) {
		a, b := m.bounds[c.first].at, m.bounds[c.last].at
		total += b - a
		for _, s := range shown {
			covered += max(0, min(s.end, b)-max(s.start, a))
		}
	}
	if total < minCMs*cmUnit {
		return 0, false
	}
	ratio := covered / total

	return ratio, ratio > maxLogoInCMChains
}

// signalSpans は、ロゴの出ていた区間を、今の見分け方の基準の秒にする。
func (m *Material) signalSpans(intervals []logo.Interval) []span {
	toSignal := func(frame int) float64 {
		t := m.Times[len(m.Times)-1] + 1/m.Fps
		if frame < len(m.Times) {
			t = m.Times[frame]
		}

		return t + m.offset
	}
	shown := make([]span, 0, len(intervals))
	for _, iv := range intervals {
		shown = append(shown, span{start: toSignal(iv.Start), end: toSignal(iv.End)})
	}

	return shown
}

// combine は、ロゴの出ていた区間と、今の見分け方の境目の候補から、本編と CM の並びを選び、CM の区間を、
// 最初のフレームからの時間で返す (#1506)。head は、番組の始まりの、ファイルの始まりからの秒 (分からなければ NaN)。
func (m *Material) combine(intervals []logo.Interval, head float64) []Section {
	// ロゴの区間を、今の見分け方の基準の秒にする。
	shown := m.signalSpans(intervals)
	// CM の区間を、最初のフレームからの時間に戻す。最初のフレームより前と、最後のフレームの後ろは切る。
	origin := m.Times[0] + m.offset
	last := m.Times[len(m.Times)-1] - m.Times[0] + 1/m.Fps
	sections := []Section{}
	// NaN に足しても NaN のままなので、分からないことは変わらない。
	head += m.offset
	for _, s := range combineSections(m.bounds, m.boundsDuration, shown, head) {
		start, end := max(s.start-origin, 0), min(s.end-origin, last)
		if end > start {
			sections = append(sections, Section{Start: seconds(start), End: seconds(end)})
		}
	}

	return sections
}

// complementSections は、ロゴの出ていた区間 intervals の外を、CM の区間にする。times は、フレームごとの時刻 (秒) で、
// 区間の時刻は、最初のフレーム (ファイルの最初の映像) からの時間にする。最後のフレームの終わりは、1 フレーム分 (フレームレート fps) 後とする。
func complementSections(intervals []logo.Interval, times []float64, fps float64) []Section {
	n := len(times)
	at := func(frame int) time.Duration {
		t := 0.0
		if frame < n {
			t = times[frame] - times[0]
		} else if n > 0 {
			t = times[n-1] - times[0] + 1/fps
		}

		return time.Duration(t * float64(time.Second))
	}
	sections := []Section{}
	cursor := 0
	for _, iv := range intervals {
		if iv.Start > cursor {
			sections = append(sections, Section{Start: at(cursor), End: at(iv.Start)})
		}
		cursor = iv.End
	}
	if cursor < n {
		sections = append(sections, Section{Start: at(cursor), End: at(n)})
	}

	return sections
}

// frames は、input の TS を FFmpeg でデコードし、最初の映像に filter を掛けたグレースケールの生のフレームを、size バイトずつ fn に渡す。
// pre は、入力の前に付ける引数。フレームは間引かず増やさない (-fps_mode passthrough)。
// フレームごとの時刻 (秒) を、showinfo の pts_time から読んで返す。フレームが落ちたり、時刻が飛んだりしても、フレームの番号でなく時刻で区間を出すためである。
// progress を渡せば、FFmpeg の -progress のまとまりと、それまでにファイルから流したバイト数を渡す (#1511)。
func (d *LogoDetector) frames(
	ctx context.Context, input *Input, pre []string, filter string, size int, progress func(*ffprogress.Block, int64), fn func([]byte),
) ([]float64, error) {
	// 大きさ 0 のフレームは読んでも先へ進まず読み終わらないので、読まない (#2369)。
	if size <= 0 {
		return nil, fmt.Errorf("invalid frame size: %d", size)
	}
	file, err := input.open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	args := append([]string{"-nostdin", "-hide_banner", "-nostats", "-progress", "pipe:2", "-loglevel", "info"}, pre...)
	video, _ := input.streams()
	args = append(args, "-f", "mpegts", "-i", "pipe:0", "-map", "0:"+video, "-vf", filter+",showinfo",
		"-fps_mode", "passthrough", "-f", "rawvideo", "pipe:1")
	cmd := exec.CommandContext(ctx, ffmpegCommand, args...)
	// 録画をディスクから読むのはこのプロセスなので、読む I/O も最低の優先度にする (設計書 6.1)。
	src := &countingReader{r: d.lowerer.Reader(file), n: atomic.Int64{}}
	cmd.Stdin = src
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("failed to open the FFmpeg stdout: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("failed to open the FFmpeg stderr: %w", err)
	}
	if err := d.lowerer.Start(cmd); err != nil {
		return nil, fmt.Errorf("failed to start FFmpeg: %w", err)
	}
	var wg sync.WaitGroup
	var log *frameLog
	onBlock := func(*ffprogress.Block) {}
	if progress != nil {
		onBlock = func(b *ffprogress.Block) { progress(b, src.n.Load()) }
	}
	wg.Go(func() { log = parseFrameLog(stderr, onBlock) })
	r := bufio.NewReaderSize(stdout, rawReadBuffer)
	buf := make([]byte, size)
	// 止められたら、読むのをやめる。FFmpeg は exec.CommandContext が止める (#2369)。
	for ctx.Err() == nil {
		if _, err := io.ReadFull(r, buf); err != nil {
			break
		}
		fn(buf)
	}
	wg.Wait()
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("failed to read the frames with FFmpeg: %w: %s", err, strings.Join(log.tail, "; "))
	}
	// FFmpeg が読み終えた後に止められたときも、途中までのフレームを返さない。
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return log.times, nil
}

// frameLog は、FFmpeg の標準エラー出力から読んだもの。
type frameLog struct {
	// times は、showinfo が出したフレームごとの時刻 (秒)。
	times []float64
	// tail は、そのほかの最後の数行。失敗したときのエラーに含める。
	tail []string
}

// showinfoFrame は、showinfo が出すフレームの行の、フレームの番号と時刻 (秒) の組。
var showinfoFrame = regexp.MustCompile(`n:\s*(\d+)\s+pts:\s*\S+\s+pts_time:(-?[0-9.]+(?:e[+-]?[0-9]+)?)`)

// parseFrameLog は、FFmpeg の標準エラー出力から、showinfo のフレームの時刻と、-progress のまとまりを読む。
//
// FFmpeg は、ログの先頭 ([Parsed_showinfo_N @ 0x...]) と本文を別々に書くので、その間に -progress のまとまりが入ることがある。
// そのときは、時刻の入った本文が progress=continue の行の後ろにつながる。行の先頭で見分けると、その時刻を落とし、
// フレームと時刻の数が合わなくなる (#1800)。そこで、行のどこにあってもフレームの番号と時刻の組を拾い、フレームの番号で並べる。
// 組を取り除いた残りは、-progress の行やほかのログとして読む。
func parseFrameLog(r io.Reader, onBlock func(*ffprogress.Block)) *frameLog {
	log := &frameLog{times: []float64{}, tail: []string{}}
	byFrame := map[int]float64{}
	parser := ffprogress.NewParser(onBlock, func(line string) {
		log.tail = append(log.tail, line)
		if len(log.tail) > maxStderrLines {
			log.tail = log.tail[1:]
		}
	})
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			matches := showinfoFrame.FindAllStringSubmatch(line, -1)
			for _, m := range matches {
				n, nerr := strconv.Atoi(m[1])
				t, terr := strconv.ParseFloat(m[2], 64)
				if nerr == nil && terr == nil {
					byFrame[n] = t
				}
			}
			switch {
			case len(matches) > 0:
				_, _ = parser.Write([]byte(showinfoFrame.ReplaceAllString(line, "")))
			case strings.Contains(line, "Parsed_showinfo"):
				// showinfo がフレームごとに出す、ほかの行 (色の情報など)。
			default:
				_, _ = parser.Write([]byte(line))
			}
		}
		// 読み残すと FFmpeg が書き込みで止まるので、最後まで読む。
		if err != nil {
			break
		}
	}
	parser.Flush()
	// フレームの番号の順に並べる。番号の範囲を回すと、ログに紛れた大きな番号で長く回るので、拾った番号だけを並べ替える。
	// 抜けた番号があれば、フレームと時刻の数が合わなくなり、ロゴを使わずに見分け直す。
	frames := slices.Sorted(maps.Keys(byFrame))
	for _, n := range frames {
		log.times = append(log.times, byFrame[n])
	}

	return log
}

// videoInfo は、録画の最初の映像の大きさと速さと、録画の長さ。
type videoInfo struct {
	width    int
	height   int
	fps      float64
	duration time.Duration
	// firstFrame は、ffprobe で読んだ最初のフレームの PTS (90kHz の単位)。今の見分け方の材料と、時刻の基準をそろえるのに使う (#1506)。
	// 分からなければ -1。
	firstFrame int64
}

// probeVideo は、ffprobe で、input の最初の映像の大きさと速さと、録画の長さと、最初のフレームの PTS を読む。
func probeVideo(ctx context.Context, input *Input) (*videoInfo, error) {
	source := probeSource(input)
	video, _ := input.streams()
	out, err := runProbe(exec.CommandContext(ctx, ffprobeCommand, "-v", "error", "-select_streams", video,
		"-show_entries", "stream=width,height,avg_frame_rate:format=duration", "-of", "json", "-f", "mpegts", "-i", source), input)
	if err != nil {
		return nil, fmt.Errorf("failed to probe the recording with ffprobe: %w", err)
	}
	var probed struct {
		Streams []struct {
			Width        int    `json:"width"`
			Height       int    `json:"height"`
			AvgFrameRate string `json:"avg_frame_rate"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &probed); err != nil {
		return nil, fmt.Errorf("failed to decode the ffprobe output: %w", err)
	}
	if len(probed.Streams) == 0 || probed.Streams[0].Width == 0 || probed.Streams[0].Height == 0 {
		return nil, ErrNoVideo
	}
	s := probed.Streams[0]
	fps := frameRate(s.AvgFrameRate)
	if fps <= 0 {
		return nil, fmt.Errorf("%w: unknown frame rate %q", ErrNoVideo, s.AvgFrameRate)
	}
	seconds, _ := strconv.ParseFloat(probed.Format.Duration, 64)
	duration := time.Duration(seconds * float64(time.Second))
	if input.Open != nil {
		// パイプで渡した頭の部分の長さでなく、ファイルの長さにする。
		duration = input.Duration
	}

	return &videoInfo{
		width: s.Width, height: s.Height, fps: fps, duration: duration,
		firstFrame: probeFirstFrame(ctx, input),
	}, nil
}

// probeBytes は、パイプで ffprobe に渡す、ファイルの先頭の大きさ。映像の大きさと速さ、最初のフレームを読むには足りる。
const probeBytes = 32 << 20

// probeSource は、ffprobe に読ませる入力。Open で渡すファイルは、パイプで渡す。
func probeSource(input *Input) string {
	if input.Open != nil {
		return "pipe:0"
	}

	return input.Path
}

// runProbe は、ffprobe の cmd を動かし、標準出力を返す。Open で渡すファイルは、頭の probeBytes だけを標準入力に流す。
func runProbe(cmd *exec.Cmd, input *Input) ([]byte, error) {
	if input.Open != nil {
		file, err := input.open()
		if err != nil {
			return nil, err
		}
		defer func() { _ = file.Close() }()
		cmd.Stdin = io.LimitReader(file, probeBytes)
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to run ffprobe: %w", err)
	}

	return out, nil
}

// probeFirstFrame は、ffprobe で、path の最初の映像の、最初にデコードできたフレームの PTS (90kHz の単位) を読む。
// 読めなければ (止められた、PTS が N/A など)、-1 を返し、今の見分け方の材料と組み合わせない。
// 頭の 2 秒だけを読む。最初の I フレームより前の PES はデコードできないので、最初のフレームは、局ロゴの見分け方の最初のフレームと同じになる。
func probeFirstFrame(ctx context.Context, input *Input) int64 {
	source := probeSource(input)
	video, _ := input.streams()
	out, err := runProbe(exec.CommandContext(ctx, ffprobeCommand, "-v", "error", "-select_streams", video, "-read_intervals", "%+2",
		"-show_entries", "frame=pts", "-of", "csv=p=0", "-f", "mpegts", "-i", source), input)
	if err != nil {
		return -1
	}
	line, _, _ := strings.Cut(string(out), "\n")
	pts, err := strconv.ParseInt(strings.Trim(strings.TrimSpace(line), ","), 10, 64)
	if err != nil || pts < 0 {
		return -1
	}

	return pts
}

// frameRate は、ffprobe の "30000/1001" の形の速さを数にする。読めなければ 0 を返す。
func frameRate(s string) float64 {
	num, den, ok := strings.Cut(s, "/")
	n, err1 := strconv.ParseFloat(num, 64)
	if !ok {
		if err1 != nil {
			return 0
		}

		return n
	}
	d, err2 := strconv.ParseFloat(den, 64)
	if err1 != nil || err2 != nil || d == 0 {
		return 0
	}

	return n / d
}
