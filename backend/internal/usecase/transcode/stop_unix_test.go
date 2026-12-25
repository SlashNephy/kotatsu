//go:build unix

package transcode_test

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/transcode"
)

// TestFFmpegChaptererStopped は、MP4 を読んでいる間に止められたら、止められたことが分かるエラーを返すことを確認する。
// River は、このエラーで、止められたジョブを失敗と区別する。読み終わらない入力には、名前付きパイプを使う。FFmpeg か ffprobe がなければ飛ばす。
func TestFFmpegChaptererStopped(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		run  func(ctx context.Context, chapterer *transcode.FFmpegChapterer, in, out string) error
	}{
		{name: "probe", run: func(ctx context.Context, chapterer *transcode.FFmpegChapterer, in, _ string) error {
			_, err := chapterer.Probe(ctx, in)

			return err
		}},
		{name: "rewrite", run: func(ctx context.Context, chapterer *transcode.FFmpegChapterer, in, out string) error {
			return chapterer.Rewrite(ctx, in, "", out)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			chapterer := newChapterer(t)
			dir := t.TempDir()
			in := filepath.Join(dir, "in.mp4")
			require.NoError(t, syscall.Mkfifo(in, 0o600))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- tt.run(ctx, chapterer, in, filepath.Join(dir, "out.mp4")) }()

			// 書く側は、コマンドが読む側を開くまで ENXIO で開けないので、開けたらコマンドが動き始めたと分かる。
			var writer *os.File
			require.Eventually(t, func() bool {
				select {
				case err := <-done:
					done <- err

					return true
				default:
				}
				var err error
				writer, err = os.OpenFile(in, os.O_WRONLY|syscall.O_NONBLOCK, 0)

				return err == nil
			}, 30*time.Second, 10*time.Millisecond)
			if writer == nil {
				require.NoError(t, <-done, "the command ended before reading the input")
			}
			defer writer.Close()
			cancel()
			assert.ErrorIs(t, <-done, context.Canceled)
		})
	}
}
