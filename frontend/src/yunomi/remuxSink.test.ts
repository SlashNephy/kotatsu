import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import type { RemuxInit } from './hevcRemuxer';
import { aheadOf, evictEnd, gapTarget, RemuxSink, remuxSinkParams } from './remuxSink';

type Span = [number, number];

// ranges は、読み込んだ範囲 (TimeRanges) の代わり。
function ranges(...spans: Span[]) {
  return {
    length: spans.length,
    start: (index: number) => spans[index]![0],
    end: (index: number) => spans[index]![1],
  };
}

describe('gapTarget', () => {
  test.each([
    { name: '何も読み込んでいない', spans: [], time: 0, want: null },
    { name: '範囲の中', spans: [[0, 10]], time: 5, want: null },
    { name: '最初の範囲より前', spans: [[0.17, 10]], time: 0, want: 0.17 },
    { name: '最後の範囲の端', spans: [[0, 10]], time: 9.95, want: null },
    {
      name: '次の範囲がある端',
      spans: [
        [0, 10],
        [20, 30],
      ],
      time: 9.95,
      want: 20,
    },
    {
      name: '範囲の間',
      spans: [
        [0, 10],
        [20, 30],
      ],
      time: 15,
      want: 20,
    },
    {
      name: '次の範囲があっても、端まで続きがある',
      spans: [
        [0, 10],
        [20, 30],
      ],
      time: 9,
      want: null,
    },
  ] as { name: string; spans: Span[]; time: number; want: number | null }[])(
    '$name',
    ({ spans, time, want }) => {
      expect(gapTarget(ranges(...spans), time, 0.1)).toBe(want);
    },
  );
});

describe('aheadOf', () => {
  test.each([
    { name: '何も読み込んでいない', spans: [], time: 0, want: 0 },
    { name: '範囲の中', spans: [[0, 10]], time: 4, want: 6 },
    {
      name: '次の範囲を含めない',
      spans: [
        [0, 10],
        [20, 30],
      ],
      time: 4,
      want: 6,
    },
    {
      name: '範囲の間なら、次の範囲の長さ',
      spans: [
        [0, 10],
        [20, 30],
      ],
      time: 15,
      want: 10,
    },
    { name: '最後の範囲の後', spans: [[0, 10]], time: 12, want: 0 },
  ] as { name: string; spans: Span[]; time: number; want: number }[])(
    '$name',
    ({ spans, time, want }) => {
      expect(aheadOf(ranges(...spans), time)).toBe(want);
    },
  );
});

describe('evictEnd', () => {
  test.each([
    { name: '何も読み込んでいない', spans: [], time: 100, want: null },
    { name: '残す長さに収まる', spans: [[0, 10]], time: 6, want: null },
    { name: '残す長さを超えた', spans: [[0, 20]], time: 10, want: 5 },
  ] as { name: string; spans: Span[]; time: number; want: number | null }[])(
    '$name',
    ({ spans, time, want }) => {
      expect(evictEnd(ranges(...spans), time, 5, 2)).toBe(want);
    },
  );
});

// FakeBuffer は、SourceBuffer の代わり。入れると updating になり、done で終わる。
class FakeBuffer extends EventTarget {
  updating = false;
  spans: Span[] = [];
  appended: number[] = [];
  types: string[] = [];
  removed: Span[] = [];
  quota = false;
  get buffered() {
    return ranges(...this.spans);
  }
  appendBuffer(data: Uint8Array) {
    if (this.quota) {
      throw new DOMException('full', 'QuotaExceededError');
    }
    this.appended.push(data[0]!);
    this.updating = true;
  }
  changeType(mimeType: string) {
    this.types.push(mimeType);
  }
  remove(from: number, to: number) {
    this.removed.push([from, to]);
    this.updating = true;
  }
  done() {
    this.updating = false;
    this.dispatchEvent(new Event('updateend'));
  }
}

class FakeMediaSource extends EventTarget {
  static last: FakeMediaSource;
  static isTypeSupported = () => true;
  readyState = 'closed';
  duration = Number.NaN;
  buffers = new Map<string, FakeBuffer>();
  ended = false;
  constructor() {
    super();
    FakeMediaSource.last = this;
  }
  addSourceBuffer(mimeType: string) {
    const buffer = new FakeBuffer();
    this.buffers.set(mimeType, buffer);

    return buffer;
  }
  endOfStream() {
    this.ended = true;
  }
  open() {
    this.readyState = 'open';
    this.dispatchEvent(new Event('sourceopen'));
  }
}

const videoInit: RemuxInit = { mimeType: 'video', data: Uint8Array.of(100) };
const audioInit: RemuxInit = { mimeType: 'audio', data: Uint8Array.of(200) };

function setup() {
  const video = document.createElement('video');
  // jsdom の映像の要素は、error を持たない。
  Object.defineProperty(video, 'error', { value: null });
  const events = { onReady: vi.fn(), onEnded: vi.fn(), onError: vi.fn() };
  const sink = new RemuxSink(video, false, events);
  const source = FakeMediaSource.last;

  return { video, events, sink, source };
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.stubGlobal('MediaSource', FakeMediaSource);
  vi.stubGlobal('ManagedMediaSource', undefined);
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:fake');
  vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
  vi.spyOn(HTMLMediaElement.prototype, 'load').mockImplementation(() => {});
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('RemuxSink', () => {
  test('MediaSource が開く前に届いた分を、開いてから届いた順に入れる', () => {
    const { sink, source, events } = setup();
    sink.open(videoInit, audioInit);
    sink.append('video', Uint8Array.of(1));
    sink.append('audio', Uint8Array.of(2));
    source.open();
    const [video, audio] = [source.buffers.get('video')!, source.buffers.get('audio')!];
    expect(video.appended).toEqual([100]);
    video.done();
    audio.done();
    expect(video.appended).toEqual([100, 1]);
    expect(audio.appended).toEqual([200, 2]);
    expect(events.onError).not.toHaveBeenCalled();
  });

  test('開いた後で、開いたことの通知が遅れて届いても、SourceBuffer を作り直さない', () => {
    const { sink, source, events } = setup();
    source.readyState = 'open';
    sink.open(videoInit, null);
    const buffer = source.buffers.get('video');
    source.open();
    expect(source.buffers.get('video')).toBe(buffer);
    expect(events.onError).not.toHaveBeenCalled();
  });

  test('すべて入れ終えてから、流れを終わらせる', () => {
    const { sink, source, events } = setup();
    source.open();
    sink.open(videoInit, null);
    sink.append('video', Uint8Array.of(1));
    sink.finish();
    const video = source.buffers.get('video')!;
    video.done();
    expect(source.ended).toBe(false);
    video.done();
    expect(source.ended).toBe(true);
    expect(events.onEnded).toHaveBeenCalledTimes(1);
  });

  test('先までバッファしたら読むのを待たせ、減ったら再開させる', () => {
    const { video, sink, source, events } = setup();
    source.open();
    sink.open(videoInit, null);
    let end = remuxSinkParams.maxAhead + 1;
    Object.defineProperty(video, 'buffered', { get: () => ranges([0, end]) });
    vi.advanceTimersByTime(remuxSinkParams.tickMs);
    expect(events.onReady).toHaveBeenLastCalledWith(false);
    end = 1;
    vi.advanceTimersByTime(remuxSinkParams.tickMs);
    expect(events.onReady).toHaveBeenLastCalledWith(true);
  });

  test('上限に当たったら、再生し終えた分を破棄してから、同じ分を入れ直す', () => {
    const { video, sink, source, events } = setup();
    source.open();
    sink.open(videoInit, null);
    const buffer = source.buffers.get('video')!;
    buffer.done();
    buffer.quota = true;
    sink.append('video', Uint8Array.of(1));
    expect(events.onReady).toHaveBeenLastCalledWith(false);
    expect(buffer.removed).toEqual([]);

    buffer.spans = [[0, 6]];
    Object.defineProperty(video, 'currentTime', { value: 3, writable: true });
    vi.advanceTimersByTime(remuxSinkParams.tickMs);
    expect(buffer.removed).toEqual([[0, 3 - remuxSinkParams.minKeepBehind]]);
    buffer.quota = false;
    buffer.done();
    expect(buffer.appended).toEqual([100, 1]);
    expect(events.onError).not.toHaveBeenCalled();
  });

  test('途中の初期化セグメントが上限に当たっても、失敗にせず入れ直す', () => {
    const { video, sink, source, events } = setup();
    source.open();
    sink.open(videoInit, null);
    const buffer = source.buffers.get('video')!;
    buffer.done();
    buffer.quota = true;
    sink.init('video', { mimeType: 'video2', data: Uint8Array.of(101) });
    expect(events.onError).not.toHaveBeenCalled();
    expect(events.onReady).toHaveBeenLastCalledWith(false);

    buffer.spans = [[0, 6]];
    Object.defineProperty(video, 'currentTime', { value: 3, writable: true });
    vi.advanceTimersByTime(remuxSinkParams.tickMs);
    buffer.quota = false;
    buffer.done();
    expect(buffer.appended).toEqual([100, 101]);
    expect(buffer.types).toEqual(['video2']);
  });

  test('ManagedMediaSource が読み込みを控えてほしい間は、読むのを待たせる', () => {
    const { sink, source, events } = setup();
    source.open();
    sink.open(videoInit, null);
    Object.assign(source, { streaming: false });
    vi.advanceTimersByTime(remuxSinkParams.tickMs);
    expect(events.onReady).toHaveBeenLastCalledWith(false);
    Object.assign(source, { streaming: true });
    vi.advanceTimersByTime(remuxSinkParams.tickMs);
    expect(events.onReady).toHaveBeenLastCalledWith(true);
  });

  test('最初の範囲より前で止まっていたら、範囲の始まりへ移る', () => {
    const { video, source, sink } = setup();
    source.open();
    sink.open(videoInit, null);
    Object.defineProperty(video, 'buffered', { get: () => ranges([0.17, 5]) });
    vi.advanceTimersByTime(remuxSinkParams.tickMs);
    expect(video.currentTime).toBeCloseTo(0.17);
  });

  test('閉じた後は、何も入れず、通知もしない', () => {
    const { sink, source, events } = setup();
    source.open();
    sink.open(videoInit, null);
    const buffer = source.buffers.get('video')!;
    sink.append('video', Uint8Array.of(1));
    sink.close();
    buffer.done();
    vi.advanceTimersByTime(1_000);
    expect(buffer.appended).toEqual([100]);
    expect(events.onReady).not.toHaveBeenCalled();
  });
});
