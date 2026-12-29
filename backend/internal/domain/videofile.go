package domain

import (
	"path"
	"strings"
)

// VideoContentType は、プール内のパス rel の拡張子から、動画の種類 (Content-Type) を返す。動画でなければ false を返す。
// その他のファイルのうち、動画だけをブラウザで再生させ (設計書 6.3)、動画が残る録画を残す (設計書 5.6) のに使う。
// 拡張子から種類を検索する mime.types はコンテナイメージにないので、種類は自分で持つ。
func VideoContentType(rel string) (string, bool) {
	switch strings.ToLower(path.Ext(rel)) {
	case ".mp4", ".m4v":
		return "video/mp4", true
	case ".webm":
		return "video/webm", true
	case ".mkv":
		return "video/x-matroska", true
	case ".ts", ".m2ts":
		return "video/mp2t", true
	}

	return "", false
}
