package ts

import (
	"crypto/md5" //nolint:gosec // G501: 外字の置き換えのテーブルは画像の MD5 で検索する (設計書 7.4)。暗号には使わない。
	"encoding/hex"
)

const (
	// drcsMaxSize は、A プロファイルの外字の幅と高さの上限。
	drcsMaxSize = 36
	// drcsMobileWidth と drcsMobileHeight は、C プロファイル (部分受信) の外字の幅と高さ。
	drcsMobileWidth  = 16
	drcsMobileHeight = 18
)

// drcsVariantDigests は、外字の画像 pixels (幅 width、高さ height、階調の数 depth) を少し変形した画像の MD5 を、検索する順に返す (#2608)。
// 同じ字形でも、局や番組によって画像の位置がずれていて、置き換えのテーブルの MD5 と合わないことがある。
// 変形は、置き換えのテーブルを作った libaribcaption と同じにする。テーブルは、この変形で当たる外字の MD5 を載せていないからである。
// pixels は、端数のビットを含むバイトまでを渡す。変形しない大きさと階調の画像では、空を返す。
func drcsVariantDigests(pixels []byte, width, height, depth int) []string {
	switch {
	case depth == 4 && width >= 4 && width <= drcsMaxSize && width%2 == 0 && height >= 1 && height <= drcsMaxSize:
		return shiftedDRCSDigests(pixels, width/2, height)
	case depth == 2 && width == drcsMobileWidth && height == drcsMobileHeight:
		return doubledDRCSDigests(pixels)
	default:
		return []string{}
	}
}

// shiftedDRCSDigests は、4 階調の画像 (A プロファイル) を、右と左に 2 画素ずらした画像の MD5 を、この順に返す。
// 画像は 1 画素が 2 ビットなので、2 画素を 4 ビットの 1 つの値として扱う。columns は、1 行にあるその値の数。
// ずらす向きの端の 2 画素が、どの行でも黒 (0) のときだけずらす。端に何かあれば、ずらすと字形が欠けるからである。
// 左の端に何かあれば、libaribcaption と同じく、左へはずらさない。
func shiftedDRCSDigests(pixels []byte, columns, rows int) []string {
	n := columns * rows
	if len(pixels) < (n+1)/2 {
		return []string{}
	}
	at := func(i int) byte { return pixels[i/2] >> (4 - i%2*4) & 0x0F }
	rightEmpty, leftEmpty := true, true
	for row := range rows {
		leftEmpty = leftEmpty && at(row*columns) == 0
		rightEmpty = rightEmpty && at(row*columns+columns-1) == 0
	}
	digests := []string{}
	// shift は、各行を横に by ずらした画像の MD5 を返す。空いた端は黒にする。
	shift := func(by int) string {
		out := make([]byte, (n+1)/2)
		for i := range n {
			if column := i%columns - by; column >= 0 && column < columns {
				out[i/2] |= at(i-by) << (4 - i%2*4)
			}
		}
		sum := md5.Sum(out) //nolint:gosec // G401: 理由は import のとおり。

		return hex.EncodeToString(sum[:])
	}
	if rightEmpty {
		digests = append(digests, shift(1))
	}
	if leftEmpty {
		digests = append(digests, shift(-1))
	}

	return digests
}

// doubledDRCSDigests は、2 階調の 16×18 の画像 (C プロファイル) を縦横 2 倍にし、4 階調の 36×36 の画像の左、中央、右に置いた画像の MD5 を、
// この順に返す。2 倍にした画像の幅は 32 なので、左から 0、2、4 画素の位置に置く。
func doubledDRCSDigests(pixels []byte) []string {
	const (
		// columns は、36×36 の画像の 1 行にある、2 画素 (4 ビット) の値の数。
		columns = drcsMaxSize / 2
		// rowBytes は、36×36 の画像の 1 行のバイト数。
		rowBytes = drcsMaxSize * 2 / 8
	)
	if len(pixels) < drcsMobileWidth*drcsMobileHeight/8 {
		return []string{}
	}
	digests := make([]string, 0, 3)
	for offset := range 3 {
		out := make([]byte, drcsMaxSize*rowBytes)
		for y := range drcsMobileHeight {
			for x := range drcsMobileWidth {
				if pixels[y*drcsMobileWidth/8+x/8]>>(7-x%8)&1 == 0 {
					continue
				}
				// 元の 1 画素を、最も濃い 2 画素にし、下の行にも同じものを置く。
				i := 2*y*columns + offset + x
				out[i/2] |= 0x0F << (4 - i%2*4)
				out[rowBytes+i/2] |= 0x0F << (4 - i%2*4)
			}
		}
		sum := md5.Sum(out) //nolint:gosec // G401: 理由は import のとおり。
		digests = append(digests, hex.EncodeToString(sum[:]))
	}

	return digests
}
