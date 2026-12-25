//go:build !windows

package kago

import (
	"errors"
	"syscall"
)

// nameTooLong は、err が、ファイルシステムに置けない長さの名前であることを表すかを返す。
func nameTooLong(err error) bool {
	return errors.Is(err, syscall.ENAMETOOLONG)
}
