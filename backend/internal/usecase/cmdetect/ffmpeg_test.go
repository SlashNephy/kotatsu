package cmdetect_test

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect"
)

func TestParseStdout(t *testing.T) {
	t.Parallel()

	// metadata フィルターが出す形。lavfi.scd.time の行だけを読む。
	got := cmdetect.ParseStdout(strings.NewReader(strings.Join([]string{
		"frame:0    pts:4431534934 pts_time:49239.277044",
		"lavfi.scd.mafd=20.041",
		"lavfi.scd.score=19.734",
		"lavfi.scd.time=49239.277044",
		"frame:1    pts:4431634033 pts_time:49240.378144",
		"lavfi.scd.time=49240.378144",
		"lavfi.scd.time=broken",
	}, "\n")))

	assert.Equal(t, []float64{49239.277044, 49240.378144}, got)
}

func TestParseStderr(t *testing.T) {
	t.Parallel()

	// silencedetect フィルターが出すログの形。ほかの行は、失敗したときに出すため、末尾だけを残す。
	// 混ぜて出させた -progress の行 (#1511) は、末尾に残さない。
	silences, tail := cmdetect.ParseStderr(strings.NewReader(strings.Join([]string{
		"Input #0, mpegts, from 'pipe:0':",
		"frame=10",
		"speed=  41x",
		"progress=continue",
		"[Parsed_silencedetect_4 @ 0x7f0cd4016cc0] silence_start: 49237.660875",
		"[Parsed_silencedetect_4 @ 0x7f0cd4016cc0] silence_end: 49238.442292 | silence_duration: 0.781417",
		// 終わりのない始まりは、次の始まりで置き換える。
		"[Parsed_silencedetect_4 @ 0x7f0cd4016cc0] silence_start: 49250",
		"[Parsed_silencedetect_4 @ 0x7f0cd4016cc0] silence_start: 49252.5",
		"[Parsed_silencedetect_4 @ 0x7f0cd4016cc0] silence_end: 49253.5 | silence_duration: 1",
		"[out#0/null @ 0x55] video:1kB audio:2kB",
	}, "\n")))

	assert.Equal(t, [][2]float64{{49237.660875, 49238.442292}, {49252.5, 49253.5}}, silences)
	assert.Equal(t, []string{"Input #0, mpegts, from 'pipe:0':", "[out#0/null @ 0x55] video:1kB audio:2kB"}, tail)
}

func TestNewSignals(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// first は、最初の映像の PTS。ticks は、最初から最後の映像までのティックの数。keyframe は、最初の I フレームの PTS (分からなければ nil)。
		first, ticks int64
		keyframe     *int64
		// scenes と silences は、FFmpeg が出す PTS のままの時刻 (秒)。
		scenes   []float64
		silences [][2]float64
		audio    []int64
		want     *cmdetect.Signals
	}{
		{
			name:  "時刻を、最初の映像からの秒にそろえる",
			first: 90_000 * 100, ticks: 90_000 * 1800,
			scenes: []float64{160.5}, silences: [][2]float64{{110, 111}}, audio: []int64{90_000 * 120},
			want: &cmdetect.Signals{Silences: [][2]float64{{10, 11}}, Scenes: []float64{60.5}, AudioChanges: []float64{20}, Duration: 1800},
		},
		{
			// 録画の先頭の、最初の I フレームより前の PES (0.5 秒) は、再生に入らないので、時刻の 0 にしない (#1811)。
			name:  "時刻を、最初の I フレームからの秒にそろえる",
			first: 90_000 * 100, ticks: 90_000 * 1800, keyframe: new(int64(90_000*100 + 45_000)),
			scenes: []float64{160.5}, silences: [][2]float64{{100.2, 100.8}, {110, 111}}, audio: []int64{90_000 * 120},
			want: &cmdetect.Signals{Silences: [][2]float64{{-0.3, 0.3}, {9.5, 10.5}}, Scenes: []float64{60}, AudioChanges: []float64{19.5}, Duration: 1799.5},
		},
		{
			name: "PTS が一周しても、続けて数える",
			// 33 ビットの PTS が一周する 10 秒前から始まる録画。FFmpeg は一周した後の時刻を、一周の分を足して出す。
			first: 1<<33 - 90_000*10, ticks: 90_000 * 60,
			scenes: []float64{float64(1<<33+90_000*20) / 90_000}, silences: [][2]float64{}, audio: []int64{90_000 * 5},
			want: &cmdetect.Signals{Silences: [][2]float64{}, Scenes: []float64{30}, AudioChanges: []float64{15}, Duration: 60},
		},
		{
			name: "FFmpeg が一周する前の時刻を負にして出しても、続けて数える",
			// 一周する直前から始まる録画では、FFmpeg は一周する前の時刻から一周の分を引いて出す。
			first: 1<<33 - 90_000*10, ticks: 90_000 * 60,
			scenes: []float64{-5}, silences: [][2]float64{{-1, 20}}, audio: []int64{},
			want: &cmdetect.Signals{Silences: [][2]float64{{9, 30}}, Scenes: []float64{5}, AudioChanges: []float64{}, Duration: 60},
		},
		{
			// PTS の差は半周 (約 13 時間 15 分) を超えると負の側に回り込む (#2318)。
			name:  "13 時間 15 分を超える録画でも、時刻と長さを負の側に回り込ませない",
			first: 90_000 * 100, ticks: 90_000 * 20 * 3600,
			scenes: []float64{100 + 14*3600}, silences: [][2]float64{{100 + 15*3600, 101 + 15*3600}}, audio: []int64{90_000 * (100 + 16*3600)},
			want: &cmdetect.Signals{
				Silences: [][2]float64{{15 * 3600, 15*3600 + 1}}, Scenes: []float64{14 * 3600}, AudioChanges: []float64{16 * 3600}, Duration: 20 * 3600,
			},
		},
		{
			name: "一周する直前から始まる 13 時間 15 分を超える録画でも、時刻と長さを負の側に回り込ませない",
			// 録画の PTS は 33 ビットで一周したままの値になり、FFmpeg は一周した後の時刻を、一周の分を足して出す。
			first: 1<<33 - 90_000*10, ticks: 90_000 * 20 * 3600,
			scenes: []float64{float64(1<<33+90_000*14*3600) / 90_000}, silences: [][2]float64{}, audio: []int64{90_000 * 15 * 3600},
			want: &cmdetect.Signals{Silences: [][2]float64{}, Scenes: []float64{14*3600 + 10}, AudioChanges: []float64{15*3600 + 10}, Duration: 20 * 3600},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			last := (tt.first + tt.ticks) % (1 << 33)
			got, err := cmdetect.NewSignals(&ts.Cues{
				FirstVideoPTS: &tt.first, LastVideoPTS: &last, VideoTicks: tt.ticks, FirstKeyframePTS: tt.keyframe, FirstAudioPTS: nil, AudioChanges: tt.audio,
			}, tt.scenes, tt.silences)
			require.NoError(t, err)
			assert.InDelta(t, tt.want.Duration, got.Duration, 0.001)
			assert.InDeltaSlice(t, tt.want.Scenes, got.Scenes, 0.001)
			assert.InDeltaSlice(t, tt.want.AudioChanges, got.AudioChanges, 0.001)
			require.Len(t, got.Silences, len(tt.want.Silences))
			for i := range got.Silences {
				assert.InDelta(t, tt.want.Silences[i][0], got.Silences[i][0], 0.001)
				assert.InDelta(t, tt.want.Silences[i][1], got.Silences[i][1], 0.001)
			}
		})
	}
}

func TestNewSignalsWithoutVideo(t *testing.T) {
	t.Parallel()

	_, err := cmdetect.NewSignals(&ts.Cues{FirstVideoPTS: nil, LastVideoPTS: nil, VideoTicks: 0, FirstKeyframePTS: nil, FirstAudioPTS: nil, AudioChanges: []int64{}}, []float64{}, [][2]float64{})
	assert.ErrorIs(t, err, cmdetect.ErrNoVideo)
}

// TestFFmpegDetectorWithoutSceneChanges は、シーンの切り替わりが 1 つもない映像でも失敗せず、CM の区間がない結果になることを確認する (#3424)。
// FFmpeg がなければ飛ばす。
func TestFFmpegDetectorWithoutSceneChanges(t *testing.T) {
	t.Parallel()

	detector, err := cmdetect.NewFFmpegDetector(nil)
	if errors.Is(err, cmdetect.ErrFFmpegNotFound) {
		t.Skip("FFmpeg is not installed")
	}
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "still.ts")
	out, err := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=gray:s=320x180:r=30000/1001",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "2", "-c:v", "mpeg2video", "-c:a", "aac", "-f", "mpegts", path).CombinedOutput()
	require.NoError(t, err, string(out))

	got, err := detector.Detect(t.Context(), &cmdetect.Input{Path: path, ServiceID: 0, Progress: nil, Program: nil, Open: nil, Duration: 0})

	require.NoError(t, err)
	assert.Empty(t, got)
}
