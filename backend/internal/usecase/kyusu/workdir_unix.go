//go:build unix

package kyusu

import (
	"fmt"
	"io/fs"
	"syscall"
)

// checkOwner は、info のディレクトリが uid のユーザーの持ち物で、グループとほかのユーザーが書けないことを確認する。
func checkOwner(info fs.FileInfo, uid int) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("%w: unknown owner", errNotPrivate)
	}
	if int64(stat.Uid) != int64(uid) {
		return fmt.Errorf("%w: owned by uid %d", errNotPrivate, stat.Uid)
	}
	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%w: writable by other users (%#o)", errNotPrivate, info.Mode().Perm())
	}

	return nil
}
