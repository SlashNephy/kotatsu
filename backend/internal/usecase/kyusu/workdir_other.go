//go:build !unix

package kyusu

import "io/fs"

// checkOwner は、Unix 以外では持ち主と権限を確認しない。Windows の一時ディレクトリはユーザーごとに分かれているからだ。
func checkOwner(fs.FileInfo, int) error {
	return nil
}
