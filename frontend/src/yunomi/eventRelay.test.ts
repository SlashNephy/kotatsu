import { describe, expect, test } from 'vitest';

import {
  awaitsRelay,
  decideRelay,
  type RelayProgram,
  type RelayTarget,
  relayWaitMs,
  watchedPrograms,
} from './eventRelay';

const at = (time: string) => Date.parse(`2026-10-10T${time}Z`);

const target = (id: string, startAt: string | null): RelayTarget => ({
  service: { id, name: id },
  program: startAt === null ? null : { id: `${id}-program`, startAt: `2026-10-10T${startAt}Z` },
});

const program = (
  id: string,
  startAt: string,
  endAt: string,
  relayedTo: RelayTarget[] = [],
  endUndecided = false,
): RelayProgram => ({
  id,
  startAt: `2026-10-10T${startAt}Z`,
  endAt: `2026-10-10T${endAt}Z`,
  endUndecided,
  relayedTo,
});

describe('watchedPrograms', () => {
  const programs = [
    program('a', '12:00:00', '13:00:00'),
    program('b', '13:00:00', '14:00:00'),
    program('c', '14:00:00', '14:00:00', [], true),
  ];
  test.each([
    { name: '放送中の番組', clock: '12:30:00', want: ['a'] },
    { name: '終わった時刻ちょうどは、次の番組', clock: '13:00:00', want: ['b'] },
    { name: '終了時刻が未定なら、始まった後は放送中', clock: '15:00:00', want: ['c'] },
    { name: '始まる前', clock: '11:00:00', want: [] },
  ])('$name', ({ clock, want }) => {
    expect(watchedPrograms(programs, at(clock))).toEqual(want);
  });
});

describe('decideRelay', () => {
  const relayed = program('a', '12:00:00', '13:00:00', [target('sub', '13:00:00')]);
  test.each([
    {
      name: '見ていた番組が終わり、リレー先の番組が始まっていれば切り替える',
      programs: [relayed],
      watched: ['a'],
      handled: [],
      clock: '13:00:00',
      want: { kind: 'follow', programId: 'a', target: target('sub', '13:00:00') },
    },
    {
      name: '見ていた番組がまだ終わっていなければ、何もしない',
      programs: [relayed],
      watched: ['a'],
      handled: [],
      clock: '12:59:59',
      want: null,
    },
    {
      name: '見ていなかった番組は追いかけない',
      programs: [relayed],
      watched: [],
      handled: [],
      clock: '13:00:00',
      want: null,
    },
    {
      name: '判断を済ませた番組は追いかけない',
      programs: [relayed],
      watched: ['a'],
      handled: ['a'],
      clock: '13:00:00',
      want: null,
    },
    {
      name: 'リレー先がなければ、何もしない',
      programs: [program('a', '12:00:00', '13:00:00')],
      watched: ['a'],
      handled: [],
      clock: '13:00:00',
      want: null,
    },
    {
      name: '終了時刻が未定なら、まだ終わっていない',
      programs: [program('a', '12:00:00', '13:00:00', [target('sub', '13:00:00')], true)],
      watched: ['a'],
      handled: [],
      clock: '13:30:00',
      want: null,
    },
    {
      name: 'リレー先の番組が EPG になければ待つ',
      programs: [program('a', '12:00:00', '13:00:00', [target('sub', null)])],
      watched: ['a'],
      handled: [],
      clock: '13:00:00',
      want: { kind: 'wait', programId: 'a', target: target('sub', null) },
    },
    {
      name: 'リレー先の番組がまだ始まっていなければ待つ',
      programs: [program('a', '12:00:00', '13:00:00', [target('sub', '13:30:00')])],
      watched: ['a'],
      handled: [],
      clock: '13:00:00',
      want: { kind: 'wait', programId: 'a', target: target('sub', '13:30:00') },
    },
    {
      name: '待つ時間を過ぎたら、追いかけるのをやめる',
      programs: [program('a', '12:00:00', '13:00:00', [target('sub', null)])],
      watched: ['a'],
      handled: [],
      clock: new Date(at('13:00:00') + relayWaitMs + 1000).toISOString().slice(11, 19),
      want: null,
    },
    {
      name: 'リレー先が複数あれば、番組が始まっている最初のものへ切り替える',
      programs: [
        program('a', '12:00:00', '13:00:00', [target('sub1', null), target('sub2', '13:00:00')]),
      ],
      watched: ['a'],
      handled: [],
      clock: '13:00:00',
      want: { kind: 'follow', programId: 'a', target: target('sub2', '13:00:00') },
    },
  ])('$name', ({ programs, watched, handled, clock, want }) => {
    expect(decideRelay(programs, new Set(watched), new Set(handled), at(clock))).toEqual(want);
  });
});

describe('awaitsRelay', () => {
  const programs = [
    program('relayed', '12:00:00', '13:00:00', [target('sub', null)]),
    program('undecided', '12:00:00', '13:00:00', [target('sub', null)], true),
    program('plain', '12:00:00', '13:00:00'),
  ];
  test.each([
    { name: '終わったばかりなら待つ', id: 'relayed', clock: '13:00:00', want: true },
    { name: '待つ時間の終わりちょうどまでは待つ', id: 'relayed', clock: '13:10:00', want: true },
    { name: '待つ時間を過ぎたら待たない', id: 'relayed', clock: '13:10:01', want: false },
    { name: '終了時刻が未定なら待つ', id: 'undecided', clock: '14:00:00', want: true },
    { name: 'リレー先がなければ待たない', id: 'plain', clock: '13:00:00', want: false },
    { name: '番組表にない番組は待たない', id: 'unknown', clock: '13:00:00', want: false },
  ])('$name', ({ id, clock, want }) => {
    expect(awaitsRelay(programs, id, at(clock))).toBe(want);
  });
});
