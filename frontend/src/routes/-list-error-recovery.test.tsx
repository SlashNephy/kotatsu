import { cleanup, fireEvent, screen } from '@testing-library/react';
import { Environment, Network, RecordSource, Store, type GraphQLResponse } from 'relay-runtime';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { documentText } from '../demo/documents';
import { createRootValue } from '../demo/data';
import { createEventHub } from '../demo/events';
import { createExecutor } from '../demo/executor';
import { renderRoute } from '../test/route';
import { Route as LibraryRoute } from './library/index';
import { Route as RecordingsRoute } from './recordings/index';
import { Route as ReservationsRoute } from './reservations';
import { Route as RulesRoute } from './rules/index';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// failing は、失敗させる問い合わせの名前と、返すエラーコード。名前が入っている間、その問い合わせに失敗を返し、
// ほかはデモのデータで応える。Set なら、サーバーの失敗 (INTERNAL_SERVER_ERROR) を返す。
// requested は、送られた問い合わせの名前を、送った順に持つ。
function createFailingEnvironment(failing: Set<string> | Map<string, string>, requested: string[]) {
  const executor = createExecutor(createRootValue(createEventHub(), Date.now()));

  return new Environment({
    network: Network.create(async (request, variables) => {
      requested.push(request.name);
      if (failing.has(request.name)) {
        const code = failing instanceof Map ? failing.get(request.name) : 'INTERNAL_SERVER_ERROR';

        return {
          data: null,
          errors: [{ message: 'failed', extensions: { code } }],
        } as unknown as GraphQLResponse;
      }

      return (await executor.execute(documentText(request), variables)) as GraphQLResponse;
    }),
    store: new Store(new RecordSource()),
  });
}

describe('一覧の読み込みに失敗した後に戻す (#2555)', () => {
  test('予約: 失敗の後にタブを切り替えると、失敗を解除し、選んだタブの一覧を読む', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const failing = new Set(['reservationsQuery']);
    const requested: string[] = [];
    await renderRoute(
      ReservationsRoute,
      '/reservations',
      '/reservations',
      createFailingEnvironment(failing, requested),
    );
    expect(await screen.findByRole('button', { name: '再試行' })).toBeTruthy();

    failing.clear();
    fireEvent.click(screen.getByRole('tab', { name: '視聴予約' }));

    await vi.waitFor(() => expect(requested).toContain('WatchReservationListQuery'));
    await vi.waitFor(() => expect(screen.queryByRole('button', { name: '再試行' })).toBeNull());
  });

  test('予約: 再試行を押すと、同じ条件で一覧を 1 回読み直す', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const failing = new Set(['reservationsQuery']);
    const requested: string[] = [];
    await renderRoute(
      ReservationsRoute,
      '/reservations',
      '/reservations',
      createFailingEnvironment(failing, requested),
    );
    await screen.findByRole('button', { name: '再試行' });
    const before = requested.filter((name) => name === 'reservationsQuery').length;

    failing.clear();
    fireEvent.click(screen.getByRole('button', { name: '再試行' }));

    expect(await screen.findAllByRole('button', { name: '予約の操作' })).not.toHaveLength(0);
    expect(requested.filter((name) => name === 'reservationsQuery')).toHaveLength(before + 1);
  });

  test('ルール: 失敗の後にタブを切り替えると、失敗を解除し、選んだタブの一覧を読む', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const failing = new Set(['rulesListQuery']);
    const requested: string[] = [];
    await renderRoute(
      RulesRoute,
      '/rules/',
      '/rules',
      createFailingEnvironment(failing, requested),
    );
    expect(await screen.findByRole('button', { name: '再試行' })).toBeTruthy();

    failing.clear();
    fireEvent.click(screen.getByRole('tab', { name: '視聴ルール' }));

    await vi.waitFor(() => expect(requested).toContain('WatchRuleListQuery'));
    await vi.waitFor(() => expect(screen.queryByRole('button', { name: '再試行' })).toBeNull());
  });

  test('録画: 再試行を押すと、同じ条件のまま一覧を 1 回読み直す', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const failing = new Set(['recordingsListQuery']);
    const requested: string[] = [];
    await renderRoute(
      RecordingsRoute,
      '/recordings/',
      '/recordings',
      createFailingEnvironment(failing, requested),
    );
    await screen.findByRole('button', { name: '再試行' });
    const before = requested.filter((name) => name === 'recordingsListQuery').length;

    failing.clear();
    fireEvent.click(screen.getByRole('button', { name: '再試行' }));

    await vi.waitFor(() => expect(screen.queryByRole('button', { name: '再試行' })).toBeNull());
    expect(requested.filter((name) => name === 'recordingsListQuery')).toHaveLength(before + 1);
  });

  test.each([
    {
      name: '録画: 条件の誤り',
      route: RecordingsRoute,
      id: '/recordings/',
      url: '/recordings',
      query: 'recordingsListQuery',
      code: 'BAD_USER_INPUT',
    },
    {
      name: 'ライブラリ: 場所の誤り',
      route: LibraryRoute,
      id: '/library/',
      url: '/library?library=demo&path=..',
      query: 'libraryDirectoryQuery',
      code: 'BAD_USER_INPUT',
    },
    {
      name: 'ライブラリ: 見つからない場所',
      route: LibraryRoute,
      id: '/library/',
      url: '/library?library=demo&path=missing',
      query: 'libraryDirectoryQuery',
      code: 'NOT_FOUND',
    },
  ])(
    '$name は、読み直しても通らないので、再試行を置かない',
    async ({ route, id, url, query, code }) => {
      vi.spyOn(console, 'error').mockImplementation(() => undefined);
      await renderRoute(route, id, url, createFailingEnvironment(new Map([[query, code]]), []));

      expect(await screen.findByRole('alert')).toBeTruthy();
      expect(screen.queryByRole('button', { name: '再試行' })).toBeNull();
    },
  );

  test('ライブラリ: サーバーの失敗では、再試行を押すと読み直す', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const failing = new Set(['libraryDirectoryQuery']);
    const requested: string[] = [];
    await renderRoute(
      LibraryRoute,
      '/library/',
      '/library?library=demo&path=',
      createFailingEnvironment(failing, requested),
    );
    await screen.findByRole('button', { name: '再試行' });
    const before = requested.filter((name) => name === 'libraryDirectoryQuery').length;

    fireEvent.click(screen.getByRole('button', { name: '再試行' }));

    await vi.waitFor(() =>
      expect(requested.filter((name) => name === 'libraryDirectoryQuery')).toHaveLength(before + 1),
    );
  });
});
