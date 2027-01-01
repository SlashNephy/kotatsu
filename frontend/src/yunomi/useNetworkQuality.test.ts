import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import type { NetworkMode, Step } from './networkQuality';
import { mediaOf } from './playerMedia';
import { decoded } from './route';
import { loadedToEnd, type NetworkStepEvent, useNetworkQuality } from './useNetworkQuality';

// ranges は、[始まり, 終わり] の並びから、読み込んである範囲を作る。
const ranges = (spans: [number, number][]) => ({
  length: spans.length,
  start: (index: number) => spans[index]![0],
  end: (index: number) => spans[index]![1],
});

describe('loadedToEnd', () => {
  test.each([
    {
      name: '今の位置の範囲が長さの終わりまであれば、読み込んである',
      spans: [[0, 600]] as [number, number][],
      currentTime: 595,
      duration: 600,
      want: true,
    },
    {
      // HLS のプレイリストの長さの和と、実際の端のずれ。
      name: '終わりの手前の誤差の内なら、読み込んである',
      spans: [[0, 599.7]] as [number, number][],
      currentTime: 595,
      duration: 600,
      want: true,
    },
    {
      name: '最後のセグメント (2 秒) が届いていなければ、読み込んでいない',
      spans: [[0, 598]] as [number, number][],
      currentTime: 590,
      duration: 600,
      want: false,
    },
    {
      name: '終わりまでの範囲が今の位置と離れていれば、読み込んでいない',
      spans: [
        [100, 120],
        [590, 600],
      ] as [number, number][],
      currentTime: 110,
      duration: 600,
      want: false,
    },
    {
      // 音声のほうが長く、映像の範囲の端を今の位置が越えたとき。
      name: '今の位置が終わりの誤差の内なら、範囲の外でも読み込んである',
      spans: [[0, 599.7]] as [number, number][],
      currentTime: 599.8,
      duration: 600,
      want: true,
    },
    {
      name: '長さが 0 なら、読み込んでいない',
      spans: [[0, 0]] as [number, number][],
      currentTime: 0,
      duration: 0,
      want: false,
    },
    {
      name: '長さが決まっていなければ (ライブ)、読み込んでいない',
      spans: [[0, 600]] as [number, number][],
      currentTime: 595,
      duration: Number.POSITIVE_INFINITY,
      want: false,
    },
    {
      name: '長さが分からなければ (NaN)、読み込んでいない',
      spans: [] as [number, number][],
      currentTime: 0,
      duration: Number.NaN,
      want: false,
    },
  ])('$name', ({ spans, currentTime, duration, want }) => {
    expect(loadedToEnd({ buffered: ranges(spans), currentTime, duration })).toBe(want);
  });
});

// bitrate は、下の再生で流す放送のビットレート (bps)。
const bitrate = 16_000_000;
// readAhead は、この端末でデコードする経路の worker が、読むのを待ち始める先読みの長さ (秒)。
const readAhead = 5;
const ladder: Step[] = [
  { name: decoded, bitrate: null },
  { name: '1080p', bitrate: 6_128_000 },
  { name: '720p', bitrate: 3_128_000 },
  { name: '480p', bitrate: 1_628_000 },
];

// playDecoded は、この端末でデコードする経路で、回線の速さを lines の順に変えながら再生し、画質の段階を動かしたことと、最後の様子を返す。
// worker と同じく、先読みが readAhead に届いたら読むのを待ち、読んだ量と待ったかを 1 秒ごとに通知する。
// 録画をすべて読み終えた後は、bps を null にする。worker は読まず、待ったことだけを通知し続ける。
function playDecoded(mode: NetworkMode, lines: { bps: number | null; seconds: number }[]) {
  const video = document.createElement('video');
  // end は、届いた映像の端 (秒)。ahead は、再生位置からそこまでの長さ。
  let end = 1;
  let ahead = 1;
  Object.defineProperties(video, {
    paused: { value: false },
    readyState: { value: HTMLMediaElement.HAVE_ENOUGH_DATA },
    currentTime: { get: () => end - ahead },
    buffered: { get: () => ranges([[0, end]]) },
  });
  const media = mediaOf(video);
  const steps: NetworkStepEvent[] = [];
  const { result, unmount } = renderHook(() =>
    useNetworkQuality(
      media,
      { current: decoded, automatic: true, networkLadder: ladder, setNetworkStep: () => {} },
      {
        mode,
        convert: false,
        decode: true,
        topBitrate: mode === 'probe' ? null : bitrate,
        ends: mode === 'rate',
        pictureInPicture: false,
        onStep: (event) => steps.push(event),
        onShortManual: () => {},
      },
    ),
  );
  act(() => {
    video.dispatchEvent(new Event('playing'));
  });
  let bytesRead = 0;
  for (const { bps, seconds } of lines) {
    for (let i = 0; i < seconds && steps.length === 0; i++) {
      act(() => {
        vi.advanceTimersByTime(1_000);
      });
      const left = Math.max(ahead - 1, 0);
      const reachable = left + (bps ?? 0) / bitrate;
      ahead = Math.min(reachable, readAhead);
      end += ahead - left;
      bytesRead += ((ahead - left) * bitrate) / 8;
      result.current.onReading({
        load: 1,
        bytesRead,
        mediaEnd: end,
        seeking: false,
        transport: null,
        source: null,
        decoder: null,
        mediaOrigin: 0,
        waited: bps === null || reachable >= readAhead,
        finished: bps === null,
      });
    }
  }
  const status = result.current.status();
  unmount();

  return { steps, status };
}

describe('この端末でデコードする経路の、受け取りの速さ', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  test('先に読んで待っている間は、速さを分からないとし、回線の不足とみなさない', () => {
    const { steps, status } = playDecoded('rate', [{ bps: 100_000_000, seconds: 60 }]);

    expect(steps).toEqual([]);
    expect(status).toMatchObject({ signals: [], receiveRate: null });
  });

  test('録画をすべて読み終えた後は、読む量が増えなくても、回線の不足とみなさない', () => {
    const { steps, status } = playDecoded('rate', [
      { bps: 100_000_000, seconds: 30 },
      { bps: null, seconds: 4 },
    ]);

    expect(steps).toEqual([]);
    expect(status).toMatchObject({ signals: [], receiveRate: null });
  });

  test.each([
    {
      name: '放送のビットレートに足りなければ、速さに収まる段階まで一度に下げる',
      lines: [{ bps: 5_000_000, seconds: 40 }],
      want: '720p',
    },
    {
      name: '待っていた後に回線が細くなったら、速さに収まる段階まで一度に下げる',
      lines: [
        { bps: 100_000_000, seconds: 30 },
        { bps: 5_000_000, seconds: 40 },
      ],
      want: '720p',
    },
    {
      // 先読みは減らないので、詰まりもバッファの減少も起きず、速さの不足だけが兆候になる。
      name: '再生は続いても、速さに余裕がなければ下げる',
      lines: [{ bps: 17_000_000, seconds: 40 }],
      want: '1080p',
    },
  ])('録画の再生で、$name', ({ lines, want }) => {
    const { steps } = playDecoded('rate', lines);

    expect(steps).toEqual([{ to: want, direction: 'down', reason: 'bandwidth' }]);
  });

  test('ライブで、放送と同じ速さで届いていれば、下げない', () => {
    const { steps, status } = playDecoded('probe', [{ bps: bitrate, seconds: 60 }]);

    expect(steps).toEqual([]);
    expect(status).toMatchObject({ signals: [], receiveRate: bitrate });
  });

  test('ライブで、回線が放送のビットレートに足りなければ、速さに収まる段階まで一度に下げる', () => {
    const { steps } = playDecoded('probe', [{ bps: 5_000_000, seconds: 40 }]);

    expect(steps).toEqual([{ to: '720p', direction: 'down', reason: 'bandwidth' }]);
  });
});
