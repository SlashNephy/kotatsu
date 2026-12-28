import { describe, expect, test } from 'vitest';

import { aacInitSegment, hevcInitSegment, mediaSegment, type Mp4Sample } from './fmp4';
import type { HevcSps } from './hevcBitstream';

// boxes は、data の from から to までに並ぶボックスを、種類と内容の範囲で返す。
function boxes(data: Uint8Array, from = 0, to = data.length) {
  const view = new DataView(data.buffer, data.byteOffset);
  const out: { type: string; start: number; end: number }[] = [];
  for (let at = from; at < to; at += view.getUint32(at)) {
    out.push({
      type: String.fromCharCode(...data.subarray(at + 4, at + 8)),
      start: at + 8,
      end: at + view.getUint32(at),
    });
  }

  return out;
}

function sample(bytes: number[], overrides: Partial<Mp4Sample> = {}): Mp4Sample {
  return {
    duration: 1_502,
    offset: 0,
    keyframe: false,
    data: [Uint8Array.from(bytes)],
    size: bytes.length,
    ...overrides,
  };
}

describe('mediaSegment', () => {
  test('mdat に、サンプルの内容を並びのとおりに入れる', () => {
    const data = mediaSegment(1, 0, [sample([1, 2]), sample([3]), sample([4, 5, 6])]);
    const [moof, mdat] = boxes(data);
    expect([moof?.type, mdat?.type]).toEqual(['moof', 'mdat']);
    expect([...data.subarray(mdat!.start, mdat!.end)]).toEqual([1, 2, 3, 4, 5, 6]);
  });

  test('32 ビットを超える時刻を書ける', () => {
    const time = 2 ** 33 + 12_345;
    const data = mediaSegment(1, time, [sample([1])]);
    const moof = boxes(data)[0]!;
    const traf = boxes(data, moof.start, moof.end).find(({ type }) => type === 'traf')!;
    const tfdt = boxes(data, traf.start, traf.end).find(({ type }) => type === 'tfdt')!;
    const view = new DataView(data.buffer);
    expect(view.getUint32(tfdt.start + 4) * 2 ** 32 + view.getUint32(tfdt.start + 8)).toBe(time);
  });
});

describe('hevcInitSegment', () => {
  const sps: HevcSps = {
    width: 3_840,
    height: 2_160,
    profileSpace: 0,
    tier: 0,
    profileIdc: 2,
    compatibility: 0x2000_0000,
    constraints: Uint8Array.of(0x90, 0, 0, 0, 0, 0),
    level: 153,
    chromaFormat: 1,
    bitDepthLuma: 10,
    bitDepthChroma: 10,
    temporalLayers: 1,
    temporalIdNested: true,
    color: { primaries: 9, transfer: 18, matrix: 9, fullRange: false },
  };
  // entry は、hvc1 のサンプルエントリーの、固定長の 78 バイトと、続くボックスを返す。
  const entry = (color: HevcSps['color']) => {
    const data = hevcInitSegment(
      {
        sps: { ...sps, color },
        vpsNals: [Uint8Array.of(0x40, 1)],
        spsNals: [Uint8Array.of(0x42, 1, 2)],
        ppsNals: [Uint8Array.of(0x44, 1)],
      },
      90_000,
    );
    let at = { start: 0, end: data.length };
    for (const type of ['moov', 'trak', 'mdia', 'minf', 'stbl', 'stsd']) {
      at = boxes(data, at.start, at.end).find((box) => box.type === type)!;
    }
    // stsd は、バージョンとフラグ、エントリーの数の 8 バイトの後にエントリーが並ぶ。
    const hvc1 = boxes(data, at.start + 8, at.end)[0]!;
    const children = boxes(data, hvc1.start + 78, hvc1.end);

    return {
      type: hvc1.type,
      size: [...data.subarray(hvc1.start + 24, hvc1.start + 28)],
      children: Object.fromEntries(
        children.map(({ type, start, end }) => [type, [...data.subarray(start, end)]]),
      ),
    };
  };

  // hvcC の期待値は、ISO/IEC 14496-15 の HEVCDecoderConfigurationRecord のフィールドの順に、手で書いたもの。
  test('大きさ、デコーダの設定、色の表し方を書く', () => {
    const { type, size, children } = entry(sps.color);
    expect(type).toBe('hvc1');
    expect(size).toEqual([0x0f, 0x00, 0x08, 0x70]);
    expect(children['hvcC']).toEqual([
      1, 2, 32, 0, 0, 0, 144, 0, 0, 0, 0, 0, 153, 240, 0, 252, 253, 250, 250, 0, 0, 15, 3, 160, 0,
      1, 0, 2, 64, 1, 161, 0, 1, 0, 3, 66, 1, 2, 162, 0, 1, 0, 2, 68, 1,
    ]);
    expect(children['colr']).toEqual([0x6e, 0x63, 0x6c, 0x78, 0, 9, 0, 18, 0, 9, 0]);
  });

  test('色の表し方が分からなければ、書かない', () => {
    expect(Object.keys(entry(null).children)).toEqual(['hvcC']);
  });
});

describe('aacInitSegment', () => {
  // AudioSpecificConfig の期待値は、FFmpeg が同じ構成の音声を MP4 に書いたときのもの。
  test.each([
    {
      name: '48 kHz の 2ch',
      sampleRate: 48_000,
      sampleRateIndex: 3,
      channels: 2,
      want: [0x11, 0x90],
    },
    {
      name: '48 kHz の 5.1ch',
      sampleRate: 48_000,
      sampleRateIndex: 3,
      channels: 6,
      want: [0x11, 0xb0],
    },
    {
      name: '32 kHz のモノラル',
      sampleRate: 32_000,
      sampleRateIndex: 5,
      channels: 1,
      want: [0x12, 0x88],
    },
  ])('$name', ({ sampleRate, sampleRateIndex, channels, want }) => {
    const data = aacInitSegment({ objectType: 2, sampleRate, sampleRateIndex, channels });
    // DecoderSpecificInfo (0x05) の長さは 2 バイト。
    const text = [...data].join(',');
    expect(text).toContain([0x05, 2, ...want, 0x06, 1, 0x02].join(','));
  });
});
