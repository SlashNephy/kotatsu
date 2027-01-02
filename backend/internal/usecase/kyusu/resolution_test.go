package kyusu_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
)

// TestTranscoderRejectsLargeVideo は、縦が 2160 ラインを超える映像を、セグメントを書かずに拒むことを確認する (設計書 7.3)。
// 映像を変換しない画質と、音声だけの画質では、映像を復号しないので拒まない。
func TestTranscoderRejectsLargeVideo(t *testing.T) {
	t.Parallel()

	transcoder := newTranscoder(t)
	// h264 と hevc は、合成する映像のエンコーダー。
	const h264, hevc = "libx264", "libx265"
	// over は、上限を超える映像の大きさ。復号が軽く済むよう、横は小さくする。
	const over = "320x2176"
	tests := []struct {
		name   string
		size   string
		codec  string
		preset string
		want   error
	}{
		{name: "上限を超える HEVC", size: over, codec: hevc, preset: vodTestPreset, want: kyusu.ErrVideoTooLarge},
		{name: "上限を超える H.264", size: over, codec: h264, preset: vodTestPreset, want: kyusu.ErrVideoTooLarge},
		{name: "上限ちょうど", size: "320x2160", codec: h264, preset: vodTestPreset, want: nil},
		{name: "音声だけの画質", size: over, codec: h264, preset: kyusu.AudioOnlyPreset, want: nil},
		{name: "映像を変換しない画質", size: over, codec: hevc, preset: kyusu.PassthroughPreset, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			data := synthesizeTS(t, "testsrc2=s="+tt.size+":r=10", 2, "-c:v", tt.codec, "-threads", "2")
			preset, ok := kyusu.PresetByName(tt.preset)
			require.True(t, ok)
			// 録画の変換も、ライブ視聴の変換と同じ結果になる。
			runs := map[string]func(dir string) error{
				"ライブ視聴": func(dir string) error {
					return transcoder.Run(t.Context(), bytes.NewReader(data), preset, kyusu.AudioFirst, dir)
				},
				"録画": func(dir string) error {
					return transcoder.RunVOD(t.Context(), bytes.NewReader(data), preset, kyusu.AudioFirst, dir, &kyusu.RunOptions{StartNumber: 0, Trim: 0, Cuts: []int64{0}, Offset: 0, Origin: 0, Started: nil})
				},
			}
			for name, run := range runs {
				dir := t.TempDir()
				err := run(dir)
				entries, readErr := os.ReadDir(dir)
				require.NoError(t, readErr, name)
				if tt.want != nil {
					require.ErrorIs(t, err, tt.want, name)
					assert.Empty(t, entries, name)

					continue
				}
				require.NoError(t, err, name)
				assert.NotEmpty(t, entries, name)
			}
		})
	}
}

// TestTranscoderSkipsLargeFramesAfterSizeChange は、途中で上限を超える大きさに変わった映像を、変わる前までしか変換しないことを確認する。
func TestTranscoderSkipsLargeFramesAfterSizeChange(t *testing.T) {
	t.Parallel()

	transcoder := newTranscoder(t)
	preset, ok := kyusu.PresetByName(vodTestPreset)
	require.True(t, ok)
	// encode は、offset 秒から始まる 2 秒 (20 フレーム) の映像をつくる。
	encode := func(size, offset string) []byte {
		return synthesizeTS(t, "testsrc2=s="+size+":r=10", 2, "-c:v", "libx264", "-preset", "ultrafast", "-threads", "2", "-output_ts_offset", offset)
	}
	frames := func(after string) int {
		dir := t.TempDir()
		src := bytes.NewReader(append(encode("320x180", "0"), encode(after, "2")...))
		// 復号できないフレームがあると、FFmpeg はエラーで終わることがあるので、書いたセグメントだけを見る。
		_ = transcoder.Run(t.Context(), src, preset, kyusu.AudioFirst, dir)
		segments, err := filepath.Glob(filepath.Join(dir, "segment*.ts"))
		require.NoError(t, err)
		count := 0
		for _, segment := range segments {
			count += len(videoPTSOfFile(t, segment))
		}

		return count
	}

	assert.Greater(t, frames("640x360"), 30)
	assert.LessOrEqual(t, frames("4096x2304"), 30)
}

// tooLargeEncoder は、映像の解像度が上限を超えていたときの Transcoder を真似る。
type tooLargeEncoder struct{}

var (
	_ kyusu.Encoder    = new(tooLargeEncoder)
	_ kyusu.VODEncoder = new(tooLargeEncoder)
)

func (tooLargeEncoder) Run(context.Context, io.Reader, *kyusu.Preset, kyusu.Audio, string) error {
	return kyusu.ErrVideoTooLarge
}

func (tooLargeEncoder) RunVOD(context.Context, io.Reader, *kyusu.Preset, kyusu.Audio, string, *kyusu.RunOptions) error {
	return kyusu.ErrVideoTooLarge
}

// TestTooLargeVideoStatus は、変換できない解像度の映像に、ライブ視聴でも録画でも 415 を返すことを確認する。プレイヤーが、つなぎ直さずに理由を出せるようにする。
func TestTooLargeVideoStatus(t *testing.T) {
	t.Parallel()

	t.Run("ライブ視聴", func(t *testing.T) {
		t.Parallel()

		f := newLiveFixture(t, &fakeOpener{err: nil}, tooLargeEncoder{})
		status, body := f.get(t, livePath+kyusu.PlaylistName)
		assert.Equal(t, http.StatusUnsupportedMediaType, status)
		assert.Equal(t, kyusu.ErrVideoTooLarge.Error(), strings.TrimSpace(body))
	})
	t.Run("録画", func(t *testing.T) {
		t.Parallel()

		f := newVODFixture(t, tooLargeEncoder{})
		status, _ := f.get(t, f.recording(t, "completed", loadTestTS(t)), "segment00000.ts")
		assert.Equal(t, http.StatusUnsupportedMediaType, status)
	})
}
