import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { Environment, Network, RecordSource, Store, type GraphQLResponse } from 'relay-runtime';
import { afterEach, describe, expect, onTestFinished, test, vi } from 'vitest';

import { documentText } from '../../demo/documents';
import { createRootValue } from '../../demo/data';
import { createEventHub } from '../../demo/events';
import { createExecutor } from '../../demo/executor';
import { createDemoEnvironment, createFailingEnvironment, renderRoute } from '../../test/route';
import { Route } from './$ruleId';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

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

    return { router, release };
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
});
