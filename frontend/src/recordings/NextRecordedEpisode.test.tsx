import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { commitLocalUpdate } from 'relay-runtime';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createTestEnvironment, renderWithRouter } from '../test/route';
import { NextRecordedEpisode } from './NextRecordedEpisode';

// watch は、テストごとに変える視聴の画面の様子。mini は、小さなプレイヤーで描いているか。
const watch = vi.hoisted(() => ({ mini: false }));

vi.mock('../yunomi/WatchHost', () => ({ useWatchMini: () => watch.mini }));

afterEach(() => {
  vi.useRealTimers();
  watch.mini = false;
  localStorage.clear();
  cleanup();
});

const recorded = {
  id: 'Recording:4',
  name: '霧笛の港 #4',
  startAt: '2026-11-15T12:00:00Z',
  thumbnailUrl: null,
  watched: false,
  service: { id: 'Service:1', name: 'こたつテレビ' },
};
const upcoming = {
  id: 'Program:5',
  name: '霧笛の港 #5',
  startAt: '2026-11-22T12:00:00Z',
  ruleKeyword: '霧笛の港',
  service: { id: 'Service:1', name: 'こたつテレビ', logoUrl: null },
};

// open は、次のエピソードの録画 next と、続きの放送 episodes のある録画を見終えたときの案内を描く。
async function open({
  next = null,
  episodes = [],
  role = 'MEMBER',
  failing = false,
  onMove = () => {},
}: {
  next?: object | null;
  episodes?: object[];
  role?: string;
  failing?: boolean;
  onMove?: (nextId: string) => void;
}) {
  const environment = createTestEnvironment((operation) =>
    operation.name === 'NextEpisodesReserveMutation'
      ? failing
        ? new Error('offline')
        : { data: { createProgramReservation: { id: 'Reservation:1' } } }
      : {
          data: {
            node: {
              __typename: 'Recording',
              id: 'Recording:3',
              nextRecordedEpisode: next,
              nextEpisodes: episodes,
            },
            viewer: { id: 'User:1', role },
          },
        },
  );

  const view = await renderWithRouter(
    <>
      <NextRecordedEpisode recordingId="Recording:3" onMove={onMove} />
      <p>読み込み済み</p>
    </>,
    environment,
  );

  return { ...view, environment };
}

describe('録画を見終えたときの、次のエピソードの案内 (#3273)', () => {
  test('録ってある次のエピソードがあれば、その再生へ移れる', async () => {
    const { router } = await open({ next: recorded, episodes: [upcoming] });

    expect(await screen.findByText(/霧笛の港/)).toBeTruthy();
    expect(screen.queryByText('視聴済み')).toBeNull();
    expect(screen.queryByRole('button', { name: /予約/ })).toBeNull();
    fireEvent.click(screen.getByRole('link', { name: '再生する' }));

    await waitFor(() =>
      expect(decodeURIComponent(router.state.location.pathname)).toBe(
        '/play/recording/Recording:4',
      ),
    );
  });

  test.each([
    { name: '「再生する」を押したら、移る先を渡す', modifier: {}, want: [['Recording:4']] },
    // 今のタブは移らないので、移った先に引き継ぐものを残さない。
    { name: '新しいタブで開いたら、渡さない', modifier: { ctrlKey: true }, want: [] },
  ])('$name', async ({ modifier, want }) => {
    const onMove = vi.fn();
    await open({ next: recorded, onMove });

    fireEvent.click(await screen.findByRole('link', { name: '再生する' }), modifier);

    expect(onMove.mock.calls).toEqual(want);
  });

  test('視聴済みのエピソードも出し、視聴済みであることを示す', async () => {
    await open({ next: { ...recorded, watched: true } });

    expect(await screen.findByText('視聴済み')).toBeTruthy();
    expect(screen.getByRole('link', { name: '再生する' })).toBeTruthy();
  });

  test('「閉じる」で、案内を消す', async () => {
    await open({ next: recorded });

    fireEvent.click(await screen.findByRole('button', { name: '閉じる' }));
    expect(screen.queryByRole('region', { name: '次のエピソード' })).toBeNull();
  });

  test('録ってある録画がなければ、続きの放送を予約できる', async () => {
    await open({ episodes: [upcoming] });

    expect(await screen.findByRole('region', { name: '続きの放送' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /霧笛の港 #5/ }));
    expect(await screen.findByText('録画予約済み')).toBeTruthy();
  });

  test('予約した後に続きの放送が読み直されても、予約した放送のままにする', async () => {
    const { environment } = await open({ episodes: [upcoming] });
    fireEvent.click(await screen.findByRole('button', { name: /霧笛の港 #5/ }));
    expect(await screen.findByText('録画予約済み')).toBeTruthy();

    // サーバーは、予約した放送を続きの放送から外す。
    act(() =>
      commitLocalUpdate(environment, (store) => {
        store.get('Recording:3')?.setLinkedRecords([], 'nextEpisodes');
      }),
    );

    expect(screen.getByRole('region', { name: '続きの放送' })).toBeTruthy();
    expect(screen.getByText('録画予約済み')).toBeTruthy();
  });

  test('予約できなかったら、失敗したことを出し、もう一度予約できる', async () => {
    await open({ episodes: [upcoming], failing: true });

    fireEvent.click(await screen.findByRole('button', { name: /霧笛の港 #5/ }));

    expect(await screen.findByRole('alert')).toBeTruthy();
    expect(screen.getByRole('button', { name: /霧笛の港 #5/ })).toBeTruthy();
  });

  test('予約できない視聴者も、録ってある次のエピソードへ移れる', async () => {
    await open({ next: recorded, role: 'VIEWER' });

    expect(await screen.findByRole('link', { name: '再生する' })).toBeTruthy();
  });

  test.each([
    { name: '次のエピソードも続きの放送もない', episodes: [], role: 'MEMBER' },
    { name: '予約できない視聴者で、続きの放送しかない', episodes: [upcoming], role: 'VIEWER' },
  ])('$name ときは、何も出さない', async ({ episodes, role }) => {
    await open({ episodes, role });

    expect(await screen.findByText('読み込み済み')).toBeTruthy();
    expect(screen.queryByRole('region')).toBeNull();
    expect(screen.queryByRole('button', { name: '閉じる' })).toBeNull();
  });
});

describe('見終えたら自動で次のエピソードへ移る設定 (#3273)', () => {
  const nextPath = '/play/recording/Recording:4';
  const enable = () => localStorage.setItem('kotatsu.player.autoPlayNext', 'true');
  // wait は、案内を出してから seconds 秒が経ったことにする。
  const wait = (seconds: number) => act(() => vi.advanceTimersByTimeAsync(seconds * 1000));

  test('設定を入れていれば、残りの秒数を出し、10 秒待ってから移る', async () => {
    enable();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const onMove = vi.fn();
    const { router } = await open({ next: recorded, onMove });
    await screen.findByText('10秒後に再生します');

    await wait(5);
    expect(screen.getByText('5秒後に再生します')).toBeTruthy();
    expect(router.state.location.pathname).toBe('/');

    await wait(6);
    await waitFor(() => expect(decodeURIComponent(router.state.location.pathname)).toBe(nextPath));
    expect(onMove.mock.calls).toEqual([['Recording:4']]);
  });

  test.each([
    { name: '設定を入れていなければ', enabled: false, mini: false, episodes: [], next: recorded },
    // 小さなプレイヤーの間に移ると、見ているほかの画面から引き戻してしまう。
    { name: '小さなプレイヤーの間は', enabled: true, mini: true, episodes: [], next: recorded },
    {
      name: '録ってある次のエピソードがなければ',
      enabled: true,
      mini: false,
      episodes: [upcoming],
      next: null,
    },
  ])('$name、待っても移らない', async ({ enabled, mini, episodes, next }) => {
    if (enabled) {
      enable();
    }
    watch.mini = mini;
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { router } = await open({ next, episodes });
    await screen.findByRole('region');

    await wait(15);

    expect(screen.queryByText(/秒後に再生します/)).toBeNull();
    expect(router.state.location.pathname).toBe('/');
  });

  test('「閉じる」を押したら、移らない', async () => {
    enable();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { router } = await open({ next: recorded });
    await screen.findByText('10秒後に再生します');

    fireEvent.click(screen.getByRole('button', { name: '閉じる' }));
    await wait(15);

    expect(router.state.location.pathname).toBe('/');
  });
});
