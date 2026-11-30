import { describe, expect, test } from 'vitest';

import {
  canRetryImmediately,
  endedEarly,
  playableStart,
  playableTailSeconds,
  brokenMediaMaxAttempts,
  skipBrokenMedia,
  reconnectDelay,
  recordingsThatTookTuner,
} from './reconnect';

describe('canRetryImmediately', () => {
  const now = Date.parse('2026-10-27T20:00:00+09:00');
  test.each([
    { name: 'まだすぐつなぎ直していない', lastAt: null, want: true },
    { name: '30 秒より前にすぐつなぎ直した', lastAt: now - 30_000, want: true },
    // つないではすぐ切れるなら、通知を出して間隔を延ばす。
    { name: '30 秒以内にすぐつなぎ直した', lastAt: now - 29_999, want: false },
  ])('$name', ({ lastAt, want }) => {
    expect(canRetryImmediately(lastAt, now)).toBe(want);
  });
});

describe('reconnectDelay', () => {
  test.each([
    { attempt: 0, want: 5 },
    { attempt: 1, want: 10 },
    { attempt: 2, want: 20 },
    { attempt: 3, want: 40 },
    { attempt: 4, want: 60 },
    // 60 秒より延ばさない。
    { attempt: 10, want: 60 },
  ])('$attempt 回目は $want 秒', ({ attempt, want }) => {
    expect(reconnectDelay(attempt)).toBe(want);
  });
});

describe('recordingsThatTookTuner', () => {
  const disconnectedAt = Date.parse('2026-10-11T20:00:00+09:00');
  const recordings = [
    { name: 'ちょうど始まった', recordedFrom: '2026-10-11T20:00:05+09:00' },
    { name: '開始の少し前に確保した', recordedFrom: '2026-10-11T19:58:30+09:00' },
    { name: '前から録画している', recordedFrom: '2026-10-11T19:30:00+09:00' },
  ];

  test('切れた時刻の前後に始まった録画だけを返す', () => {
    expect(recordingsThatTookTuner(recordings, disconnectedAt).map((r) => r.name)).toEqual([
      'ちょうど始まった',
      '開始の少し前に確保した',
    ]);
  });

  test('録画がなければ、空', () => {
    expect(recordingsThatTookTuner([], disconnectedAt)).toEqual([]);
  });
});

describe('endedEarly', () => {
  test.each([
    { name: '終わりまで受け取った', bufferedEnd: 1795, duration: 1800, want: false },
    { name: '終わりの少し手前まで受け取った', bufferedEnd: 1790, duration: 1800, want: false },
    { name: '途中で切れた', bufferedEnd: 600, duration: 1800, want: true },
  ])('$name', ({ bufferedEnd, duration, want }) => {
    expect(endedEarly(bufferedEnd, duration)).toBe(want);
  });
});

describe('skipBrokenMedia', () => {
  test.each([
    {
      name: '初めて止まったら、I フレーム 1 つ分先から読み直す',
      position: 22.7,
      last: null,
      want: { from: 22.7, to: 23.2, attempts: 1 },
    },
    {
      name: '前に飛び越えた先より進んで止まったら、別の壊れた所なので、止まった位置から飛び越える',
      position: 40,
      last: { from: 22.7, to: 23.2, attempts: 3 },
      want: { from: 40, to: 40.5, attempts: 1 },
    },
    {
      name: '前に飛び越えた先から進んでいなければ、飛び越えた先からさらに進める',
      position: 23.2,
      last: { from: 22.7, to: 23.2, attempts: 1 },
      want: { from: 22.7, to: 23.7, attempts: 2 },
    },
    {
      name: '上限の 1 回前までは、さらに進める',
      position: 25.2,
      last: { from: 22.7, to: 25.2, attempts: brokenMediaMaxAttempts - 1 },
      want: { from: 22.7, to: 25.7, attempts: brokenMediaMaxAttempts },
    },
    {
      name: '同じ壊れた所を上限の回数まで飛び越えても止まるなら、飛び越えない',
      position: 25.7,
      last: { from: 22.7, to: 25.7, attempts: brokenMediaMaxAttempts },
      want: null,
    },
    {
      name: '最初に止まった位置より前で止まったら (戻るシークの後など)、止まった位置から飛び越える',
      position: 10,
      last: { from: 22.7, to: 23.2, attempts: 1 },
      want: { from: 10, to: 10.5, attempts: 1 },
    },
  ])('$name', ({ position, last, want }) => {
    expect(skipBrokenMedia(position, last)).toEqual(want);
  });
});

describe('playableStart', () => {
  test.each([
    { name: '終わりから離れた位置は、そのまま', seconds: 600, duration: 1800, want: 600 },
    {
      name: '終わりの直前は、映像が入るだけ手前から読む (#1576)',
      seconds: 1799.9,
      duration: 1800,
      want: 1800 - playableTailSeconds,
    },
    {
      name: '終わりを越えた位置も、同じく手前から読む',
      seconds: 1810,
      duration: 1800,
      want: 1800 - playableTailSeconds,
    },
    { name: '録画が短ければ、始まりから読む', seconds: 1, duration: 1, want: 0 },
  ])('$name', ({ seconds, duration, want }) => {
    expect(playableStart(seconds, duration)).toBe(want);
  });
});
