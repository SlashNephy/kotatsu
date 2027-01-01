package transcode_test

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/lib/ffprogress"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
	"github.com/SlashNephy/kotatsu/internal/usecase/transcode"
)

// testTS は、合成した 720×480 の約 6 秒の TS (サービス 1024)。I フレームは 0.5 秒ごとにあり、音声は映像より少し先に始まる。
const testTS = "../../../testdata/ts/test.ts"

// interlacedInput は、放送と同じ 1080i の MPEG-2 のテスト用の TS。
const interlacedInput = "test-mpeg2-1080i.ts"

// telecineFilter は、24p の 144 フレーム (6 秒) を、2:3 プルダウンで 180 フレームのインターレースの映像にする FFmpeg のフィルター。
const telecineFilter = "trim=end_frame=144,pad=480:272,telecine=first_field=top:pattern=23,setfield=tff"

// newChapterer は、本物の FFmpeg を使う Chapterer を返す。FFmpeg か ffprobe のない環境 (CI など) では飛ばす。
func newChapterer(t *testing.T) *transcode.FFmpegChapterer {
	t.Helper()

	chapterer, err := transcode.NewFFmpegChapterer(nil)
	if errors.Is(err, transcode.ErrFFmpegNotFound) {
		t.Skip("FFmpeg is not installed")
	}
	require.NoError(t, err)

	return chapterer
}

// encodeMP4 は、src の TS を、本物の FFmpeg で 360p の MP4 に変換して、dir に書く。
func encodeMP4(t *testing.T, src, dir string) string {
	t.Helper()

	encoder, err := transcode.NewFFmpegEncoder(&config.Kyusu{Encoder: "", VAAPIDevice: "", WorkDir: ""}, nil, nil)
	require.NoError(t, err)
	preset, ok := kyusu.PresetByName("360p")
	require.True(t, ok)
	in, err := os.Open(src)
	require.NoError(t, err)
	defer in.Close()
	out := filepath.Join(dir, "test.360p.mp4")
	require.NoError(t, encoder.Encode(t.Context(), in, preset, kyusu.FrameOutputFrames, out, io.Discard))

	return out
}

// TestFFmpegEncoderProgress は、本物の FFmpeg が、変換しながら -progress のまとまりを出し、最後のまとまりが progress=end で、
// そのフレーム数が MP4 のフレーム数と同じであることを確認する (#1511)。進み具合の分子に使う。
func TestFFmpegEncoderProgress(t *testing.T) {
	t.Parallel()

	newChapterer(t)
	encoder, err := transcode.NewFFmpegEncoder(&config.Kyusu{Encoder: "", VAAPIDevice: "", WorkDir: ""}, nil, nil)
	require.NoError(t, err)
	preset, ok := kyusu.PresetByName("360p")
	require.True(t, ok)
	in, err := os.Open(testTS)
	require.NoError(t, err)
	defer in.Close()
	blocks := []ffprogress.Block{}
	parser := ffprogress.NewParser(func(b *ffprogress.Block) { blocks = append(blocks, *b) }, nil)
	out := filepath.Join(t.TempDir(), "test.360p.mp4")
	require.NoError(t, encoder.Encode(t.Context(), in, preset, kyusu.FrameOutputFrames, out, parser))
	require.NotEmpty(t, blocks)
	last := blocks[len(blocks)-1]
	assert.True(t, last.End)
	for _, b := range blocks[:len(blocks)-1] {
		assert.False(t, b.End)
	}

	cmd := exec.CommandContext(t.Context(), "ffprobe", "-v", "error", "-select_streams", "v:0", "-count_frames",
		"-show_entries", "stream=nb_read_frames", "-of", "csv=p=0", out)
	frames, err := cmd.Output()
	require.NoError(t, err)
	assert.Equal(t, strings.TrimSpace(string(frames)), strconv.FormatInt(last.Frame, 10))

	// フレームレートは、TS のファイルから読む。
	rate, err := encoder.ProbeFrameRate(t.Context(), testTS)
	require.NoError(t, err)
	assert.InDelta(t, 30000.0/1001, rate, 0.01)
}

// TestFFmpegEncoderFilm は、本物の FFmpeg で、2:3 プルダウンの映像を、元の 24p と同じ数のフレームに組み直し、受信が途切れた録画でも、
// 映像の長さを変えないことを確認する (#3433)。長さが変わると、途切れた後の音声とずれる。
func TestFFmpegEncoderFilm(t *testing.T) {
	t.Parallel()

	newChapterer(t)
	encoder, err := transcode.NewFFmpegEncoder(&config.Kyusu{Encoder: "", VAAPIDevice: "", WorkDir: ""}, nil, nil)
	require.NoError(t, err)
	preset, ok := kyusu.PresetByName("360p")
	require.True(t, ok)

	tests := []struct {
		name string
		// gap は、受信が途切れて、途中の 2 秒が抜けているかどうか。
		gap bool
	}{
		{name: "continuous", gap: false},
		{name: "with a gap", gap: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			src := filepath.Join(dir, "film.ts")
			filter := telecineFilter
			if tt.gap {
				filter = telecineFilter + ",select='not(between(n,60,119))'"
			}
			b, err := exec.CommandContext(t.Context(), "ffmpeg", "-hide_banner", "-loglevel", "error",
				"-f", "lavfi", "-i", "testsrc2=size=480x270:rate=24000/1001",
				"-vf", filter,
				"-fps_mode", "passthrough", "-c:v", "mpeg2video", "-flags", "+ildct+ilme", "-b:v", "8M", "-f", "mpegts", src).CombinedOutput()
			require.NoError(t, err, string(b))
			in, err := os.Open(src)
			require.NoError(t, err)
			defer in.Close()
			out := filepath.Join(dir, "out.mp4")
			require.NoError(t, encoder.Encode(t.Context(), in, preset, kyusu.FrameOutputFilm, out, io.Discard))

			got, err := exec.CommandContext(t.Context(), "ffprobe", "-v", "error", "-select_streams", "v:0", "-count_frames",
				"-show_entries", "stream=r_frame_rate,nb_read_frames", "-of", "csv=p=0", out).Output()
			require.NoError(t, err)
			rate, frames, ok := strings.Cut(strings.TrimSpace(string(got)), ",")
			require.True(t, ok)
			assert.Equal(t, "24000/1001", rate)
			count, err := strconv.Atoi(frames)
			require.NoError(t, err)
			assert.InDelta(t, 144, count, 1)
		})
	}
}

// TestFFmpegEncoderNVENC は、NVENC で、放送と同じ 1080i の MPEG-2 と、BS4K に似せた 10 ビットの HEVC を、選んだ高さの 8 ビットの MP4 に
// 変換できることを確認する (#3434)。1080i は、フィールドごとに 1 フレームにすれば 59.94fps、そうでなければ 29.97fps になる。
// 10 ビットの HEVC はプログレッシブなので、どちらでも 59.94fps のまま出す。
// NVENC の使える GPU がなければ、テストを飛ばす。
func TestFFmpegEncoderNVENC(t *testing.T) {
	t.Parallel()

	newChapterer(t)
	if err := exec.CommandContext(t.Context(), "ffmpeg", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=30", "-t", "0.1", "-c:v", "h264_nvenc", "-f", "null", "-").Run(); err != nil {
		t.Skip("NVENC is not available")
	}
	encoder, err := transcode.NewFFmpegEncoder(&config.Kyusu{Encoder: config.EncoderNVENC, VAAPIDevice: "", WorkDir: t.TempDir()}, nil, nil)
	require.NoError(t, err)

	tests := []struct {
		name   string
		input  string
		preset string
		output kyusu.FrameOutput
		want   string
	}{
		{name: "1080i", input: interlacedInput, preset: preset720p, want: "h264,720,yuv420p,30000/1001"},
		{name: "1080i fields", input: interlacedInput, preset: preset1080pHEVC, output: kyusu.FrameOutputFields, want: "hevc,1080,yuv420p,60000/1001"},
		{name: "1080i film", input: interlacedInput, preset: preset720p, output: kyusu.FrameOutputFilm, want: "h264,720,yuv420p,24000/1001"},
		{name: "10-bit progressive", input: "test-hevc-main10.ts", preset: preset720p, want: "h264,720,yuv420p,60000/1001"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			preset, ok := kyusu.PresetByName(tt.preset)
			require.True(t, ok)
			in, err := os.Open(filepath.Join(filepath.Dir(testTS), tt.input))
			require.NoError(t, err)
			defer in.Close()
			out := filepath.Join(t.TempDir(), "out.mp4")
			require.NoError(t, encoder.Encode(t.Context(), in, preset, tt.output, out, io.Discard))

			got, err := exec.CommandContext(t.Context(), "ffprobe", "-v", "error", "-select_streams", "v:0",
				"-show_entries", "stream=codec_name,height,pix_fmt,r_frame_rate", "-of", "csv=p=0", out).Output()
			require.NoError(t, err)
			assert.Equal(t, tt.want, strings.TrimSpace(string(got)))
		})
	}
}

// probed は、ffprobe が報告する MP4 のストリームとチャプター。
type probed struct {
	Streams []struct {
		CodecType string `json:"codec_type"`
		StartTime string `json:"start_time"`
	} `json:"streams"`
	Chapters []struct {
		StartTime string            `json:"start_time"`
		EndTime   string            `json:"end_time"`
		Tags      map[string]string `json:"tags"`
	} `json:"chapters"`
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
}

// probe は、ffprobe -show_chapters で、MP4 のストリームとチャプターを読む。
func probe(t *testing.T, path string) *probed {
	t.Helper()

	out, err := exec.CommandContext(t.Context(), "ffprobe", "-v", "error", "-show_streams", "-show_chapters", "-show_format", "-of", "json", path).Output()
	require.NoError(t, err)
	var p probed
	require.NoError(t, json.Unmarshal(out, &p))

	return &p
}

// probedChapter は、ffprobe が読んだチャプターの、名前と始まりと終わり (ミリ秒)。
type probedChapter struct {
	title      string
	start, end int64
}

func (p *probed) chapters(t *testing.T) []probedChapter {
	t.Helper()

	chapters := make([]probedChapter, 0, len(p.Chapters))
	for _, c := range p.Chapters {
		chapters = append(chapters, probedChapter{title: c.Tags["title"], start: millis(t, c.StartTime), end: millis(t, c.EndTime)})
	}

	return chapters
}

// millis は、ffprobe の秒の文字列を、ミリ秒に丸める。
func millis(t *testing.T, s string) int64 {
	t.Helper()

	f, err := strconv.ParseFloat(s, 64)
	require.NoError(t, err)

	return time.Duration(f * float64(time.Second)).Round(time.Millisecond).Milliseconds()
}

// TestFFmpegChapterer は、本物の FFmpeg で、変換した MP4 に ffmetadata のチャプターをコピーし、書き直し、外せることを確認する (#1510)。
// コピーし直しても、映像と音声のストリーム、映像の始まりの時刻、長さは変わらず、前のチャプターのトラックも残らない。
func TestFFmpegChapterer(t *testing.T) {
	t.Parallel()

	chapterer := newChapterer(t)
	dir := t.TempDir()
	original := encodeMP4(t, testTS, dir)
	before, err := chapterer.Probe(t.Context(), original)
	require.NoError(t, err)
	// 音声が映像より先に始まるので、MP4 の映像は 0 より後から始まる。
	require.Positive(t, before.VideoStart)
	assert.Zero(t, before.Chapters)
	sec := func(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }
	chapters := []transcode.Chapter{
		{Start: 0, End: sec(1.5), Title: "本編"},
		{Start: sec(1.5), End: sec(3.25), Title: "CM"},
		{Start: sec(3.25), End: before.Duration, Title: "本編"},
	}
	want := []probedChapter{
		{title: "本編", start: 0, end: 1500},
		{title: "CM", start: 1500, end: 3250},
		{title: "本編", start: 3250, end: before.Duration.Milliseconds()},
	}

	tests := []struct {
		name     string
		chapters []transcode.Chapter
		want     []probedChapter
		// wantStreams は、コピーした MP4 のストリームの数。チャプターを書くと、映像と音声に、チャプターのトラックが 1 つ加わる。
		wantStreams int
	}{
		{name: "write", chapters: chapters, want: want, wantStreams: 3},
		{name: "rewrite", chapters: chapters, want: want, wantStreams: 3},
		{name: "strip", chapters: []transcode.Chapter{}, want: []probedChapter{}, wantStreams: 2},
	}
	// 前のステップの MP4 をコピーし直していく。
	in := original
	for i, tt := range tests {
		metadata := ""
		if len(tt.chapters) > 0 {
			metadata = filepath.Join(dir, strconv.Itoa(i)+".ffmetadata")
			require.NoError(t, os.WriteFile(metadata, transcode.FFMetadata(tt.chapters), 0o600))
		}
		out := filepath.Join(dir, strconv.Itoa(i)+".mp4")
		require.NoError(t, chapterer.Rewrite(t.Context(), in, metadata, out), tt.name)

		p := probe(t, out)
		assert.Equal(t, tt.want, p.chapters(t), tt.name)
		assert.Len(t, p.Streams, tt.wantStreams, tt.name)
		after, err := chapterer.Probe(t.Context(), out)
		require.NoError(t, err)
		assert.Equal(t, before.VideoStart, after.VideoStart, tt.name)
		assert.Equal(t, before.Duration, after.Duration, tt.name)
		assert.Equal(t, len(tt.want), after.Chapters, tt.name)
		in = out
	}
}
