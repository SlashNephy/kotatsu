// Package transcode は、録画を終えた後に、録画を変換して MP4 を足す (#1253、設計書 6.1)。
// 元の TS は残し、変換した MP4 は、録画の「その他のファイル」として記録する。
package transcode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/lib/procprio"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
)

const (
	// ffmpegCommand は、変換に使う FFmpeg のコマンド。
	ffmpegCommand = "ffmpeg"
	// audioBitrate は、音声のビットレート (kbps)。ファイルに残すので、ライブ視聴 (kyusu) より高くする。
	audioBitrate = 192
	// stderrLimit は、失敗の説明に添える FFmpeg の標準エラー出力の長さ。
	stderrLimit = 4096
	// waitDelay は、FFmpeg を止めてから、標準出力を読み終えるまで待つ時間の上限。FFmpeg が作った子プロセスが出力を握ったままでも、
	// ジョブを終えられるようにする。
	waitDelay = 10 * time.Second
)

// ErrFFmpegNotFound は、FFmpeg が見つからないことを表す。
var ErrFFmpegNotFound = errors.New("FFmpeg is not found")

// Encoder は、TS を読んで MP4 を書く。
type Encoder interface {
	// Encode は、src の TS を、preset の画質の MP4 にして out に書く。progress には、FFmpeg の -progress の出力を書く。
	// output は、インターレースの映像から、フレームをどう作って出すか (#1509、#3433)。
	Encode(ctx context.Context, src io.Reader, preset *kyusu.Preset, output kyusu.FrameOutput, out string, progress io.Writer) error
	// ProbeFrameRate は、TS のファイル path の最初の映像のフレームレートを読む。読めなければ 0 を返す。
	// 録画の映像の形式に、フレームレートがないとき (HEVC) に、進み具合の見込みのフレーム数を求めるのに使う (#1511)。
	ProbeFrameRate(ctx context.Context, path string) (float64, error)
	// MeasureFields は、TS のファイル path の、offset から length の間の、フィールドどうしの輝度の差を計測する (#1509)。
	// 出すフレームレートを自動で選ぶときに、映像が 24p 系、30p、60i のどれかを見分けるのに使う。
	MeasureFields(ctx context.Context, path string, offset, length time.Duration) (*FieldDiffs, error)
}

// FFmpegEncoder は、FFmpeg で変換する。映像のエンコーダーは、kyusu と同じ設定 (config.Kyusu の encoder) を使う。
// 録画の後処理なので、OS の最低の優先度で動かし、ライブ視聴の変換 (kyusu) に CPU を譲る (#1511)。
type FFmpegEncoder struct {
	cfg     *config.Kyusu
	lowerer *procprio.Lowerer
	// env は、変換する FFmpeg に渡す環境変数。nil なら、Kotatsu の環境変数を引き継ぐ (kyusu.CUDACacheEnv)。
	env []string
}

var _ Encoder = new(FFmpegEncoder)

// NewFFmpegEncoder は FFmpegEncoder を返す。FFmpeg がなければ ErrFFmpegNotFound を返す。
// ffprobe は、進み具合の見込みにしか使わないので、なくても変換する。
// lowerer は、FFmpeg を最低の優先度で動かす。nil なら、優先度を変えない。
func NewFFmpegEncoder(cfg *config.Kyusu, lowerer *procprio.Lowerer, logger *slog.Logger) (*FFmpegEncoder, error) {
	if _, err := exec.LookPath(ffmpegCommand); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFFmpegNotFound, err)
	}

	return &FFmpegEncoder{cfg: cfg, lowerer: lowerer, env: kyusu.CUDACacheEnv(cfg, logger)}, nil
}

// Encode は、src の TS を、preset の画質の MP4 にして out に書く。-progress の出力は、標準出力から progress に書く。
func (e *FFmpegEncoder) Encode(ctx context.Context, src io.Reader, preset *kyusu.Preset, output kyusu.FrameOutput, out string, progress io.Writer) error {
	// コマンドは定数で、引数は設定のエンコーダーと固定のテーブルの画質、録画のセグメントから作った出力のパスから組み立てる。
	cmd := exec.CommandContext(ctx, ffmpegCommand, FFmpegArgs(e.cfg, preset, output, out)...) //nolint:gosec // G204 の誤検知。理由は上のとおり。
	cmd.Env = e.env
	// 録画をディスクから読むのはこのプロセスなので、読む I/O も最低の優先度にする (設計書 6.1)。
	cmd.Stdin = e.lowerer.Reader(src)
	cmd.Stdout = progress
	cmd.WaitDelay = waitDelay
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{buf: &stderr, limit: stderrLimit}
	if err := e.lowerer.Run(cmd); err != nil {
		if ctx.Err() != nil {
			// ctx のエラーを包まないと、nekonote が止まっただけでも River が失敗とみなし、試した回数に数える。
			return fmt.Errorf("FFmpeg was stopped: %w", ctx.Err())
		}

		return fmt.Errorf("failed to transcode the recording: %w: %s", err, stderr.String())
	}

	return nil
}

func (e *FFmpegEncoder) ProbeFrameRate(ctx context.Context, path string) (float64, error) {
	cmd := exec.CommandContext(ctx, ffprobeCommand, "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=avg_frame_rate,r_frame_rate", "-of", "json", path)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &limitedWriter{buf: &stderr, limit: stderrLimit}
	if err := e.lowerer.Run(cmd); err != nil {
		return 0, fmt.Errorf("failed to probe the frame rate: %w: %s", err, stderr.String())
	}
	var probed struct {
		Streams []struct {
			AvgFrameRate string `json:"avg_frame_rate"`
			RFrameRate   string `json:"r_frame_rate"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &probed); err != nil {
		return 0, fmt.Errorf("failed to decode the ffprobe output: %w", err)
	}
	if len(probed.Streams) == 0 {
		return 0, nil
	}
	if rate := parseRate(probed.Streams[0].AvgFrameRate); rate > 0 {
		return rate, nil
	}

	return parseRate(probed.Streams[0].RFrameRate), nil
}

// parseRate は、ffprobe が出す「30000/1001」の形のフレームレートを読む。読めないか 0/0 なら 0 を返す。
func parseRate(s string) float64 {
	num, den, ok := strings.Cut(s, "/")
	if !ok {
		return 0
	}
	n, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0
	}
	d, err := strconv.ParseFloat(den, 64)
	if err != nil || d == 0 {
		return 0
	}

	return n / d
}

// FFmpegArgs は、標準入力の TS を、preset の画質の MP4 にして out に書く FFmpeg の引数を返す。
// 映像は、kyusu と同じく、x264 と x265 では、CPU の bwdif でインターレースを解除してから縮め、8 ビットにする (設計書 7.3)。
// VAAPI、QSV、NVENC では、kyusu と同じく、復号から縮小までを GPU でする (kyusu.VAAPIVideo、kyusu.QSVVideo、kyusu.NVENCVideo、#1970、#1999、#3434)。
// bwdif は、インターレースのフラグのあるフレームだけを解除する (deint=interlaced)。FrameOutputFields なら、フィールドごとに 1 フレームにし (send_field)、
// kyusu の 60fps の画質と同じく 59.94 fps に固定して、ビットレートを 1.4 倍にする (#1509)。FrameOutputFrames なら、フレームごとに解除する (send_frame)。
// FrameOutputFilm なら、どのエンコーダーでも、CPU で復号して 24p に組み直す (kyusu.FilmFilter、#3433)。縮小とエンコードは、GPU を使う設定なら GPU でする。
// 音声は、最初の音声を AAC にする。MP4 は、先頭にインデックスを置き (faststart)、読み込み終える前から再生できるようにする。
func FFmpegArgs(cfg *config.Kyusu, preset *kyusu.Preset, output kyusu.FrameOutput, out string) []string {
	height := strconv.Itoa(preset.Height)
	deinterlace := "bwdif=0:-1:1"
	bitrate := preset.VideoBitrate
	switch output {
	case kyusu.FrameOutputFields:
		deinterlace = "bwdif=1:-1:1,fps=60000/1001"
		bitrate = bitrate * fieldBitrateNumerator / fieldBitrateDenominator
	case kyusu.FrameOutputFilm:
		deinterlace = kyusu.FilmFilter
	case kyusu.FrameOutputFrames:
	}
	filter := deinterlace + ",scale=-2:" + height + ",format=yuv420p"
	device := []string{}
	options := []string{}
	var encoder string
	switch cfg.Encoder {
	case config.EncoderVAAPI:
		device, filter = kyusu.VAAPIVideo(cfg.VAAPIDevice, preset.Height, output)
		encoder = map[kyusu.Codec]string{kyusu.CodecH264: "h264_vaapi", kyusu.CodecHEVC: "hevc_vaapi"}[preset.Codec]
	case config.EncoderQSV:
		device, filter = kyusu.QSVVideo(cfg.VAAPIDevice, preset.Height, output)
		encoder = map[kyusu.Codec]string{kyusu.CodecH264: "h264_qsv", kyusu.CodecHEVC: "hevc_qsv"}[preset.Codec]
	case config.EncoderNVENC:
		device, filter = kyusu.NVENCVideo(preset.Height, output)
		encoder = map[kyusu.Codec]string{kyusu.CodecH264: "h264_nvenc", kyusu.CodecHEVC: "hevc_nvenc"}[preset.Codec]
	default:
		// ファイルに残すので、ライブ視聴 (veryfast) より、速さより大きさを優先する。
		encoder = map[kyusu.Codec]string{kyusu.CodecH264: "libx264", kyusu.CodecHEVC: "libx265"}[preset.Codec]
		options = []string{"-preset", "medium"}
	}
	if preset.Codec == kyusu.CodecHEVC {
		// Safari は、hvc1 のタグのない HEVC の MP4 を再生しない。
		options = append(options, "-tag:v", "hvc1")
	}
	args := make([]string, 0, 48)
	// 進み具合は、-progress のまとまりを標準出力に出させて読む (#1511)。標準エラー出力の統計の行は出さない。
	args = append(args, "-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-nostats", "-progress", "pipe:1")
	args = append(args, device...)
	args = append(args, "-f", "mpegts", "-i", "pipe:0", "-map", "0:v:0", "-map", "0:a:0?")
	args = append(args, "-vf", filter, "-c:v", encoder)
	args = append(args, options...)
	args = append(args,
		"-b:v", strconv.Itoa(bitrate)+"k", "-maxrate", strconv.Itoa(bitrate*3/2)+"k", "-bufsize", strconv.Itoa(bitrate*2)+"k",
		"-c:a", "aac", "-b:a", strconv.Itoa(audioBitrate)+"k", "-ac", "2", "-ar", "48000",
		"-movflags", "+faststart", "-f", "mp4", out,
	)

	return args
}

// limitedWriter は、書かれたものの先頭 limit バイトだけを残す。
type limitedWriter struct {
	buf   *bytes.Buffer
	limit int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if room := w.limit - w.buf.Len(); room > 0 {
		w.buf.Write(p[:min(room, len(p))])
	}

	return len(p), nil
}
