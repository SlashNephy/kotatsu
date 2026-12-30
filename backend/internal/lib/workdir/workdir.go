// Package workdir は、ジョブが大きな一時ファイルを置く作業ディレクトリを作り、プロセスが落ちて残ったものを片付ける。
package workdir

import (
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

// Kind は、作業ディレクトリの種類。
type Kind struct {
	// Prefix は、名前の先頭。後ろに os.MkdirTemp が数字を付ける。
	Prefix string
	// AbandonedAfter は、最後に書いてから、使われていないとみなすまでの時間。書き終えたファイルを読む間は更新日時が変わらないので、
	// ジョブの時間の上限より長くする。
	AbandonedAfter time.Duration
}

// Make は、kind の作業ディレクトリを parent の下に作り、そのパスを返す。使い終えたら、呼び出し側が消す。
// プロセスが途中で落ちると消せずに残るので、作る前に、残っているものを片付ける。片付けに失敗しても、警告を残して続ける。
func Make(ctx context.Context, parent string, kind Kind, clk clock.Clock, logger *slog.Logger) (string, error) {
	RemoveAbandoned(ctx, parent, kind, clk, logger)
	dir, err := os.MkdirTemp(parent, kind.Prefix)
	if err != nil {
		return "", fmt.Errorf("failed to create a working directory: %w", err)
	}

	return dir, nil
}

// RemoveAbandoned は、プロセスが途中で落ちて parent の下に残った、kind の作業ディレクトリを消す。失敗しても、警告を残すだけにする。
// Make も呼ぶが、残ったものが空き容量を減らしているので、Make の前に空き容量を確認するときは、確認する前に呼ぶ。
func RemoveAbandoned(ctx context.Context, parent string, kind Kind, clk clock.Clock, logger *slog.Logger) {
	if err := kind.removeAbandoned(parent, clk.Now()); err != nil {
		logger.WarnContext(ctx, "failed to remove abandoned work directories", logattr.String("directory", parent), logattr.Error(err))
	}
}

// removeAbandoned は、parent の下の作業ディレクトリのうち、最後に書いてから AbandonedAfter を過ぎたものを消す。
// parent は、ほかのプロセスのジョブや、ほかのソフトも使うので、名前の形が違うものと、使われているかもしれないものは消さない。
func (k Kind) removeAbandoned(parent string, now time.Time) error {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return fmt.Errorf("failed to list the work directories: %w", err)
	}
	errs := []error{}
	for _, entry := range entries {
		// シンボリックリンクは IsDir が false になるので、リンクの先を消すことはない。
		if !entry.IsDir() || !k.owns(entry.Name()) {
			continue
		}
		dir := filepath.Join(parent, entry.Name())
		written, err := lastWritten(dir)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
			// ほかのジョブが先に消したか、同じディレクトリを共有するほかのユーザーのもの。
			continue
		}
		if err != nil {
			errs = append(errs, err)

			continue
		}
		if now.Sub(written) <= k.AbandonedAfter {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			errs = append(errs, fmt.Errorf("failed to remove the work directory: %w", err))
		}
	}

	return errors.Join(errs...)
}

// owns は、name が、Make の作るディレクトリの名前の形 (Prefix に数字が続く) かを返す。
// Prefix が空だと、名前が数字だけの、ほかのディレクトリまで消してしまうので、当てはまるものはないとみなす。
func (k Kind) owns(name string) bool {
	suffix, ok := strings.CutPrefix(name, k.Prefix)

	return ok && k.Prefix != "" && suffix != "" && strings.Trim(suffix, "0123456789") == ""
}

// lastWritten は、作業ディレクトリ dir と、その中のファイルの更新日時のうち、最も新しいものを返す。
// ファイルに追記してもディレクトリの更新日時は変わらないので、書いている間も新しいとみなせるよう、ファイルも見る。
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
