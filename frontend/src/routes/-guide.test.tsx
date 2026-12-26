import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import type { DemoRoot } from '../demo';
import { GraphQLRequestError } from '../relay/environment';
import { createDemoEnvironment, renderRoute } from '../test/route';
import { Route } from './guide/index';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

type Row = { service: { channelType: { type: string } }; programs: Record<string, unknown>[] };
type GuideArgs = { from: string; to: string; view?: string | null };

// withShortPrograms は、番組表を地上波と BS の 1 局ずつにし、番組表ビューを当てていないときの地上波だけ、
// 1 時間ごとに 3 分の番組を置いて目盛りを伸ばす。
function withShortPrograms(root: DemoRoot) {
  (root['createGuideView'] as (args: object) => unknown)({
    input: { name: '長い番組', genres: [], hideEmptyServices: false, freeOnly: false },
  });

  return {
    guide: (args: GuideArgs) => {
      const rows = (root['guide'] as (args: GuideArgs) => Row[])(args);
      const from = Date.parse(args.from);

      return ['GR', 'BS'].map((type) => {
        const { service, programs } = rows.find((row) => row.service.channelType.type === type)!;
        const minutes = type === 'GR' && args.view == null ? 3 : 60;

        return {
          service,
          programs: Array.from({ length: 24 }, (_, i) => ({
            ...programs[0],
            id: `${String(programs[0]!['id'])}:${minutes}:${i}`,
            startAt: new Date(from + i * 3_600_000).toISOString(),
            endAt: new Date(from + i * 3_600_000 + minutes * 60_000).toISOString(),
          })),
        };
      });
    },
  };
}

const scroller = () => screen.getByTestId('guide-scroller');
const hourTop = (label: string) => Number.parseFloat(screen.getByText(label).style.top);

// openAt は、地上波の番組表を開き、hour 時の線を上端に出す。その線の位置を返す。
async function openAt(hour: string) {
  await renderRoute(Route, '/guide/', '/guide?type=GR', createDemoEnvironment(withShortPrograms));
  await screen.findByTestId('guide-scroller');
  const top = hourTop(hour);
  scroller().scrollTop = top;
  fireEvent.scroll(scroller());
  await act(() => new Promise((resolve) => requestAnimationFrame(() => resolve(undefined))));

  return top;
}

describe('番組表のスクロールの位置', () => {
  test('種別を変えても、見ていた時刻を上端に保つ', async () => {
    const before = await openAt('22');

    await act(async () => {
      fireEvent.click(screen.getByRole('radio', { name: 'BS' }));
    });

    expect(hourTop('22')).toBeLessThan(before);
    expect(scroller().scrollTop).toBeCloseTo(hourTop('22'));
  });

  test('番組表ビューを変えても、見ていた時刻を上端に保つ', async () => {
    const before = await openAt('22');

    await act(async () => {
      fireEvent.click(screen.getByRole('combobox', { name: '番組表ビュー' }));
    });
    await act(async () => {
      fireEvent.click(await screen.findByRole('option', { name: '長い番組' }));
    });

    expect(hourTop('22')).toBeLessThan(before);
    expect(scroller().scrollTop).toBeCloseTo(hourTop('22'));
  });
});

describe('番組表ビューのエラー', () => {
  // renderMissingView は、消したビュー GuideView:missing を当てた番組表だけを、見つからないと失敗させる。
  const renderMissingView = async (url: string) => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const environment = createDemoEnvironment(withShortPrograms, {
      hold: (request, variables) => {
        if (request.name === 'guideQuery' && variables['view'] === 'GuideView:missing') {
          throw new GraphQLRequestError('not found', 404, 'NOT_FOUND');
        }

        return false;
      },
    });

    return renderRoute(Route, '/guide/', url, environment);
  };

  test('消したビューのリンクを開いてからビューを外すと、エラーの表示を消して番組表を出す', async () => {
    const { router } = await renderMissingView('/guide?view=GuideView:missing');

    fireEvent.click(await screen.findByRole('button', { name: 'すべての番組を表示する' }));

    expect(await screen.findByTestId('guide-scroller')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(router.state.location.search).not.toHaveProperty('view');
  });

  test('番組表を出しているときに、消したビューへ移ると、見つからないと示す', async () => {
    const { router } = await renderMissingView('/guide');
    await screen.findByTestId('guide-scroller');

    await act(() => router.navigate({ to: '/guide', search: { view: 'GuideView:missing' } }));

    expect(await screen.findByRole('button', { name: 'すべての番組を表示する' })).toBeTruthy();
    expect(screen.queryByTestId('guide-scroller')).toBeNull();
  });
});
