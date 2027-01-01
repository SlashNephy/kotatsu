import { describe, expect, test } from 'vitest';

import type { BroadcastRatesSnapshot } from './broadcastRates';
import type { DecodePictureStats, DecodeStats } from './decodeProtocol';
import { decodeLagStatus, decodeReading } from './decodeReading';
import { StreamMeter } from './streamMeter';

const picture: DecodePictureStats = {
  width: 1440,
  height: 1080,
  interlaced: true,
  film: false,
  interpolated: false,
  upscaled: null,
  anime4K: false,
  notUpscaled: { width: 1348, height: 758 },
  hdr: false,
};

function stats(override: Partial<DecodeStats> = {}): DecodeStats {
  return {
    decodeMs: null,
    presented: 0,
    dropped: 0,
    bytesRead: 0,
    waited: false,
    finished: false,
    skippingB: false,
    decoder: { name: 'builtin', threads: 1 },
    picture,
    lag: { lag: null, maxLag: 0, jumps: 0 },
    shownFps: null,
    ...override,
  };
}

const rates: BroadcastRatesSnapshot = {
  bps: null,
  totalBps: null,
  seconds: null,
  drops: 3,
  errors: 1,
  scrambled: 0,
  clock: null,
};

describe('decodeReading', () => {
  test.each([
    {
      name: '内訳が届いていなければ、TS の異常の数は出さない',
      rates: null,
      want: null,
    },
    {
      name: '内訳の数を、TS の異常の数にする',
      rates,
      want: { dropped: 3, errors: 1, scrambled: 0 },
    },
  ])('$name', ({ rates, want }) => {
    const reading = decodeReading({
      load: 1,
      stats: stats(),
      receivedEnd: 1,
      mediaOrigin: 900,
      rates,
    });

    expect(reading.transport).toEqual(want);
  });

  test.each([
    { name: 'まだデコードしていなければ、放送の映像は出さない', picture: null, want: null },
    {
      name: '符号化された大きさと、拡大していない理由を出す',
      picture,
      want: {
        width: 1440,
        height: 1080,
        interlaced: true,
        notUpscaled: { width: 1348, height: 758 },
      },
    },
  ])('$name', ({ picture, want }) => {
    const reading = decodeReading({
      load: 1,
      stats: stats({ picture }),
      receivedEnd: null,
      mediaOrigin: null,
      rates: null,
    });

    if (want === null) {
      expect(reading.source).toBeNull();
    } else {
      expect(reading.source).toMatchObject({ ...want, shownFps: null, unfiltered: false });
    }
  });

  test('読んだ量を、届いた音の終わりの進みあたりのビットレートにする', () => {
    const meter = new StreamMeter();
    const feed = (at: number, bytesRead: number, receivedEnd: number) =>
      meter.feedTs(
        at,
        decodeReading({
          load: 1,
          stats: stats({ bytesRead }),
          receivedEnd,
          mediaOrigin: 900,
          rates: null,
        }),
      );
    feed(1_000, 1_000_000, 1);
    feed(2_000, 3_000_000, 2);

    expect(meter.bitrate.rate(2_000)).toBe(16_000_000);
    expect(meter.mediaOrigin).toBe(900);
  });

  test('届いた音の終わりが分かるまでに読んだ量は、ビットレートに数えない', () => {
    const meter = new StreamMeter();
    const feed = (at: number, bytesRead: number, receivedEnd: number | null) =>
      meter.feedTs(
        at,
        decodeReading({
          load: 1,
          stats: stats({ bytesRead }),
          receivedEnd,
          mediaOrigin: receivedEnd === null ? null : 900,
          rates: null,
        }),
      );
    // 起点が決まる前に 2 MB 読み、決まってから 1 秒で 2 MB 読んだ。
    feed(1_000, 2_000_000, null);
    feed(2_000, 2_000_000, 0.1);
    feed(3_000, 4_000_000, 1.1);

    expect(meter.bitrate.rate(3_000)).toBe(16_000_000);
  });

  test.each([
    { waited: true, finished: false },
    { waited: true, finished: true },
    { waited: false, finished: false },
  ])('worker が読むのを待ったかと、読み終えたか (%o) を、そのまま渡す', (read) => {
    const reading = decodeReading({
      load: 1,
      stats: stats(read),
      receivedEnd: null,
      mediaOrigin: null,
      rates: null,
    });

    expect(reading).toMatchObject(read);
  });

  test('worker が計測したフレームレートを、映しているフレームレートとして出す', () => {
    const reading = decodeReading({
      load: 1,
      stats: stats({ shownFps: 59.94 }),
      receivedEnd: null,
      mediaOrigin: null,
      rates: null,
    });

    expect(reading.source?.shownFps).toBe(59.94);
  });
});

describe('decodeLagStatus', () => {
  test.each([
    { name: '様子が届いていなければ出さない', stats: null, want: null },
    {
      name: '数えた遅れと飛び直した回数を出す',
      stats: stats({ lag: { lag: 0.02, maxLag: 0.5, jumps: 2 } }),
      want: { measurable: true, lag: 0.02, maxLag: 0.5, jumps: 2, dropRatio: null },
    },
  ])('$name', ({ stats, want }) => {
    expect(decodeLagStatus(stats)).toEqual(want);
  });
});
