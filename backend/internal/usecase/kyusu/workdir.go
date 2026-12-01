package kyusu

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/SlashNephy/kotatsu/internal/lib/logattr"
)

// defaultWorkDirName は、作業ディレクトリを設定していないときに、OS の一時ディレクトリの下に作るディレクトリの名前。
const defaultWorkDirName = "kotatsu-kyusu"

// errNotPrivate は、既定の作業ディレクトリが Kotatsu のユーザーだけが書けるディレクトリでないことを表す。
var errNotPrivate = errors.New("the directory is not private to the current user")

// prepareWorkDir は、作業ディレクトリの下の name のディレクトリを作り直し、そのパスを返す。前に動いていたときの HLS が残っていれば消す。
//
// 作業ディレクトリを設定していなければ、OS の一時ディレクトリの下の kotatsu-kyusu を使う。ほかのユーザーと共有するホストでは、
// 先に作られたディレクトリに HLS を置くと、そのユーザーに差し替えられるので、既にあるディレクトリは、uid のユーザーの持ち物で、
// ほかのユーザーが書けないものに限って使う。条件に合わなければ、起動は止めずに警告を残し、一時ディレクトリの下に新しく作ったディレクトリを使う (#2378)。
// 設定した作業ディレクトリ (Kubernetes の emptyDir など) は、管理者が選んだものなので、そのまま使う。
func prepareWorkDir(workDir, name string, uid int, logger *slog.Logger) (string, error) {
	if workDir == "" {
		var err error
		if workDir, err = defaultWorkDir(uid, logger); err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return "", fmt.Errorf("failed to create the work directory: %w", err)
	}
	dir := filepath.Join(workDir, name)
	if err := os.RemoveAll(dir); err != nil {
		return "", fmt.Errorf("failed to clean the work directory: %w", err)
	}
	// 同じ作業ディレクトリを使う kyusu (all のライブ視聴と録画の再生や、同じホストの複数の kyusu) が並んで作り直すので、既にあっても使う。
	// 既定の場所は Kotatsu のユーザーだけが書けることを確認したので、ほかのユーザーはここに作れない。
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("failed to create the work directory: %w", err)
	}

	return dir, nil
}

// defaultWorkDir は、作業ディレクトリを設定していないときに使うディレクトリを返す。
func defaultWorkDir(uid int, logger *slog.Logger) (string, error) {
	dir := filepath.Join(os.TempDir(), defaultWorkDirName)
	err := os.Mkdir(dir, 0o700)
	if err == nil || errors.Is(err, os.ErrExist) {
		err = checkPrivate(dir, uid)
	}
	if err == nil {
		return dir, nil
	}
	fallback, mkErr := os.MkdirTemp(os.TempDir(), defaultWorkDirName+"-")
	if mkErr != nil {
		return "", fmt.Errorf("failed to create the work directory: %w", errors.Join(err, mkErr))
	}
	if logger != nil {
		logger.Warn("the default work directory is not private to Kotatsu; using another directory. Set kyusu.work_dir, or remove the directory",
			logattr.String("directory", dir), logattr.String("fallback", fallback), logattr.Error(err))
	}

	return fallback, nil
}

// checkPrivate は、dir がシンボリックリンクでないディレクトリで、uid のユーザーの持ち物で、ほかのユーザーが書けないことを確認する。
func checkPrivate(dir string, uid int) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("failed to check the work directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: not a directory", errNotPrivate)
	}

	return checkOwner(info, uid)
}
