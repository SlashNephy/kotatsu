package autocaption

import (
	"cmp"
	"context"
	"log/slog"
	"os"

	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/workdir"
)

// workDirs は、取り出した WAV を置く作業ディレクトリの種類を返す。ジョブは JobTimeout で打ち切られるので、打ち切った後の片付けと、
// 共有ストレージの時計のずれを見込んで、その 2 倍を過ぎたら、使われていないとみなす。
func workDirs() workdir.Kind {
	return workdir.Kind{Prefix: "kotatsu-captions-", AbandonedAfter: 2 * JobTimeout}
}

// MakeWorkDir は、取り出した WAV を置く作業ディレクトリを parent の下に作り、そのパスを返す。parent が空なら OS の一時ディレクトリの下に作る。
// 使い終えたら、呼び出し側が消す。
func MakeWorkDir(ctx context.Context, parent string, clk clock.Clock, logger *slog.Logger) (string, error) {
	return workdir.Make(ctx, cmp.Or(parent, os.TempDir()), workDirs(), clk, logger)
}
