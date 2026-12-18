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

  test('eventId が一致し、時間が重なる番組の index を返す', () => {
    const programs = [
      { eventId: 1, startAt: at(-60), endAt: at(0) },
      { eventId: 7, startAt: at(0), endAt: at(60) },
    ];

    expect(recordedProgramIndex(programs, { ...target, eventId: 7 })).toBe(1);
  });

  test('eventId が一致しても、時間が重ならなければ -1 を返す', () => {
    const programs = [{ eventId: 7, startAt: at(60), endAt: at(120) }];

    expect(recordedProgramIndex(programs, { ...target, eventId: 7 })).toBe(-1);
  });

  test('eventId が null なら、重なりが最も長い番組の index を返す', () => {
    const programs = [
      { eventId: 1, startAt: at(-30), endAt: at(15) },
      { eventId: 2, startAt: at(15), endAt: at(90) },
    ];

    expect(recordedProgramIndex(programs, { ...target, eventId: null })).toBe(1);
  });

  test('eventId が一致し、終わりが未定で、始まりが録画の中にある番組の index を返す', () => {
    const programs = [{ eventId: 7, startAt: at(30), endAt: at(30) }];

    expect(recordedProgramIndex(programs, { ...target, eventId: 7 })).toBe(0);
  });

  test('終わりが未定の番組は、始まりが録画の外なら -1 を返す', () => {
    const programs = [{ eventId: 7, startAt: at(-10), endAt: at(-10) }];

    expect(recordedProgramIndex(programs, { ...target, eventId: 7 })).toBe(-1);
    expect(recordedProgramIndex(programs, { ...target, eventId: null })).toBe(-1);
  });

  test('eventId が null なら、終わりが未定の番組より、重なる番組を優先する', () => {
    const programs = [
      { eventId: 1, startAt: at(10), endAt: at(10) },
      { eventId: 2, startAt: at(20), endAt: at(50) },
    ];

    expect(recordedProgramIndex(programs, { ...target, eventId: null })).toBe(1);
    expect(recordedProgramIndex(programs.slice(0, 1), { ...target, eventId: null })).toBe(0);
  });

  test('候補がなければ -1 を返す', () => {
    const programs = [{ eventId: 1, startAt: at(-60), endAt: at(0) }];

    expect(recordedProgramIndex(programs, { ...target, eventId: null })).toBe(-1);
    expect(recordedProgramIndex([], { ...target, eventId: 1 })).toBe(-1);
  });
});
