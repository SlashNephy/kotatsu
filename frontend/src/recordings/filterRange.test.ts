import { afterEach, describe, expect, test } from 'vitest';

import { defaultTimeZone, setTimeZone } from '../futon/timeZone';
import { broadcastRange } from './filterRange';

describe('broadcastRange', () => {
  afterEach(() => {
    setTimeZone(defaultTimeZone);
  });

  // 期待する値は端末のタイムゾーンによらない UTC の時刻で書く。表示のタイムゾーンの 0 時で日を区切る (#2557)。
  test.each([
    { name: '区切らない', zone: 'Asia/Tokyo', from: '', to: '', want: {} },
    {
      name: '両端を含む',
      zone: 'Asia/Tokyo',
      from: '2026-10-01',
      to: '2026-10-31',
      want: { since: '2026-09-30T15:00:00.000Z', until: '2026-10-31T15:00:00.000Z' },
    },
    {
      name: '始まりだけ',
      zone: 'Asia/Tokyo',
      from: '2026-10-16',
      to: '',
      want: { since: '2026-10-15T15:00:00.000Z' },
    },
    {
      name: '終わりだけ',
      zone: 'Asia/Tokyo',
      from: '',
      to: '2026-12-05',
      want: { until: '2026-12-05T15:00:00.000Z' },
    },
    { name: '日付でない値は区切らない', zone: 'Asia/Tokyo', from: 'yesterday', to: '', want: {} },
    {
      name: 'UTC の表示',
      zone: 'UTC',
      from: '2026-12-05',
      to: '2026-12-05',
      want: { since: '2026-12-05T00:00:00.000Z', until: '2026-12-06T00:00:00.000Z' },
    },
    {
      // 夏時間の終わる日は 25 時間ある。
      name: '夏時間の終わる日',
      zone: 'Europe/London',
      from: '2026-10-25',
      to: '2026-10-25',
      want: { since: '2026-10-24T23:00:00.000Z', until: '2026-10-26T00:00:00.000Z' },
    },
    {
      // 夏時間の始まる日は 23 時間しかない。
      name: '夏時間の始まる日',
      zone: 'Europe/London',
      from: '2026-03-29',
      to: '2026-03-29',
      want: { since: '2026-03-29T00:00:00.000Z', until: '2026-03-29T23:00:00.000Z' },
    },
    {
      name: '月と年をまたぐ',
      zone: 'Asia/Tokyo',
      from: '2026-12-31',
      to: '2026-12-31',
      want: { since: '2026-12-30T15:00:00.000Z', until: '2026-12-31T15:00:00.000Z' },
    },
  ])('$name', ({ zone, from, to, want }) => {
    expect(setTimeZone(zone)).toBe(true);
    expect(broadcastRange(from, to)).toEqual(want);
  });
});
