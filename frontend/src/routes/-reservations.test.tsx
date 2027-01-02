import { Checkbox, Menu, type CheckboxProps, type MenuProps } from '@mantine/core';
import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { Environment, Network, RecordSource, Store, type GraphQLResponse } from 'relay-runtime';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { documentText } from '../demo/documents';
import { createRootValue } from '../demo/data';
import { generatePrograms } from '../demo/epg';
import { createEventHub } from '../demo/events';
import { createExecutor } from '../demo/executor';

import { createDemoEnvironment, createTestEnvironment, renderRoute } from '../test/route';
import { Route } from './reservations';

// Checkbox と Menu は動きを変えずに、描いた回数だけを数えられるようにする。予約の行を描き直したかを確認するのに使う。
vi.mock(import('@mantine/core'), async (importOriginal) => {
  const original = await importOriginal();
  const { Checkbox, Menu } = original;

  return {
    ...original,
    Checkbox: Object.assign(
      vi.fn((props: CheckboxProps) => <Checkbox {...props} />),
      Checkbox,
    ),
    Menu: Object.assign(
      vi.fn((props: MenuProps) => <Menu {...props} />),
      Menu,
    ),
  };
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// rowOf は、予約の操作のボタンを含む、予約の行を返す。
function rowOf(button: HTMLElement): HTMLElement {
  return button.closest<HTMLElement>('[data-state]')!;
}

// firstRow は、操作できる先頭の予約の行を返す。
function firstRow(): HTMLElement {
  return rowOf(screen.getAllByRole('button', { name: '予約の操作' })[0]!);
}

describe('予約の一覧', () => {
  test('Kotatsu が同じエピソードを録画済みと分かって無効にした予約は、理由と先に録った局を出し、有効に戻すと理由を消す (#1500)', async () => {
    await renderRoute(Route, '/reservations', '/reservations', createDemoEnvironment());
    // デモでは、地上波の「こたつ探偵」の予約を、BS の局で先に録ったものと同じエピソードと分かったものとして置いている。
    const reason = await screen.findByText(/^同じエピソードを.+で録画済みなので録画しない$/);
    const row = rowOf(reason);
    expect(row.dataset.disabled).toBe('true');
    expect(within(row).getByText('無効')).toBeDefined();

    fireEvent.click(within(row).getByRole('button', { name: '予約の操作' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: '有効にする' }));

    await waitFor(() => expect(row.dataset.disabled).toBeUndefined());
    expect(screen.queryByText(/^同じエピソードを.+で録画済みなので録画しない$/)).toBeNull();
  });

  test('録画中の予約のメニューには、無効と削除の代わりに中止を出し、確認してから中止する', async () => {
    const now = Date.now();
    const executor = createExecutor(createRootValue(createEventHub(), now));
    await executor.execute(
      'mutation ($input: TimeReservationInput!) { createTimeReservation(input: $input) { id } }',
      {
        input: {
          service: 'Service:1024',
          name: '録画中の検証',
          startAt: new Date(now - 10 * 60_000).toISOString(),
          endAt: new Date(now + 50 * 60_000).toISOString(),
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
    const row = (await screen.findByText('録画中の検証')).closest<HTMLElement>('[data-state]')!;
    const actions = within(row).getByRole('button', { name: '予約の操作' });

    fireEvent.click(actions);
    const stop = await screen.findByRole('menuitem', { name: '録画を中止' });
    expect(screen.queryByRole('menuitem', { name: '無効にする' })).toBeNull();
    expect(screen.queryByRole('menuitem', { name: '取り消す' })).toBeNull();
    fireEvent.click(stop);

    const dialog = await screen.findByRole('dialog', { name: '録画を中止' });
    expect(within(dialog).getByText(/ここまでに録れた分は残ります/)).toBeDefined();
    // 確認するまでは、録画中のままにする。
    expect(within(row).getByText('録画中')).toBeDefined();
    fireEvent.click(within(dialog).getByRole('button', { name: '中止する' }));

    // 手動予約は消えるので、一覧からも消す。
    await waitFor(() => expect(screen.queryByText('録画中の検証')).toBeNull());
    expect(screen.queryByRole('dialog', { name: '録画を中止' })).toBeNull();
  });

  test('ルールにも一致する手動予約を削除すると、一覧に、無効の予約として残す', async () => {
    const now = Date.now();
    const executor = createExecutor(createRootValue(createEventHub(), now));
    const programs = generatePrograms(now);
    const listed = await executor.execute(
      `query ($from: Time!, $to: Time!) {
        reservations(from: $from, to: $to, first: 100, kinds: [RULE]) { edges { node { name startAt eventId service { id } } } }
      }`,
      { from: new Date(now).toISOString(), to: new Date(now + 7 * 24 * 60 * 60_000).toISOString() },
    );
    const target = (
      listed.data as {
        reservations: {
          edges: {
            node: { name: string; startAt: string; eventId: number; service: { id: string } };
          }[];
        };
      }
    ).reservations.edges
      .map((edge) => edge.node)
      .find((node) => Date.parse(node.startAt) > now)!;
    const program = programs.find(
      (item) => item.service.id === target.service.id && item.eventId === target.eventId,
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
    const rows = () =>
      screen.getAllByRole('button', { name: '予約の操作' }).map((button) => rowOf(button));
    await screen.findAllByRole('button', { name: '予約の操作' });
    const count = rows().length;

    // 削除のメニューは、手動予約の行にだけ出る。
    let found = false;
    for (const row of rows()) {
      if (!row.textContent?.includes(target.name) || row.dataset.disabled !== undefined) {
        continue;
      }
      fireEvent.click(within(row).getByRole('button', { name: '予約の操作' }));
      await screen.findByRole('menuitem', { name: '無効にする' });
      const remove = screen.queryByRole('menuitem', { name: '取り消す' });
      if (remove !== null) {
        fireEvent.click(remove);
        found = true;
        break;
      }
      fireEvent.click(within(row).getByRole('button', { name: '予約の操作' }));
      await waitFor(() => expect(screen.queryByRole('menuitem')).toBeNull());
    }
    expect(found).toBe(true);
    const disabled = rows().filter((row) => row.dataset.disabled === 'true').length;
    const dialog = await screen.findByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: '取り消す' }));

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() =>
      expect(rows().filter((row) => row.dataset.disabled === 'true')).toHaveLength(disabled + 1),
    );
    expect(rows()).toHaveLength(count);
  });

  test('行を個別に無効にした後に、まとめて有効にすると、その行も有効の表示になる (#1425)', async () => {
    await renderRoute(Route, '/reservations', '/reservations', createDemoEnvironment());
    const actions = await screen.findAllByRole('button', { name: '予約の操作' });
    const row = rowOf(actions[0]!);
    expect(row.dataset.disabled).toBeUndefined();

    fireEvent.click(actions[0]!);
    fireEvent.click(await screen.findByRole('menuitem', { name: '無効にする' }));
    await waitFor(() => expect(firstRow().dataset.disabled).toBe('true'));

    fireEvent.click(screen.getByRole('button', { name: '選択' }));
    fireEvent.click(within(firstRow()).getByRole('checkbox'));
    await act(async () =>
      fireEvent.click(screen.getByRole('button', { name: '選択した1件を有効にする' })),
    );

    await waitFor(() => expect(firstRow().dataset.disabled).toBeUndefined());
  });

  test('続きで読んだ行を個別に無効にしてから、まとめて有効にすると、読み直した続きでも有効の表示になる (#1425)', async () => {
    // 1 ページ (25 件) に収まらないよう、デモの予約を 30 件足す。
    const now = Date.now();
    const executor = createExecutor(createRootValue(createEventHub(), now));
    const programs = generatePrograms(now)
      .filter((item) => item.start > now + 60 * 60_000)
      .slice(0, 30);
    for (const program of programs) {
      await executor.execute(
        'mutation ($program: ID!) { createProgramReservation(input: { program: $program }) { id } }',
        { program: program.id },
      );
    }
    const environment = new Environment({
      network: Network.create(
        async (request, variables) =>
          (await executor.execute(documentText(request), variables)) as GraphQLResponse,
      ),
      store: new Store(new RecordSource()),
    });
    await renderRoute(Route, '/reservations', '/reservations', environment);
    const loadMore = async () => {
      const before = screen.getAllByRole('button', { name: '予約の操作' }).length;
      fireEvent.click(await screen.findByRole('button', { name: 'さらに読み込む' }));
      await waitFor(() =>
        expect(screen.getAllByRole('button', { name: '予約の操作' }).length).toBeGreaterThan(
          before,
        ),
      );
    };
    const lastRow = () => rowOf(screen.getAllByRole('button', { name: '予約の操作' }).at(-1)!);
    await screen.findAllByRole('button', { name: '予約の操作' });
    await loadMore();

    fireEvent.click(within(lastRow()).getByRole('button', { name: '予約の操作' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: '無効にする' }));
    await waitFor(() => expect(lastRow().dataset.disabled).toBe('true'));

    fireEvent.click(screen.getByRole('button', { name: '選択' }));
    fireEvent.click(within(lastRow()).getByRole('checkbox'));
    await act(async () =>
      fireEvent.click(screen.getByRole('button', { name: '選択した1件を有効にする' })),
    );
    await screen.findByRole('button', { name: 'さらに読み込む' });
    await loadMore();

    expect(lastRow().dataset.disabled).toBeUndefined();
  });

  test('続きを読み込む間に無効にした続きの予約は、読み込んだ後も無効の表示のまま出す', async () => {
    // 3 ページ目 (1 ページは 25 件) まであるよう、デモの予約を 60 件足す。3 ページ目は、release を呼ぶまで待たせる。
    const now = Date.now();
    const executor = createExecutor(createRootValue(createEventHub(), now));
    const programs = generatePrograms(now)
      .filter((item) => item.start > now + 60 * 60_000)
      .slice(0, 60);
    for (const program of programs) {
      await executor.execute(
        'mutation ($program: ID!) { createProgramReservation(input: { program: $program }) { id } }',
        { program: program.id },
      );
    }
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    let loads = 0;
    const environment = new Environment({
      network: Network.create(async (request, variables) => {
        if (request.name === 'reservationsQuery' && variables.after != null && ++loads === 2) {
          await held;
        }

        return (await executor.execute(documentText(request), variables)) as GraphQLResponse;
      }),
      store: new Store(new RecordSource()),
    });
    await renderRoute(Route, '/reservations', '/reservations', environment);
    const menus = () => screen.getAllByRole('button', { name: '予約の操作' });
    const first = (await screen.findAllByRole('button', { name: '予約の操作' })).length;
    fireEvent.click(await screen.findByRole('button', { name: 'さらに読み込む' }));
    await waitFor(() => expect(menus().length).toBeGreaterThan(first));
    const second = menus().length;
    // デモには、同じエピソードを録画済みで無効にした予約があり、時刻によって 2 ページ目に入るので、有効な予約を選ぶ。
    const index = menus().findLastIndex((button) => rowOf(button).dataset.disabled === undefined);
    expect(index).toBeGreaterThanOrEqual(first);
    const row = () => rowOf(menus()[index]!);

    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));
    await waitFor(() => expect(loads).toBe(2));
    fireEvent.click(menus()[index]!);
    fireEvent.click(await screen.findByRole('menuitem', { name: '無効にする' }));
    await waitFor(() => expect(row().dataset.disabled).toBe('true'));

    await act(async () => release());
    await waitFor(() => expect(menus().length).toBeGreaterThan(second));
    expect(row().dataset.disabled).toBe('true');
  });

  test('予約を選んだり外したりしても、その行の選ぶ欄のほかは描き直さない', async () => {
    await renderRoute(Route, '/reservations', '/reservations', createDemoEnvironment());
    fireEvent.click(await screen.findByRole('button', { name: '選択' }));
    const boxes = screen.getAllByRole<HTMLInputElement>('checkbox');
    expect(boxes.length).toBeGreaterThan(1);
    const box = boxes.find((element) => !element.disabled)!;
    vi.mocked(Checkbox).mockClear();
    vi.mocked(Menu).mockClear();
    const label = box.getAttribute('aria-label');
    const drawn = () => vi.mocked(Checkbox).mock.calls.map(([props]) => props['aria-label']);

    fireEvent.click(box);
    expect(box.checked).toBe(true);
    expect(screen.getByRole('button', { name: '選択した1件を無効にする' })).toBeTruthy();
    expect(boxes.filter((element) => element.checked)).toEqual([box]);
    expect(drawn()).toEqual([label]);
    expect(Menu).not.toHaveBeenCalled();

    fireEvent.click(box);
    expect(box.checked).toBe(false);
    expect(drawn()).toEqual([label, label]);
    expect(Menu).not.toHaveBeenCalled();
  });

  test('まとめての操作は絞り込みで隠れた、選んだ予約には及ばない (#2339)', async () => {
    // 地上波のチューナーは 2 台なので、同じ時間帯に 3 つ予約すると、1 つは競合になる。
    // デモのデータにある予約と重なると、チューナーが埋まって 3 つとも競合になるので、重ならない時間帯に入れる。
    const now = Date.now();
    const executor = createExecutor(createRootValue(createEventHub(), now));
    const existing = await executor.execute(
      `query ($from: Time!, $to: Time!) {
        reservations(from: $from, to: $to, first: 100) { edges { node { startAt endAt } } }
      }`,
      { from: new Date(now).toISOString(), to: new Date(now + 48 * 60 * 60_000).toISOString() },
    );
    const busy = (
      existing.data as { reservations: { edges: { node: { startAt: string; endAt: string } }[] } }
    ).reservations.edges.map(({ node }) => ({
      from: Date.parse(node.startAt),
      to: Date.parse(node.endAt),
    }));
    const start = new Date(now + 2 * 60 * 60_000);
    start.setUTCMinutes(0, 0, 0);
    while (
      busy.some(({ from, to }) => from < start.getTime() + 60 * 60_000 && start.getTime() < to)
    ) {
      start.setTime(start.getTime() + 60 * 60_000);
    }
    for (const [index, service] of ['Service:1024', 'Service:1032', 'Service:1040'].entries()) {
      await executor.execute(
        'mutation ($input: TimeReservationInput!) { createTimeReservation(input: $input) { id } }',
        {
          input: {
            service,
            name: `検証の予約${index + 1}`,
            startAt: start.toISOString(),
            endAt: new Date(start.getTime() + 60 * 60_000).toISOString(),
          },
        },
      );
    }
    const states = async () => {
      const result = await executor.execute(
        `query ($from: Time!, $to: Time!) {
          reservations(from: $from, to: $to, first: 100) {
            edges { node { name enabled assignment { state } } }
          }
        }`,
        { from: new Date(now).toISOString(), to: new Date(now + 48 * 60 * 60_000).toISOString() },
      );
      return (
        result.data as {
          reservations: {
            edges: { node: { name: string; enabled: boolean; assignment: { state: string } } }[];
          };
        }
      ).reservations.edges
        .map((edge) => edge.node)
        .filter((node) => node.name.startsWith('検証の予約'));
    };
    const before = await states();
    const conflict = before.find((node) => node.assignment.state === 'CONFLICT')!.name;
    const ok = before.find((node) => node.assignment.state === 'OK')!.name;
    const environment = new Environment({
      network: Network.create(
        async (request, variables) =>
          (await executor.execute(documentText(request), variables)) as GraphQLResponse,
      ),
      store: new Store(new RecordSource()),
    });
    await renderRoute(Route, '/reservations', '/reservations', environment);
    await screen.findByRole('button', { name: '選択' });

    // 競合していない予約も選んでから、録画が欠ける見込みの予約に絞る。
    fireEvent.click(screen.getByRole('button', { name: '選択' }));
    fireEvent.click(await screen.findByRole('checkbox', { name: ok }));
    fireEvent.click(screen.getByRole('checkbox', { name: conflict }));
    expect(screen.getByRole('button', { name: '選択した2件を無効にする' })).toBeDefined();
    await act(async () =>
      fireEvent.click(screen.getByRole('button', { name: /録画が欠ける見込み/ })),
    );
    await waitFor(() => expect(screen.queryByRole('checkbox', { name: ok })).toBeNull());
    await screen.findByRole('checkbox', { name: conflict });

    await act(async () =>
      fireEvent.click(screen.getByRole('button', { name: '選択した1件を無効にする' })),
    );

    await waitFor(async () =>
      expect(
        Object.fromEntries((await states()).map((node) => [node.name, node.enabled])),
      ).toMatchObject({ [ok]: true, [conflict]: false }),
    );
  });

  test('絞り込みを変えて読み直す間も、絞り込みのボタンと前の一覧を出したままにする', async () => {
    const executor = createExecutor(createRootValue(createEventHub(), Date.now()));
    let release: () => void = () => {};
    let hold = false;
    const environment = new Environment({
      network: Network.create(async (request, variables) => {
        if (hold) {
          await new Promise<void>((resolve) => {
            release = resolve;
          });
        }
        return (await executor.execute(documentText(request), variables)) as GraphQLResponse;
      }),
      store: new Store(new RecordSource()),
    });
    await renderRoute(Route, '/reservations', '/reservations', environment);
    const before = (await screen.findAllByRole('button', { name: '予約の操作' })).length;

    hold = true;
    const filter = screen.getByRole('button', { name: /録画が欠ける見込み/ });
    expect(filter.getAttribute('aria-pressed')).toBe('false');
    await act(async () => fireEvent.click(filter));

    expect(filter.isConnected).toBe(true);
    expect(filter.getAttribute('aria-pressed')).toBe('true');
    expect(screen.getAllByRole('button', { name: '予約の操作' })).toHaveLength(before);

    hold = false;
    await act(async () => release());
    await waitFor(() =>
      expect(screen.queryAllByRole('button', { name: '予約の操作' }).length).toBeLessThan(before),
    );
  });
});

describe('視聴予約の一覧', () => {
  // サーバーは、終了時刻が未定の番組の endAt に、開始の 1 ミリ秒後を返す。
  test('終了時刻が未定の番組は、終わりの時刻の代わりに未定と出す', async () => {
    const environment = createTestEnvironment((request) =>
      request.name === 'WatchReservationListQuery'
        ? {
            data: {
              watchReservations: [
                {
                  notifyAt: '2026-12-31T11:55:00Z',
                  program: {
                    id: 'Program:1',
                    name: '炭火の匠',
                    startAt: '2026-12-31T12:00:00Z',
                    endAt: '2026-12-31T12:00:00.001Z',
                    endUndecided: true,
                    watchReserved: true,
                    service: {
                      id: 'Service:1',
                      name: 'こたつテスト1',
                      logoUrl: null,
                      channelType: { type: 'GR', id: 'ChannelType:GR' },
                    },
                  },
                },
              ],
            },
          }
        : undefined,
    );
    await renderRoute(Route, '/reservations', '/reservations?watch=true', environment);
    await screen.findByText('炭火の匠');

    expect(screen.getByText(/〜/).textContent).toMatch(/ \d{2}:\d{2} 〜 終了未定$/);
  });
});
