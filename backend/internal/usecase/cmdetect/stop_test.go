package cmdetect_test

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect"
)

// stallingFile は、最初に読まれたら started を閉じ、stopped が閉じるまで何も返さないファイル。
type stallingFile struct {
	io.ReadSeekCloser

	stopped <-chan struct{}
	started chan struct{}
	once    sync.Once
}

func (f *stallingFile) Read([]byte) (int, error) {
	f.once.Do(func() { close(f.started) })
	<-f.stopped

	return 0, io.EOF
}

// TestDetectorStopped は、録画を読んでいる間に止められたら、止められたことが分かるエラーを返すことを確認する。
// River は、このエラーで、止められたジョブを失敗と区別する。FFmpeg か ffprobe がなければ飛ばす。
func TestDetectorStopped(t *testing.T) {
	t.Parallel()

	newFFmpeg := func(*testing.T) (cmdetect.Detector, error) { return cmdetect.NewFFmpegDetector(nil) }
	// 止められたら、ロゴを使えないときの見分け方は呼ばない。
	newLogo := func(t *testing.T) (cmdetect.Detector, error) {
		t.Helper()

		return cmdetect.NewLogoDetectorWith(NewMockDetector(gomock.NewController(t)))
	}
	tests := []struct {
		name        string
		newDetector func(t *testing.T) (cmdetect.Detector, error)
		// stallAt は、録画を何回目に開いたときに、読み終わらないファイルを渡すか。
		stallAt int
	}{
		{name: "ffmpeg", newDetector: newFFmpeg, stallAt: 1},
		{name: "logo: probing the video", newDetector: newLogo, stallAt: 1},
		// 映像の大きさと、最初のフレームを読んだ後に、学習のフレームを読む。
		{name: "logo: reading the frames", newDetector: newLogo, stallAt: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			detector, err := tt.newDetector(t)
			if errors.Is(err, cmdetect.ErrFFmpegNotFound) {
				t.Skip("FFmpeg is not installed")
			}
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			started := make(chan struct{})
			opened := 0
			input := &cmdetect.Input{
				Path: "library/test.ts", ServiceID: 0, Progress: nil, Program: nil, Duration: time.Second,
				Open: func() (io.ReadSeekCloser, error) {
					file, err := os.Open("../../../testdata/ts/test-mpeg2-480i-motion.ts")
					if err != nil {
						return nil, err
					}
					opened++
					if opened == tt.stallAt {
						return &stallingFile{ReadSeekCloser: file, stopped: ctx.Done(), started: started, once: sync.Once{}}, nil
					}

					return file, nil
				},
			}
			done := make(chan error, 1)
			go func() {
				_, err := detector.Detect(ctx, input)
				done <- err
			}()
			select {
			case <-started:
			case err := <-done:
				require.FailNow(t, "the detector returned before it was stopped", "%v", err)
			}
			cancel()
			assert.ErrorIs(t, <-done, context.Canceled)
		})
	}
}
