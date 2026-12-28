import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { defaultTimeZone, setTimeZone } from '../../futon/timeZone';
import { createDemoEnvironment, renderRoute } from '../../test/route';
import { Route } from './index';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  setTimeZone(defaultTimeZone);
});

describe('GuidePage', () => {
  test.each(['2024-13-45', '2024-02-30', '2023-02-29', '2024-04-31', 'abc'])(
    '存在しない日付や形の違う値 %s の URL は、日付を捨てて今日の番組表を出す (#1430)',
    async (date) => {
      vi.spyOn(console, 'error').mockImplementation(() => undefined);
      await renderRoute(Route, '/guide/', `/guide?date=${date}`, createDemoEnvironment());

      // 2 月 30 日のような日付も、次の月に繰り越さず、今日の放送日 (4 時に替わる) を出す。
      const today = new Intl.DateTimeFormat('ja-JP', {
        timeZone: 'Asia/Tokyo',
        month: 'numeric',
        day: 'numeric',
        weekday: 'short',
      }).format(Date.now() - 4 * 60 * 60_000);
      expect(await screen.findByText(today)).toBeTruthy();
      expect(
        screen.queryByText('読み込めませんでした。時間をおいてやり直してください。'),
      ).toBeNull();
    },
  );

  test('存在する日付の URL は、そのまま使う', async () => {
    const { router } = await renderRoute(
      Route,
      '/guide/',
      '/guide?date=2024-02-29',
      createDemoEnvironment(),
    );

    expect(router.state.matches.at(-1)?.search).toHaveProperty('date', '2024-02-29');
  });

  // 夏時間の切り替えの日は、放送日が 23 時間か 25 時間になるので、翌日の 4 時まで読む (#2337)。
  test.each([
    {
      name: '夏時間が始まる日は、23 時間の番組表を読む',
      date: '2026-03-28',
      want: { from: '2026-03-28T04:00:00.000Z', to: '2026-03-29T03:00:00.000Z' },
    },
    {
      name: '夏時間が終わる日は、25 時間の番組表を読む',
      date: '2026-10-24',
      want: { from: '2026-10-24T03:00:00.000Z', to: '2026-10-25T04:00:00.000Z' },
    },
  ])('$name', async ({ date, want }) => {
    setTimeZone('Europe/London');
    const windows: { from: unknown; to: unknown }[] = [];

    await renderRoute(
      Route,
      '/guide/',
      `/guide?date=${date}`,
      createDemoEnvironment(
        {},
        {
          hold: (request, variables) => {
            if (request.name === 'guideQuery') {
              windows.push({ from: variables.from, to: variables.to });
            }

            return false;
          },
        },
      ),
    );

    expect(windows[0]).toEqual(want);
  });

  test.each([
    { name: 'ビューがなければ、選ぶ欄を出さない', views: [], url: '/guide', shown: false },
    { name: 'ビューがあれば、選ぶ欄を出す', views: ['アニメだけ'], url: '/guide', shown: true },
  ])('$name', async ({ views, url, shown }) => {
    const environment = createDemoEnvironment({
      guideViews: () =>
        views.map((name, i) => ({
          __typename: 'GuideView',
          id: `GuideView:${i}`,
          name,
          genres: [],
          excludeGenres: [],
          minDurationSeconds: null,
          services: [],
          hideEmptyServices: false,
          freeOnly: false,
        })),
    });
    await renderRoute(Route, '/guide/', url, environment);

    expect(await screen.findByRole('button', { name: 'ビューを作成' })).toBeTruthy();
    expect(screen.queryByRole('combobox', { name: '番組表ビュー' }) !== null).toBe(shown);
  });

  test('過去の日の年を打ち直す途中では移らず、保持期間の中の日付になったら移る', async () => {
    const now = Date.parse('2026-12-20T03:00:00Z');
    vi.spyOn(Date, 'now').mockReturnValue(now);
    const environment = createDemoEnvironment(
      { oldestArchivedProgramAt: '2026-12-01T03:00:00Z' },
      { now },
    );
    const { router } = await renderRoute(Route, '/guide/', '/guide', environment);
    const visited: unknown[] = [];
    router.subscribe('onBeforeNavigate', ({ toLocation }) => visited.push(toLocation.search));
    fireEvent.click(await screen.findByRole('button', { name: /日付を選ぶ/ }));
    const field = await screen.findByLabelText('過去の日');

    // ブラウザは、年を 1 桁打つごとに、0 で埋めた日付を入れる。
    for (const value of ['0002-12-10', '0020-12-10', '0202-12-10', '2026-11-30', '2026-12-20']) {
      fireEvent.change(field, { target: { value } });
    }
    fireEvent.change(field, { target: { value: '2026-12-10' } });

    await waitFor(() => expect(router.state.location.search).toHaveProperty('date', '2026-12-10'));
    expect(visited).toEqual([{ date: '2026-12-10' }]);
  });

  // 番組表に出さない局 (非表示のサービスや、無効にした種別のサービス) の予約は、番組表の中にないので、予約から番組を引いて詳細を開く。
  test('番組表にない予約から開くと、予約の番組の詳細を開く', async () => {
    const environment = createDemoEnvironment((root) => ({
      node: (args: { id: string }) =>
        args.id === 'Reservation:hidden'
          ? {
              __typename: 'Reservation',
              id: args.id,
              program: { __typename: 'Program', id: 'Program:hidden' },
            }
          : (root['node'] as (args: { id: string }) => unknown)(args),
    }));
    const { router } = await renderRoute(
      Route,
      '/guide/',
      '/guide?reservation=Reservation:hidden',
      environment,
    );

    await waitFor(() =>
      expect(router.state.location.search).toHaveProperty('program', 'Program:hidden'),
    );
    expect(router.state.location.search).not.toHaveProperty('reservation');
  });

  test('予約に番組がなければ (時刻予約)、予約を外すだけにする', async () => {
    const environment = createDemoEnvironment((root) => ({
      node: (args: { id: string }) =>
        args.id === 'Reservation:time'
          ? { __typename: 'Reservation', id: args.id, program: null }
          : (root['node'] as (args: { id: string }) => unknown)(args),
    }));
    const { router } = await renderRoute(
      Route,
      '/guide/',
      '/guide?reservation=Reservation:time',
      environment,
    );

    await waitFor(() => expect(router.state.location.search).not.toHaveProperty('reservation'));
    expect(router.state.location.search).not.toHaveProperty('program');
  });
});
