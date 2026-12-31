import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createDemoEnvironment, createFailingEnvironment, renderRoute } from '../../../test/route';
import { saveCaptionTrack } from '../../../yunomi/captionTrack';
import { Route } from './$recordingId';

// device は、テストごとに変える端末の能力。convert は、ブラウザの中で変換する経路を使えるか。
const device = vi.hoisted(() => ({ convert: false }));

// jsdom には MediaSource がないので、変換できる端末としても振る舞えるようにする。
vi.mock('../../../yunomi/capabilities', () => ({
  detectCapabilities: () => ({
    convert: device.convert,
    hls: false,
    hevc: false,
    hevcUhd: false,
    decode: false,
  }),
}));
// TsPlayer は jsdom で動かないので、放送の字幕を重ねるかどうか、映像に重ねるもの、操作バーだけを描く部品に置き換える。
vi.mock('../../../yunomi/TsPlayer', () => ({
  TsPlayer: ({
    captions,
    underlay,
    controls,
  }: {
    captions: boolean;
    underlay?: ReactNode;
    controls: ReactNode;
  }) => (
    <>
      {controls}
      <p>{captions ? '放送の字幕を重ねる' : '放送の字幕を重ねない'}</p>
      {underlay}
    </>
  ),
}));

afterEach(() => {
  vi.useRealTimers();
  device.convert = false;
  localStorage.clear();
  cleanup();
  vi.restoreAllMocks();
});

describe('recordings PlayPage', () => {
  test('エラーの後に別の録画へ移ると、エラーの表示を消して読み直す (#1453)', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    // 1 つ目は読み込みに失敗する。2 つ目は、応答を返さず読み込み中のままにする。
    const { environment, requested } = createFailingEnvironment('Recording:1');
    const { router } = await renderRoute(
      Route,
      '/play/recording/$recordingId',
      '/play/recording/Recording:1',
      environment,
    );
    expect(
      await screen.findByText('読み込めませんでした。時間をおいてやり直してください。'),
    ).toBeTruthy();

    await act(() =>
      router.navigate({
        to: '/play/recording/$recordingId',
        params: { recordingId: 'Recording:2' },
      }),
    );

    expect(screen.queryByText('読み込めませんでした。時間をおいてやり直してください。')).toBeNull();
    expect(requested.some((variables) => variables.includes('Recording:2'))).toBe(true);
  });

  test('右の枠に番組表の見出しを出し、先頭で開く', async () => {
    // 録画の ID は、デモで録画済みの最初のもの。
    let recordingId = '';
    const environment = createDemoEnvironment((root) => {
      const edges = (
        root.recordings as (args: { first: number }) => { edges: { node: { id: string } }[] }
      )({
        first: 1,
      }).edges;
      recordingId = edges[0]!.node.id;

      return {};
    });
    await renderRoute(
      Route,
      '/play/recording/$recordingId',
      `/play/recording/${encodeURIComponent(recordingId)}`,
      environment,
    );

    await screen.findByRole('radiogroup', { name: '右側に出す一覧' });
    const guide = await screen.findByRole('radio', { name: '番組表' });

    expect((guide as HTMLInputElement).checked).toBe(true);
  });

  test.each([
    { name: '録ってある次のエピソードがあれば、その再生へ移る', hasNext: true },
    { name: '次のエピソードを録っていなければ、移らない', hasNext: false },
  ])('Shift+n で、$name (#3273)', async ({ hasNext }) => {
    const ids: string[] = [];
    const environment = createDemoEnvironment((root) => {
      const { recordings, node } = root as {
        recordings: (args: { first: number }) => { edges: { node: { id: string } }[] };
        node: (args: { id: string }) => Record<string, unknown> | null;
      };
      ids.push(...recordings({ first: 2 }).edges.map((edge) => edge.node.id));

      return {
        node: (args: { id: string }) => {
          const found = node(args);

          return args.id === ids[0]
            ? { ...found, nextRecordedEpisode: hasNext ? node({ id: ids[1]! }) : null }
            : found;
        },
      };
    });
    const { router } = await renderRoute(
      Route,
      '/play/recording/$recordingId',
      `/play/recording/${encodeURIComponent(ids[0]!)}`,
      environment,
    );
    await screen.findByRole('radiogroup', { name: '右側に出す一覧' });

    const navigate = vi.spyOn(router, 'navigate');

    fireEvent.keyDown(window, { key: 'N', shiftKey: true });

    // 移らないことは、移る前の画面を見ても区別できないので、移る処理を呼んだ回数で確認する。
    expect(navigate).toHaveBeenCalledTimes(hasNext ? 1 : 0);
    await waitFor(() =>
      expect(decodeURIComponent(router.state.location.pathname)).toBe(
        `/play/recording/${ids[hasNext ? 1 : 0]}`,
      ),
    );
  });

  // スリープタイマーは、開くたびに切った状態から始める。次のエピソードへ続けて見るときだけ、残りの時間を引き継ぐ (設計書 7.5)。
  test('次のエピソードへ移ると、スリープタイマーを引き継ぐ。履歴で開き直したときは、切った状態から始める (#3273)', async () => {
    device.convert = true;
    const ids: string[] = [];
    const environment = createDemoEnvironment((root) => {
      const { recordings, node } = root as {
        recordings: (args: { first: number }) => { edges: { node: { id: string } }[] };
        node: (args: { id: string }) => Record<string, unknown> | null;
      };
      ids.push(...recordings({ first: 2 }).edges.map((edge) => edge.node.id));

      return {
        node: (args: { id: string }) => ({
          ...node(args),
          videoFormat: 'HD',
          nextRecordedEpisode: args.id === ids[0] ? node({ id: ids[1]! }) : null,
        }),
      };
    });
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { router } = await renderRoute(
      Route,
      '/play/recording/$recordingId',
      `/play/recording/${encodeURIComponent(ids[0]!)}`,
      environment,
    );
    const path = () => decodeURIComponent(router.state.location.pathname);
    const openSleepTimer = async () => {
      fireEvent.click(await screen.findByRole('button', { name: '設定' }));

      return screen.findByRole<HTMLInputElement>('combobox', { name: 'スリープタイマー' });
    };
    fireEvent.click(await openSleepTimer());
    fireEvent.click(await screen.findByRole('option', { name: '30 分後に止める' }));
    await act(() => vi.advanceTimersByTimeAsync(10 * 60_000));

    fireEvent.keyDown(window, { key: 'N', shiftKey: true });
    await waitFor(() => expect(path()).toBe(`/play/recording/${ids[1]}`));
    expect((await openSleepTimer()).value).toBe('30 分後に止める');
    expect(screen.getByText('あと 20 分で止めます')).toBeTruthy();

    act(() => router.history.back());
    await waitFor(() => expect(path()).toBe(`/play/recording/${ids[0]}`));
    expect((await openSleepTimer()).value).toBe('切る');

    act(() => router.history.forward());
    await waitFor(() => expect(path()).toBe(`/play/recording/${ids[1]}`));
    expect((await openSleepTimer()).value).toBe('切る');
  });

  // 自動生成の字幕がないまま放送の字幕も止めると、字幕が何も出なくなる (設計書 7.4、#3067)。
  test.each([
    {
      name: '自動生成した字幕がまだなければ、放送の字幕を重ねる',
      count: 0,
      want: '放送の字幕を重ねる',
    },
    {
      name: '自動生成した字幕があれば、放送の字幕を重ねない',
      count: 1,
      want: '放送の字幕を重ねない',
    },
  ])('字幕の種類が「自動生成」でも、$name', async ({ count, want }) => {
    device.convert = true;
    saveCaptionTrack(localStorage, 'auto');
    let recordingId = '';
    const environment = createDemoEnvironment((root) => {
      const { recordings, node } = root as {
        recordings: (args: { first: number }) => {
          edges: { node: { id: string; service: { videoFormat: string } } }[];
        };
        node: (args: { id: string }) => object;
      };
      // 4K の録画は別のプレイヤーで再生する。デモの録画の並びは時刻で変わり、先頭が 4K のこともあるので、除いて選ぶ。
      recordingId = recordings({ first: 25 }).edges.find(
        ({ node }) => node.service.videoFormat !== 'UHD',
      )!.node.id;

      return {
        node: (args: { id: string }) => ({
          ...node(args),
          autoCaptions: Array.from({ length: count }, () => ({
            from: '2026-11-11T00:00:00+09:00',
            to: '2026-11-11T00:00:05+09:00',
            text: '字幕',
          })),
          autoCaptionsStatus: {
            state: count === 0 ? 'RUNNING' : 'GENERATED',
            generatedAt: null,
            model: null,
            count,
            progress: null,
          },
        }),
      };
    });
    await renderRoute(
      Route,
      '/play/recording/$recordingId',
      `/play/recording/${encodeURIComponent(recordingId)}`,
      environment,
    );

    expect(await screen.findByText(want)).toBeTruthy();
  });

  // TS を消して MP4 だけが残った録画でも、アニメの画面などの「再生」はここへ移る (#3301)。
  test(
    'TS がなく、その他のファイルだけの録画では、録画の画面へ案内する',
    { timeout: 20000 },
    async () => {
      let recordingId = '';
      const environment = createDemoEnvironment((root) => {
        const { recordings, node } = root as {
          recordings: (args: { first: number }) => { edges: { node: { id: string } }[] };
          node: (args: { id: string }) => object;
        };
        recordingId = recordings({ first: 1 }).edges[0]!.node.id;

        return {
          node: (args: { id: string }) => ({
            ...node(args),
            recordedUntil: '2026-11-11T00:30:00+09:00',
            files: [{ kind: 'OTHER', size: 1000 }],
          }),
        };
      });
      await renderRoute(
        Route,
        '/play/recording/$recordingId',
        `/play/recording/${encodeURIComponent(recordingId)}`,
        environment,
      );

      const link = await screen.findByRole('link', { name: '録画の画面を開く' });
      expect(decodeURIComponent(link.getAttribute('href') ?? '')).toBe(
        `/recordings/${recordingId}`,
      );
    },
  );
});
