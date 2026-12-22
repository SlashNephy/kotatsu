import { describe, expect, test } from 'vitest';

import { seasonAt, seasonOfMonth } from './season';

describe('seasonOfMonth', () => {
  test.each([
    { month: 11, want: null },
    { month: 12, want: 'winter' },
    { month: 1, want: 'winter' },
    { month: 2, want: 'winter' },
    { month: 3, want: null },
    { month: 7, want: null },
  ])('$month 月は $want', ({ month, want }) => {
    expect(seasonOfMonth(month)).toBe(want);
  });
});

describe('seasonAt', () => {
  test.each([
    {
      name: '東京で 12 月になった時刻は、冬',
      date: '2026-11-30T15:00:00Z',
      zone: 'Asia/Tokyo',
      want: 'winter',
    },
    {
      name: '同じ時刻でも、まだ 11 月のタイムゾーンでは、冬でない',
      date: '2026-11-30T15:00:00Z',
      zone: 'UTC',
      want: null,
    },
    {
      name: '東京で 2 月の最後の時刻は、冬',
      date: '2027-02-28T14:59:59Z',
      zone: 'Asia/Tokyo',
      want: 'winter',
    },
    {
      name: '東京で 3 月になった時刻は、冬でない',
      date: '2027-02-28T15:00:00Z',
      zone: 'Asia/Tokyo',
      want: null,
    },
  ])('$name', ({ date, zone, want }) => {
    expect(seasonAt(new Date(date), zone)).toBe(want);
  });

  test('知らないタイムゾーンでは、端末の時刻で決める', () => {
    // 月の半ばなら、端末のタイムゾーンがどこでも同じ月になる。
    expect(seasonAt(new Date('2026-12-15T12:00:00Z'), 'Nowhere/Unknown')).toBe('winter');
    expect(seasonAt(new Date('2026-07-15T12:00:00Z'), 'Nowhere/Unknown')).toBeNull();
  });
});
