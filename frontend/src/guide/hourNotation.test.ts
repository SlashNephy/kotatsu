import { afterEach, describe, expect, test } from 'vitest';

import { defaultTimeZone, setTimeZone } from '../futon/timeZone';
import { guideHour, guideTime } from './hourNotation';

const at = (iso: string) => Date.parse(iso);

describe('guideTime', () => {
  test.each([
    { name: '朝は同じ', time: '2026-10-16T05:30:00+09:00', extended: true, want: '05:30' },
    { name: '夜も同じ', time: '2026-10-16T23:15:00+09:00', extended: true, want: '23:15' },
    {
      name: '深夜は 24 時以降で表す',
      time: '2026-10-17T01:05:00+09:00',
      extended: true,
      want: '25:05',
    },
    {
      name: '放送日の終わりの直前',
      time: '2026-10-17T03:59:00+09:00',
      extended: true,
      want: '27:59',
    },
    {
      name: '24 時間表記では、深夜は 0 時から',
      time: '2026-10-17T01:05:00+09:00',
      extended: false,
      want: '01:05',
    },
  ])('$name', ({ time, extended, want }) => {
    expect(guideTime(at(time), extended)).toBe(want);
  });

  test('目盛りの時は、28 時間表記で 4〜27 になる', () => {
    expect(guideHour(at('2026-10-16T04:00:00+09:00'), true)).toBe(4);
    expect(guideHour(at('2026-10-17T00:00:00+09:00'), true)).toBe(24);
    expect(guideHour(at('2026-10-17T00:00:00+09:00'), false)).toBe(0);
  });
});

// 夏時間の切り替えの日は、放送日が 23 時間か 25 時間になるので、放送日の始まりから経った時間では時を決められない (#2337)。
describe('guideTime on the days the clocks change', () => {
  afterEach(() => {
    setTimeZone(defaultTimeZone);
  });

  test.each([
    {
      // 2026-03-29 の 1 時 (GMT) に時計を 2 時へ進めるので、3 時半は放送日の始まりから 22 時間半。
      name: '夏時間が始まる日の 3 時半は 27 時半',
      time: '2026-03-29T03:30:00+01:00',
      want: '27:30',
    },
    {
      name: '夏時間が始まる日の、進めた直後の 2 時は 26 時',
      time: '2026-03-29T02:00:00+01:00',
      want: '26:00',
    },
    {
      // 2026-10-25 の 2 時 (BST) に時計を 1 時へ戻すので、3 時半は放送日の始まりから 24 時間半。
      name: '夏時間が終わる日の 3 時半は 27 時半',
      time: '2026-10-25T03:30:00+00:00',
      want: '27:30',
    },
    {
      name: '夏時間が終わる日の 1 回目の 1 時半は 25 時半',
      time: '2026-10-25T01:30:00+01:00',
      want: '25:30',
    },
    {
      name: '夏時間が終わる日の 2 回目の 1 時半も 25 時半',
      time: '2026-10-25T01:30:00+00:00',
      want: '25:30',
    },
  ])('$name', ({ time, want }) => {
    setTimeZone('Europe/London');

    expect(guideTime(at(time), true)).toBe(want);
  });
});
