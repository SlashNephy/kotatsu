package kyusu

import (
	"errors"
	"io"
	"sync/atomic"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// maxTranscodeHeight は、変換する映像の縦のライン数の上限 (設計書 7.3、付録 A)。
const maxTranscodeHeight = 2160

// maxTranscodePixels は、FFmpeg に復号させるフレームの画素数の上限。sizeChecker が読むのは最初の解像度だけなので、途中で上限を超える映像に
// 変わっても、FFmpeg がそのフレームのメモリを確保しないようにする。縦は、コーデックが 64 ラインの倍数に切り上げた大きさにする。
const maxTranscodePixels = 4096 * 2176

// ErrVideoTooLarge は、映像の解像度が maxTranscodeHeight を超えていて、変換しないことを表す。
var ErrVideoTooLarge = errors.New("the video resolution is too high to transcode")

// sizeChecker は、src を読みながら映像の解像度を読み、上限を超えていたら ErrVideoTooLarge を返して読むのをやめる。
// 番組情報の解像度は、チューナーサーバーが返さないことも、実際の映像と違うこともあるので、映像そのものから読む。
// 解像度を含むデータは、上限を超えていれば呼び出し側に渡さないので、FFmpeg はその映像を復号しない。
type sizeChecker struct {
	src io.Reader
	// analyzer は、解像度を読み終えたら nil にする。
	analyzer *ts.Analyzer
	// onTooLarge は、上限を超えていたときに 1 度だけ呼ぶ。
	onTooLarge func()
	tooLarge   atomic.Bool
}

var _ io.Reader = new(sizeChecker)

func newSizeChecker(src io.Reader, onTooLarge func()) *sizeChecker {
	return &sizeChecker{
		src: src, analyzer: ts.NewAnalyzer(nil), onTooLarge: onTooLarge, tooLarge: atomic.Bool{},
	}
}

func (c *sizeChecker) Read(p []byte) (int, error) {
	if c.tooLarge.Load() {
		return 0, ErrVideoTooLarge
	}
	n, err := c.src.Read(p)
	if c.analyzer == nil || n == 0 {
		return n, err
	}
	// Analyzer は、読めないデータを数えるだけで、エラーを返さない。
	_, _ = c.analyzer.Write(p[:n])
	video := c.analyzer.VideoFormat()
	if video == nil {
		return n, err
	}
	c.analyzer = nil
	if video.Height > maxTranscodeHeight {
		c.tooLarge.Store(true)
		c.onTooLarge()

		return 0, ErrVideoTooLarge
	}

	return n, err
}
