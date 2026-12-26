//go:build windows

package kago

import (
	"errors"

	"golang.org/x/sys/windows"
)

// nameTooLong は、err が、ファイルシステムに置けない長さか文字の名前であることを表すかを返す。
func nameTooLong(err error) bool {
	return errors.Is(err, windows.ERROR_INVALID_NAME) || errors.Is(err, windows.ERROR_FILENAME_EXCED_RANGE)
}
