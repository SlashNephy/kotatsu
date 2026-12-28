import { describe, expect, test } from 'vitest';

import { hevcCodec, parseSps, splitNals } from './hevcBitstream';

// hex は、16 進の文字列をバイト列にする。
function hex(text: string): Uint8Array {
  return Uint8Array.from(text.match(/../g) ?? [], (byte) => Number.parseInt(byte, 16));
}

describe('splitNals', () => {
  test.each([
    { name: '空の入力', data: [], want: [] },
    { name: 'start code がない', data: [0x40, 0x01, 0x0c], want: [] },
    {
      name: '3 バイトと 4 バイトの start code が混ざる',
      data: [0, 0, 0, 1, 0x46, 0x01, 0x50, 0, 0, 1, 0x40, 0x01, 0x0c],
      want: [
        [0x46, 0x01, 0x50],
        [0x40, 0x01, 0x0c],
      ],
    },
    {
      name: '後ろの 0 の詰め物を含めない',
      data: [0, 0, 1, 0x46, 0x01, 0x50, 0, 0, 0, 0, 1, 0x26, 0x01, 0xaf, 0, 0, 0],
      want: [
        [0x46, 0x01, 0x50],
        [0x26, 0x01, 0xaf],
      ],
    },
    {
      name: '途中の 00 00 03 と 00 00 02 では区切らない',
      data: [0, 0, 1, 0x26, 0x01, 0, 0, 3, 1, 0, 0, 2, 0xaf],
      want: [[0x26, 0x01, 0, 0, 3, 1, 0, 0, 2, 0xaf]],
    },
    {
      name: 'ヘッダーに満たないものを含めない',
      data: [0, 0, 1, 0x26, 0, 0, 1, 0x26, 0x01, 0xaf],
      want: [[0x26, 0x01, 0xaf]],
    },
  ])('$name', ({ data, want }) => {
    expect(splitNals(Uint8Array.from(data)).map((nal) => [...nal])).toEqual(want);
  });
});

// 期待値は、同じビットストリームを ffprobe で読んだもの。
describe('parseSps と hevcCodec', () => {
  test.each([
    {
      name: '10 ビットの HLG で、時間方向の層が 3 つあり、切り抜きのある映像',
      nal: '42010402200000030090000003000003005a0000a005020169dd3659594aca565924caf016a1224120800001f48000753004',
      want: {
        width: 636,
        height: 358,
        profileIdc: 2,
        tier: 0,
        level: 90,
        chromaFormat: 1,
        bitDepthLuma: 10,
        bitDepthChroma: 10,
        temporalLayers: 3,
        color: { primaries: 9, transfer: 18, matrix: 9, fullRange: false },
      },
      codec: 'hvc1.2.4.L90.90',
    },
    {
      name: '8 ビットで、色を書いていない映像',
      nal: '42010101600000030090000003000003005aa005020169dd65959a49395e02d01000003e90000ea60080',
      want: {
        width: 636,
        height: 358,
        profileIdc: 1,
        tier: 0,
        level: 90,
        chromaFormat: 1,
        bitDepthLuma: 8,
        bitDepthChroma: 8,
        temporalLayers: 1,
        color: null,
      },
      codec: 'hvc1.1.6.L90.90',
    },
    {
      name: '2160p の High tier の映像',
      nal: '420101222000000300900000030000030099a001e020021c4d96566924caf016a0202020800001f48000753004',
      want: {
        width: 3840,
        height: 2160,
        profileIdc: 2,
        tier: 1,
        level: 153,
        bitDepthLuma: 10,
        color: { primaries: 1, transfer: 1, matrix: 1, fullRange: false },
      },
      codec: 'hvc1.2.4.H153.90',
    },
  ])('$name', ({ nal, want, codec }) => {
    const sps = parseSps(hex(nal));
    expect(sps).toMatchObject(want);
    expect(hevcCodec(sps)).toBe(codec);
  });

  test('途中で切れていたら投げる', () => {
    expect(() => parseSps(hex('420101016000000300900000'))).toThrow();
  });
});
