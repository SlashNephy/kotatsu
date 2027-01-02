import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { Environment, Network, RecordSource, Store, type GraphQLResponse } from 'relay-runtime';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { documentText } from '../../demo/documents';
import { createRootValue } from '../../demo/data';
import { createEventHub } from '../../demo/events';
import { createExecutor } from '../../demo/executor';

import { createDemoEnvironment, renderRoute } from '../../test/route';
import { Route } from './index';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// setup は、デモのルール (こたつ探偵、縁側の午後) に、予約のないルールを 1 つ足した環境を作る。
// executor は、操作の後のルールを、画面を通さずに確認するのに使う。failing に名前を入れた操作は失敗させる。
async function setup(failing: ReadonlySet<string> = new Set()) {
  const executor = createExecutor(createRootValue(createEventHub(), Date.now()));
  await executor.execute('mutation ($input: RuleInput!) { createRule(input: $input) { id } }', {
    input: {
      name: '終わったアニメ',
      memo: 'ＦＩＮＡＬ',
      conditions: { keywords: [{ text: '放送の終わった番組', fields: ['NAME'] }] },
    },
  });
  const environment = new Environment({
    network: Network.create(async (request, variables) => {
      if (failing.has(request.name)) {
        throw new Error('network error');
      }

      return (await executor.execute(documentText(request), variables)) as GraphQLResponse;
    }),
    store: new Store(new RecordSource()),
  });
  const enabledOf = async () => {
    const result = await executor.execute('{ rules { name enabled } }', {});

    return Object.fromEntries(
      (result.data as { rules: { name: string; enabled: boolean }[] }).rules.map((rule) => [
        rule.name,
        rule.enabled,
      ]),
    );
  };

  return { environment, enabledOf };
}

// shownRules は、一覧に出しているルールの名前を、出している順に返す。
function shownRules(): string[] {
  return screen
    .queryAllByRole('link')
    .filter((link) => /\/rules\/Rule/.test(link.getAttribute('href') ?? ''))
    .map((link) => link.textContent ?? '');
}

// choose は、名前が label の選択肢の入力を開き、option を選ぶ。
async function choose(label: string, option: string) {
  fireEvent.click(screen.getByRole('combobox', { name: label }));
  await act(async () => fireEvent.click(await screen.findByRole('option', { name: option })));
}

describe('ルールの一覧', () => {
  test('URL の語で、全角で書いたメモのルールを、半角の語から見つける (#1493)', async () => {
    const { environment } = await setup();
    await renderRoute(Route, '/rules/', '/rules?q=final', environment);

    await waitFor(() => expect(shownRules()).toEqual(['終わったアニメ']));
    expect(screen.getByRole('textbox', { name: '名前、メモ、キーワードで検索' })).toHaveProperty(
      'value',
      'final',
    );
    expect(screen.getByText('3件中1件')).toBeDefined();
  });

  test('打った語で絞り、URL に残す。合うものがなければ、絞り込みを解いて全部に戻せる', async () => {
    const { environment } = await setup();
    const { router } = await renderRoute(Route, '/rules/', '/rules', environment);
    await waitFor(() => expect(shownRules()).toHaveLength(3));

    fireEvent.change(screen.getByRole('textbox', { name: '名前、メモ、キーワードで検索' }), {
      target: { value: 'こたつ' },
    });
    await waitFor(() => expect(shownRules()).toEqual(['こたつ探偵']));
    expect(router.state.location.search).toEqual({ q: 'こたつ' });

    fireEvent.change(screen.getByRole('textbox', { name: '名前、メモ、キーワードで検索' }), {
      target: { value: 'どれにもない語' },
    });
    expect(await screen.findByText('条件に合うルールはありません')).toBeDefined();

    fireEvent.click(screen.getByRole('button', { name: '絞り込みを解除' }));
    await waitFor(() => expect(shownRules()).toHaveLength(3));
    expect(router.state.location.search).toEqual({});
  });

  test('入力の外で URL の語が消えたら、入力も空にして全部を出す', async () => {
    const { environment } = await setup();
    const { router } = await renderRoute(Route, '/rules/', '/rules?q=こたつ', environment);
    await waitFor(() => expect(shownRules()).toEqual(['こたつ探偵']));

    // 上のメニューの「ルール」から開き直したときと同じく、クエリのない /rules へ移る。
    await act(() => router.navigate({ to: '/rules', search: {} }));

    await waitFor(() => expect(shownRules()).toHaveLength(3));
    expect(screen.getByRole('textbox', { name: '名前、メモ、キーワードで検索' })).toHaveProperty(
      'value',
      '',
    );
  });

  test('視聴ルールのタブへ移ると、探す語と絞り込みと並べ替えを URL から外す', async () => {
    const { environment } = await setup();
    const { router } = await renderRoute(
      Route,
      '/rules/',
      '/rules?q=こたつ&state=enabled&sort=name&order=desc',
      environment,
    );
    await waitFor(() => expect(shownRules()).toEqual(['こたつ探偵']));

    fireEvent.click(screen.getByRole('tab', { name: '視聴ルール' }));

    await waitFor(() => expect(router.state.location.search).toEqual({ watch: true }));
  });

  test('並べ替えを URL から読み、向きを変えられる', async () => {
    const { environment } = await setup();
    const { router } = await renderRoute(Route, '/rules/', '/rules?sort=name', environment);

    await waitFor(() =>
      expect(shownRules()).toEqual(['こたつ探偵', '縁側の午後', '終わったアニメ']),
    );

    fireEvent.click(screen.getByRole('button', { name: '昇順' }));
    await waitFor(() =>
      expect(shownRules()).toEqual(['終わったアニメ', '縁側の午後', 'こたつ探偵']),
    );
    expect(router.state.location.search).toEqual({ sort: 'name', order: 'desc' });
  });

  test('まとめての操作は、絞り込みで隠れた、選んだルールには及ばない (#1493)', async () => {
    const { environment, enabledOf } = await setup();
    await renderRoute(Route, '/rules/', '/rules', environment);
    await waitFor(() => expect(shownRules()).toHaveLength(3));

    // 予約のあるルールを先に選んでから、予約のないルールに絞る。
    fireEvent.click(screen.getByRole('button', { name: '選択' }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'こたつ探偵' }));
    await choose('予約で絞り込む', 'これからの予約なし');
    // 選んでいる間は、名前はリンクにならず、カードのどこを押しても選ぶ。
    await waitFor(() =>
      expect(screen.getAllByRole('checkbox').map((box) => box.getAttribute('aria-label'))).toEqual([
        '終わったアニメ',
      ]),
    );
    expect(shownRules()).toEqual([]);
    expect(screen.getByRole('button', { name: '選択した0件を無効にする' })).toHaveProperty(
      'disabled',
      true,
    );

    fireEvent.click(screen.getByRole('button', { name: '表示中の1件を選択' }));
    await act(async () =>
      fireEvent.click(screen.getByRole('button', { name: '選択した1件を無効にする' })),
    );

    await waitFor(async () =>
      expect(await enabledOf()).toEqual({
        こたつ探偵: true,
        縁側の午後: true,
        終わったアニメ: false,
      }),
    );
  });

  test('有効と無効の切り替えに失敗した通知は、やり直して成功したら閉じる', async () => {
    let failing = true;
    await renderRoute(
      Route,
      '/rules/',
      '/rules',
      createDemoEnvironment((root) => ({
        setRuleEnabled: (...args: unknown[]) => {
          if (failing) {
            throw new Error('failed');
          }

          return (root['setRuleEnabled'] as (...args: unknown[]) => unknown)(...args);
        },
      })),
    );
    const toggle = () => screen.getAllByRole('switch', { name: '有効' })[0]!;
    await screen.findAllByRole('switch', { name: '有効' });

    await act(async () => fireEvent.click(toggle()));
    expect(await screen.findByRole('alert')).toBeDefined();

    failing = false;
    await act(async () => fireEvent.click(toggle()));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
  });
});

// bulkFailure は、まとめての操作とスイッチが失敗したときの表示。
const bulkFailure = '切り替えられませんでした。時間をおいてやり直してください。';

// bulkActions は、まとめての操作の一覧。送る mutation、押すボタン、確認のダイアログの見出しとボタン、成功の表示を持つ。
const bulkActions = [
  {
    action: '無効',
    mutation: 'rulesSetManyEnabledMutation',
    button: '選択した1件を無効にする',
    dialog: null,
    confirm: null,
    success: '1件のルールを無効にしました',
  },
  {
    action: '有効',
    mutation: 'rulesSetManyEnabledMutation',
    button: '選択した1件を有効にする',
    dialog: null,
    confirm: null,
    success: '1件のルールを有効にしました',
  },
  {
    action: '削除',
    mutation: 'rulesDeleteManyMutation',
    button: '選択した1件を削除',
    dialog: 'ルールの削除',
    confirm: '削除',
    success: '1件のルールを削除しました',
  },
  {
    action: 'グループの移動',
    mutation: 'rulesSetManyGroupMutation',
    button: '選択した1件をグループへ移動',
    dialog: 'ルールをグループへ移動',
    confirm: '選択した1件をグループへ移動',
    success: '1件のルールを移しました',
  },
];

// operate は、選んだルールへのまとめての操作のボタンを押し、確認のダイアログがあれば、そこでも押す。
async function operate({ button, dialog, confirm }: (typeof bulkActions)[number]) {
  await act(async () => fireEvent.click(screen.getByRole('button', { name: button })));
  if (dialog !== null) {
    const opened = await screen.findByRole('dialog', { name: dialog });
    await act(async () => fireEvent.click(within(opened).getByRole('button', { name: confirm })));
  }
}

describe('まとめての操作の結果の表示', () => {
  test.each(bulkActions)(
    '「$action」が失敗した後、やり直して成功したら、失敗の表示を消す',
    async (target) => {
      const failing = new Set([target.mutation]);
      const { environment } = await setup(failing);
      await renderRoute(Route, '/rules/', '/rules', environment);
      await waitFor(() => expect(shownRules()).toHaveLength(3));
      fireEvent.click(screen.getByRole('button', { name: '選択' }));
      fireEvent.click(screen.getByRole('checkbox', { name: '終わったアニメ' }));

      await operate(target);
      expect(await screen.findByText(bulkFailure)).toBeDefined();

      failing.clear();
      await operate(target);
      expect(await screen.findByText(target.success)).toBeDefined();
      expect(screen.queryByText(bulkFailure)).toBeNull();
    },
  );

  test.each(bulkActions)(
    'まとめての操作が成功した後、「$action」が失敗したら、前の成功の表示を消す',
    async (target) => {
      const failing = new Set<string>();
      const { environment } = await setup(failing);
      await renderRoute(Route, '/rules/', '/rules', environment);
      await waitFor(() => expect(shownRules()).toHaveLength(3));
      fireEvent.click(screen.getByRole('button', { name: '選択' }));
      fireEvent.click(screen.getByRole('checkbox', { name: '終わったアニメ' }));
      await operate(bulkActions[0]!);
      expect(await screen.findByText(bulkActions[0]!.success)).toBeDefined();

      failing.add(target.mutation);
      fireEvent.click(screen.getByRole('button', { name: '選択' }));
      fireEvent.click(screen.getByRole('checkbox', { name: '縁側の午後' }));
      await operate(target);
      expect(await screen.findByText(bulkFailure)).toBeDefined();
      expect(screen.queryByText(bulkActions[0]!.success)).toBeNull();
    },
  );

  test('まとめての操作が成功した後、スイッチの切り替えが失敗したら、前の成功の表示を消す', async () => {
    const { environment } = await setup(new Set(['rulesEnableMutation']));
    await renderRoute(Route, '/rules/', '/rules', environment);
    await waitFor(() => expect(shownRules()).toHaveLength(3));
    fireEvent.click(screen.getByRole('button', { name: '選択' }));
    fireEvent.click(screen.getByRole('checkbox', { name: '終わったアニメ' }));
    await operate(bulkActions[0]!);
    expect(await screen.findByText(bulkActions[0]!.success)).toBeDefined();

    await act(async () => fireEvent.click(screen.getAllByRole('switch')[0]!));
    expect(await screen.findByText(bulkFailure)).toBeDefined();
    expect(screen.queryByText(bulkActions[0]!.success)).toBeNull();
  });
});

describe('止まったルールと終わったルール (#3276)', () => {
  // listed は、rule にルールの項目を上書きした一覧を出す。
  async function listed(rule: Record<string, unknown>) {
    const environment = createDemoEnvironment((root) => {
      const rules = root['rules'] as () => Record<string, unknown>[];

      return {
        rules: () => rules().map((r) => (r['name'] === 'こたつ探偵' ? { ...r, ...rule } : r)),
      };
    });
    await renderRoute(Route, '/rules/', '/rules', environment);
    await waitFor(() => expect(shownRules()).toContain('こたつ探偵'));
  }
  const activity = (
    state: 'STALLED' | 'ENDED',
    missedCount: number,
    recordingId: string | null,
  ) => ({
    state,
    intervalWeeks: 1,
    missedCount,
    expectedAt: null,
    lastRecorded: {
      service: null,
      name: 'こたつ探偵 #12',
      startAt: '2026-12-19T13:00:00Z',
      recordingId,
    },
  });

  test('止まったルールに、抜けた回数と、最後の録画へのリンクを出す', async () => {
    await listed({ activity: activity('STALLED', 2, 'Recording:1') });

    expect(screen.getByText('止まっています')).toBeDefined();
    expect(screen.getByText('条件に合う放送が2回続けて見つかりません。')).toBeDefined();
    expect(
      screen
        .getByRole('link', { name: /^最後の録画: 12\/19.*こたつ探偵 #12$/ })
        .getAttribute('href'),
    ).toBe('/recordings/Recording%3A1');
  });

  test('1 回だけ抜けたルールでは、回数を出さない', async () => {
    await listed({ activity: activity('STALLED', 1, 'Recording:1') });

    expect(screen.getByText('条件に合う次の放送が見つかりません。')).toBeDefined();
  });

  test('終わったルールは、止まったルールと見分けられる。録画を消していれば、リンクにしない', async () => {
    await listed({ activity: activity('ENDED', 0, null) });

    expect(screen.getByText('終わりました')).toBeDefined();
    expect(screen.queryByText('止まっています')).toBeNull();
    expect(screen.getByText(/^最後の録画: /)).toBeDefined();
    expect(screen.queryByRole('link', { name: /^最後の録画: / })).toBeNull();
  });

  test('無効にしたルールには、状態を出さない', async () => {
    await listed({ enabled: false, activity: activity('STALLED', 2, null) });

    expect(screen.queryByText('止まっています')).toBeNull();
  });
});
