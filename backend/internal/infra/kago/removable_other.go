//go:build !linux && !darwin

package kago

// checkRemovable は、Linux と macOS 以外では権限を確認できないので、消せるものとする。
func checkRemovable(string) error {
	return nil
}
