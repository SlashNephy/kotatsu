import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { Environment, Network, RecordSource, Store, type GraphQLResponse } from 'relay-runtime';
import { afterEach, expect, test, vi } from 'vitest';

import { documentText } from '../demo/documents';
import { createRootValue } from '../demo/data';
import { generatePrograms } from '../demo/epg';
import { createEventHub } from '../demo/events';
import { createExecutor } from '../demo/executor';
import { createDemoEnvironment, renderRoute } from '../test/route';
import { Route } from './reservations';

// 予約の一覧は、問い合わせる時間帯を履歴の項目に残す (#2146)。ほかのテストで実際の時計から決めた時間帯を引き継がないよう、
// 時計を止めるこのテストは別のファイル (別のモジュール) にする。

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

test('開いた時刻から 8 日間の、出している期間を示す (#2558)', async () => {
  // 2026-11-11 12:00 (日本時間)。
  const now = Date.UTC(2026, 10, 11, 3, 0);
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(now);
  await renderRoute(Route, '/reservations', '/reservations', createDemoEnvironment({}, { now }));

  expect(await screen.findByText('11/11(水) 12:00 〜 11/19(木) 12:00の予約')).toBeTruthy();
});

test('時刻予約のタブは、8 日より先の時刻予約も出し、ほかの種類の予約は出さない (#2558)', async () => {
  const now = Date.UTC(2026, 10, 11, 3, 0);
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(now);
  const executor = createExecutor(createRootValue(createEventHub(), now));
  // 20 日後の時刻予約を作る。録画の一覧 (8 日間) には出ない。
  const start = now + 20 * 24 * 60 * 60_000;
  await executor.execute(
    'mutation ($input: TimeReservationInput!) { createTimeReservation(input: $input) { id } }',
    {
      input: {
        service: 'Service:1024',
        startAt: new Date(start).toISOString(),
        endAt: new Date(start + 60 * 60_000).toISOString(),
        name: '遠い時刻予約',
      },
    },
  );
  // 番組予約も 1 件作る。時刻予約のタブには出さない。
  const program = generatePrograms(now).find((item) => item.start > now + 60 * 60_000)!;
  await executor.execute(
    'mutation ($program: ID!) { createProgramReservation(input: { program: $program }) { id } }',
    { program: program.id },
  );
  const environment = new Environment({
    network: Network.create(
      async (request, variables) =>
        (await executor.execute(documentText(request), variables)) as GraphQLResponse,
    ),
    store: new Store(new RecordSource()),
  });
  await renderRoute(Route, '/reservations', '/reservations?time=true', environment);

  expect(await screen.findByRole('link', { name: /遠い時刻予約/ })).toBeTruthy();
  // 期間を区切らないので、期間は示さない。
  expect(screen.queryByText(/〜.+の予約$/)).toBeNull();
  // 時刻予約のタブには、番組予約とルール予約を出さない。行の先頭の種類のマークで確認する。
  expect(screen.queryAllByRole('img', { name: 'ルール予約' })).toHaveLength(0);
  expect(screen.queryAllByRole('img', { name: '番組予約' })).toHaveLength(0);
  expect(screen.getAllByRole('img', { name: '時刻予約' }).length).toBeGreaterThan(0);
});

test('録画予約と時刻予約のタブを切り替えたら、選んでいる状態を引き継がない (#2558)', async () => {
  const now = Date.UTC(2026, 10, 11, 3, 0);
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(now);
  const executor = createExecutor(createRootValue(createEventHub(), now));
  // 明日の時刻予約は、どちらのタブにも出る。
  const start = now + 24 * 60 * 60_000;
  await executor.execute(
    'mutation ($input: TimeReservationInput!) { createTimeReservation(input: $input) { id } }',
    {
      input: {
        service: 'Service:1024',
        startAt: new Date(start).toISOString(),
        endAt: new Date(start + 60 * 60_000).toISOString(),
        name: '明日の時刻予約',
      },
    },
  );
  const environment = new Environment({
    network: Network.create(
      async (request, variables) =>
        (await executor.execute(documentText(request), variables)) as GraphQLResponse,
    ),
    store: new Store(new RecordSource()),
  });
  await renderRoute(Route, '/reservations', '/reservations', environment);
  await screen.findByRole('link', { name: /明日の時刻予約/ });
  fireEvent.click(screen.getByRole('button', { name: '選択' }));
  fireEvent.click(screen.getByRole('checkbox', { name: '明日の時刻予約' }));

  fireEvent.click(screen.getByRole('tab', { name: '時刻予約' }));

  // 期間を示す文は、録画予約のタブだけに出る。
  await waitFor(() => expect(screen.queryByText(/〜.+の予約$/)).toBeNull());
  expect(await screen.findByRole('link', { name: /明日の時刻予約/ })).toBeTruthy();
  expect(screen.queryByRole('checkbox', { name: '明日の時刻予約' })).toBeNull();
});
