import { md5 } from './md5';

// 外字の画像を少し変形した画像の MD5 (#2608、設計書 7.4)。同じ字形でも、局や番組によって画像の位置がずれていて、
// 置き換えのテーブルの MD5 と合わないことがある。変形は、テーブルを作った libaribcaption と同じにする。
// テーブルは、この変形で当たる外字の MD5 を載せていないからである。サーバー (backend/internal/lib/ts/drcsvariant.go) と同じにする。

// DRCSImage は、外字の画像。depth は、aribb24.js が渡す 1 画素のビット数。
type DRCSImage = { width: number; height: number; depth: number; binary: ArrayBuffer };

// maxSize は、A プロファイルの外字の幅と高さの上限。
const maxSize = 36;
// mobileWidth と mobileHeight は、C プロファイル (部分受信) の外字の幅と高さ。
const mobileWidth = 16;
const mobileHeight = 18;

// drcsVariantDigests は、外字の画像を少し変形した画像の MD5 を、置き換えのテーブルを検索する順に返す。
// 変形しない大きさと階調の画像では、空を返す。
export function drcsVariantDigests(image: DRCSImage): string[] {
  const { width, height, depth } = image;
  const pixels = new Uint8Array(image.binary);
  if (
    depth === 2 &&
    width >= 4 &&
    width <= maxSize &&
    width % 2 === 0 &&
    height >= 1 &&
    height <= maxSize
  ) {
    return shiftedDigests(pixels, width / 2, height);
  }
  if (depth === 1 && width === mobileWidth && height === mobileHeight) {
    return doubledDigests(pixels);
  }

  return [];
}

// shiftedDigests は、4 階調の画像 (A プロファイル) を、右と左に 2 画素ずらした画像の MD5 を、この順に返す。
// 画像は 1 画素が 2 ビットなので、2 画素を 4 ビットの 1 つの値として扱う。columns は、1 行にあるその値の数。
// ずらす向きの端の 2 画素が、どの行でも黒 (0) のときだけずらす。端に何かあれば、ずらすと字形が欠けるからである。
function shiftedDigests(pixels: Uint8Array, columns: number, rows: number): string[] {
  const n = columns * rows;
  const size = Math.ceil(n / 2);
  // aribb24.js は、端数のビットを含むバイトを渡さない。足りなければ、最後の値が分からないので変形しない。
  if (pixels.length < size) {
    return [];
  }
  const at = (i: number) => (pixels[i >> 1]! >> (4 - (i & 1) * 4)) & 0x0f;
  let rightEmpty = true;
  let leftEmpty = true;
  for (let row = 0; row < rows; row++) {
    leftEmpty &&= at(row * columns) === 0;
    rightEmpty &&= at(row * columns + columns - 1) === 0;
  }
  // shift は、各行を横に by ずらした画像の MD5 を返す。空いた端は黒にする。
  const shift = (by: number) => {
    const out = new Uint8Array(size);
    for (let i = 0; i < n; i++) {
      const column = (i % columns) - by;
      if (column >= 0 && column < columns) {
        out[i >> 1]! |= at(i - by) << (4 - (i & 1) * 4);
      }
    }

    return md5(out);
  };
  const digests: string[] = [];
  if (rightEmpty) {
    digests.push(shift(1));
  }
  if (leftEmpty) {
    digests.push(shift(-1));
  }

  return digests;
}

// doubledDigests は、2 階調の 16×18 の画像 (C プロファイル) を縦横 2 倍にし、4 階調の 36×36 の画像の左、中央、右に置いた画像の MD5 を、
// この順に返す。2 倍にした画像の幅は 32 なので、左から 0、2、4 画素の位置に置く。
function doubledDigests(pixels: Uint8Array): string[] {
  // columns は、36×36 の画像の 1 行にある、2 画素 (4 ビット) の値の数。rowBytes は、その 1 行のバイト数。
  const columns = maxSize / 2;
  const rowBytes = (maxSize * 2) / 8;
  if (pixels.length < (mobileWidth * mobileHeight) / 8) {
    return [];
  }
  const digests: string[] = [];
  for (let offset = 0; offset < 3; offset++) {
    const out = new Uint8Array(maxSize * rowBytes);
    for (let y = 0; y < mobileHeight; y++) {
      for (let x = 0; x < mobileWidth; x++) {
        if (((pixels[(y * mobileWidth) / 8 + (x >> 3)]! >> (7 - (x & 7))) & 1) === 0) {
          continue;
        }
        // 元の 1 画素を、最も濃い 2 画素にし、下の行にも同じものを置く。
        const i = 2 * y * columns + offset + x;
        out[i >> 1]! |= 0x0f << (4 - (i & 1) * 4);
        out[rowBytes + (i >> 1)]! |= 0x0f << (4 - (i & 1) * 4);
      }
    }
    digests.push(md5(out));
  }

  return digests;
}
