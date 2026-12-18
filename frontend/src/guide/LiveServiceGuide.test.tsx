import { cleanup, fireEvent, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { generatePrograms } from '../demo/epg';
import { toHalfWidth } from '../futon';
import { createDemoEnvironment, renderWithRouter } from '../test/route';
import { isAiring, LiveServiceGuide } from './LiveServiceGuide';

const now = Date.UTC(2026, 10, 11, 3, 0);

// 放送中かどうかと読む範囲は今の時刻で決めるので、時計を now に止める。待ち合わせのタイマーは本物のまま使う。
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(now);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

// airing は、デモの番組表で now に放送している番組の 1 つ。
const airing = generatePrograms(now).find((program) => program.start <= now && now < program.end)!;

describe('LiveServiceGuide', () => {
  test('見ているサービスの番組を、放送中の番組から時刻の順に並べ、放送中の番組にマークを付ける', async () => {
    await renderWithRouter(
      <LiveServiceGuide serviceId={airing.service.id} height={400} />,
      createDemoEnvironment({}, { now }),
    );

    const items = await screen.findAllByRole('button');
    // 先頭は放送中の番組で、マーク (aria-current) はその番組だけに付く。
    expect(items[0]?.getAttribute('aria-current')).toBe('true');
    expect(within(items[0]!).getByText(toHalfWidth(airing.name), { exact: false })).toBeTruthy();
    expect(items.filter((item) => item.getAttribute('aria-current') === 'true')).toHaveLength(1);
    // 2 番目からは、放送中の番組の後に始まる番組を並べる。
    const next = generatePrograms(now).find(
      (program) => program.service.id === airing.service.id && program.start === airing.end,
    )!;
    expect(within(items[1]!).getByText(toHalfWidth(next.name), { exact: false })).toBeTruthy();
  });

  test('番組を押すと、番組の詳細を開く', async () => {
    await renderWithRouter(
      <LiveServiceGuide serviceId={airing.service.id} height={400} />,
      createDemoEnvironment({}, { now }),
    );

    const [first] = await screen.findAllByRole('button');
    fireEvent.click(first!);

    expect(await screen.findByRole('dialog', { name: '番組の詳細' })).toBeTruthy();
  });

  test('録画のある番組には、録画のマークを付ける', async () => {
    type GuideRow = { programs: { id: string }[] };
    type GuideResolver = (args: object) => GuideRow[];
    // 放送中の番組だけ、録画したことにする。
    const environment = createDemoEnvironment(
      (root) => ({
        guide: (args: object) =>
          (root.guide as GuideResolver)(args).map((row) => ({
            ...row,
            programs: row.programs.map((program) =>
              program.id === airing.id ? { ...program, recorded: true } : program,
            ),
          })),
      }),
      { now },
    );
    await renderWithRouter(
      <LiveServiceGuide serviceId={airing.service.id} height={400} />,
      environment,
    );

    const items = await screen.findAllByRole('button');
    expect(within(items[0]!).getByRole('img', { name: '録画あり' })).toBeTruthy();
    expect(within(items[1]!).queryByRole('img', { name: '録画あり' })).toBeNull();
  });

  test('開いたとき、放送中の番組が枠の中央に来るよう、枠のスクロールだけを動かす', async () => {
    // jsdom はレイアウトを計算しないので、行の位置と枠の高さは決めた値を返す。
    vi.spyOn(HTMLElement.prototype, 'offsetTop', 'get').mockReturnValue(500);
    vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(40);
    vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(400);
    const setScrollTop = vi.spyOn(Element.prototype, 'scrollTop', 'set');
    const scrollIntoView = vi.spyOn(Element.prototype, 'scrollIntoView');
    await renderWithRouter(
      <LiveServiceGuide serviceId={airing.service.id} height={400} />,
      createDemoEnvironment({}, { now }),
    );

    await screen.findAllByRole('button');

    // 500 - (400 - 40) / 2。ページのスクロールを動かす scrollIntoView は呼ばない。
    expect(setScrollTop).toHaveBeenCalledTimes(1);
    expect(setScrollTop).toHaveBeenCalledWith(320);
    expect(scrollIntoView).not.toHaveBeenCalled();
  });
});

describe('isAiring', () => {
  const at = (minute: number) => new Date(now + minute * 60_000).toISOString();

  test('終わりが未定の番組は、endAt が始まりと同じでも、次の番組が始まるまで放送中とみなす', () => {
    const programs = [
      { startAt: at(-30), endAt: at(-30), endUndecided: true },
      { startAt: at(30), endAt: at(60), endUndecided: false },
    ];

    expect(isAiring(programs, 0, now)).toBe(true);
    expect(isAiring(programs, 0, now + 30 * 60_000)).toBe(false);
    expect(isAiring(programs.slice(0, 1), 0, now + 120 * 60_000)).toBe(true);
  });

  test('終わりが決まった番組は、始まりから終わりの前までを放送中とする', () => {
    const programs = [{ startAt: at(-30), endAt: at(0), endUndecided: false }];

    expect(isAiring(programs, 0, now - 60_000)).toBe(true);
    expect(isAiring(programs, 0, now)).toBe(false);
  });
});
