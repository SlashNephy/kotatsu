import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { Environment, Network, RecordSource, Store, type GraphQLResponse } from 'relay-runtime';
import { afterEach, expect, test } from 'vitest';

import { documentText } from '../demo/documents';
import { createRootValue } from '../demo/data';
import { generatePrograms } from '../demo/epg';
import { createEventHub } from '../demo/events';
import { createExecutor } from '../demo/executor';

import { createDemoEnvironment, renderRoute } from '../test/route';
import { Route } from './reservations';

// 読み込んだ続きは、モジュールの中に履歴の位置ごとに残る。ほかのテストの続きから始まらないよう、ファイルを分ける。
afterEach(cleanup);

// disableLast は、いちばん下の予約を選んで、まとめての操作で無効にする。終わると、画面は一覧を読み直す。
async function disableLast() {
  fireEvent.click(await screen.findByRole('button', { name: '選択' }));
  fireEvent.click(screen.getAllByRole('checkbox').at(-1)!);
  await act(async () =>
    fireEvent.click(screen.getByRole('button', { name: '選択した1件を無効にする' })),
  );
}

test('まとめての操作が成功した後、次の操作が失敗したら、前の成功の表示を消す', async () => {
  let calls = 0;
  const environment = createDemoEnvironment((root) => ({
    setReservationsEnabled: (args: { ids: string[]; enabled: boolean }) => {
      if (++calls > 1) {
        throw new Error('failed');
      }

      return (
        root.setReservationsEnabled as (args: { ids: string[]; enabled: boolean }) => unknown
      )(args);
    },
  }));
  await renderRoute(Route, '/reservations', '/reservations', environment);
  await disableLast();
  await screen.findByText('1件の予約を無効にしました');

  await disableLast();
  await screen.findByText('切り替えられませんでした。時間をおいてやり直してください。');
  expect(screen.queryByText('1件の予約を無効にしました')).toBeNull();
});

// setupPages は、2 ページ目 (1 ページは 25 件) があるよう、デモの予約を 40 件足した環境を作る。
// 2 ページ目は、fail が返すエラーで失敗させる。loaded には、最初のページを読んだときの状態の絞り込みを残す。
async function setupPages(fail: () => Error | Promise<Error>) {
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
  const loaded: unknown[] = [];
  const environment = new Environment({
    network: Network.create(async (request, variables) => {
      if (request.name === 'reservationsQuery') {
        if (variables.after != null) {
          throw await fail();
        }
        loaded.push(variables.states);
      }

      return (await executor.execute(documentText(request), variables)) as GraphQLResponse;
    }),
    store: new Store(new RecordSource()),
  });

  return { environment, loaded };
}

const failure = '続きを読み込めませんでした。時間をおいてやり直してください。';

test('続きの読み込みに失敗した後、絞り込みを変えて読めたら、失敗の表示を消す', async () => {
  const { environment, loaded } = await setupPages(() => new Error('failed'));
  await renderRoute(Route, '/reservations', '/reservations', environment);
  fireEvent.click(await screen.findByRole('button', { name: 'さらに読み込む' }));
  await screen.findByText(failure);

  fireEvent.click(screen.getByRole('button', { name: /録画が欠ける見込み/ }));
  await waitFor(() => expect(loaded.at(-1)).toEqual(['PARTIAL', 'CONFLICT']));
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: /録画が欠ける見込み/ }).getAttribute('aria-pressed'),
    ).toBe('true'),
  );

  expect(screen.queryByText(failure)).toBeNull();
});

test('続きの読み込みに失敗した後、操作が終わって一覧を読み直したら、失敗の表示を消す', async () => {
  const { environment, loaded } = await setupPages(() => new Error('failed'));
  await renderRoute(Route, '/reservations', '/reservations', environment);
  fireEvent.click(await screen.findByRole('button', { name: 'さらに読み込む' }));
  await screen.findByText(failure);

  const before = loaded.length;
  await disableLast();
  await screen.findByText('1件の予約を無効にしました');
  await waitFor(() => expect(loaded.length).toBe(before + 1));

  expect(screen.queryByText(failure)).toBeNull();
});

test('続きを読み込む間に一覧を読み直したら、その続きの失敗は出さない', async () => {
  let fail: (error: Error) => void = () => {};
  const { environment, loaded } = await setupPages(
    () =>
      new Promise((resolve) => {
        fail = resolve;
      }),
  );
  await renderRoute(Route, '/reservations', '/reservations', environment);
  fireEvent.click(await screen.findByRole('button', { name: 'さらに読み込む' }));

  const before = loaded.length;
  await disableLast();
  await screen.findByText('1件の予約を無効にしました');
  await waitFor(() => expect(loaded.length).toBe(before + 1));
  await act(async () => fail(new Error('failed')));

  await waitFor(() =>
    expect(screen.getByRole<HTMLButtonElement>('button', { name: 'さらに読み込む' }).disabled).toBe(
      false,
    ),
  );
  expect(screen.queryByText(failure)).toBeNull();
});
