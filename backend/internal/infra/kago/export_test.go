package kago

import (
	"io/fs"
	"os"
)

// ScanThrough は、ディレクトリ dir をプールとし、wrap で包んだファイルシステムを通して走査する。読み出しのエラーを起こすテストに使う。
func ScanThrough(dir string, wrap func(fs.FS) fs.FS) (*ScanResult, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	return scanRoot(root, wrap(root.FS()), "main", []os.FileInfo{}, "")
}
