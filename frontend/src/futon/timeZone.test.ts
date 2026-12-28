import { afterEach, describe, expect, test, vi } from 'vitest';

import timeZoneQuery from './__generated__/timeZoneQuery.graphql';
import {
  defaultTimeZone,
  fromWallClock,
  loadTimeZone,
  setTimeZone,
  timeZone,
  zonedFormat,
  zoneOffset,
} from './timeZone';

const hour = 3_600_000;

afterEach(() => {
  setTimeZone(defaultTimeZone);
  vi.unstubAllGlobals();
});

describe('zoneOffset', () => {
  test.each([
    { zone: 'Asia/Tokyo', at: '2026-10-16T12:00:00Z', want: 9 * hour },
    { zone: 'UTC', at: '2026-10-16T12:00:00Z', want: 0 },
    // ニューヨークは、夏時間の間は UTC-4、冬は UTC-5。
    { zone: 'America/New_York', at: '2026-07-01T12:00:00Z', want: -4 * hour },
    { zone: 'America/New_York', at: '2026-12-01T12:00:00Z', want: -5 * hour },
    { zone: 'Asia/Kolkata', at: '2026-10-16T12:00:00Z', want: 5.5 * hour },
  ])('$zone の $at は $want', ({ zone, at, want }) => {
    setTimeZone(zone);

    expect(zoneOffset(Date.parse(at))).toBe(want);
  });
});

describe('fromWallClock', () => {
  test.each([
    { zone: 'Asia/Tokyo', local: '2026-10-16T21:00:00Z', want: '2026-10-16T12:00:00.000Z' },
    { zone: 'America/New_York', local: '2026-07-01T08:00:00Z', want: '2026-07-01T12:00:00.000Z' },
    { zone: 'America/New_York', local: '2026-12-01T07:00:00Z', want: '2026-12-01T12:00:00.000Z' },
    // 2026-03-08 の 2 時に時計を 3 時へ進めるので、2:30 はない。切り替える前の差 (UTC-5) で読み、3:30 (UTC-4) になる。
    { zone: 'America/New_York', local: '2026-03-08T02:30:00Z', want: '2026-03-08T07:30:00.000Z' },
    // 2026-11-01 の 2 時に時計を 1 時へ戻すので、1:30 は 2 回ある。早いほう (UTC-4) にする。
    { zone: 'America/New_York', local: '2026-11-01T01:30:00Z', want: '2026-11-01T05:30:00.000Z' },
  ])('$zone の壁時計 $local は $want', ({ zone, local, want }) => {
    setTimeZone(zone);

    expect(new Date(fromWallClock(Date.parse(local))).toISOString()).toBe(want);
  });
});

describe('zonedFormat', () => {
  test('書くときのタイムゾーンで書く', () => {
    const format = zonedFormat({ hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
    const at = Date.parse('2026-10-16T12:00:00Z');
    expect(format.format(at)).toBe('21:00');

    setTimeZone('Europe/London');

    expect(format.format(at)).toBe('13:00');
  });

  test('タイムゾーンを渡せば、今のタイムゾーンを変えずに、そのタイムゾーンで書く (#2331)', () => {
    const format = zonedFormat({ hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
    const at = Date.parse('2026-10-16T12:00:00Z');

    expect(format.format(at, 'Europe/London')).toBe('13:00');
    expect(format.format(at, 'America/New_York')).toBe('08:00');
    expect(format.format(at)).toBe('21:00');
    expect(timeZone()).toBe(defaultTimeZone);
  });

  test('渡したタイムゾーンをブラウザが知らなければ、今のタイムゾーンで書く', () => {
    const format = zonedFormat({ hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });

    expect(format.format(Date.parse('2026-10-16T12:00:00Z'), 'Asia/Edo')).toBe('21:00');
  });
});

describe('setTimeZone', () => {
  test('知らない名前では変えない', () => {
    expect(setTimeZone('Asia/Edo')).toBe(false);
    expect(timeZone()).toBe(defaultTimeZone);
  });
});

describe('loadTimeZone', () => {
  test('サーバーに query で聞いたタイムゾーンに変える', async () => {
    const fetch = vi.fn(() =>
      Promise.resolve(Response.json({ data: { timeZone: 'Europe/London' } })),
    );
    vi.stubGlobal('fetch', fetch);

    await loadTimeZone();

    expect(timeZone()).toBe('Europe/London');
    const [, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
    expect(JSON.parse(init.body as string)).toEqual({
      documentId: timeZoneQuery.params.id,
      variables: {},
    });
  });

  test('読めなければ、既定のタイムゾーンのままにする', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(() => Promise.resolve(new Response('', { status: 401 }))),
    );

    await loadTimeZone();

    expect(timeZone()).toBe(defaultTimeZone);
  });
});
