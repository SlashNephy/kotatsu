//go:build linux || darwin

package kago

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// checkRemovable は、ディレクトリ dir の中のファイルを消せなければ、エラーを返す。
// ファイルを消すのに要るのは、ファイルではなくディレクトリに書き込む権限である。読み取り専用のファイルシステムでもエラーになる。
// ファイルを作って試すと、空き容量がないときに失敗するので、権限だけを確認する。
func checkRemovable(dir string) error {
	if err := unix.Access(dir, unix.W_OK|unix.X_OK); err != nil {
		return fmt.Errorf("failed to access %s for writing: %w", dir, err)
	}

	return nil
}
