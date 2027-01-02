import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createDemoEnvironment, renderRoute } from '../../test/route';
import { Route } from './index';

afterEach(cleanup);

// setup は、タイムシフトで 1 局を録っていて、字幕の検索で 1 番組が当たる環境で、画面を開く。届いた検索の引数を requested に入れる。
const setup = async (url: string) => {
  const requested: unknown[] = [];
  const service = { id: 'Service:1024', name: 'みかん放送', logoUrl: null };
  const environment = createDemoEnvironment(() => ({
    timeshiftServices: () => [service],
    timeshiftCaptionSearch: (args: unknown) => {
      requested.push(args);

      return {
        truncated: false,
        results: [
          {
            program: {
              name: '夕方の番組',
              startAt: '2026-12-24T10:00:00.250Z',
              endAt: null,
              service,
            },
            matches: [
              {
                from: '2026-12-24T10:01:05.100Z',
                to: '2026-12-24T10:01:07Z',
                text: 'みかんの話題',
              },
            ],
          },
        ],
      };
    },
  }));
  const { router } = await renderRoute(Route, '/timeshift/', url, environment);

  return { requested, router };
};

describe('タイムシフトの字幕検索 (設計書 5.7)', () => {
  test('検索を押すまで探さず、押すと URL に条件を載せて探す', async () => {
    const { requested, router } = await setup('/timeshift');
    const input = await screen.findByRole('textbox', { name: /字幕の文/ });
    fireEvent.change(input, { target: { value: 'みかん' } });
    expect(requested).toEqual([]);

    fireEvent.click(screen.getByRole('button', { name: '検索' }));
    await screen.findByText('夕方の番組');
    const keywords = [{ text: 'みかん', regexp: false, caseSensitive: false }];
    expect(requested).toEqual([{ keywords, keywordMatch: 'ALL', serviceId: null }]);
    expect(router.state.location.search).toEqual({ keywords });
  });

  test('当たった字幕を押すと、番組の始まりからの秒を切り捨てた位置から再生する', async () => {
    const keywords = encodeURIComponent(
      JSON.stringify([{ text: 'みかん', regexp: false, caseSensitive: false }]),
    );
    await setup(`/timeshift?keywords=${keywords}`);
    const link = await screen.findByRole('link', { name: /みかんの話題/ });
    const url = new URL(link.getAttribute('href') ?? '', 'http://localhost');
    // 64.85 秒。切り上げると、字幕が出た後から始まる。
    expect(url.searchParams.get('t')).toBe('64');
  });

  test('条件を変えて探し直すときは、新しい条件だけで探し、同じ条件なら読み直す', async () => {
    const { requested } = await setup('/timeshift');
    const input = await screen.findByRole('textbox', { name: /字幕の文/ });
    const submit = async (text: string, count: number) => {
      fireEvent.change(input, { target: { value: text } });
      fireEvent.click(screen.getByRole('button', { name: '検索' }));
      await waitFor(() => expect(requested).toHaveLength(count));
      await screen.findByText('夕方の番組');
    };
    await submit('みかん', 1);
    await submit('こたつ', 2);
    await submit('こたつ', 3);
    expect(
      requested.map((args) => (args as { keywords: { text: string }[] }).keywords[0]?.text),
    ).toEqual(['みかん', 'こたつ', 'こたつ']);
  });

  test('タイムシフトで録っていない放送局での絞り込みは無視する', async () => {
    const keywords = encodeURIComponent(
      JSON.stringify([{ text: 'みかん', regexp: false, caseSensitive: false }]),
    );
    const { requested } = await setup(`/timeshift?keywords=${keywords}&service=Service%3A9999`);
    await screen.findByText('夕方の番組');
    expect(requested).toMatchObject([{ serviceId: null }]);
  });
});
