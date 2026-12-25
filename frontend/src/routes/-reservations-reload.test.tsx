import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { Environment, Network, RecordSource, Store, type GraphQLResponse } from 'relay-runtime';
import { afterEach, expect, test } from 'vitest';

import { documentText } from '../demo/documents';
import { createRootValue } from '../demo/data';
import { generatePrograms } from '../demo/epg';
import { createEventHub } from '../demo/events';
import { createExecutor } from '../demo/executor';

import { renderRoute } from '../test/route';
import { Route } from './reservations';

// 読み込んだ続きは、モジュールの中に履歴の位置ごとに残る。ほかのテストの続きから始まらないよう、ファイルを分ける。
afterEach(cleanup);

test('続きを読み込む間に一覧を読み直したら、読み直す前の続きは足さない', async () => {
  // 2 ページ目 (1 ページは 25 件) があるよう、デモの予約を 40 件足す。2 ページ目は、release を呼ぶまで待たせる。
  const now = Date.now();
  const executor = createExecutor(createRootValue(createEventHub(), now));
  for (const program of generatePrograms(now)
    .filter((item) => item.start > now + 60 * 60_000)
    .slice(0, 40)) {
    await executor.execute(
      'mutation ($program: ID!) { createProgramReservation(input: { program: $program }) { id } }',
      { program: program.id },
    );
  }
  let release = () => {};
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  const requests: string[] = [];
  const environment = new Environment({
    network: Network.create(async (request, variables) => {
      const more = request.name === 'reservationsQuery' && variables.after != null;
      requests.push(more ? 'more' : request.name);
      if (more) {
        await held;
      }

      return (await executor.execute(documentText(request), variables)) as GraphQLResponse;
    }),
    store: new Store(new RecordSource()),
  });
  await renderRoute(Route, '/reservations', '/reservations', environment);
  const menus = () => screen.getAllByRole('button', { name: '予約の操作' });
  await screen.findAllByRole('button', { name: '予約の操作' });
  const first = menus().length;
  fireEvent.click(await screen.findByRole('button', { name: 'さらに読み込む' }));
  await waitFor(() => expect(requests).toContain('more'));

  // まとめて無効にすると、一覧を読み直す。
  const loads = requests.filter((name) => name === 'reservationsQuery').length;
  fireEvent.click(screen.getByRole('button', { name: '選ぶ' }));
  fireEvent.click(screen.getAllByRole('checkbox').at(-1)!);
  fireEvent.click(await screen.findByRole('button', { name: /^無効にする|^選んだ.*無効/ }));
  await waitFor(() =>
    expect(requests.filter((name) => name === 'reservationsQuery').length).toBeGreaterThan(loads),
  );
  await act(async () => release());

  await waitFor(() =>
    expect(screen.getByRole<HTMLButtonElement>('button', { name: 'さらに読み込む' }).disabled).toBe(
      false,
    ),
  );
  expect(menus()).toHaveLength(first);
});
