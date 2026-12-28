package model

import "context"

// CaptureLibraryFile は、キャプチャを撮ったライブラリのファイル (#2931)。今も同じファイルかは、リゾルバがファイルの情報を読んで決める。
type CaptureLibraryFile struct {
	Library string `json:"library"`
	Path    string `json:"path"`
	// FileID は、撮ったときのファイルの ID。スキーマには出さない。
	FileID string `json:"-"`
	// Identify は、ファイルの今の ID を返す。一覧の 1 回の問い合わせで、同じファイルを何度も読まないよう、一覧で共有する。
	// nil なら、リゾルバが 1 つずつ読む。スキーマには出さない。
	Identify func(ctx context.Context) (string, bool) `json:"-"`
}
