import { describe, expect, test } from 'vitest';

import { aacInitSegment, mediaSegment, type Mp4Sample } from './fmp4';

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
