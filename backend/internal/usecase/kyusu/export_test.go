package kyusu

import (
	"log/slog"
	"time"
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
