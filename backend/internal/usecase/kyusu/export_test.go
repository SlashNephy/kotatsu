package kyusu

import (
	"log/slog"
	"time"

	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
)

// Reap は reap をテストから呼ぶ。
func (l *Live) Reap(now time.Time) {
	l.reap(now)
}

// Reap は reap をテストから呼ぶ。
func (v *VOD) Reap(now time.Time) {
	v.reap(now)
}

// PrepareWorkDirAs は prepareWorkDir を、uid のユーザーが Kotatsu を動かしているものとしてテストから呼ぶ。
func PrepareWorkDirAs(workDir, name string, uid int, logger *slog.Logger) (string, error) {
	return prepareWorkDir(workDir, name, uid, logger)
}

// CUDACacheEnvAs は cudaCacheEnv を、uid のユーザーが Kotatsu を動かしているものとしてテストから呼ぶ。
func CUDACacheEnvAs(cfg *config.Kyusu, uid int, logger *slog.Logger) []string {
	return cudaCacheEnv(cfg, uid, logger)
}

// VODPlaylist は vodPlaylist をテストから呼ぶ。タイムシフトのように、I フレームの時間が 0 から始まらない場合を確認するのに使う。
// 映像は起点から残っているものとする。
func VODPlaylist(keyframes []time.Duration, inProgress, passthrough, sliding bool) string {
	return vodPlaylist(vodSegments(keyframes, 0, inProgress, passthrough), inProgress, sliding)
}

// NextSegment は、start 番目から書き始め、writing 番目を書き始めたエンコーダーが、dir に次に書くセグメントの番号を返す。
func NextSegment(dir string, start, writing int) int {
	run := &vodRun{next: start}
	run.writing.Store(int64(writing))

	return run.nextSegment(dir)
}

// PassthroughOptions は passthroughOptions をテストから呼ぶ。
func PassthroughOptions(points []stream.Keyframe, number int) (*RunOptions, time.Duration, error) {
	return passthroughOptions(points, number)
}
