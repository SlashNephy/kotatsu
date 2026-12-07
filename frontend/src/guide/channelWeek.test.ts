import { afterEach, describe, expect, test } from 'vitest';

import { defaultTimeZone, setTimeZone } from '../futon/timeZone';

import { channelWeekColumns } from './channelWeek';
import type { GuideProgram } from './GuideGrid';

const hour = 3_600_000;
// today は、2026-10-17 (土) 12:00 (日本時間)。放送日は 2026-10-17 04:00 (日本時間) に始まる。
const today = Date.parse('2026-10-17T03:00:00Z');
const dayStart = Date.parse('2026-10-16T19:00:00Z');

function program(id: string, startAt: number, minutes: number): GuideProgram {
  return {
    id,
    startAt,
    endAt: startAt + minutes * 60_000,
    endUndecided: false,
    name: id,
    genre: undefined,
    shared: false,
    reserved: false,
    watchReserved: false,
    recorded: false,
  };
}

describe('channelWeekColumns', () => {
  test('放送日ごとの列に分け、各列の番組の時刻を今日の放送日へずらす', () => {
    const programs = [
      // 今日の放送日の前 (3 時半) に始まった番組は、前の放送日のものなので出さない。
      program('昨日の 27 時半', dayStart - hour / 2, 60),
      program('今日の 21 時', dayStart + 17 * hour, 60),
      program('今日の 27 時 (翌日の 3 時)', dayStart + 23 * hour, 30),
      program('明日の 4 時', dayStart + 24 * hour, 60),
      program('7 日後の 12 時', dayStart + (7 * 24 + 8) * hour, 30),
      program('8 日後', dayStart + 8 * 24 * hour, 30),
    ];

    const columns = channelWeekColumns(
      today,
      'S',
      (from) => new Date(from).toISOString(),
      programs,
      8,
    );

    expect(columns.map((column) => column.id)).toEqual([
      'S:0',
      'S:1',
      'S:2',
      'S:3',
      'S:4',
      'S:5',
      'S:6',
      'S:7',
    ]);
    expect(columns[0]?.name).toBe('2026-10-16T19:00:00.000Z');
    expect(columns.map((column) => column.programs.map((p) => p.id))).toEqual([
      ['今日の 21 時', '今日の 27 時 (翌日の 3 時)'],
      ['明日の 4 時'],
      [],
      [],
      [],
      [],
      [],
      ['7 日後の 12 時'],
    ]);
    // 明日の 4 時の番組は、今日の放送日の 4 時の位置に置く。長さは変えない。
    expect(columns[1]?.programs[0]?.startAt).toBe(dayStart);
    expect(columns[1]?.programs[0]?.endAt).toBe(dayStart + hour);
    expect(columns[7]?.programs[0]?.startAt).toBe(dayStart + 8 * hour);
  });

  test('列ごとに、EPG が届いている時刻を、今日の放送日へずらして持つ', () => {
    const programs = [
      // 今日は 4 時から 27 時半まで届いている。日の終わりの 1 時間前までに届いていれば、すべて届いたとみなす。
      program('今日', dayStart, 23.5 * 60),
      // 明日は、今日から続く番組の後、12 時まで届いている。
      program('明日の 3 時半から', dayStart + 23.5 * hour, 30),
      program('明日の 4 時', dayStart + 24 * hour, 8 * 60),
    ];

    const columns = channelWeekColumns(today, 'S', String, programs, 3);

    expect(columns.map((column) => column.receivedUntil)).toEqual([
      undefined,
      dayStart + 8 * hour,
      // 明後日は 1 つも届いていないので、日の始まりから届いていないとする。
      dayStart,
    ]);
  });
});

// 夏時間の切り替えの日は、放送日が 23 時間か 25 時間になる。番組は元の時刻と同じ壁時計の時刻の位置に置く (#2337)。
describe('channelWeekColumns on the days the clocks change', () => {
  afterEach(() => {
    setTimeZone(defaultTimeZone);
  });

  const at = (iso: string) => Date.parse(iso);
  // place は、カラムの番組の、今日の放送日での位置と、枠に書く時刻を返す。
  const place = (column: { programs: GuideProgram[] } | undefined) =>
    column?.programs.map((p) => ({
      id: p.id,
      startAt: new Date(p.startAt).toISOString(),
      endAt: new Date(p.endAt).toISOString(),
      labelAt: p.labelAt === undefined ? undefined : new Date(p.labelAt).toISOString(),
    }));

  test('夏時間が始まる日の番組は、進めた後も同じ時刻の位置に置く', () => {
    setTimeZone('Europe/London');
    // 今日は 2026-03-27 (金)。3/28 の放送日は 3/29 の 4 時 (BST) までの 23 時間になる。
    const programs = [
      program('0 時半から 2 時半まで', at('2026-03-29T00:30:00+00:00'), 60),
      program('2 時半', at('2026-03-29T02:30:00+01:00'), 60),
      program('3 時半', at('2026-03-29T03:30:00+01:00'), 30),
    ];

    const columns = channelWeekColumns(at('2026-03-27T12:00:00+00:00'), 'S', String, programs, 2);

    expect(place(columns[1])).toEqual([
      {
        // 飛ばした 1 時台をまたぐので、今日の放送日では 0 時半から 2 時半までの枠にする。
        id: '0 時半から 2 時半まで',
        startAt: '2026-03-28T00:30:00.000Z',
        endAt: '2026-03-28T02:30:00.000Z',
        labelAt: '2026-03-29T00:30:00.000Z',
      },
      {
        id: '2 時半',
        startAt: '2026-03-28T02:30:00.000Z',
        endAt: '2026-03-28T03:30:00.000Z',
        labelAt: '2026-03-29T01:30:00.000Z',
      },
      {
        id: '3 時半',
        startAt: '2026-03-28T03:30:00.000Z',
        endAt: '2026-03-28T04:00:00.000Z',
        labelAt: '2026-03-29T02:30:00.000Z',
      },
    ]);
  });

  test('説明に入れる終了の時刻は、今日の放送日へずらす前の終了時刻にする (#2560)', () => {
    setTimeZone('Europe/London');
    const programs = [
      program('0 時半から 2 時半まで', at('2026-03-29T00:30:00+00:00'), 60),
      program('3 時半', at('2026-03-29T03:30:00+01:00'), 30),
    ];

    const columns = channelWeekColumns(at('2026-03-27T12:00:00+00:00'), 'S', String, programs, 2);

    expect(columns[1]?.programs.map((p) => new Date(p.labelEndAt ?? 0).toISOString())).toEqual([
      '2026-03-29T01:30:00.000Z',
      '2026-03-29T03:00:00.000Z',
    ]);
  });

  test('夏時間が終わる日は、2 回ある時間帯の番組を同じ位置に並べ、3 時台の番組も今日の放送日に収める', () => {
    setTimeZone('Europe/London');
    // 今日は 2026-10-23 (金)。10/24 の放送日は 10/25 の 4 時 (GMT) までの 25 時間になる。
    const programs = [
      program('1 回目の 1 時', at('2026-10-25T01:00:00+01:00'), 60),
      program('2 回目の 1 時', at('2026-10-25T01:00:00+00:00'), 60),
      program('3 時半', at('2026-10-25T03:30:00+00:00'), 30),
    ];

    const columns = channelWeekColumns(at('2026-10-23T12:00:00+01:00'), 'S', String, programs, 2);

    // 今日の放送日の 4 時は、10/24 の 3 時 (UTC)。
    expect(place(columns[1])).toEqual([
      {
        id: '1 回目の 1 時',
        startAt: '2026-10-24T00:00:00.000Z',
        endAt: '2026-10-24T01:00:00.000Z',
        labelAt: '2026-10-25T00:00:00.000Z',
      },
      {
        id: '2 回目の 1 時',
        startAt: '2026-10-24T00:00:00.000Z',
        endAt: '2026-10-24T01:00:00.000Z',
        labelAt: '2026-10-25T01:00:00.000Z',
      },
      {
        id: '3 時半',
        startAt: '2026-10-24T02:30:00.000Z',
        endAt: '2026-10-24T03:00:00.000Z',
        labelAt: '2026-10-25T03:30:00.000Z',
      },
    ]);
  });

  test('2 回ある時間帯の番組は、開始の位置の順に並べ直す', () => {
    setTimeZone('Europe/London');
    const programs = [
      // 1 時 45 分 (BST) から 30 分の番組は、戻した後の 1 時 15 分 (GMT) に終わる。
      program('1 回目の 1 時 45 分', at('2026-10-25T01:45:00+01:00'), 30),
      program('2 回目の 1 時 15 分', at('2026-10-25T01:15:00+00:00'), 30),
    ];

    const columns = channelWeekColumns(at('2026-10-23T12:00:00+01:00'), 'S', String, programs, 2);

    // 壁時計では終わりが始まりより前になる番組は、元の長さで描く。
    expect(place(columns[1])?.map(({ id, startAt, endAt }) => ({ id, startAt, endAt }))).toEqual([
      {
        id: '2 回目の 1 時 15 分',
        startAt: '2026-10-24T00:15:00.000Z',
        endAt: '2026-10-24T00:45:00.000Z',
      },
      {
        id: '1 回目の 1 時 45 分',
        startAt: '2026-10-24T00:45:00.000Z',
        endAt: '2026-10-24T01:15:00.000Z',
      },
    ]);
  });

  test('今日が夏時間の始まる日なら、ほかの日の飛ばされた時刻の番組は、進めた後の時刻の位置に置く', () => {
    setTimeZone('Europe/London');
    // 今日は 2026-03-28 (土)。今日の放送日には、1 時台 (GMT) がない。
    const programs = [
      program('翌日の 1 時半', at('2026-03-30T01:30:00+01:00'), 30),
      program('翌日の 2 時半', at('2026-03-30T02:30:00+01:00'), 30),
    ];

    const columns = channelWeekColumns(at('2026-03-28T12:00:00+00:00'), 'S', String, programs, 2);

    expect(place(columns[1])?.map(({ id, startAt }) => ({ id, startAt }))).toEqual([
      // 今日の 1 時半はないので、2 時半 (BST) の位置に置く。枠の時刻は元の 1 時半のまま。
      { id: '翌日の 1 時半', startAt: '2026-03-29T01:30:00.000Z' },
      { id: '翌日の 2 時半', startAt: '2026-03-29T01:30:00.000Z' },
    ]);
  });

  test('飛ばした時刻にちょうど終わる番組は、飛ばした時間帯へ伸ばさない', () => {
    setTimeZone('Europe/London');
    const programs = [
      program('0 時から 1 時まで', at('2026-03-29T00:00:00+00:00'), 60),
      program('進めた後の 2 時', at('2026-03-29T02:00:00+01:00'), 60),
    ];

    const columns = channelWeekColumns(at('2026-03-27T12:00:00+00:00'), 'S', String, programs, 2);

    expect(place(columns[1])?.map(({ id, startAt, endAt }) => ({ id, startAt, endAt }))).toEqual([
      {
        id: '0 時から 1 時まで',
        startAt: '2026-03-28T00:00:00.000Z',
        endAt: '2026-03-28T01:00:00.000Z',
      },
      {
        id: '進めた後の 2 時',
        startAt: '2026-03-28T02:00:00.000Z',
        endAt: '2026-03-28T03:00:00.000Z',
      },
    ]);
  });

  test('今日が夏時間の終わる日なら、今日のカラムの番組は 2 回ある時間帯のそれぞれの位置に置く', () => {
    setTimeZone('Europe/London');
    // 今日の放送日の軸には、1 時台が 2 回ある。
    const programs = [
      program('1 回目の 1 時', at('2026-10-25T01:00:00+01:00'), 60),
      program('2 回目の 1 時', at('2026-10-25T01:00:00+00:00'), 30),
      program('2 回目の 1 時半', at('2026-10-25T01:30:00+00:00'), 30),
    ];

    const columns = channelWeekColumns(at('2026-10-24T12:00:00+01:00'), 'S', String, programs, 1);

    expect(place(columns[0])?.map(({ id, startAt, endAt }) => ({ id, startAt, endAt }))).toEqual([
      {
        id: '1 回目の 1 時',
        startAt: '2026-10-25T00:00:00.000Z',
        endAt: '2026-10-25T01:00:00.000Z',
      },
      {
        id: '2 回目の 1 時',
        startAt: '2026-10-25T01:00:00.000Z',
        endAt: '2026-10-25T01:30:00.000Z',
      },
      {
        id: '2 回目の 1 時半',
        startAt: '2026-10-25T01:30:00.000Z',
        endAt: '2026-10-25T02:00:00.000Z',
      },
    ]);
  });
});
