import { act, cleanup, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test } from 'vitest';

import { createDemoEnvironment, renderWithRouter } from '../test/route';
import { LineupBanner, RememberedLineupAlert } from './LineupBanner';
import { dismissLineupAlerts, lineupAlertWindowMs } from './lineupAlerts';

const occurredAt = new Date().toISOString();
const alert = { id: 'n1', message: 'BS のチャンネルが放送で変わりました', occurredAt };

// listed は、サーバーが返す、まだ読んでいないお知らせ。
const listed = (nodes: object[]) => ({
  notifications: () => ({
    edges: nodes.map((node) => ({ node: { readAt: null, ...node } })),
  }),
});

const hold = { hold: ({ name }: { name: string }) => name === 'LineupBannerQuery' };

beforeEach(() => localStorage.clear());
afterEach(cleanup);

describe('LineupBanner (#1519)', () => {
  test('前に出していたお知らせは、サーバーの応答を待つ間も出す', async () => {
    await renderWithRouter(<LineupBanner />, createDemoEnvironment(listed([alert])));
    expect(await screen.findByText(/BS のチャンネルが放送で変わりました/)).toBeDefined();
    cleanup();

    await renderWithRouter(<LineupBanner />, createDemoEnvironment({}, hold));
    expect(await screen.findByText(/BS のチャンネルが放送で変わりました/)).toBeDefined();
  });

  test('サーバーになくなっていたら消し、次に開いたときも出さない', async () => {
    await renderWithRouter(<LineupBanner />, createDemoEnvironment(listed([alert])));
    await screen.findByText(/BS のチャンネルが放送で変わりました/);
    cleanup();

    await renderWithRouter(<LineupBanner />, createDemoEnvironment(listed([])));
    await act(async () => {});
    expect(screen.queryByRole('status')).toBeNull();
    cleanup();

    await renderWithRouter(<LineupBanner />, createDemoEnvironment({}, hold));
    expect(screen.queryByRole('status')).toBeNull();
  });

  test('既読にしたものと、出しておく長さを過ぎたものは、応答を待つ間に出さない', async () => {
    await renderWithRouter(<LineupBanner />, createDemoEnvironment(listed([alert])));
    await screen.findByText(/BS のチャンネルが放送で変わりました/);
    cleanup();
    const key = localStorage.key(0)!;
    const saved = localStorage.getItem(key)!;
    act(() => dismissLineupAlerts(['other']));
    await renderWithRouter(<LineupBanner />, createDemoEnvironment({}, hold));
    expect(screen.queryByRole('status')).toBeNull();
    cleanup();

    const old = new Date(Date.now() - lineupAlertWindowMs - 1000).toISOString();
    localStorage.setItem(key, saved.replace(occurredAt, old));
    await renderWithRouter(<LineupBanner />, createDemoEnvironment({}, hold));
    expect(screen.queryByRole('status')).toBeNull();
  });

  test('ログインの画面には出さず、次にログインした人にも出さない', async () => {
    await renderWithRouter(<LineupBanner />, createDemoEnvironment(listed([alert])));
    await screen.findByText(/BS のチャンネルが放送で変わりました/);
    cleanup();

    await renderWithRouter(<RememberedLineupAlert />, createDemoEnvironment(), '/login');
    expect(screen.queryByRole('status')).toBeNull();
    cleanup();

    await renderWithRouter(<RememberedLineupAlert />, createDemoEnvironment());
    expect(screen.queryByRole('status')).toBeNull();
  });
});
