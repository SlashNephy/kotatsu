import { describe, expect, test } from 'vitest';

import { recordedRatio, watchProgress } from './watchProgress';

describe('watchProgress', () => {
  test.each([
    { name: '再生していなければ null', savedMs: null, duration: 600, want: null },
    { name: '長さが分からなければ null', savedMs: 60_000, duration: 0, want: null },
    { name: '見た位置の割合にする', savedMs: 150_000, duration: 600, want: 0.25 },
    { name: '最初で止めたら 0', savedMs: 0, duration: 600, want: 0 },
    { name: '終わりの近くまで見ていたら 1', savedMs: 595_000, duration: 600, want: 1 },
    { name: '長さを超えた位置でも 1', savedMs: 700_000, duration: 600, want: 1 },
    { name: '負の位置は 0', savedMs: -1_000, duration: 600, want: 0 },
  ])('$name', ({ savedMs, duration, want }) => {
    expect(watchProgress(savedMs, duration)).toBe(want);
  });
});

describe('recordedRatio', () => {
  const start = '2026-11-11T12:00:00Z';
  const at = (minutes: number) => Date.parse(start) + minutes * 60_000;

  test.each([
    { name: '予定の長さのうち過ぎた割合にする', end: 60, now: 15, want: 0.25 },
    { name: '始まる前は 0', end: 60, now: -5, want: 0 },
    { name: '予定の終わりを過ぎても 1', end: 60, now: 70, want: 1 },
    { name: '長さがなければ 0', end: 0, now: 10, want: 0 },
  ])('$name', ({ end, now, want }) => {
    expect(recordedRatio(start, new Date(at(end)).toISOString(), at(now))).toBe(want);
  });
});
