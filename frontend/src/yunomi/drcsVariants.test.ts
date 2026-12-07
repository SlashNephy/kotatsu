import { describe, expect, test } from 'vitest';

import { drcsVariantDigests } from './drcsVariants';

const bytes = (hex: string) =>
  new Uint8Array(hex.match(/../g)!.map((byte) => Number.parseInt(byte, 16))).buffer;

// 期待する MD5 は、同じ画像を libaribcaption (vendor/libaribcaption/SOURCE の commit) の GetDRCSDigest に渡して求めた値。
// サーバーのテスト (backend/internal/lib/ts/caption_test.go) と同じ画像を使う。
describe('drcsVariantDigests', () => {
  test.each([
    {
      name: '4 階調で両端が黒なら、右、左の順に 2 画素ずらす',
      image: { width: 8, height: 4, depth: 2, binary: bytes('067001600bf002f0') },
      expected: ['cef3190229aa88a52cfdf9b52caa2d89', '38450aecc4fc3219db7a05f2d8ca3a9e'],
    },
    {
      name: '右の端が黒でなければ、右へはずらさない',
      image: { width: 8, height: 4, depth: 2, binary: bytes('0c210f730dd708d9') },
      expected: ['70bc88c9523a114299ed51de804c0d95'],
    },
    {
      name: '左の端が黒でなければ、左へはずらさない',
      image: { width: 8, height: 4, depth: 2, binary: bytes('53c07d708eb04db0') },
      expected: ['0463e4d736e430fc9855ea9cee326a1c'],
    },
    {
      name: '画素のビット数がバイトにそろわない 4 階調は、端数のバイトがあれば変形する',
      image: { width: 6, height: 3, depth: 2, binary: bytes('0a00b00c00') },
      expected: ['8f45cdbb095c4440201f2b1da928e12f', 'b74315b8eaf9f8b8622e9195abdf65ff'],
    },
    {
      // aribb24.js は、端数のビットを含むバイトを渡さない。
      name: '端数のバイトがなければ変形しない',
      image: { width: 6, height: 3, depth: 2, binary: bytes('0a00b00c') },
      expected: [],
    },
    {
      name: '2 階調の 16×18 は、2 倍にして 36×36 の左、中央、右に置く',
      image: {
        width: 16,
        height: 18,
        depth: 1,
        binary: bytes('1966fb7f2f908295424b45799d1767e5b593808129caf3107a430f5d8ac7e8e3d6f0f33f'),
      },
      expected: [
        'fef56972d622f2602e8c45e12ffc350a',
        '821977fb43c9e6655fae37dc2cd37892',
        'a8a37c234aeb659c1b84469592ffe323',
      ],
    },
    {
      name: '幅が奇数の 4 階調は変形しない',
      image: { width: 7, height: 4, depth: 2, binary: bytes('df097885d16cb8') },
      expected: [],
    },
  ])('$name', ({ image, expected }) => {
    expect(drcsVariantDigests(image)).toEqual(expected);
  });
});
