import { cleanup, fireEvent, screen } from '@testing-library/react';
import { Environment, Network, RecordSource, Store, type GraphQLResponse } from 'relay-runtime';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createRootValue } from '../demo/data';
import { createEventHub } from '../demo/events';
import { createExecutor } from '../demo/executor';
import { renderRoute } from '../test/route';
import { Route as ReservationsRoute } from './reservations';
import { Route as RulesRoute } from './rules/index';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// failing は、失敗させる問い合わせの名前。名前が入っている間、その問い合わせにサーバーの失敗を返し、ほかはデモのデータで応える。
// requested は、送られた問い合わせの名前を、送った順に持つ。
function createFailingEnvironment(failing: Set<string>, requested: string[]) {
  const executor = createExecutor(createRootValue(createEventHub(), Date.now()));

  return new Environment({
    network: Network.create(async (request, variables) => {
      requested.push(request.name);
      if (failing.has(request.name)) {
        return {
          data: null,
          errors: [{ message: 'internal', extensions: { code: 'INTERNAL_SERVER_ERROR' } }],
        } as unknown as GraphQLResponse;
      }

      return (await executor.execute(request.text ?? '', variables)) as GraphQLResponse;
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
});
