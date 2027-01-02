import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { GraphQLError } from 'graphql';
import { useSyncExternalStore } from 'react';
import { Environment, Network, RecordSource, Store, type GraphQLResponse } from 'relay-runtime';
import { afterEach, describe, expect, onTestFinished, test, vi } from 'vitest';

import { documentText } from '../../demo/documents';
import { createRootValue } from '../../demo/data';
import { createEventHub } from '../../demo/events';
import { createExecutor } from '../../demo/executor';
import { createDemoEnvironment, createFailingEnvironment, renderRoute } from '../../test/route';
import { Route } from './$ruleId';

// ruleChanges は、ほかの端末でルールが変わった通知の代わり。bump を呼ぶと、画面が読み直す。
const ruleChanges = vi.hoisted(() => {
  let count = 0;
  const listeners = new Set<() => void>();

  return {
    bump: () => {
      count += 1;
      listeners.forEach((listener) => listener());
    },
    get: () => count,
    subscribe: (listener: () => void) => {
      listeners.add(listener);

      return () => listeners.delete(listener);
    },
  };
});

vi.mock('../../changes/DataChanges', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../changes/DataChanges')>()),
  useDataChanges: () => useSyncExternalStore(ruleChanges.subscribe, ruleChanges.get),
}));

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// rejectBadKeywords は、本物のサーバーと同じく、語が「(」の行を、送った行の中の位置と理由を付けて拒むプレビューを返す。
function rejectBadKeywords(args: { input: { conditions: { keywords: { text: string }[] } } }) {
  const invalidKeywords = args.input.conditions.keywords.flatMap(({ text }, index) =>
    text === '(' ? [{ list: 'keywords', index, reason: 'missing closing )' }] : [],
  );
  if (invalidKeywords.length > 0) {
    throw new GraphQLError('invalid conditions', {
      extensions: { code: 'BAD_USER_INPUT', invalidKeywords },
    });
  }

  return { edges: [], pageInfo: { hasNextPage: false, endCursor: null } };
}

describe('RulePage', () => {
  test('エラーの後に別のルールへ移ると、エラーの表示を消して読み直す (#1453)', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    // 1 つ目は読み込みに失敗する。2 つ目は、応答を返さず読み込み中のままにする。
    const { environment, requested } = createFailingEnvironment('Rule:1');
    const { router } = await renderRoute(Route, '/rules/$ruleId', '/rules/Rule:1', environment);
    expect(
      await screen.findByText('読み込めませんでした。時間をおいてやり直してください。'),
    ).toBeTruthy();

    await act(() => router.navigate({ to: '/rules/$ruleId', params: { ruleId: 'Rule:2' } }));

    expect(screen.queryByText('読み込めませんでした。時間をおいてやり直してください。')).toBeNull();
    expect(requested.some((variables) => variables.includes('Rule:2'))).toBe(true);
  });

  test('ファイル名のテンプレートが誤っていれば保存させず、直せば保存できる', async () => {
    Object.defineProperty(document, 'fonts', {
      configurable: true,
      value: { addEventListener: () => undefined, removeEventListener: () => undefined },
    });
    onTestFinished(() => {
      Reflect.deleteProperty(document, 'fonts');
    });
    let id = '';
    const environment = createDemoEnvironment((root) => {
      id = (root['rules'] as () => { id: string }[])()[0]!.id;

      return {
        previewFileName: ({ template }: { template: string }) =>
          template === '{{'
            ? { fileName: null, error: '1: unclosed action' }
            : { fileName: 'x.m2ts', error: null },
      };
    });
    await renderRoute(Route, '/rules/$ruleId', `/rules/${id}`, environment);
    const template = await screen.findByRole('textbox', { name: 'ファイル名のテンプレート' });
    const save = () => screen.getByRole<HTMLButtonElement>('button', { name: '保存' });
    expect(save().disabled).toBe(false);

    fireEvent.change(template, { target: { value: '{{' } });
    await waitFor(() => expect(save().disabled).toBe(true));

    fireEvent.change(template, { target: { value: '{{.Name}}' } });
    expect(save().disabled).toBe(false);
  });

  test('誤ったキーワードの行の下に理由を出し、修正したら消す', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const environment = createDemoEnvironment({ previewRule: rejectBadKeywords });
    await renderRoute(Route, '/rules/$ruleId', '/rules/new', environment);
    const add = (await screen.findAllByRole('button', { name: 'キーワードを追加' }))[0]!;
    const row = (index: number) =>
      screen.getByRole('textbox', { name: `含めるキーワード（${index}行目）` });
    while (screen.queryByRole('textbox', { name: '含めるキーワード（3行目）' }) === null) {
      fireEvent.click(add);
    }
    fireEvent.change(row(1), { target: { value: 'こたつ' } });

    // 空の 2 行目は送らないので、tenban の 2 番目の行は、画面の 3 行目にあたる。
    fireEvent.change(row(3), { target: { value: '(' } });
    expect(await screen.findByText('missing closing )')).toBeTruthy();
    expect([1, 2, 3].filter((i) => row(i).getAttribute('aria-invalid') === 'true')).toEqual([3]);
    // 待っても通らないので、時間をおくよう促さない。
    expect(
      screen.getByText('プレビューを取得できませんでした。条件を確認してください。'),
    ).toBeTruthy();

    fireEvent.change(row(3), { target: { value: 'みかん' } });
    expect(screen.queryByText(/この行のキーワードが正しくありません/)).toBeNull();
  });

  test('その場で新しいグループを作って選び、保存するとルールがそのグループに入る (#1493)', async () => {
    // jsdom には document.fonts がなく、メモの入力 (Textarea の autosize) が読むので、何もしないものを置く。
    Object.defineProperty(document, 'fonts', {
      configurable: true,
      value: { addEventListener: () => undefined, removeEventListener: () => undefined },
    });
    onTestFinished(() => {
      Reflect.deleteProperty(document, 'fonts');
    });
    const executor = createExecutor(createRootValue(createEventHub(), Date.now()));
    const rulesOf = async () =>
      (
        (await executor.execute('{ rules { id name group { name } } }', {})).data as {
          rules: { id: string; name: string; group: { name: string } | null }[];
        }
      ).rules;
    const target = (await rulesOf()).find((rule) => rule.name === 'こたつ探偵')!;
    const environment = new Environment({
      network: Network.create(
        async (request, variables) =>
          (await executor.execute(documentText(request), variables)) as GraphQLResponse,
      ),
      store: new Store(new RecordSource()),
    });
    await renderRoute(Route, '/rules/$ruleId', `/rules/${target.id}`, environment);

    const chooseGroup = async (name: string) => {
      fireEvent.click(await screen.findByRole('combobox', { name: 'グループ' }));
      await act(async () => fireEvent.click(await screen.findByRole('option', { name })));
    };
    await chooseGroup('新しいグループ…');
    fireEvent.change(screen.getByRole('textbox', { name: '新しいグループの名前' }), {
      target: { value: '深夜アニメ' },
    });
    // グループを作る前に保存すると、選んだように見えても、元のグループのまま保存される。
    const save = screen.getByRole<HTMLButtonElement>('button', { name: '保存' });
    expect(save.disabled).toBe(true);
    // 作るのをやめて別のグループを選び直せば、保存できる。
    await chooseGroup('その他（グループなし）');
    expect(save.disabled).toBe(false);
    await chooseGroup('新しいグループ…');
    fireEvent.change(screen.getByRole('textbox', { name: '新しいグループの名前' }), {
      target: { value: '深夜アニメ' },
    });
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'グループを作成' })));
    await waitFor(() =>
      expect(screen.getByRole('combobox', { name: 'グループ' })).toHaveProperty(
        'value',
        '深夜アニメ',
      ),
    );
    expect(save.disabled).toBe(false);
    // グループは作った時点で保存し、ルールは保存するまで変えない。
    expect((await rulesOf()).find((rule) => rule.id === target.id)?.group).toBeNull();

    await act(async () => fireEvent.click(screen.getByRole('button', { name: '保存' })));

    await waitFor(async () =>
      expect((await rulesOf()).find((rule) => rule.id === target.id)?.group).toEqual({
        name: '深夜アニメ',
      }),
    );
  });

  // editRule は、ルールの編集の画面を開く。tenban と同じく、0 の小数秒を書かない日時を返す。release を呼ぶまで、保存の応答を返さない。
  const editRule = async () => {
    Object.defineProperty(document, 'fonts', {
      configurable: true,
      value: { addEventListener: () => undefined, removeEventListener: () => undefined },
    });
    onTestFinished(() => {
      Reflect.deleteProperty(document, 'fonts');
    });
    const executor = createExecutor(createRootValue(createEventHub(), Date.now()));
    const { rules } = (await executor.execute('{ rules { id name } }', {})).data as {
      rules: { id: string; name: string }[];
    };
    const target = rules.find((rule) => rule.name === 'こたつ探偵')!;
    let release = () => {};
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const environment = new Environment({
      network: Network.create(async (request, variables) => {
        const response = await executor.execute(documentText(request), variables);
        if (request.name === 'RuleEditorUpdateMutation') {
          await gate;
        }

        return JSON.parse(
          JSON.stringify(response).replaceAll(/(T\d\d:\d\d:\d\d)\.000Z/g, '$1Z'),
        ) as GraphQLResponse;
      }),
      store: new Store(new RecordSource()),
    });
    const { router } = await renderRoute(
      Route,
      '/rules/$ruleId',
      `/rules/${target.id}`,
      environment,
    );
    await screen.findByLabelText('有効期間の開始');

    // deleteRule は、ほかの端末でルールを消す。画面が読み直すのは、ruleChanges.bump を呼んだとき。
    const deleteRule = async () => {
      const { errors } = await executor.execute(
        'mutation ($ids: [ID!]!) { deleteRules(ids: $ids) { __typename } }',
        { ids: [target.id] },
      );
      expect(errors).toBeUndefined();
    };
    const ruleNames = async () =>
      (
        (await executor.execute('{ rules { name } }', {})).data as { rules: { name: string }[] }
      ).rules.map((rule) => rule.name);

    return { router, release, deleteRule, ruleNames, id: target.id };
  };
  const saved = /^保存しました/;
  const outdated = /編集を始めた後に変更されました/;

  test.each([
    {
      name: '有効期間を変える',
      edit: () =>
        fireEvent.change(screen.getByLabelText('有効期間の開始'), {
          target: { value: '2027-01-10' },
        }),
    },
    {
      name: '照合する項目を、画面に並ぶ順と違う順に選ぶ',
      edit: () => {
        const field = (value: string) =>
          document.querySelector<HTMLInputElement>(`input[type=checkbox][value=${value}]`)!;
        for (const value of ['DESCRIPTION', 'EXTENDED']) {
          if (field(value).checked) {
            fireEvent.click(field(value));
          }
        }
        fireEvent.click(field('EXTENDED'));
        fireEvent.click(field('DESCRIPTION'));
      },
    },
  ])('$name と、保存した後に「変更されました」を出さず、確認なしに移れる', async ({ edit }) => {
    const { router, release } = await editRule();
    edit();
    release();
    await act(async () => fireEvent.click(screen.getByRole('button', { name: '保存' })));

    expect(await screen.findByText(saved)).toBeTruthy();
    expect(screen.queryByText(outdated)).toBeNull();
    await act(() => router.navigate({ to: '/' }));
    expect(router.state.location.pathname).toBe('/');
  });

  test('保存の応答を待つ間に続けた入力は残し、保存したとも、ほかで変更されたとも伝えない', async () => {
    const { release } = await editRule();
    const name = screen.getByRole<HTMLInputElement>('textbox', { name: 'タイトル' });
    fireEvent.change(name, { target: { value: 'こたつ探偵2' } });
    fireEvent.click(screen.getByRole('button', { name: '保存' }));
    fireEvent.change(name, { target: { value: 'こたつ探偵23' } });
    const save = document.querySelector('button[type=submit]')!;
    expect(save.hasAttribute('data-loading')).toBe(true);
    release();
    await waitFor(() => expect(save.hasAttribute('data-loading')).toBe(false));

    expect(name.value).toBe('こたつ探偵23');
    expect(screen.queryByText(saved)).toBeNull();
    expect(screen.queryByText(outdated)).toBeNull();
  });

  test('編集を始めた後にルールが消えても、入力を残し、新しいルールとして保存できる (#3298)', async () => {
    const { router, deleteRule, ruleNames, id } = await editRule();
    const name = screen.getByRole<HTMLInputElement>('textbox', { name: 'タイトル' });
    fireEvent.change(name, { target: { value: 'こたつ探偵（書きかけ）' } });
    await deleteRule();
    await act(async () => ruleChanges.bump());

    expect(await screen.findByText(/このルールは削除されました/)).toBeTruthy();
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'タイトル' }).value).toBe(
      'こたつ探偵（書きかけ）',
    );
    expect(screen.queryByText('ルールが見つかりませんでした')).toBeNull();
    const before = await ruleNames();
    await act(async () =>
      fireEvent.click(screen.getByRole('button', { name: '新しいルールとして保存' })),
    );

    await waitFor(async () =>
      expect(await ruleNames()).toEqual([...before, 'こたつ探偵（書きかけ）']),
    );
    // 作ったルールの編集に移る。確認は出さない。
    await waitFor(() => expect(router.state.location.pathname).not.toContain(id));
    expect(await screen.findByRole('button', { name: '保存' })).toBeTruthy();
    expect(screen.queryByText(/このルールは削除されました/)).toBeNull();
  });

  test('開く前に消えていたルールは、前に読んだ内容が残っていても、見つからないことだけを出す (#3298)', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { router, deleteRule, id } = await editRule();
    await act(() => router.navigate({ to: '/' }));
    await deleteRule();
    await act(() => router.navigate({ to: '/rules/$ruleId', params: { ruleId: id } }));

    expect(await screen.findByText('ルールが見つかりませんでした')).toBeTruthy();
    expect(screen.queryByText(/このルールは削除されました/)).toBeNull();
  });

  test('保存した後にルールが消えたら、保存したことを出したままにしない (#3298)', async () => {
    const { release, deleteRule } = await editRule();
    fireEvent.change(screen.getByLabelText('有効期間の開始'), { target: { value: '2027-01-10' } });
    release();
    await act(async () => fireEvent.click(screen.getByRole('button', { name: '保存' })));
    expect(await screen.findByText(saved)).toBeTruthy();
    await deleteRule();
    await act(async () => ruleChanges.bump());

    expect(await screen.findByText(/このルールは削除されました/)).toBeTruthy();
    expect(screen.queryByText(saved)).toBeNull();
  });
});

describe('止まったルールの候補 (#3276)', () => {
  // open は、放送のない時間帯だけを録る「こたつ探偵」の編集画面を、state のルールとして開く。
  // rulePatch でルールを、previewRule でプレビューの応答を変える。
  async function open(
    state: 'STALLED' | 'ENDED',
    rulePatch: Record<string, unknown> = {},
    overrides: Record<string, unknown> = {},
  ) {
    const environment = createDemoEnvironment((root) => {
      const node = root['node'] as (args: { id: string }) => Record<string, unknown>;

      return {
        ...overrides,
        node: (args: { id: string }) => {
          const rule = node(args);

          return {
            ...rule,
            conditions: {
              ...(rule['conditions'] as object),
              timeRanges: [
                { weekdays: [0, 1, 2, 3, 4, 5, 6], startMinute: 300, durationMinutes: 1 },
              ],
            },
            activity: {
              state,
              intervalWeeks: 1,
              missedCount: 2,
              expectedAt: null,
              lastRecorded: {
                service: null,
                name: 'こたつ探偵 #12',
                ruleKeyword: 'こたつ探偵',
                startAt: '2026-12-19T13:00:00Z',
                recordingId: null,
              },
            },
            ...rulePatch,
          };
        },
      };
    });
    await renderRoute(Route, '/rules/$ruleId', '/rules/Rule:1', environment);
  }

  test('候補を選ぶと、その条件だけを入力に反映し、プレビューに一致する番組を出す', async () => {
    await open('STALLED');

    const apply = await screen.findByRole('button', {
      name: '曜日と時間帯を外す: 条件に反映',
    });
    expect(screen.queryByTestId('rule-preview')).toBeNull();
    // キーワードは最後の録画の作品名と同じなので、作品名で探す候補は出さない。
    expect(screen.getAllByRole('button', { name: /: 条件に反映$/ })).toHaveLength(1);

    fireEvent.click(apply);

    await waitFor(() =>
      expect(screen.getByTestId('rule-preview').textContent).toContain('こたつ探偵'),
    );
    // ルールの名前とキーワードは、どちらも「こたつ探偵」のまま変わらない。
    expect(screen.getAllByDisplayValue('こたつ探偵')).toHaveLength(2);
  });

  test('終わったルールには、候補を出さない', async () => {
    await open('ENDED');

    await screen.findByRole('button', { name: '保存' });
    expect(screen.queryByRole('button', { name: /: 条件に反映$/ })).toBeNull();
  });

  test('無効にしたルールには、候補を出さない', async () => {
    await open('STALLED', { enabled: false });

    await screen.findByRole('button', { name: '保存' });
    expect(screen.queryByRole('button', { name: /: 条件に反映$/ })).toBeNull();
  });

  test('どの候補にも一致する番組がなければ、そのことを示す', async () => {
    await open(
      'STALLED',
      {},
      {
        previewRule: () => ({
          edges: [],
          pageInfo: { hasNextPage: false, endCursor: null },
          warnings: [],
        }),
      },
    );

    expect(
      await screen.findByText('条件をゆるめても、一致する番組は見つかりません。'),
    ).toBeTruthy();
  });

  test('候補を探せなければ、エラーを示す', async () => {
    await open(
      'STALLED',
      {},
      {
        previewRule: () => {
          throw new Error('failed');
        },
      },
    );

    expect(await screen.findByText(/^条件を変えて一致する番組を探せませんでした。/)).toBeTruthy();
  });
});
