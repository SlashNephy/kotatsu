import { describe, expect, test } from 'vitest';

import { layoutColumn, type ProgramTime } from './layout';
import { moveFocus, programAt } from './navigation';

const minute = 60_000;
const dayStart = Date.parse('2026-10-11T04:00:00+09:00');
const at = (m: number) => dayStart + m * minute;

function program(startMinute: number, endMinute: number, endUndecided = false): ProgramTime {
  return {
    startAt: at(startMinute),
    // 終了時刻が未定の番組は、tenban が開始の 1 ミリ秒後を endAt にして返す。
    endAt: endUndecided ? at(startMinute) + 1 : at(endMinute),
    endUndecided,
  };
}

function column(programs: ProgramTime[]) {
  return { programs, layout: layoutColumn(programs) };
}

describe('programAt', () => {
  test.each([
    {
      name: 'その時刻に放送している番組',
      programs: [program(0, 30), program(30, 60), program(60, 90)],
      time: at(45),
      want: 1,
    },
    {
      name: '境の時刻は、そこから始まる番組',
      programs: [program(0, 30), program(30, 60)],
      time: at(30),
      want: 1,
    },
    {
      name: '終了時刻が未定の番組は、次の番組の開始までとみなす',
      programs: [program(0, 0, true), program(50, 60)],
      time: at(20),
      want: 0,
    },
    {
      name: '重なる番組は、先に始まるほう',
      programs: [program(0, 60), program(10, 40)],
      time: at(20),
      want: 0,
    },
    {
      name: '番組のない時間帯は、その後で最初に始まる番組',
      programs: [program(0, 30), program(90, 120)],
      time: at(45),
      want: 1,
    },
    {
      name: 'その後に番組がなければ、最後の番組',
      programs: [program(0, 30), program(30, 60)],
      time: at(200),
      want: 1,
    },
    { name: '番組がなければ -1', programs: [], time: at(0), want: -1 },
  ])('$name', ({ programs, time, want }) => {
    expect(programAt(column(programs), time)).toBe(want);
  });
});

describe('moveFocus', () => {
  // 0: 0〜30、30〜60、60〜120 分。1: 番組なし。2: 0〜50、50〜55、55〜120 分。
  const columns = [
    column([program(0, 30), program(30, 60), program(60, 120)]),
    column([]),
    column([program(0, 50), program(50, 55), program(55, 120)]),
  ];

  test.each([
    {
      name: '下は、同じカラムの次の番組',
      from: { column: 0, program: 0 },
      time: at(0),
      key: 'ArrowDown' as const,
      want: { column: 0, program: 1 },
    },
    {
      name: '上は、同じカラムの前の番組',
      from: { column: 2, program: 2 },
      time: at(55),
      key: 'ArrowUp' as const,
      want: { column: 2, program: 1 },
    },
    {
      name: '最初の番組から上へは移らない',
      from: { column: 0, program: 0 },
      time: at(0),
      key: 'ArrowUp' as const,
      want: null,
    },
    {
      name: '最後の番組から下へは移らない',
      from: { column: 0, program: 2 },
      time: at(60),
      key: 'ArrowDown' as const,
      want: null,
    },
    {
      name: '右は、番組のないカラムを飛ばして、同じ時刻の番組',
      from: { column: 0, program: 1 },
      time: at(30),
      key: 'ArrowRight' as const,
      want: { column: 2, program: 0 },
    },
    {
      name: '左は、渡した時刻の番組 (移る前の番組の開始ではない)',
      from: { column: 2, program: 2 },
      time: at(30),
      key: 'ArrowLeft' as const,
      want: { column: 0, program: 1 },
    },
    {
      name: '左端のカラムから左へは移らない',
      from: { column: 0, program: 1 },
      time: at(30),
      key: 'ArrowLeft' as const,
      want: null,
    },
    {
      name: '右端のカラムから右へは移らない',
      from: { column: 2, program: 0 },
      time: at(0),
      key: 'ArrowRight' as const,
      want: null,
    },
  ])('$name', ({ from, time, key, want }) => {
    expect(moveFocus(columns, from, time, key)).toEqual(want);
  });
});
