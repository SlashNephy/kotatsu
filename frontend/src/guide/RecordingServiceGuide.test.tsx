import { cleanup, fireEvent, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { generatePrograms } from '../demo/epg';
import { toHalfWidth } from '../futon';
import { createDemoEnvironment, renderWithRouter } from '../test/route';
import { RecordingServiceGuide, recordedProgramIndex } from './RecordingServiceGuide';

const now = Date.UTC(2026, 10, 11, 3, 0);
const hour = 3_600_000;

// 読む範囲は録画の時刻で決まるが、デモの番組表は now を基準に作るので、時計を now に止める。待ち合わせのタイマーは本物のまま使う。
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(now);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

// past は、デモの番組表で now の 30 時間前に放送していた番組。同じ局の前後 12 時間にも番組がある。
const past = generatePrograms(now).find(
  (program) => program.start <= now - 30 * hour && now - 30 * hour < program.end,
)!;
const recording = {
  startAt: new Date(past.start).toISOString(),
  endAt: new Date(past.end).toISOString(),
  eventId: past.eventId,
};

describe('RecordingServiceGuide', () => {
  test('録画の局の前後の番組を時刻の順に並べ、録画の番組にだけ帯を付ける', async () => {
    await renderWithRouter(
      <RecordingServiceGuide serviceId={past.service.id} recording={recording} height={400} />,
      createDemoEnvironment({}, { now }),
    );

    const items = await screen.findAllByRole('button');
    const marked = items.filter((item) => item.getAttribute('aria-current') === 'true');
    expect(marked).toHaveLength(1);
    expect(within(marked[0]!).getByText(toHalfWidth(past.name), { exact: false })).toBeTruthy();
    // 録画の番組の前にも後にも、番組がある。
    const index = items.indexOf(marked[0]!);
    expect(index).toBeGreaterThan(0);
    expect(index).toBeLessThan(items.length - 1);
  });

  test('番組を押すと、番組の詳細を開く', async () => {
    await renderWithRouter(
      <RecordingServiceGuide serviceId={past.service.id} recording={recording} height={400} />,
      createDemoEnvironment({}, { now }),
    );

    const [first] = await screen.findAllByRole('button');
    fireEvent.click(first!);

    expect(await screen.findByRole('dialog', { name: '番組の詳細' })).toBeTruthy();
  });

  test('当時の番組がなければ、そう示す', async () => {
    await renderWithRouter(
      <RecordingServiceGuide serviceId={past.service.id} recording={recording} height={400} />,
      createDemoEnvironment(
        (root) => ({
          guide: (args: object) =>
            (root.guide as (args: object) => { programs: unknown[] }[])(args).map((row) => ({
              ...row,
              programs: [],
            })),
        }),
        { now },
      ),
    );

    expect(await screen.findByText('当時の番組の情報が残っていません')).toBeTruthy();
  });
});

describe('recordedProgramIndex', () => {
  const at = (minute: number) => new Date(now + minute * 60_000).toISOString();
  const target = { startAt: at(0), endAt: at(60) };
  const program = (eventId: number, from: number, to: number) => ({
    eventId,
    startAt: at(from),
    endAt: at(to),
    endUndecided: false,
  });
  // undecided は、終わりが未定の番組。endAt は始まりと同じか、1ms 後になる。
  const undecided = (eventId: number, from: number, extraMs = 0) => ({
    eventId,
    startAt: at(from),
    endAt: new Date(Date.parse(at(from)) + extraMs).toISOString(),
    endUndecided: true,
  });

  test('eventId が一致し、時間が重なる番組の index を返す', () => {
    const programs = [program(1, -60, 0), program(7, 0, 60)];

    expect(recordedProgramIndex(programs, { ...target, eventId: 7 })).toBe(1);
  });

  test('eventId が一致しても時間が重ならず、ほかの番組が重なれば、その番組の index を返す', () => {
    const programs = [program(7, 60, 120), program(1, 0, 30)];

    expect(recordedProgramIndex(programs, { ...target, eventId: 7 })).toBe(1);
  });

  test('eventId が一致する番組がなければ、重なりが最も長い番組の index を返す', () => {
    const programs = [program(1, -30, 15), program(2, 15, 90)];

    expect(recordedProgramIndex(programs, { ...target, eventId: 7 })).toBe(1);
  });

  test('eventId が一致する番組が重なれば、ほかの番組の重なりが長くても、一致する番組を返す', () => {
    const programs = [program(7, -30, 15), program(2, 15, 90)];

    expect(recordedProgramIndex(programs, { ...target, eventId: 7 })).toBe(0);
  });

  test('eventId が null なら、重なりが最も長い番組の index を返す', () => {
    const programs = [program(1, -30, 15), program(2, 15, 90)];

    expect(recordedProgramIndex(programs, { ...target, eventId: null })).toBe(1);
  });

  test.each([0, 1])(
    '終わりが未定で、録画より前に始まった番組は、次の番組が始まるまでを放送時間として、index を返す (endAt が始まりの %i ms 後)',
    (extraMs) => {
      const programs = [undecided(7, -30, extraMs), program(8, 20, 90)];

      expect(recordedProgramIndex(programs, { ...target, eventId: 7 })).toBe(0);
      expect(recordedProgramIndex(programs, { ...target, eventId: null })).toBe(1);
    },
  );

  test.each([0, 1])(
    '終わりが未定で、録画の中に始まった番組は、index を返す (endAt が始まりの %i ms 後)',
    (extraMs) => {
      const programs = [undecided(7, 30, extraMs)];

      expect(recordedProgramIndex(programs, { ...target, eventId: 7 })).toBe(0);
      expect(recordedProgramIndex(programs, { ...target, eventId: null })).toBe(0);
    },
  );

  test('終わりが未定の番組の次の番組が録画より前に始まっていれば、候補にならない', () => {
    const programs = [undecided(7, -30), program(8, -10, -5)];

    expect(recordedProgramIndex(programs, { ...target, eventId: 7 })).toBe(-1);
  });

  test('終わりが未定の番組が録画の終わりに始まれば、候補にならない', () => {
    const programs = [undecided(8, -10), undecided(7, 60)];

    // 7 は録画の終わりに始まるので重ならず、eventId が合う番組がないため、重なる 8 を返す。
    expect(recordedProgramIndex(programs, { ...target, eventId: 7 })).toBe(0);
    expect(recordedProgramIndex(programs.slice(1), { ...target, eventId: 7 })).toBe(-1);
  });

  test('重なりの長さが同じなら、先に始まる番組の index を返す', () => {
    const programs = [program(1, -30, 30), program(2, 30, 90)];

    expect(recordedProgramIndex(programs, { ...target, eventId: null })).toBe(0);
  });

  test('候補がなければ -1 を返す', () => {
    const programs = [program(1, -60, 0)];

    expect(recordedProgramIndex(programs, { ...target, eventId: null })).toBe(-1);
    expect(recordedProgramIndex([], { ...target, eventId: 1 })).toBe(-1);
  });
});
