import Hls from 'hls.js';
import { describe, expect, test, vi } from 'vitest';

import { followSlidingPlaylist } from './slidingPlaylist';

// Fragment は、プレイリストのセグメント。hls.js と同じく、setStart で時刻を置き直す。
class Fragment {
  start: number;
  constructor(start: number) {
    this.start = start;
  }
  setStart(value: number) {
    this.start = value;
  }
}

// setup は、hls.js の代わりに、イベントだけを出せるものと、時刻と読み込んだ範囲を決められる video を用意する。
function setup(start: number) {
  const handlers = new Map<string, (event: string, data: unknown) => void>();
  const instance = {
    hasEnoughToStart: false,
    startLoad: vi.fn(),
    on: (event: string, handler: (event: string, data: unknown) => void) => {
      handlers.set(event, handler);
    },
  };
  const video = document.createElement('video');
  let time = 0;
  Object.defineProperty(video, 'currentTime', {
    get: () => time,
    set: (value: number) => {
      time = value;
    },
  });
  const setBuffered = (from: number, to: number) => {
    Object.defineProperty(video, 'buffered', {
      configurable: true,
      get: () => ({ length: 1, start: () => from, end: () => to }),
    });
  };
  setBuffered(0, 0);
  const setReadyState = (readyState: number) => {
    Object.defineProperty(video, 'readyState', { configurable: true, get: () => readyState });
  };
  const unfollow = followSlidingPlaylist(instance as unknown as Hls, Hls.Events, video, start);
  // load は、番号 startSN から始まるプレイリストを初めて読んだことにし、置き直したセグメントの時刻を返す。
  const load = (startSN: number) => {
    const fragments = [new Fragment(0), new Fragment(2), new Fragment(4)];
    handlers.get(Hls.Events.MANIFEST_LOADED)?.('', {
      levels: [{ details: { startSN, fragments } }],
    });

    return fragments.map((fragment) => fragment.start);
  };
  // update は、プレイリストを読み直し、先頭の時刻が fragmentStart になったことにする。
  const update = (fragmentStart: number) => {
    handlers.get(Hls.Events.LEVEL_UPDATED)?.('', { details: { fragmentStart } });
  };
  const seek = (seconds: number) => {
    video.currentTime = seconds;
    video.dispatchEvent(new Event('seeking'));
  };

  return { instance, video, setBuffered, setReadyState, unfollow, load, update, seek };
}

describe('followSlidingPlaylist', () => {
  test.each([
    { name: '先頭が消えていなければ、時刻を変えない', startSN: 0, start: 100, want: [0, 2, 4] },
    { name: '先頭が消えていれば、番号の時刻に置く', startSN: 20, start: 100, want: [40, 42, 44] },
  ])('$name', ({ startSN, start, want }) => {
    const { instance, load } = setup(start);

    expect(load(startSN)).toEqual(want);
    expect(instance.startLoad).not.toHaveBeenCalled();
  });

  test('読み始める位置が消えていれば、残った先頭から読む', () => {
    const { instance, load } = setup(15);

    load(20);

    expect(instance.startLoad).toHaveBeenCalledExactlyOnceWith(40);
  });

  test.each([
    { name: '消えた範囲へシークしたら、残った先頭へ移る', to: 15, buffered: [100, 130], want: 40 },
    { name: '消えた範囲でも、読み込んであれば移らない', to: 15, buffered: [10, 30], want: 15 },
    { name: '残った範囲へシークしたら、そのまま移る', to: 60, buffered: [100, 130], want: 60 },
  ])('$name', ({ to, buffered, want }) => {
    const { video, setBuffered, load, update, seek } = setup(100);
    load(0);
    update(40);
    setBuffered(buffered[0] ?? 0, buffered[1] ?? 0);

    seek(to);

    expect(video.currentTime).toBe(want);
  });

  test.each([
    { name: '続きを読み込めていなければ、残った先頭へ移る', ready: 2, started: true, want: 80 },
    { name: '読み込んだ分を再生できる間は移らない', ready: 4, started: true, want: 44 },
    { name: '再生を始める前は移らない', ready: 1, started: false, want: 44 },
  ])('見ている位置より先まで消えたとき、$name', ({ ready, started, want }) => {
    const { instance, video, setReadyState, load, update } = setup(10);
    load(0);
    instance.hasEnoughToStart = started;
    setReadyState(ready);
    video.currentTime = 44;

    update(80);

    expect(video.currentTime).toBe(want);
  });

  test('外した後のシークには関わらない', () => {
    const { video, unfollow, load, seek } = setup(100);
    load(20);
    unfollow();

    seek(15);

    expect(video.currentTime).toBe(15);
  });
});
