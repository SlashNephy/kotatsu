package kyusu_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
)

// テストで使う画質の名前。
const (
	preset720p   = "720p"
	preset720p60 = "720p60"
)

func loadTestTS(t *testing.T) []byte {
	t.Helper()

	return loadTS(t, "test.ts")
}

// continuousTSSeconds は、generateContinuousTS で作る TS の長さ (秒)。
// tsreadex は、字幕のデータが PCR で 15 秒途切れたときに、空の字幕のデータを補う (-c 5)。test.ts (6 秒) を繰り返して流すと、
// PCR が 6 秒ごとに戻るので、空のデータが一度も補われない。-copyts で動かすライブ視聴の FFmpeg は、この入力では字幕の流れに
// データが届かないまま、セグメントを書かずに止まった (#2756 の作業で見つけた)。実際の放送では PCR が戻らないので、この止まり方はしない。
// 15 秒より長い TS を繰り返せば、最初の継ぎ目より前に空のデータが補われる。
const continuousTSSeconds = "20"

// generateContinuousTS は、ライブ視聴のテストで繰り返して流す TS を、FFmpeg で合成して返す。
// FFmpeg がなければ、newTranscoder がテストを飛ばすので、その後に呼ぶ。
func generateContinuousTS(t *testing.T) []byte {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin",
		"-f", "lavfi", "-i", "testsrc2=s=320x240:r=30000/1001:d="+continuousTSSeconds,
		"-f", "lavfi", "-i", "sine=d="+continuousTSSeconds,
		"-c:v", "mpeg2video", "-c:a", "aac", "-f", "mpegts", "pipe:1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	require.NoError(t, err, stderr.String())

	return data
}

// loadTS は、testdata/ts の name の TS を返す。
func loadTS(t *testing.T, name string) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "ts", name))
	require.NoError(t, err)

	return data
}

// newTranscoder は、x264 の Transcoder を返す。FFmpeg か tsreadex がなければ、テストを飛ばす。
func newTranscoder(t *testing.T) *kyusu.Transcoder {
	t.Helper()

	transcoder, err := kyusu.NewTranscoder(&config.Kyusu{Encoder: config.EncoderX264, VAAPIDevice: "", WorkDir: ""}, nil)
	if errors.Is(err, kyusu.ErrToolNotFound) {
		t.Skip("FFmpeg or tsreadex is not installed")
	}
	require.NoError(t, err)
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}

	return transcoder
}

// probedStream は、ffprobe が報告するストリーム。
type probedStream struct {
	CodecType string `json:"codec_type"`
	CodecName string `json:"codec_name"`
	Height    int    `json:"height"`
	FrameRate string `json:"r_frame_rate"`
	PixFmt    string `json:"pix_fmt"`
}

func probe(t *testing.T, path string) []probedStream {
	t.Helper()

	out, err := exec.CommandContext(t.Context(), "ffprobe", "-v", "error", "-show_streams", "-of", "json", path).Output()
	require.NoError(t, err)
	var probed struct {
		Streams []probedStream `json:"streams"`
	}
	require.NoError(t, json.Unmarshal(out, &probed))

	return probed.Streams
}

// TestTranscoderWritesHLS は、TS を、画質のプリセットどおりの映像と、AAC の音声と、字幕の ID3 timed metadata を持つ
// MPEG-TS のセグメントの HLS にすることを確認する (設計書 7.3)。
// テスト用の TS には字幕がないので、ID3 timed metadata は、tsreadex が補う空のデータである。
// BS4K に似せた 10 ビットの HEVC の入力でも、ブラウザで再生できる 8 ビットの映像にすることと、
// 変換しないプリセットでは、HEVC をそのまま送ることを確認する (#806)。
func TestTranscoderWritesHLS(t *testing.T) {
	t.Parallel()

	transcoder := newTranscoder(t)
	// frames30 と frames60 は、ffprobe が返すフレームレート (29.97fps と 59.94fps)。
	const frames30, frames60 = "30000/1001", "60000/1001"
	// mpeg2 は地上波に似せた MPEG-2 の入力、bs4k は BS4K に似せた 10 ビットの HEVC の入力。
	const mpeg2, bs4k = "test.ts", "test-hevc-main10.ts"
	// yuv420p は、ブラウザが復号できる 8 ビットの画素の形式。
	const yuv420p = "yuv420p"
	tests := []struct {
		// input は、testdata/ts の入力の TS。
		input      string
		preset     string
		wantCodec  string
		wantHeight int
		// wantFrameRate は、映像のフレームレート。test.ts は 29.97fps のインターレースなので、60fps のプリセットでは倍になる。
		// test-hevc-main10.ts は 59.94fps のプログレッシブなので、どのプリセットでもそのまま送る。
		wantFrameRate string
		// wantPixFmt は、映像の画素の形式。変換するプリセットでは、ブラウザが復号できる 8 ビットにする。
		// 変換しないプリセットでは、入力の 10 ビットのまま送る。
		wantPixFmt string
	}{
		{input: mpeg2, preset: "360p", wantCodec: string(kyusu.CodecH264), wantHeight: 360, wantFrameRate: frames30, wantPixFmt: yuv420p},
		{input: mpeg2, preset: preset720p, wantCodec: string(kyusu.CodecH264), wantHeight: 720, wantFrameRate: frames30, wantPixFmt: yuv420p},
		{input: mpeg2, preset: "360p-hevc", wantCodec: string(kyusu.CodecHEVC), wantHeight: 360, wantFrameRate: frames30, wantPixFmt: yuv420p},
		{input: mpeg2, preset: preset720p60, wantCodec: string(kyusu.CodecH264), wantHeight: 720, wantFrameRate: frames60, wantPixFmt: yuv420p},
		{input: bs4k, preset: "360p", wantCodec: string(kyusu.CodecH264), wantHeight: 360, wantFrameRate: frames60, wantPixFmt: yuv420p},
		{input: bs4k, preset: "360p-hevc", wantCodec: string(kyusu.CodecHEVC), wantHeight: 360, wantFrameRate: frames60, wantPixFmt: yuv420p},
		{input: bs4k, preset: preset720p60, wantCodec: string(kyusu.CodecH264), wantHeight: 720, wantFrameRate: frames60, wantPixFmt: yuv420p},
		{input: bs4k, preset: kyusu.PassthroughPreset, wantCodec: string(kyusu.CodecHEVC), wantHeight: 180, wantFrameRate: frames60, wantPixFmt: "yuv420p10le"},
	}
	for _, tt := range tests {
		t.Run(tt.input+"/"+tt.preset, func(t *testing.T) {
			t.Parallel()

			preset, ok := kyusu.PresetByName(tt.preset)
			require.True(t, ok)
			dir := t.TempDir()
			require.NoError(t, transcoder.Run(t.Context(), bytes.NewReader(loadTS(t, tt.input)), preset, kyusu.AudioFirst, dir))

			playlist, err := os.ReadFile(filepath.Join(dir, kyusu.PlaylistName))
			require.NoError(t, err)
			assert.Contains(t, string(playlist), "#EXT-X-INDEPENDENT-SEGMENTS")
			assert.Contains(t, string(playlist), "#EXTINF:")
			segments, err := filepath.Glob(filepath.Join(dir, "segment*.ts"))
			require.NoError(t, err)
			require.NotEmpty(t, segments)
			sort.Strings(segments)
			assert.Contains(t, string(playlist), filepath.Base(segments[0]))
			data, err := os.ReadFile(segments[0])
			require.NoError(t, err)
			assert.Zero(t, len(data)%ts.PacketSize, "a segment consists of whole TS packets")

			got := map[string]probedStream{}
			for _, s := range probe(t, segments[0]) {
				got[s.CodecType] = s
			}
			assert.Equal(t, tt.wantCodec, got["video"].CodecName)
			assert.Equal(t, tt.wantHeight, got["video"].Height)
			assert.Equal(t, tt.wantFrameRate, got["video"].FrameRate)
			assert.Equal(t, tt.wantPixFmt, got["video"].PixFmt)
			assert.Equal(t, "aac", got["audio"].CodecName)
			assert.Equal(t, "timed_id3", got["data"].CodecName, "subtitles are carried as ID3 timed metadata")
		})
	}
}

// TestTranscoderWritesAudioOnlyHLS は、映像を送らないプリセットでは、映像を入れず、AAC の音声と字幕の ID3 timed metadata だけの
// MPEG-TS のセグメントの HLS にすることを確認する (#1513)。
func TestTranscoderWritesAudioOnlyHLS(t *testing.T) {
	t.Parallel()

	preset, ok := kyusu.PresetByName(kyusu.AudioOnlyPreset)
	require.True(t, ok)
	dir := t.TempDir()
	require.NoError(t, newTranscoder(t).Run(t.Context(), bytes.NewReader(loadTestTS(t)), preset, kyusu.AudioFirst, dir))

	playlist, err := os.ReadFile(filepath.Join(dir, kyusu.PlaylistName))
	require.NoError(t, err)
	assert.Contains(t, string(playlist), "#EXTINF:")
	segments, err := filepath.Glob(filepath.Join(dir, "segment*.ts"))
	require.NoError(t, err)
	require.NotEmpty(t, segments)
	sort.Strings(segments)
	got := map[string]probedStream{}
	for _, s := range probe(t, segments[0]) {
		got[s.CodecType] = s
	}
	assert.NotContains(t, got, "video")
	assert.Equal(t, "aac", got["audio"].CodecName)
	assert.Equal(t, "timed_id3", got["data"].CodecName, "subtitles are carried as ID3 timed metadata")
}

// loopReader は、data を繰り返し返す。チューナーのストリームのように、終わらない入力にする。
type loopReader struct {
	data []byte
	pos  int
}

func (r *loopReader) Read(p []byte) (int, error) {
	n := copy(p, r.data[r.pos:])
	r.pos = (r.pos + n) % len(r.data)

	return n, nil
}

var _ io.Reader = new(loopReader)

// TestTranscoderStopsWithContext は、終わらない入力でも、ctx が終わればプロセスを止めて戻ることを確認する。
func TestTranscoderStopsWithContext(t *testing.T) {
	t.Parallel()

	transcoder := newTranscoder(t)
	preset, ok := kyusu.PresetByName("360p")
	require.True(t, ok)
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	src := &loopReader{data: generateContinuousTS(t), pos: 0}
	done := make(chan error, 1)
	go func() {
		done <- transcoder.Run(ctx, src, preset, kyusu.AudioFirst, dir)
	}()
	require.Eventually(t, func() bool {
		playlist, err := os.ReadFile(filepath.Join(dir, kyusu.PlaylistName))

		return err == nil && strings.Contains(string(playlist), "#EXTINF:")
	}, 30*time.Second, 100*time.Millisecond, "the playlist is written while the input continues")

	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(10 * time.Second):
		t.Fatal("the transcoder did not stop")
	}
}

// stallingReader は、data を一度返した後、unblock が閉じられるまで止まる。番組の間で途切れたチューナーのストリームに当たる。
type stallingReader struct {
	data    []byte
	unblock <-chan struct{}
}

func (r *stallingReader) Read(p []byte) (int, error) {
	if len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]

		return n, nil
	}
	<-r.unblock

	return 0, io.EOF
}

// TestTranscoderReportsEncoderFailure は、入力が途切れている間に FFmpeg が失敗しても、待ち続けずに、FFmpeg のエラーを返すことを確認する。
func TestTranscoderReportsEncoderFailure(t *testing.T) {
	t.Parallel()

	newTranscoder(t)
	// VAAPI のデバイスがないので、FFmpeg は起動してすぐに失敗する。
	transcoder, err := kyusu.NewTranscoder(&config.Kyusu{Encoder: config.EncoderVAAPI, VAAPIDevice: "/nonexistent/renderD128", WorkDir: ""}, nil)
	require.NoError(t, err)
	preset, ok := kyusu.PresetByName("360p")
	require.True(t, ok)
	unblock := make(chan struct{})
	t.Cleanup(func() { close(unblock) })
	dir := t.TempDir()
	done := make(chan error, 1)
	src := &stallingReader{data: loadTestTS(t), unblock: unblock}
	go func() {
		done <- transcoder.Run(t.Context(), src, preset, kyusu.AudioFirst, dir)
	}()

	select {
	case err := <-done:
		require.ErrorContains(t, err, "FFmpeg failed")
	case <-time.After(30 * time.Second):
		t.Fatal("the transcoder did not return after FFmpeg failed")
	}
}

// twoAudioTS は、test.ts の映像に、第 1 音声として 1 kHz の音を、第 2 音声として無音を付けた TS を作る。
// tsreadex は、放送と同じく、PMT の stream_identifier_descriptor (component_tag) で第 2 音声を見分けるので、付け足す。
func twoAudioTS(t *testing.T) []byte {
	t.Helper()

	path := filepath.Join(t.TempDir(), "two-audio.ts")
	//nolint:gosec // G204: 引数は固定の値と、テスト用の一時ディレクトリのパスだけ。
	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-hide_banner", "-loglevel", "error",
		"-i", filepath.Join("..", "..", "..", "testdata", "ts", "test.ts"),
		"-f", "lavfi", "-i", "sine=frequency=1000:sample_rate=48000",
		"-f", "lavfi", "-i", "anullsrc=channel_layout=stereo:sample_rate=48000",
		"-map", "0:v:0", "-map", "1:a", "-map", "2:a", "-c:v", "copy", "-c:a", "aac", "-shortest", "-f", "mpegts", path)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	data, err := os.ReadFile(path)
	require.NoError(t, err)

	return tagComponents(t, data)
}

// tagComponents は、FFmpeg が書いた PMT の ES に、順に stream_identifier_descriptor を付ける。
// component_tag は、映像は 0x00、第 1 音声は 0x10、第 2 音声は 0x11 (ARIB TR-B14)。
// FFmpeg の PMT は 1 つのパケットに収まり、ES に記述子を持たないものとして扱う。
func tagComponents(t *testing.T, data []byte) []byte {
	t.Helper()

	componentTags := []byte{0x00, 0x10, 0x11}

	const pmtPID = 0x1000 // FFmpeg の mpegts の PMT の PID の既定値
	out := make([]byte, 0, len(data))
	for i := 0; i+ts.PacketSize <= len(data); i += ts.PacketSize {
		packet := data[i : i+ts.PacketSize]
		pid := int(packet[1]&0x1f)<<8 | int(packet[2])
		if pid != pmtPID || packet[1]&0x40 == 0 {
			out = append(out, packet...)

			continue
		}
		section := packet[5:] // ヘッダーの 4 バイトと pointer_field (0) の後
		length := int(section[1]&0x0f)<<8 | int(section[2])
		programInfoLength := int(section[10]&0x0f)<<8 | int(section[11])
		esStart, esEnd := 12+programInfoLength, 3+length-4
		rebuilt := append([]byte{}, section[:esStart]...)
		// added は、足した記述子のバイト数。section_length に足す。
		var added uint16
		for pos, n := esStart, 0; pos < esEnd; n++ {
			infoLength := int(section[pos+3]&0x0f)<<8 | int(section[pos+4])
			require.Zero(t, infoLength, "FFmpeg writes no ES descriptors")
			require.Less(t, n, len(componentTags))
			rebuilt = append(rebuilt, section[pos], section[pos+1], section[pos+2], 0xf0, 3, 0x52, 1, componentTags[n])
			added += 3
			pos += 5
		}
		binary.BigEndian.PutUint16(rebuilt[1:3], binary.BigEndian.Uint16(rebuilt[1:3])+added)
		rebuilt = binary.BigEndian.AppendUint32(rebuilt, mpegCRC32(rebuilt))
		next := append(append([]byte{}, packet[:5]...), rebuilt...)
		require.LessOrEqual(t, len(next), ts.PacketSize)
		for len(next) < ts.PacketSize {
			next = append(next, 0xff)
		}
		out = append(out, next...)
	}

	return out
}

// mpegCRC32 は、PSI のセクションの CRC (MPEG-2 の CRC-32) を返す。
func mpegCRC32(b []byte) uint32 {
	crc := uint32(0xffffffff)
	for _, v := range b {
		crc ^= uint32(v) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}

	return crc
}

// meanVolume は、HLS のセグメントの音声の平均の音量 (dB) を返す。無音なら、およそ -91 dB になる。
func meanVolume(t *testing.T, path string) float64 {
	t.Helper()

	out, err := exec.CommandContext(t.Context(), "ffmpeg", "-hide_banner", "-i", path,
		"-map", "0:a:0", "-af", "volumedetect", "-f", "null", "-").CombinedOutput()
	require.NoError(t, err, string(out))
	match := regexp.MustCompile(`mean_volume: (-?[0-9.]+) dB`).FindSubmatch(out)
	require.NotNil(t, match, string(out))
	volume, err := strconv.ParseFloat(string(match[1]), 64)
	require.NoError(t, err)

	return volume
}

// TestTranscoderSelectsAudio は、選んだ音声だけを HLS に入れることを確認する (設計書 7.5)。
func TestTranscoderSelectsAudio(t *testing.T) {
	t.Parallel()

	transcoder := newTranscoder(t)
	src := twoAudioTS(t)
	preset, ok := kyusu.PresetByName("360p")
	require.True(t, ok)
	tests := []struct {
		name   string
		audio  kyusu.Audio
		silent bool
	}{
		{name: "第 1 音声", audio: kyusu.AudioFirst, silent: false},
		{name: "第 2 音声", audio: kyusu.AudioSecond, silent: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			require.NoError(t, transcoder.Run(t.Context(), bytes.NewReader(src), preset, tt.audio, dir))
			segments, err := filepath.Glob(filepath.Join(dir, "segment*.ts"))
			require.NoError(t, err)
			require.NotEmpty(t, segments)
			sort.Strings(segments)

			audios := 0
			for _, s := range probe(t, segments[0]) {
				if s.CodecType == "audio" {
					audios++
				}
			}
			assert.Equal(t, 1, audios, "only the selected audio is encoded")
			volume := meanVolume(t, segments[0])
			if tt.silent {
				assert.Less(t, volume, -80.0)
			} else {
				assert.Greater(t, volume, -40.0)
			}
		})
	}
}

// TestTranscoderRunVODDiscardsThePartialSegment は、映像を変換しないプリセットの VOD を ctx で止めたとき、
// 書きかけのセグメントの一時ファイルを残さないことを確認する (#1094)。
// 入力をそのまま流すスクリプトを、FFmpeg と tsreadex として PATH に置く。PATH はプロセスで共有するので、並行して動かさない。
func TestTranscoderRunVODDiscardsThePartialSegment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake tools are shell scripts")
	}
	bin := t.TempDir()
	for _, tool := range []string{"ffmpeg", "tsreadex"} {
		require.NoError(t, os.WriteFile(filepath.Join(bin, tool), []byte("#!/bin/sh\nexec cat\n"), 0o755)) //nolint:gosec // G306: PATH から実行するスクリプトなので、実行権限が要る。
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	transcoder, err := kyusu.NewTranscoder(&config.Kyusu{Encoder: config.EncoderX264, VAAPIDevice: "", WorkDir: ""}, nil)
	require.NoError(t, err)
	preset, ok := kyusu.PresetByName(kyusu.PassthroughPreset)
	require.True(t, ok)
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	src := &loopReader{data: loadTestTS(t), pos: 0}
	done := make(chan error, 1)
	go func() {
		done <- transcoder.RunVOD(ctx, src, preset, kyusu.AudioFirst, dir, &kyusu.RunOptions{StartNumber: 0, Trim: 0, Cuts: []int64{0}, Offset: 0, Origin: 0})
	}()
	require.Eventually(t, func() bool {
		partial, err := filepath.Glob(filepath.Join(dir, "*.tmp"))

		return err == nil && len(partial) > 0
	}, 30*time.Second, 10*time.Millisecond, "the first segment is being written")

	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(10 * time.Second):
		t.Fatal("the transcoder did not stop")
	}
	// 書き終えたセグメントは置いたまま残る。書きかけのものだけを破棄する。
	partial, err := filepath.Glob(filepath.Join(dir, "*.tmp"))
	require.NoError(t, err)
	assert.Empty(t, partial, "the temporary file of the partial segment is removed")
}

// firstPTS は、TS の最初のストリーム (stream は、映像なら "v:0"、音声なら "a:0") のパケットの PTS (秒) を返す。
func firstPTS(t *testing.T, path, stream string) float64 {
	t.Helper()

	out, err := exec.CommandContext(t.Context(), "ffprobe", "-v", "error", "-select_streams", stream, "-show_entries", "packet=pts_time",
		"-read_intervals", "%+#1", "-of", "csv=p=0", path).Output()
	require.NoError(t, err)
	pts, err := strconv.ParseFloat(strings.TrimRight(strings.TrimSpace(string(out)), ","), 64)
	require.NoError(t, err)

	return pts
}

// TestTranscoderKeepsBroadcastPTS は、ライブ視聴のセグメントの PTS を、入力の放送の PTS のままにすることを確認する (#1515)。
// 画面は、hls.js が画面の時刻 0 に置いた PTS を、放送の時刻の起点にして「放送から N 秒」を出す。
// 音声は、入力の最初の音声と同じ PTS から始まる。映像は、インターレースの解除とエンコードの分、1 フレームより小さくずれる。
func TestTranscoderKeepsBroadcastPTS(t *testing.T) {
	t.Parallel()

	transcoder := newTranscoder(t)
	input := filepath.Join("..", "..", "..", "testdata", "ts", "test.ts")
	for _, name := range []string{preset720p, kyusu.PassthroughPreset} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			preset, ok := kyusu.PresetByName(name)
			require.True(t, ok)
			dir := t.TempDir()
			require.NoError(t, transcoder.Run(t.Context(), bytes.NewReader(loadTS(t, "test.ts")), preset, kyusu.AudioFirst, dir))
			segments, err := filepath.Glob(filepath.Join(dir, "segment*.ts"))
			require.NoError(t, err)
			require.NotEmpty(t, segments)
			sort.Strings(segments)

			assert.InDelta(t, firstPTS(t, input, "a:0"), firstPTS(t, segments[0], "a:0"), 0.05)
			assert.InDelta(t, firstPTS(t, input, "v:0"), firstPTS(t, segments[0], "v:0"), 1.0/29.97)
		})
	}
}

// TestTranscoderNVENCSplitsSegmentsEvery2s は、NVENC でも、HLS のセグメントを 2 秒ごとに区切ることを確認する (#1845)。
// NVENC は、-force_key_frames で置いたキーフレームを、既定では IDR でない I フレームにするので、-forced-idr が要る。
// NVENC の使える GPU がなければ、テストを飛ばす。
func TestTranscoderNVENCSplitsSegmentsEvery2s(t *testing.T) {
	t.Parallel()

	transcoder, err := kyusu.NewTranscoder(&config.Kyusu{Encoder: config.EncoderNVENC, VAAPIDevice: "", WorkDir: ""}, nil)
	if errors.Is(err, kyusu.ErrToolNotFound) {
		t.Skip("FFmpeg or tsreadex is not installed")
	}
	require.NoError(t, err)
	if !nvencAvailable(t) {
		t.Skip("NVENC is not available")
	}

	preset, ok := kyusu.PresetByName(preset720p)
	require.True(t, ok)
	dir := t.TempDir()
	// test.ts は約 6 秒なので、2 秒のセグメントが 3 本できる。
	require.NoError(t, transcoder.Run(t.Context(), bytes.NewReader(loadTS(t, "test.ts")), preset, kyusu.AudioFirst, dir))

	playlist, err := os.ReadFile(filepath.Join(dir, kyusu.PlaylistName))
	require.NoError(t, err)
	durations := []float64{}
	for line := range strings.SplitSeq(string(playlist), "\n") {
		if rest, ok := strings.CutPrefix(line, "#EXTINF:"); ok {
			d, err := strconv.ParseFloat(strings.TrimSuffix(rest, ","), 64)
			require.NoError(t, err)
			durations = append(durations, d)
		}
	}
	// 最後のセグメントは、入力の終わりで短くなりうるので比較しない。
	require.GreaterOrEqual(t, len(durations), 3, "segments: %v", durations)
	for _, d := range durations[:len(durations)-1] {
		assert.InDelta(t, 2.0, d, 0.1, "every segment is about 2 seconds: %v", durations)
	}
}

// TestTranscoderQSVSplitsSegmentsEvery2s は、QSV でも、どの画質でも HLS のセグメントを 2 秒ごとに区切ることを確認する (#1848)。
// 30 fps の画質では、scale_qsv の後のフレームの長さが前の時間の単位のままになり、HLS の muxer が最初のフレームを複製し続ける。
// 60 fps の画質では、-force_key_frames で置いたキーフレームが IDR にならないことがある。
// QSV の使える GPU がなければ、テストを飛ばす。
func TestTranscoderQSVSplitsSegmentsEvery2s(t *testing.T) {
	t.Parallel()

	device := gpuDevice(t, config.EncoderQSV)
	if device == "" {
		t.Skip("QSV is not available")
	}
	transcoder, err := kyusu.NewTranscoder(&config.Kyusu{Encoder: config.EncoderQSV, VAAPIDevice: device, WorkDir: ""}, nil)
	if errors.Is(err, kyusu.ErrToolNotFound) {
		t.Skip("FFmpeg or tsreadex is not installed")
	}
	require.NoError(t, err)

	// 放送と同じ 1080i の MPEG-2 を 30 秒つくる。60 fps の画質で IDR でないキーフレームが混ざり始めるのは、5 秒ほど後からである。
	input := filepath.Join(t.TempDir(), "in.ts")
	generate := exec.CommandContext(t.Context(), "ffmpeg", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc2=size=1440x1080:rate=30000/1001", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "30",
		"-vf", "setfield=tff", "-c:v", "mpeg2video", "-flags", "+ilme+ildct", "-b:v", "15M", "-c:a", "aac", "-ac", "2", "-f", "mpegts", input)
	out, err := generate.CombinedOutput()
	require.NoError(t, err, string(out))
	data, err := os.ReadFile(input)
	require.NoError(t, err)

	for _, name := range []string{preset720p, preset720p60, "720p-hevc"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			preset, ok := kyusu.PresetByName(name)
			require.True(t, ok)
			dir := t.TempDir()
			require.NoError(t, transcoder.Run(t.Context(), bytes.NewReader(data), preset, kyusu.AudioFirst, dir))

			playlist, err := os.ReadFile(filepath.Join(dir, kyusu.PlaylistName))
			require.NoError(t, err)
			durations := []float64{}
			sequence := -1
			for line := range strings.SplitSeq(string(playlist), "\n") {
				if rest, ok := strings.CutPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"); ok {
					sequence, err = strconv.Atoi(rest)
					require.NoError(t, err)
				}
				if rest, ok := strings.CutPrefix(line, "#EXTINF:"); ok {
					d, err := strconv.ParseFloat(strings.TrimSuffix(rest, ","), 64)
					require.NoError(t, err)
					durations = append(durations, d)
				}
			}
			// プレイリストには、最後の数本だけが残る。最後のセグメントは、入力の終わりで短くなりうるので比較しない。
			require.GreaterOrEqual(t, len(durations), 3, "segments: %v", durations)
			// 最初のフレームを複製すると、映像が延びてセグメントが増える。30 秒の入力なら、セグメントは 15 本 (と端の 1 本) に収まる。
			assert.LessOrEqual(t, sequence+len(durations), 16, "the video is not stretched: sequence %d, segments %v", sequence, durations)
			for _, d := range durations[:len(durations)-1] {
				assert.InDelta(t, 2.0, d, 0.1, "every segment is about 2 seconds: %v", durations)
			}
		})
	}
}

// gpuDevice は、encoder (vaapi か qsv) で H.264 をエンコードできる、このマシンの GPU の VAAPI のデバイスを返す。なければ、空を返す。
// VAAPI のデバイスには、復号しかできないもの (NVIDIA の GPU の VA-API のドライバーなど) もあるので、エンコードを試して選ぶ。
// QSV では、VAAPI のデバイスから QSV のデバイスを作ってエンコードする (#1999)。
func gpuDevice(t *testing.T, encoder string) string {
	t.Helper()

	devices, err := filepath.Glob("/dev/dri/renderD*")
	require.NoError(t, err)
	for _, device := range devices {
		args := []string{
			"-hide_banner", "-loglevel", "error", "-init_hw_device", "vaapi=va:" + device, "-filter_hw_device", "va",
			"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=30", "-t", "0.1",
		}
		if encoder == config.EncoderQSV {
			args = append(args, "-vf", "format=nv12,hwupload,hwmap=derive_device=qsv,format=qsv", "-c:v", "h264_qsv")
		} else {
			args = append(args, "-vf", "format=nv12,hwupload", "-c:v", "h264_vaapi")
		}
		args = append(args, "-f", "null", "-")
		if err := exec.CommandContext(t.Context(), "ffmpeg", args...).Run(); err == nil {
			return device
		}
	}

	return ""
}

// nvencAvailable は、このマシンの GPU の NVENC で H.264 をエンコードできるかを返す。
func nvencAvailable(t *testing.T) bool {
	t.Helper()

	return exec.CommandContext(t.Context(), "ffmpeg", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=30", "-t", "0.1", "-c:v", "h264_nvenc", "-f", "null", "-").Run() == nil
}

// TestTranscoderNVENCKeepsPictureOnSizeChange は、NVENC で、番組の境目で映像の大きさが変わっても (1440x1080 から 1920x1080)、
// 映像の端を切らないことを確認する (#3434)。エンコーダーの大きさは最初のフレームで決まるので、後の映像はその大きさに縮める。
// 左半分が黒、右半分が白の映像を入れ、変わった後も、左の 4 分の 1 が黒く、右の 4 分の 1 が白いままで、境目が真ん中にあることを見る。
// NVENC の使える GPU がなければ、テストを飛ばす。
func TestTranscoderNVENCKeepsPictureOnSizeChange(t *testing.T) {
	t.Parallel()

	if !nvencAvailable(t) {
		t.Skip("NVENC is not available")
	}
	transcoder, err := kyusu.NewTranscoder(&config.Kyusu{Encoder: config.EncoderNVENC, VAAPIDevice: "", WorkDir: ""}, nil)
	if errors.Is(err, kyusu.ErrToolNotFound) {
		t.Skip("FFmpeg or tsreadex is not installed")
	}
	require.NoError(t, err)

	var input bytes.Buffer
	for i, size := range []string{"1440x1080", "1920x1080"} {
		path := filepath.Join(t.TempDir(), "in.ts")
		out, err := exec.CommandContext(t.Context(), "ffmpeg", "-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", "color=black:size="+size+":rate=30000/1001", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "4",
			"-vf", "drawbox=x=iw/2:w=iw/2:h=ih:color=white:t=fill,setfield=tff", "-c:v", "mpeg2video", "-flags", "+ilme+ildct", "-b:v", "8M",
			"-c:a", "aac", "-ac", "2", "-output_ts_offset", strconv.Itoa(i*4), "-f", "mpegts", path).CombinedOutput()
		require.NoError(t, err, string(out))
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		input.Write(data)
	}
	preset, ok := kyusu.PresetByName(preset720p)
	require.True(t, ok)
	dir := t.TempDir()
	require.NoError(t, transcoder.Run(t.Context(), &input, preset, kyusu.AudioFirst, dir))

	segments, err := filepath.Glob(filepath.Join(dir, "segment*.ts"))
	require.NoError(t, err)
	sort.Strings(segments)
	require.GreaterOrEqual(t, len(segments), 4)
	for _, segment := range []string{segments[0], segments[3]} {
		// 最初のフレームを、横 8 画素、縦 1 画素の白黒に縮めて読む。
		pixels, err := exec.CommandContext(t.Context(), "ffmpeg", "-hide_banner", "-loglevel", "error", "-i", segment,
			"-frames:v", "1", "-vf", "scale=8:1:flags=area,format=gray", "-f", "rawvideo", "-").Output()
		require.NoError(t, err)
		require.Len(t, pixels, 8)
		for x, v := range pixels {
			if x < 4 {
				assert.Less(t, v, byte(64), "%s: %v", filepath.Base(segment), pixels)
			} else {
				assert.Greater(t, v, byte(192), "%s: %v", filepath.Base(segment), pixels)
			}
		}
	}
}

// TestTranscoderHardwareDecode は、VAAPI、QSV、NVENC で、復号から縮小までを GPU でして、画質のプリセットどおりの 8 ビットの映像の HLS を書き、
// セグメントを 2 秒ごとに区切ることを確認する (#1970、#1999、#3434)。インターレースの MPEG-2 は、60fps の画質ではフィールドごとに 1 フレームにし、
// BS4K に似せた 10 ビットの HEVC のプログレッシブの映像は、デインターレースを通さずに 59.94fps のまま送る。
// GPU が復号できない形式 (H.264 の 4:4:4) の入力でも、CPU で復号して、同じく変換する。
// そのエンコーダーを使える GPU がなければ、そのエンコーダーのテストを飛ばす。
func TestTranscoderHardwareDecode(t *testing.T) {
	t.Parallel()

	// 入力をつくる前に、使える GPU を確認する。どれも使えなければ (FFmpeg がないときを含む)、テストを飛ばす。
	devices := map[string]string{}
	for _, encoder := range []string{config.EncoderVAAPI, config.EncoderQSV} {
		if device := gpuDevice(t, encoder); device != "" {
			devices[encoder] = device
		}
	}
	// NVENC は、デバイスを選ばない。
	if nvencAvailable(t) {
		devices[config.EncoderNVENC] = ""
	}
	if len(devices) == 0 {
		t.Skip("no hardware encoder is available")
	}

	// 放送と同じ 1080i の MPEG-2 と、GPU が復号できない H.264 の 4:4:4 を、それぞれ 10 秒つくる。
	// tsreadex は放送の映像の形式 (MPEG-2、H.264、HEVC) しか通さないので、復号できない形式は H.264 のプロファイルで作る。
	// 入力の名前。bs4k は BS4K に似せた 10 ビットの HEVC、mpeg2 は放送と同じ 1080i の MPEG-2、h264444 は GPU が復号できない H.264 の 4:4:4。
	const bs4k, mpeg2, h264444 = "bs4k", "mpeg2", "h264-444"
	inputs := map[string][]byte{
		bs4k: loadTS(t, "test-hevc-main10.ts"),
	}
	for name, codec := range map[string][]string{
		mpeg2:   {"-vf", "setfield=tff", "-c:v", "mpeg2video", "-flags", "+ilme+ildct", "-b:v", "15M"},
		h264444: {"-c:v", "libx264", "-pix_fmt", "yuv444p", "-preset", "ultrafast"},
	} {
		input := filepath.Join(t.TempDir(), name+".ts")
		args := make([]string, 0, 32)
		args = append(args,
			"-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=1440x1080:rate=30000/1001",
			"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "10",
		)
		args = append(args, codec...)
		args = append(args, "-c:a", "aac", "-ac", "2", "-f", "mpegts", input)
		out, err := exec.CommandContext(t.Context(), "ffmpeg", args...).CombinedOutput()
		require.NoError(t, err, string(out))
		data, err := os.ReadFile(input)
		require.NoError(t, err)
		inputs[name] = data
	}

	const frames30, frames60 = "30000/1001", "60000/1001"
	tests := []hardwareHLSCase{
		{input: mpeg2, preset: preset720p, wantCodec: string(kyusu.CodecH264), wantHeight: 720, wantFrameRate: frames30},
		{input: mpeg2, preset: preset720p60, wantCodec: string(kyusu.CodecH264), wantHeight: 720, wantFrameRate: frames60},
		{input: mpeg2, preset: "720p-hevc", wantCodec: string(kyusu.CodecHEVC), wantHeight: 720, wantFrameRate: frames30},
		{input: bs4k, preset: vodTestPreset, wantCodec: string(kyusu.CodecH264), wantHeight: 360, wantFrameRate: frames60},
		{input: bs4k, preset: preset720p60, wantCodec: string(kyusu.CodecH264), wantHeight: 720, wantFrameRate: frames60},
		{input: h264444, preset: preset720p, wantCodec: string(kyusu.CodecH264), wantHeight: 720, wantFrameRate: frames30},
	}
	for _, encoder := range []string{config.EncoderVAAPI, config.EncoderQSV, config.EncoderNVENC} {
		t.Run(encoder, func(t *testing.T) {
			t.Parallel()

			device, ok := devices[encoder]
			if !ok {
				t.Skip(encoder + " is not available")
			}
			transcoder, err := kyusu.NewTranscoder(&config.Kyusu{Encoder: encoder, VAAPIDevice: device, WorkDir: ""}, nil)
			if errors.Is(err, kyusu.ErrToolNotFound) {
				t.Skip("FFmpeg or tsreadex is not installed")
			}
			require.NoError(t, err)
			for _, tt := range tests {
				t.Run(tt.input+"/"+tt.preset, func(t *testing.T) {
					t.Parallel()

					preset, ok := kyusu.PresetByName(tt.preset)
					require.True(t, ok)
					dir := t.TempDir()
					require.NoError(t, transcoder.Run(t.Context(), bytes.NewReader(inputs[tt.input]), preset, kyusu.AudioFirst, dir))

					assertHardwareHLS(t, dir, &tt)
				})
			}
		})
	}
}

// hardwareHLSCase は、TestTranscoderHardwareDecode の 1 つの場合。
type hardwareHLSCase struct {
	input         string
	preset        string
	wantCodec     string
	wantHeight    int
	wantFrameRate string
}

// assertHardwareHLS は、dir に書いた HLS の最初のセグメントが tt のとおりの 8 ビットの映像で、セグメントが 2 秒ずつであることを確認する。
func assertHardwareHLS(t *testing.T, dir string, tt *hardwareHLSCase) {
	t.Helper()

	segments, err := filepath.Glob(filepath.Join(dir, "segment*.ts"))
	require.NoError(t, err)
	require.NotEmpty(t, segments)
	sort.Strings(segments)
	got := map[string]probedStream{}
	for _, s := range probe(t, segments[0]) {
		got[s.CodecType] = s
	}
	assert.Equal(t, tt.wantCodec, got["video"].CodecName)
	assert.Equal(t, tt.wantHeight, got["video"].Height)
	assert.Equal(t, tt.wantFrameRate, got["video"].FrameRate)
	assert.Equal(t, "yuv420p", got["video"].PixFmt)

	playlist, err := os.ReadFile(filepath.Join(dir, kyusu.PlaylistName))
	require.NoError(t, err)
	durations := []float64{}
	for line := range strings.SplitSeq(string(playlist), "\n") {
		if rest, ok := strings.CutPrefix(line, "#EXTINF:"); ok {
			d, err := strconv.ParseFloat(strings.TrimSuffix(rest, ","), 64)
			require.NoError(t, err)
			durations = append(durations, d)
		}
	}
	// 最後のセグメントは、入力の終わりで短くなりうるので比較しない。
	require.GreaterOrEqual(t, len(durations), 2, "segments: %v", durations)
	for _, d := range durations[:len(durations)-1] {
		assert.InDelta(t, 2.0, d, 0.1, "every segment is about 2 seconds: %v", durations)
	}
}
