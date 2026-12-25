// Package thumbnail は、録画のインデックスから I フレームの位置を引き、代表画像と、シークバー用のプレビュー画像を作る (設計書 6.1)。
//
// 画像は、I フレームから始まる TS の一部を FFmpeg に渡し、最初のフレームを 1 枚取り出して作る。
// 録画全体をデコードしないので、長い録画でも速く作れる。プレビュー画像は、一定間隔のフレームを 1 枚のタイル画像にまとめる。
package thumbnail

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"io"
	"math"
	"slices"
	"time"

	"github.com/SlashNephy/kotatsu/internal/lib/sharedfile"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

const (
	// ThumbnailWidth と ThumbnailHeight は、代表画像の大きさ。16:9 に収め、余白は黒で埋める。
	// FFmpeg に渡すフィルター (thumbnailFilter、tileFilter) の大きさと揃える。
	ThumbnailWidth  = 480
	ThumbnailHeight = 270
	// TileWidth と TileHeight は、プレビュー画像の 1 フレームの大きさ。
	TileWidth  = 320
	TileHeight = 180
	// Columns は、プレビュー画像の 1 行のフレームの数。
	Columns = 10
	// MaxFrames は、プレビュー画像のフレームの数の上限。長い録画では、間隔を広げて収める。
	MaxFrames = 100
	// DefaultInterval は、プレビュー画像のフレームの間隔の下限。
	DefaultInterval = 10 * time.Second
	// ThumbnailPosition は、代表画像にするフレームの位置 (録画の長さに対する割合)。
	// 録画の先頭は、前の番組の終わりや CM のことが多いので、少し入ったところにする。
	ThumbnailPosition = 0.25
	// chunkSize は、1 枚を取り出すのに FFmpeg へ渡す TS の大きさの上限。GOP 1 つ分 (地上波で 1 MiB ほど) より十分に大きくする。
	chunkSize = 4 << 20
	// jpegQuality は、プレビュー画像を JPEG にするときの品質。
	jpegQuality = 80
	// thumbnailAttempts は、代表画像を取り出せなかったときに、後ろの I フレームで再試行する回数。
	thumbnailAttempts = 3
	// avoidMargin は、代表画像に選ばない区間 (Options.Avoid) の前後に足す余白。CM の区間の境目は無音で決めるので、
	// 境目のすぐ外の I フレームには、CM の絵が残っていることがある (#1810)。
	avoidMargin = time.Second
	// LiveThumbnailLag は、録画中の録画の代表画像 (#1236) を、書いた終わりからどれだけ前の I フレームから作るか。
	// 終わりの I フレームは、GOP の続きをまだ書いていないことがあるので、少し前にする。
	LiveThumbnailLag = 10 * time.Second
	// StartThumbnailDelay は、録画中の録画の最初の代表画像を、番組の放送予定の始まりからどれだけ後の I フレームから作るか。
	// 録画は開始マージンの分だけ早く書き始めるので、録画の先頭は前の番組の終わりや CM のことが多い。番組に入ったところから作る。
	StartThumbnailDelay = 5 * time.Second
)

var (
	// ErrNoKeyframe は、インデックスに I フレームがないので、画像を作れないことを表す。
	ErrNoKeyframe = errors.New("the recording has no keyframe in its index")
	// ErrNoFrame は、どの I フレームからも、画像を取り出せなかったことを表す。
	ErrNoFrame = errors.New("failed to extract any frame from the recording")
)

//go:generate go tool go-enum --values --nocomments

// Size は、取り出すフレームの大きさ。
//
// ENUM(
// Thumbnail // 代表画像の大きさ (ThumbnailWidth × ThumbnailHeight)。
// Tile // プレビュー画像の 1 フレームの大きさ (TileWidth × TileHeight)。
// )
type Size int

// Extractor は、TS の最初のキーフレームを、size の大きさに収めた JPEG にする。
type Extractor interface {
	Extract(ctx context.Context, r io.Reader, size Size) ([]byte, error)
}

// Segment は、録画の 1 つのセグメントのファイルと、そのインデックス。
type Segment struct {
	// Path は、セグメントのファイルの絶対パス。
	Path string
	// Start は、録画の始まりから、このセグメントの始まりまでの時間。
	Start time.Duration
	Index []ts.IndexEntry
	// Open は、Path の代わりにファイルを開く。ライブラリのファイル (#1734) のように、ライブラリの口 (medialib) で読むのに使う。
	// nil なら Path を開く。
	Open func() (io.ReadSeekCloser, error)
}

// Manifest は、プレビュー画像のフレームの並びの説明。画面は、これを見て、シークバーの位置に合うフレームを切り出す。
type Manifest struct {
	// Width と Height は、1 フレームの大きさ。
	Width  int `json:"width"`
	Height int `json:"height"`
	// Columns は、1 行のフレームの数。フレームは、左上から右へ、行が埋まったら次の行へ並べる。
	Columns int `json:"columns"`
	// Times は、各フレームの、録画の始まりからの時間 (秒)。
	Times []float64 `json:"times"`
}

// Frame は、プレビュー画像から切り出す 1 フレームの位置と、プレビュー画像全体の大きさ (ピクセル)。
type Frame struct {
	X, Y          int
	Width, Height int
	// SheetWidth と SheetHeight は、プレビュー画像全体の大きさ。
	SheetWidth, SheetHeight int
}

// Frame は、index 番目のフレームの位置を返す。そのフレームがなければ false を返す。
// フレームは、左上から右へ Columns 個ずつ並ぶ。Columns 個より少なければ、プレビュー画像の幅はその数のフレームの幅になる。
// 画面 (frontend/src/recordings/previewFrame.ts) も、同じ並べ方で切り出す。
func (m *Manifest) Frame(index int) (Frame, bool) {
	count := len(m.Times)
	if m.Columns <= 0 || index < 0 || index >= count {
		return Frame{X: 0, Y: 0, Width: 0, Height: 0, SheetWidth: 0, SheetHeight: 0}, false
	}
	rows := (count + m.Columns - 1) / m.Columns

	return Frame{
		X: index % m.Columns * m.Width, Y: index / m.Columns * m.Height,
		Width: m.Width, Height: m.Height,
		SheetWidth: min(count, m.Columns) * m.Width, SheetHeight: rows * m.Height,
	}, true
}

// FrameBefore は、position 以前で、いちばん近いフレームの番号を返す。position より前にフレームがなければ false を返す。
// 後のフレームは選ばないので、まだ見ていない場面を見せない。Times は小さい順に並んでいる。
func (m *Manifest) FrameBefore(position time.Duration) (int, bool) {
	i, found := slices.BinarySearch(m.Times, position.Seconds())
	if found {
		return i, true
	}
	if i == 0 {
		return 0, false
	}

	return i - 1, true
}

// Result は、作った画像。
type Result struct {
	// Thumbnail は、代表画像の JPEG。
	Thumbnail []byte
	// Preview は、プレビュー画像の JPEG。作らないときは nil。
	Preview []byte
	// Manifest は、プレビュー画像の説明。作らないときは nil。
	Manifest *Manifest
}

// Options は Generator の設定。
type Options struct {
	// Preview は、プレビュー画像を作るかどうか。低スペック機では、無効にできる。
	Preview bool
	// Interval は、プレビュー画像のフレームの間隔の下限。0 なら DefaultInterval。
	Interval time.Duration
	// Latest は、代表画像を、録画の長さの ThumbnailPosition の位置ではなく、書いた終わりの近くから作るかどうか。
	// 録画中の録画の、今の様子を示すのに使う (#1236)。
	Latest bool
	// Avoid は、代表画像に選ばない区間 (CM の区間、#1810)。時間は、Segment.Start と同じく最初のセグメントの始まりからで、
	// 途切れた区間も含めて数える。区間の外に I フレームがなければ、区間を気にせずに選ぶ。Latest と At では使わない。
	Avoid []Span
	// At は、代表画像を、この時間に最も近い I フレームから作るかどうか。時間は、Avoid と同じく最初のセグメントの始まりからで、
	// 途切れた区間も含めて数える。録画中の録画の、番組の始まりの代表画像に使う。nil なら使わない。Latest より優先する。
	At *time.Duration
}

// Span は、録画の始まりからの時間の区間 [Start, End)。
type Span struct {
	Start, End time.Duration
}

// Generator は、録画の代表画像とプレビュー画像を作る。
type Generator struct {
	extractor Extractor
	opts      Options
}

// NewGenerator は Generator を返す。opts が nil なら、プレビュー画像も、既定の間隔で作る。
func NewGenerator(extractor Extractor, opts *Options) *Generator {
	o := Options{Preview: true, Interval: DefaultInterval, Latest: false, Avoid: nil, At: nil}
	if opts != nil {
		o = *opts
	}
	if o.Interval <= 0 {
		o.Interval = DefaultInterval
	}

	return &Generator{extractor: extractor, opts: o}
}

// keyframe は、録画の中の 1 つの I フレームの位置。
type keyframe struct {
	segment int
	offset  int64
	// at は、録画の始まりからの時間。途切れた区間を含めない (再生の時間)。
	at time.Duration
	// wall は、録画の始まりからの時間。途切れた区間も含めて数える (CM の区間と同じ数え方)。
	wall time.Duration
}

// Generate は、セグメントのインデックスから I フレームを選び、代表画像と、設定していればプレビュー画像を作る。
func (g *Generator) Generate(ctx context.Context, segments []Segment) (*Result, error) {
	keyframes := keyframesOf(segments)
	if len(keyframes) == 0 {
		return nil, ErrNoKeyframe
	}
	thumbnail, err := g.thumbnail(ctx, segments, keyframes)
	if err != nil {
		return nil, err
	}
	result := &Result{Thumbnail: thumbnail, Preview: nil, Manifest: nil}
	if !g.opts.Preview {
		return result, nil
	}
	result.Preview, result.Manifest, err = g.preview(ctx, segments, keyframes)
	if err != nil {
		return nil, err
	}

	return result, nil
}

// thumbnail は、録画の ThumbnailPosition の位置に最も近い I フレームから、代表画像を作る。
// Avoid の区間 (CM) にかかる I フレームは選ばず、区間の外で最も近いものにする (#1810)。
// 取り出せなければ、後ろの I フレームで再試行する。Latest なら、書いた終わりの LiveThumbnailLag 前に最も近い I フレームから作り、
// 取り出せなければ、前の I フレームで再試行する (後ろは、まだ書き終えていないことがあるため)。
// At なら、その時間 (途切れた区間も含めて数える) に最も近い I フレームから作り、取り出せなければ後ろの I フレームで再試行する
// (前は、前の番組の終わりのことがあるため)。
func (g *Generator) thumbnail(ctx context.Context, segments []Segment, keyframes []keyframe) ([]byte, error) {
	duration := keyframes[len(keyframes)-1].at
	target, step := time.Duration(float64(duration)*ThumbnailPosition), 1
	usable := func(int) bool { return true }
	var start int
	switch {
	case g.opts.At != nil:
		start = nearestWall(keyframes, *g.opts.At)
	case g.opts.Latest:
		target, step = max(duration-LiveThumbnailLag, 0), -1
		start = nearest(keyframes, target, usable)
	default:
		if outside := g.outsideAvoid(keyframes); slices.Contains(outside, true) {
			usable = func(i int) bool { return outside[i] }
		}
		start = nearest(keyframes, target, usable)
	}
	errs := []error{}
	for i, attempt := start, 0; i >= 0 && i < len(keyframes) && attempt < thumbnailAttempts; i += step {
		if !usable(i) {
			continue
		}
		attempt++
		frame, err := g.extract(ctx, segments, keyframes[i], SizeThumbnail)
		if err == nil {
			return frame, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		errs = append(errs, err)
	}

	return nil, fmt.Errorf("%w: %w", ErrNoFrame, errors.Join(errs...))
}

// outsideAvoid は、I フレームごとに、Avoid のどの区間 (前後に avoidMargin を足したもの) にもかからないかを返す。
func (g *Generator) outsideAvoid(keyframes []keyframe) []bool {
	outside := make([]bool, len(keyframes))
	for i := range keyframes {
		outside[i] = !slices.ContainsFunc(g.opts.Avoid, func(span Span) bool {
			return keyframes[i].wall >= span.Start-avoidMargin && keyframes[i].wall < span.End+avoidMargin
		})
	}

	return outside
}

// preview は、一定間隔の I フレームから取り出したフレームを、1 枚のタイル画像にまとめる。
// 間隔は Interval を下限に、フレームが MaxFrames に収まるよう広げる。取り出せなかったフレームは飛ばす。
func (g *Generator) preview(ctx context.Context, segments []Segment, keyframes []keyframe) ([]byte, *Manifest, error) {
	duration := keyframes[len(keyframes)-1].at
	interval := max(g.opts.Interval, time.Duration(math.Ceil(float64(duration)/MaxFrames)))
	frames := []image.Image{}
	manifest := &Manifest{Width: TileWidth, Height: TileHeight, Columns: Columns, Times: []float64{}}
	last := -1
	errs := []error{}
	for target := time.Duration(0); target <= duration && len(frames) < MaxFrames; target += interval {
		i := nearest(keyframes, target, func(int) bool { return true })
		// I フレームの間隔が、プレビュー画像のフレームの間隔より広ければ、同じ I フレームを二度使わない。
		if i == last {
			continue
		}
		last = i
		data, err := g.extract(ctx, segments, keyframes[i], SizeTile)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			errs = append(errs, err)

			continue
		}
		frame, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to decode a preview frame: %w", err))

			continue
		}
		frames = append(frames, frame)
		manifest.Times = append(manifest.Times, keyframes[i].at.Seconds())
	}
	if len(frames) == 0 {
		return nil, nil, fmt.Errorf("%w: %w", ErrNoFrame, errors.Join(errs...))
	}
	preview, err := tile(frames, manifest)
	if err != nil {
		return nil, nil, err
	}

	return preview, manifest, nil
}

// extract は、I フレームから始まる TS の一部を、Extractor に渡して 1 枚にする。
func (g *Generator) extract(ctx context.Context, segments []Segment, k keyframe, size Size) ([]byte, error) {
	var file io.ReadSeekCloser
	var err error
	if open := segments[k.segment].Open; open != nil {
		file, err = open()
	} else {
		file, err = sharedfile.Open(segments[k.segment].Path)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to open the segment: %w", err)
	}
	defer file.Close()
	if _, err := file.Seek(k.offset, io.SeekStart); err != nil {
		return nil, fmt.Errorf("failed to seek the segment: %w", err)
	}

	return g.extractor.Extract(ctx, io.LimitReader(file, chunkSize), size)
}

// keyframesOf は、セグメントのインデックスを、録画の始まりからの時間の順に並べる。
// 放送の PTS が途中で飛んだり、セグメントの時間が重なったりしても、時間の順に並べ直す。
// 時間は、再生と同じく、途切れた区間を含めない (設計書 7.2)。プレビュー画像のフレームを、シークバーの位置に合わせるためである。
// 並べた I フレームの間が ts.MaxKeyframeInterval より空いていたら、間で途切れたので、直前の I フレームの間隔だけ進める。
// セグメントの始まりからの時間は前の I フレームからの PTS の差を足して求める。最初の I フレームからの差を直に求めると、
// 差が半周 (約 13 時間 15 分) を超えたところで負の側に回り込み、後の I フレームが先頭に並ぶ (#2318)。
// セグメントの途中で PTS が戻ったら、間で途切れたので、直前の I フレームの間隔だけ進める。戻ったまま足すと、後の I フレームが前に混ざる。
func keyframesOf(segments []Segment) []keyframe {
	keyframes := []keyframe{}
	for i := range segments {
		var ticks int64
		step := int64(ts.DefaultKeyframeInterval) * ts.PTSClock / int64(time.Second)
		for j, entry := range segments[i].Index {
			if j > 0 {
				d := ts.PTSDiff(segments[i].Index[j-1].PTS, entry.PTS)
				switch {
				case d <= 0:
					d = step
				case d <= int64(ts.MaxKeyframeInterval)*ts.PTSClock/int64(time.Second):
					step = d
				}
				ticks += d
			}
			// ティックの数に time.Second をそのまま掛けると、約 28 時間 28 分で int64 の範囲を超えるので、秒と秒未満に分けて掛ける。
			at := segments[i].Start + time.Duration(ticks/ts.PTSClock)*time.Second + time.Duration(ticks%ts.PTSClock)*time.Second/ts.PTSClock
			keyframes = append(keyframes, keyframe{segment: i, offset: entry.Offset, at: at, wall: at})
		}
	}
	slices.SortStableFunc(keyframes, func(a, b keyframe) int { return cmp.Compare(a.at, b.at) })
	var removed time.Duration
	interval := ts.DefaultKeyframeInterval
	for i := 1; i < len(keyframes); i++ {
		d := keyframes[i].at - removed - keyframes[i-1].at
		switch {
		case d > ts.MaxKeyframeInterval:
			removed += d - interval
		case d > 0:
			interval = d
		}
		keyframes[i].at -= removed
	}

	return keyframes
}

// nearest は、usable な I フレームのうち、時間 target に最も近いものの添え字を返す。usable なものがなければ -1 を返す。
// keyframes は時間の順に並んでいる。
func nearest(keyframes []keyframe, target time.Duration, usable func(int) bool) int {
	best := -1
	for i := range keyframes {
		if usable(i) && (best < 0 || (keyframes[i].at-target).Abs() < (keyframes[best].at-target).Abs()) {
			best = i
		}
	}

	return best
}

// nearestWall は、途切れた区間も含めて数えた時間 (keyframe.wall) が target に最も近い I フレームの添え字を返す。
// keyframes は空でないものを渡す。
func nearestWall(keyframes []keyframe, target time.Duration) int {
	best := 0
	for i := range keyframes {
		if (keyframes[i].wall - target).Abs() < (keyframes[best].wall - target).Abs() {
			best = i
		}
	}

	return best
}

// tile は、フレームを、manifest の並べ方 (Manifest.Frame) で 1 枚の JPEG にする。フレームは TileWidth × TileHeight に収めてある。
func tile(frames []image.Image, manifest *Manifest) ([]byte, error) {
	first, ok := manifest.Frame(0)
	if !ok {
		return nil, ErrNoFrame
	}
	canvas := image.NewRGBA(image.Rect(0, 0, first.SheetWidth, first.SheetHeight))
	for i, frame := range frames {
		f, ok := manifest.Frame(i)
		if !ok {
			return nil, fmt.Errorf("the manifest has no frame %d", i)
		}
		at := image.Pt(f.X, f.Y)
		draw.Draw(canvas, image.Rectangle{Min: at, Max: at.Add(image.Pt(f.Width, f.Height))}, frame, frame.Bounds().Min, draw.Src)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, canvas, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, fmt.Errorf("failed to encode the preview: %w", err)
	}

	return buf.Bytes(), nil
}
