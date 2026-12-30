// Package cmdetect は、録画の中の CM の区間を見分ける (設計書 6.1、#479)。
//
// 見分け方は Detector で差し替えられる。FFmpeg の無音の検出とシーンの切り替わりに、TS の中の手掛かりを合わせる FFmpegDetector (既定) と、
// 録画ごとに局ロゴを学習し、ロゴの出ていない所を CM とみなす LogoDetector (#1505) がある。どちらも外部のツールを使わない。
// 見分けた区間は、Detector の名前とバージョンと一緒に DB に残すので、Detector を修正したら、バージョンを上げて録り直さずに見分け直せる。
package cmdetect

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/SlashNephy/kotatsu/internal/lib/ffprogress"
	"github.com/SlashNephy/kotatsu/internal/lib/sharedfile"
)

// Section は、CM とみなした区間。Start と End は、ファイルの最初の映像からの時間。
type Section struct {
	Start time.Duration
	End   time.Duration
}

// Input は、Detector に渡す録画ファイル。
type Input struct {
	// Path は、TS のファイルのパス。
	Path string
	// ServiceID は、録画したサービスの ID (program_number)。TS の PAT と PMT から、そのサービスの映像と音声の PID を取得するのに使う。
	// 録画は、代表画像と同じく、録画したサービスだけの TS であることを前提にする。
	ServiceID uint16
	// Progress は、FFmpeg の -progress のまとまり b と、それまでにファイルから FFmpeg に流したバイト数 read を受け取る (#1511)。
	// nil なら受け取らない。
	Progress func(b *ffprogress.Block, read int64)
	// Program は、録画した番組の、番組表の時刻 (#1506)。分からないか、使わないときは nil。
	Program *Program
	// Open は、TS のファイルを開く。nil なら Path を開く。ローカルのパスのないファイル (ライブラリのファイル。#1734) で使う。
	// Path は、ログに出す名前にだけ使う。
	Open func() (io.ReadSeekCloser, error)
	// Duration は、TS の長さ。Open で渡すファイルは、ffprobe が終わりまで読めないので、インデックスから求めて渡す。Open が nil なら使わない。
	Duration time.Duration
	// Gaps は、録画の途切れた区間のうち、ファイルの途中に入るもの。時刻はファイルを書き始めた日時からの時間。
	// 引き継ぎや再起動で分かれたセグメントをつないだファイルでは、途中に入る (設計書 5.4)。なければ空。
	Gaps []Section
}

// streams は、FFmpeg に読ませる映像と音声のストリームの指定 (入力の番号を除いたもの)。録画は、録画したサービスだけの TS なので
// (代表画像と同じく)、最初の映像と音声を読む。Open で渡すファイル (ライブラリのファイル) は、ほかのソフトで丸ごと録った、
// 複数のサービスを含む TS のこともあるので、ServiceID の番組 (MPEG-TS の program_number) の最初の映像と音声を読む。
func (in *Input) streams() (string, string) {
	if in.Open != nil && in.ServiceID != 0 {
		program := fmt.Sprintf("p:%d:", in.ServiceID)

		return program + "v:0", program + "a:0"
	}

	return "v:0", "a:0"
}

// filterGraph は、映像を縮めてシーンの切り替わりを、音声から無音の区間を探す FFmpeg のフィルター。
// 切り替わりの時刻を出すだけで、フレームはすべて出力に流す。切り替わったフレームだけを流すと、切り替わりが 1 つもない映像で
// 出力に何も届かず、FFmpeg がエンコーダーを開けずに失敗する (#3424)。
func filterGraph(input *Input) string {
	video, audio := input.streams()

	return "[0:" + video + "]scale=160:90,scdet=threshold=" + sceneThreshold +
		",metadata=print:key=lavfi.scd.time:file=pipe\\\\:1[v];" +
		"[0:" + audio + "]silencedetect=noise=" + silenceNoise + ":d=" + silenceDuration + "[a]"
}

// open は、TS のファイルを開く。
func (in *Input) open() (io.ReadCloser, error) {
	if in.Open != nil {
		file, err := in.Open()
		if err != nil {
			return nil, fmt.Errorf("failed to open the file: %w", err)
		}

		return file, nil
	}
	file, err := sharedfile.Open(in.Path)
	if err != nil {
		return nil, fmt.Errorf("failed to open the recording file: %w", err)
	}

	return file, nil
}

//go:generate go tool mockgen -typed -destination=mock_detector_test.go -package=cmdetect_test . Detector

// Detector は、録画ファイルから CM の区間を見分ける。
type Detector interface {
	// Name は、DB に残す、見分け方の名前。
	Name() string
	// Version は、見分け方のバージョン。見分け方を変えたら上げる。
	Version() int32
	// Detect は、input のファイルの CM の区間を、始まりの順に返す。見つからなければ空のスライスを返す。
	Detect(ctx context.Context, input *Input) ([]Section, error)
}

// Report は、見分けた結果の添え書き (#1508)。DB に残し、録画の詳細に出す。
type Report struct {
	// Note は、いつもの見分け方で決められなかった理由。決められたら空。
	Note string
	// Missing は、映像の欠け (映像をデコードできなかった所) の長さの合計。
	Missing time.Duration
}

// Reporter は、区間と一緒に、見分けた結果の添え書きを返せる Detector (#1508)。
type Reporter interface {
	// DetectWithReport は、Detect と同じ区間と、その添え書きを返す。
	DetectWithReport(ctx context.Context, input *Input) ([]Section, *Report, error)
}

// MaterialDetector は、見分けた材料を残し、材料から読み直さずに判定し直せる Detector (#1507)。
type MaterialDetector interface {
	// DetectWithMaterial は、区間と添え書きと、判定し直すための材料を返す。材料を残せない回は nil を返す。
	DetectWithMaterial(ctx context.Context, input *Input) ([]Section, *Report, *Material, error)
	// Redetect は、材料から判定し直す。program は、Input.Program と同じ番組の時刻。材料だけでは決められなければ、ok を false にする。
	Redetect(material *Material, program *Program) (sections []Section, report *Report, ok bool)
}

// WindowDetector は、セグメントが分かれた録画に、録画全体で番組のウィンドウを置ける MaterialDetector (#1506)。
// セグメントごとに見分けた後、材料からウィンドウを置き、セグメントごとの番組の時刻 (Program.Fixed) で判定し直す。
type WindowDetector interface {
	// ProgramWindows は、セグメントごとの材料 materials と、ファイルの始まりの時刻 starts から、録画全体で番組のウィンドウを置き、
	// セグメントごとに Redetect に渡す番組の時刻を返す。starts と program.Start は、録画を始めた日時からの時間にする。
	// 置けなければ ok を false にする。
	ProgramWindows(materials []*Material, starts []time.Duration, program *Program) (programs []*Program, ok bool)
}
