package model

// CaptureLibraryFile は、キャプチャを撮ったライブラリのファイル (#2931)。今も同じファイルかは、リゾルバがファイルの情報を読んで決める。
type CaptureLibraryFile struct {
	Library string `json:"library"`
	Path    string `json:"path"`
	// FileID は、撮ったときのファイルの ID。スキーマには出さない。
	FileID string `json:"-"`
}
