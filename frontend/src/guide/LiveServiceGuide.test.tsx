import { cleanup, fireEvent, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { generatePrograms } from '../demo/epg';
import { toHalfWidth } from '../futon';
import { createDemoEnvironment, renderWithRouter } from '../test/route';
import { LiveServiceGuide } from './LiveServiceGuide';

const now = Date.UTC(2026, 10, 11, 3, 0);

// 放送中かどうかと読む範囲は今の時刻で決めるので、時計を now に止める。待ち合わせのタイマーは本物のまま使う。
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(now);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

// airing は、デモの番組表で now に放送している番組の 1 つ。
const airing = generatePrograms(now).find((program) => program.start <= now && now < program.end)!;

describe('LiveServiceGuide', () => {
  test('見ているサービスの番組を、放送中の番組から時刻の順に並べ、放送中の番組に印を付ける', async () => {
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
});
