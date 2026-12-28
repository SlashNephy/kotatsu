import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { GraphQLError } from 'graphql';
import { afterEach, describe, expect, test, vi } from 'vitest';

import type { DemoRoot } from '../../../demo';
import { createDemoEnvironment, createFailingEnvironment, renderRoute } from '../../../test/route';
import { Route } from './$serviceId';

// プレイヤーは映像を再生するので、渡された番組の名前と、番組が終わったときの読み直しだけを出すものに替える。
vi.mock('../../../yunomi/LivePlayer', () => ({
  LivePlayer: ({
    source,
  }: {
    source: {
      data: { guide: readonly { programs: readonly { name: string }[] }[] };
      onProgramEnd: () => void;
    };
  }) => (
    <button type="button" onClick={source.onProgramEnd}>
      {source.data.guide[0]?.programs[0]?.name ?? '番組なし'}
    </button>
  ),
}));

afterEach(() => {
  cleanup();
  for (const name of ['fullscreenElement', 'exitFullscreen']) {
    Reflect.deleteProperty(document, name);
  }
  vi.restoreAllMocks();
  vi.useRealTimers();
});

// serviceId は、デモの最初のサービス。
async function openLive(answers: (GraphQLError | string)[]) {
  let calls = 0;
  let serviceId = '';
  const environment = createDemoEnvironment((root: DemoRoot) => {
    serviceId = (root.services as () => { id: string }[])()[0]!.id;
    const guide = root.guide as (args: unknown) => { programs: object[] }[];

    return {
      // 番組を読むたびに、answers の順に、番組の名前を変えて返すか、失敗させる。
      guide: (args: unknown) => {
        const answer = answers[Math.min(calls, answers.length - 1)]!;
        calls++;
        if (answer instanceof GraphQLError) {
          throw answer;
        }
        const [row] = guide(args);

        return [{ ...row, programs: [{ ...row!.programs[0], name: answer }] }];
      },
    };
  });
  await renderRoute(
    Route,
    '/play/live/$serviceId',
    `/play/live/${encodeURIComponent(serviceId)}`,
    environment,
  );

  return { calls: () => calls };
}

function graphQLError(code: string) {
  return new GraphQLError('failed', { extensions: { code } });
}

describe('LiveServicePage', () => {
  test('全画面のまま局を読めなければ、エラーと、全画面を終えるボタンを出す', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    let fullscreen: Element | null = document.body;
    const setFullscreen = (element: Element | null) => {
      fullscreen = element;
      document.dispatchEvent(new Event('fullscreenchange'));
    };
    Object.defineProperty(document, 'fullscreenElement', {
      configurable: true,
      get: () => fullscreen,
    });
    Object.defineProperty(document, 'exitFullscreen', {
      configurable: true,
      value: () => Promise.resolve(setFullscreen(null)),
    });
    const { environment } = createFailingEnvironment('Service:1');
    await renderRoute(Route, '/play/live/$serviceId', '/play/live/Service:1', environment);

    // 全画面の間は、data-fullscreen を付けた要素の中だけが見える。
    const error = await screen.findByText('読み込めませんでした。時間をおいてやり直してください。');
    expect(error.closest('[data-fullscreen]')).not.toBeNull();
    await act(async () => screen.getByRole('button', { name: '全画面を終える' }).click());
    expect(error.closest('[data-fullscreen]')).toBeNull();
    expect(screen.queryByRole('button', { name: '全画面を終える' })).toBeNull();
  });

  test('エラーの後に別のサービスへ移ると、エラーの表示を消して読み直す (#1453)', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    // 1 つ目は読み込みに失敗する。2 つ目は、応答を返さず読み込み中のままにする。
    const { environment, requested } = createFailingEnvironment('Service:1');
    const { router } = await renderRoute(
      Route,
      '/play/live/$serviceId',
      '/play/live/Service:1',
      environment,
    );
    expect(
      await screen.findByText('読み込めませんでした。時間をおいてやり直してください。'),
    ).toBeTruthy();

    await act(() =>
      router.navigate({ to: '/play/live/$serviceId', params: { serviceId: 'Service:2' } }),
    );

    expect(screen.queryByText('読み込めませんでした。時間をおいてやり直してください。')).toBeNull();
    expect(requested.some((variables) => variables.includes('Service:2'))).toBe(true);
  });

  test('番組の読み直しに失敗しても、プレイヤーを残し、読めたら番組を更新する (#2814)', async () => {
    const random = vi.spyOn(Math, 'random').mockReturnValue(0);
    const { calls } = await openLive(['前の番組', graphQLError('INTERNAL'), '次の番組']);
    const player = await screen.findByRole('button', { name: '前の番組' });

    fireEvent.click(player);
    await waitFor(() => expect(calls()).toBe(2));
    await act(async () => undefined);
    // 待っている間に呼ばれても、重ねて読まない。
    fireEvent.click(player);

    expect(screen.getByRole('button', { name: '前の番組' })).toBe(player);
    expect(calls()).toBe(2);
    await waitFor(() => expect(screen.getByRole('button', { name: '次の番組' })).toBe(player), {
      timeout: 5000,
    });
    // 裏で読んだ番組を使い、画面の側では読み直さない。
    expect(calls()).toBe(3);
    random.mockRestore();
  });

  test('読み直しても通らない失敗なら、読み直しを続けずに理由を示す', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    await openLive(['前の番組', graphQLError('NOT_FOUND')]);

    fireEvent.click(await screen.findByRole('button', { name: '前の番組' }));

    expect(await screen.findByText('放送局が見つかりませんでした')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '前の番組' })).toBeNull();
  });

  test('画面のバージョンが古くて読み直せなければ、プレイヤーを残し、読み直しをやめる (#2864)', async () => {
    const random = vi.spyOn(Math, 'random').mockReturnValue(0);
    const { calls } = await openLive(['前の番組', graphQLError('CLIENT_OUTDATED'), '次の番組']);
    const player = await screen.findByRole('button', { name: '前の番組' });

    fireEvent.click(player);
    await waitFor(() => expect(calls()).toBe(2));
    // ほかの失敗なら、1.3 秒で読み直す。
    await act(() => new Promise((resolve) => setTimeout(resolve, 2000)));
    fireEvent.click(player);

    expect(screen.getByRole('button', { name: '前の番組' })).toBe(player);
    expect(calls()).toBe(2);
    random.mockRestore();
  });

  test('最初の読み込みに失敗したら、再試行で読み直せる', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    await openLive([graphQLError('INTERNAL'), '今の番組']);

    fireEvent.click(await screen.findByRole('button', { name: '再試行' }));

    expect(await screen.findByRole('button', { name: '今の番組' })).toBeTruthy();
  });
});
