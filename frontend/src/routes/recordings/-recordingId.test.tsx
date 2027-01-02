import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Environment, Network, RecordSource, Store, type GraphQLResponse } from 'relay-runtime';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createRootValue } from '../../demo/data';
import { createEventHub } from '../../demo/events';
import { documentText } from '../../demo/documents';
import { createExecutor } from '../../demo/executor';
import type { DemoRoot } from '../../demo';
import { nodeWith, withAlternatives } from '../../storybook/conditions';
import { createDemoEnvironment, createTestEnvironment, renderRoute } from '../../test/route';
import { Route } from './$recordingId';

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

// completedRecording は、時刻 now のデモで、録画を終えた録画の ID を返す。
async function completedRecording(now: number): Promise<string> {
  const result = await createExecutor(createRootValue(createEventHub(), now)).execute(
    `query { recordings(first: 100) { edges { node { id state } } } }`,
    {},
  );
  const edges = (
    result.data as { recordings: { edges: { node: { id: string; state: string } }[] } }
  ).recordings.edges;

  return edges.find((edge) => edge.node.state === 'COMPLETED')!.node.id;
}

describe('RecordingPage', () => {
  test('エラーの後に別の録画へ移ると、エラーの表示を消して読み直す (#1422)', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    // 1 つ目の録画は見つからない。2 つ目の録画は、応答を返さず読み込み中のままにする。
    const requested: unknown[] = [];
    const environment = createTestEnvironment((_, variables) => {
      requested.push(variables.id);

      return variables.id === 'Recording:1'
        ? { data: { viewer: { role: 'ADMIN' }, tags: [], node: null } }
        : undefined;
    });
    const { router } = await renderRoute(
      Route,
      '/recordings/$recordingId',
      '/recordings/Recording:1',
      environment,
    );
    expect(await screen.findByText('録画が見つかりませんでした')).toBeTruthy();

    await act(() =>
      router.navigate({ to: '/recordings/$recordingId', params: { recordingId: 'Recording:2' } }),
    );

    expect(screen.queryByText('録画が見つかりませんでした')).toBeNull();
    expect(requested).toContain('Recording:2');
  });

  test('CM の解析を頼むと、待っている、解析している、終えたを、読み直して出す (#1571)', async () => {
    // デモは、頼んでから 3 秒待ち、15 秒で解析し終える。デモの映像は CM を含まないので、区間は見つからない。
    const now = Date.now();
    const recordingId = await completedRecording(now);
    await renderRoute(
      Route,
      '/recordings/$recordingId',
      `/recordings/${recordingId}`,
      createDemoEnvironment({}, { now }),
    );
    expect(await screen.findByText('まだ解析していません')).toBeTruthy();
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });

    // 「CMの区間」のカードの三点のメニューから頼む。
    fireEvent.click(screen.getByRole('button', { name: 'CMの区間のほかの操作' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'CMの区間を解析する' }));
    await act(() => vi.advanceTimersByTimeAsync(0));
    expect(screen.getByText('解析を待っています')).toBeTruthy();

    // 終わったことは、変更の通知が届かなくても、読み直して出す。
    await act(() => vi.advanceTimersByTimeAsync(5_000));
    expect(screen.getByText('解析しています')).toBeTruthy();
    expect(screen.getByRole('progressbar', { name: '解析しています' })).toBeTruthy();

    await act(() => vi.advanceTimersByTimeAsync(15_000));
    expect(screen.getByText('CMは見つかりませんでした')).toBeTruthy();
    expect(screen.queryByText('解析しています')).toBeNull();
  });

  test('延長の上限で止めた録画では、途切れた区間がなくても、止めた時刻と理由を出す (#3397)', async () => {
    const now = Date.now();
    const recordingId = await completedRecording(now);
    await renderRoute(
      Route,
      '/recordings/$recordingId',
      `/recordings/${recordingId}`,
      createDemoEnvironment(
        nodeWith(recordingId, { state: 'PARTIAL', gaps: [], cutOffAt: '2026-12-01T16:00:00Z' }),
        { now },
      ),
    );

    expect(
      await screen.findByText(
        '番組の終わりが予定より3時間を超えて遅れたため、1:00に録画を止めました。その後の放送は録画していません',
      ),
    ).toBeTruthy();
    expect(screen.queryByText(/録画が途切れた区間があります/)).toBeNull();
  });

  test.each([
    { state: 'FAILED', shown: true },
    { state: 'PARTIAL', shown: true },
    { state: 'COMPLETED_WITH_ERRORS', shown: true },
    { state: 'STOPPED', shown: false },
    { state: 'COMPLETED', shown: false },
  ])(
    '録り直せる放送は、失敗したか欠けた録画にだけ出す: $state (#3275)',
    async ({ state, shown }) => {
      const now = Date.now();
      const recordingId = await completedRecording(now);
      const overrides = (root: DemoRoot) =>
        nodeWith(recordingId, {
          state,
          ...withAlternatives('灯台の地図 #2')(root),
        })(root);
      await renderRoute(
        Route,
        '/recordings/$recordingId',
        `/recordings/${recordingId}`,
        createDemoEnvironment(overrides, { now }),
      );

      expect(await screen.findByText('録画の品質')).toBeTruthy();
      if (shown) {
        expect(await screen.findByText('録り直せる放送')).toBeTruthy();
      } else {
        // 出すときは別のクエリの応答を待ってから出るので、その分を待ってから、ないことを確認する。
        await act(() => new Promise((resolve) => setTimeout(resolve, 100)));
        expect(screen.queryByText('録り直せる放送')).toBeNull();
      }
    },
  );

  test('タグの保存の応答を待つ間に足したタグは、応答が届いても残す', async () => {
    const now = Date.now();
    const recordingId = await completedRecording(now);
    const executor = createExecutor(createRootValue(createEventHub(), now));
    let release = () => {};
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const environment = new Environment({
      network: Network.create(async (request, variables) => {
        const response = await executor.execute(documentText(request), variables);
        if (request.name === 'RecordingIdTagsMutation') {
          await gate;
        }

        return response as GraphQLResponse;
      }),
      store: new Store(new RecordSource()),
    });
    await renderRoute(Route, '/recordings/$recordingId', `/recordings/${recordingId}`, environment);
    const input = await screen.findByRole('combobox', { name: 'タグ' });
    const save = screen.getByRole<HTMLButtonElement>('button', { name: '保存' });
    const user = userEvent.setup();
    const add = async (tag: string) => {
      await user.click(input);
      await user.keyboard(`${tag}{Enter}`);
    };

    await add('送ったタグ');
    await user.click(save);
    await add('続けて足したタグ');
    await act(async () => {
      release();
      await gate;
    });
    await waitFor(() => expect(save.dataset['loading']).toBeUndefined());

    expect(screen.getByText('送ったタグ')).toBeTruthy();
    expect(screen.getByText('続けて足したタグ')).toBeTruthy();
    expect(save.disabled).toBe(false);

    // 続きを保存すると、サーバーのタグと同じになる。
    await user.click(save);
    await waitFor(() => expect(save.disabled).toBe(true));
    expect(screen.getByText('続けて足したタグ')).toBeTruthy();
  });
});

// actionError は、録画の操作が失敗したときの表示。
const actionError = '操作できませんでした。時間をおいてやり直してください。';

// requests は、録画の詳細から頼むジョブの一覧。送る mutation、メニューから選ぶかどうか、押すボタン、受け付けたときの表示を持つ。
const requests = [
  {
    mutation: 'RecordingIdDetectCmMutation',
    menu: 'CMの区間のほかの操作',
    button: 'CMの区間を解析する',
    accepted: '解析を待っています',
  },
  {
    mutation: 'RecordingIdGenerateCaptionsMutation',
    menu: '自動生成の字幕のほかの操作',
    button: '自動字幕を生成する',
    accepted: /^字幕を生成するモデルが、サーバーに置かれていません/,
  },
  {
    mutation: 'RecordingIdRegenerateMutation',
    menu: '画像と解析の操作',
    button: 'サムネイルを再生成する',
    accepted: '作り直しを始めました。終わると画像が入れ替わります',
  },
  {
    mutation: 'RecordingIdReanalyzeMutation',
    menu: '画像と解析の操作',
    button: 'TSファイルを再解析する',
    accepted: '解析をやり直しています。終わるとドロップの集計と画像が入れ替わります',
  },
];

// renderFailing は、録画を終えた録画の詳細を開く。failing に名前を入れた操作は失敗させる。
async function renderFailing(failing: ReadonlySet<string>) {
  const now = Date.now();
  const recordingId = await completedRecording(now);
  const executor = createExecutor(createRootValue(createEventHub(), now));
  // 視聴済みの記録を消す操作も試せるよう、視聴済みにしておく。
  await executor.execute(
    'mutation ($id: ID!) { setRecordingWatched(id: $id, watched: true) { id } }',
    { id: recordingId },
  );
  const environment = new Environment({
    network: Network.create(async (request, variables) => {
      if (failing.has(request.name)) {
        throw new Error('network error');
      }

      return (await executor.execute(documentText(request), variables)) as GraphQLResponse;
    }),
    store: new Store(new RecordSource()),
  });
  await renderRoute(Route, '/recordings/$recordingId', `/recordings/${recordingId}`, environment);
}

// send は、requests の 1 つを、カードのメニューから頼む。
async function send({ menu, button }: { menu: string; button: string }) {
  fireEvent.click(await screen.findByRole('button', { name: menu }));
  const target = await screen.findByRole('menuitem', { name: button });
  await act(async () => fireEvent.click(target));
}

describe('録画の詳細の操作の結果の表示', () => {
  test.each(requests)(
    '「$button」が失敗した後、やり直して受け付けられたら、失敗の表示を消す',
    async (request) => {
      const failing = new Set([request.mutation]);
      await renderFailing(failing);
      await send(request);
      expect(await screen.findByText(actionError)).toBeTruthy();

      failing.clear();
      await send(request);
      expect(await screen.findByText(request.accepted)).toBeTruthy();
      expect(screen.queryByText(actionError)).toBeNull();
    },
  );

  test.each(requests)(
    '画像の作り直しを受け付けた後、「$button」が失敗したら、受け付けた表示を消す',
    async (request) => {
      const failing = new Set<string>();
      await renderFailing(failing);
      const regenerate = requests[2]!;
      await send(regenerate);
      expect(await screen.findByText(regenerate.accepted)).toBeTruthy();

      failing.add(request.mutation);
      await send(request);
      expect(await screen.findByText(actionError)).toBeTruthy();
      expect(screen.queryByText(regenerate.accepted)).toBeNull();
    },
  );

  // operations は、結果を受け付けた表示を出さない操作。失敗したときの表示と、操作の手順を持つ。
  const operations = [
    {
      action: '削除保護の切り替え',
      mutation: 'RecordingIdProtectMutation',
      failure: actionError,
      operate: async () => {
        fireEvent.click(screen.getByRole('switch', { name: /^削除保護/ }));
      },
    },
    {
      action: 'タグの保存',
      mutation: 'RecordingIdTagsMutation',
      failure: actionError,
      operate: async () => {
        await userEvent.type(screen.getByRole('combobox', { name: 'タグ' }), '冬{Enter}');
        fireEvent.click(screen.getByRole('button', { name: '保存' }));
      },
    },
    {
      action: '視聴済みの記録の削除',
      mutation: 'WatchedToggleMutation',
      failure: actionError,
      operate: async () => {
        fireEvent.click(screen.getByRole('button', { name: '視聴済み' }));
        const dialog = await screen.findByRole('dialog', { name: '視聴済みの記録の削除' });
        fireEvent.click(within(dialog).getByRole('button', { name: '削除' }));
      },
    },
    {
      action: '録画の削除',
      mutation: 'RecordingIdDeleteMutation',
      failure: '削除できませんでした。時間をおいてやり直してください。',
      operate: async () => {
        fireEvent.click(screen.getByRole('button', { name: '録画のほかの操作' }));
        fireEvent.click(await screen.findByRole('menuitem', { name: '削除' }));
        const dialog = await screen.findByRole('dialog', { name: '録画の削除' });
        fireEvent.click(within(dialog).getByRole('button', { name: '削除' }));
      },
    },
  ];

  test.each(operations)(
    '画像の作り直しを受け付けた後、「$action」が失敗したら、受け付けた表示を消す',
    async ({ mutation, failure, operate }) => {
      await renderFailing(new Set([mutation]));
      const regenerate = requests[2]!;
      await send(regenerate);
      expect(await screen.findByText(regenerate.accepted)).toBeTruthy();

      await operate();
      expect(await screen.findByText(failure)).toBeTruthy();
      expect(screen.queryByText(regenerate.accepted)).toBeNull();
    },
  );
});
