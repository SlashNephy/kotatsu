package domain

import (
	"fmt"
	"hash/fnv"
	"unicode/utf8"
)

// maxNameBytes は、多くのファイルシステムでの、名前 1 つあたりの長さの上限。
const maxNameBytes = 255

// FitFileName は、base に suffix を付けた名前を返す。
// 名前が maxNameBytes を超えるときは、base を文字の境界で切り詰める。切り詰めて同じ名前になるファイル (末尾の連番だけが違うものなど) を
// 見分けられるように、元の base から求めた値を足す。同じ base と suffix からは、いつも同じ名前を作る。
func FitFileName(base, suffix string) string {
	if len(base)+len(suffix) <= maxNameBytes {
		return base + suffix
	}
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(base))
	suffix = fmt.Sprintf("~%08x%s", hash.Sum32(), suffix)
	cut := max(maxNameBytes-len(suffix), 0)
	for cut > 0 && !utf8.RuneStart(base[cut]) {
		cut--
	}

	return base[:cut] + suffix
}
