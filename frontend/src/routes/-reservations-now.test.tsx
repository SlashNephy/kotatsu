import { act, cleanup, fireEvent, screen, within } from '@testing-library/react';
import { Environment, Network, RecordSource, Store, type GraphQLResponse } from 'relay-runtime';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { documentText } from '../demo/documents';
import { createRootValue } from '../demo/data';
import { generatePrograms } from '../demo/epg';
import { createEventHub } from '../demo/events';
import { createExecutor } from '../demo/executor';

import { renderRoute } from '../test/route';
import { Route } from './reservations';

// 予約の一覧は、問い合わせる時間帯を履歴の項目に残す (#2146)。ほかのテストで実際の時計から決めた時間帯を引き継がないよう、
// 時計を止めるこのテストは別のファイル (別のモジュール) にする。

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('開いたまま予約の始まりと終わりを過ぎる (#2556)', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  // wakeAt は、時計を at に進め、画面がまた見えるようになったことにする。端末のスリープの後と同じく、時刻を確認し直す。
  const wakeAt = async (at: number) => {
    vi.setSystemTime(at);
    await act(async () => document.dispatchEvent(new Event('visibilitychange')));
  };

  // openReserved は、1 時間後に始まる番組を予約して一覧を開き、選ぶ欄を出す。その番組を返す。
  const openReserved = async () => {
    const now = Date.UTC(2026, 10, 11, 3, 0);
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(now);
    // 1 時間後に始まる番組を予約する。名前で行を探すので、ほかの予約と名前の重ならない番組を選ぶ。
    const executor = createExecutor(createRootValue(createEventHub(), now));
    const programs = generatePrograms(now);
    const program = programs.find(
      (item) =>
        item.start > now + 60 * 60_000 &&
        item.isFree &&
        !item.endUndecided &&
        programs.filter((other) => other.name === item.name).length === 1,
    )!;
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
    await renderRoute(Route, '/reservations', '/reservations', environment);
    await screen.findAllByRole('button', { name: '予約の操作' });
    fireEvent.click(screen.getByRole('button', { name: '選択' }));

    return program;
  };

  test('始まったら録画中として選べなくし、終わったら一覧から外す', async () => {
    const program = await openReserved();
    const checkbox = () => screen.queryByRole('checkbox', { name: program.name });
    expect(await screen.findByRole('checkbox', { name: program.name })).toHaveProperty(
      'disabled',
      false,
    );

    // 選んでおいた予約は、録画が始まったら選ぶのをやめ、まとめての操作の対象から外す。
    fireEvent.click(checkbox()!);
    expect(screen.getByRole('button', { name: '選択した1件を無効にする' })).toBeTruthy();

    await wakeAt(program.start + 60_000);
    expect(checkbox()).toHaveProperty('disabled', true);
    expect(checkbox()).toHaveProperty('checked', false);
    expect(screen.queryByRole('button', { name: '選択した1件を無効にする' })).toBeNull();

    await wakeAt(program.end + 60_000);
    expect(checkbox()).toBeNull();
  });

  test('録画の設定を開いている間に始まっても、ダイアログを閉じず、入力を残す', async () => {
    const program = await openReserved();
    const row = (await screen.findByRole('checkbox', { name: program.name })).closest<HTMLElement>(
      '[data-state]',
    )!;
    fireEvent.click(within(row).getByRole('button', { name: '予約の操作' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: '録画の設定' }));
    const priority = await screen.findByRole<HTMLInputElement>('textbox', { name: /優先度/ });
    fireEvent.change(priority, { target: { value: '7' } });

    await wakeAt(program.start + 60_000);

    expect(screen.getByRole<HTMLInputElement>('textbox', { name: /優先度/ }).value).toBe('7');
  });
});
