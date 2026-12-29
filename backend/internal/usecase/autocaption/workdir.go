package autocaption

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/logattr"
)

const (
	// workDirPrefix は、取り出した WAV を置く作業ディレクトリの名前の先頭。後ろに os.MkdirTemp が数字を付ける。
	workDirPrefix = "kotatsu-captions-"
	// abandonedAfter は、作業ディレクトリを最後に書いてから、使われていないとみなすまでの時間。
	// 書き起こしの間は WAV を読むだけで、更新日時が変わらない。ジョブは JobTimeout で打ち切られるので、
	// 打ち切った後の片付けと、共有ストレージの時計のずれを見込んで、その 2 倍にする。
	abandonedAfter = 2 * JobTimeout
)

// MakeWorkDir は、取り出した WAV を置く作業ディレクトリを parent の下に作り、そのパスを返す。parent が空なら OS の一時ディレクトリの下に作る。
// 使い終えたら、呼び出し側が消す。プロセスが途中で落ちると消せずに残るので、作る前に、残っているものを片付ける。片付けに失敗しても、警告を残して続ける。
func MakeWorkDir(ctx context.Context, parent string, clk clock.Clock, logger *slog.Logger) (string, error) {
	parent = cmp.Or(parent, os.TempDir())
	if err := removeAbandonedWorkDirs(parent, clk.Now()); err != nil {
		logger.WarnContext(ctx, "failed to remove abandoned caption work directories", logattr.String("directory", parent), logattr.Error(err))
	}
	dir, err := os.MkdirTemp(parent, workDirPrefix)
	if err != nil {
		return "", fmt.Errorf("failed to create a working directory: %w", err)
	}

	return dir, nil
}

// removeAbandonedWorkDirs は、parent の下の作業ディレクトリのうち、最後に書いてから abandonedAfter を過ぎたものを消す。
// parent は、ほかのプロセスの字幕のジョブや、ほかのソフトも使うので、名前の形が違うものと、使われているかもしれないものは消さない。
func removeAbandonedWorkDirs(parent string, now time.Time) error {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return fmt.Errorf("failed to list the work directories: %w", err)
	}
	errs := []error{}
	for _, entry := range entries {
		// シンボリックリンクは IsDir が false になるので、リンクの先を消すことはない。
		if !entry.IsDir() || !isWorkDirName(entry.Name()) {
			continue
		}
		dir := filepath.Join(parent, entry.Name())
		written, err := lastWritten(dir)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
			// ほかのジョブが先に消したか、OS の一時ディレクトリを共有するほかのユーザーのもの。
			continue
		}
		if err != nil {
			errs = append(errs, err)

			continue
		}
		if now.Sub(written) <= abandonedAfter {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			errs = append(errs, fmt.Errorf("failed to remove the work directory: %w", err))
		}
	}

	return errors.Join(errs...)
}

// isWorkDirName は、name が、MakeWorkDir の作るディレクトリの名前の形 (workDirPrefix に数字が続く) かを返す。
func isWorkDirName(name string) bool {
	suffix, ok := strings.CutPrefix(name, workDirPrefix)

	return ok && suffix != "" && strings.Trim(suffix, "0123456789") == ""
}

// lastWritten は、作業ディレクトリ dir と、その中のファイルの更新日時のうち、最も新しいものを返す。
// ファイルに追記してもディレクトリの更新日時は変わらないので、WAV を書いている間も新しいとみなせるよう、ファイルも見る。
func lastWritten(dir string) (time.Time, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return time.Time{}, fmt.Errorf("failed to inspect the work directory: %w", err)
	}
	latest := info.ModTime()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return time.Time{}, fmt.Errorf("failed to list the work directory: %w", err)
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return time.Time{}, fmt.Errorf("failed to inspect a file in the work directory: %w", err)
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}

	return latest, nil
}
