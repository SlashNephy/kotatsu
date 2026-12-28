import { MantineProvider } from '@mantine/core';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { RelayEnvironmentProvider } from 'react-relay';
import { afterEach, describe, expect, test } from 'vitest';

import { theme } from '../futon';
import i18next from '../i18n';
import { createTestEnvironment } from '../test/route';
import {
  DramaEpisode,
  dramaEpisodeLabel,
  isDramaMatchTarget,
  parseTMDBSeriesId,
  TMDB_NOTICE,
  type DramaEpisodeItem,
} from './DramaEpisode';

const t = i18next.t;

afterEach(() => {
  cleanup();
});

// episode は、もうパパ！のシーズン 1 第 7 話に結びついた番組。
function episode(overrides: Partial<DramaEpisodeItem> = {}): DramaEpisodeItem {
  return {
    series: {
      tmdbId: 331304,
      name: 'もうパパ！',
      originalName: 'もうパパ！',
      url: 'https://www.themoviedb.org/tv/331304',
    },
    seriesSource: 'SEARCH',
    seasonNumber: 1,
    episodeNumber: 7,
    episodeName: '第7話の名前',
    url: 'https://www.themoviedb.org/tv/331304/season/1/episode/7',
    ...overrides,
  };
}

function renderEpisode(item: DramaEpisodeItem | null, canOverride: boolean) {
  return render(
    <RelayEnvironmentProvider environment={createTestEnvironment(() => undefined)}>
      <MantineProvider env="test" theme={theme}>
        <DramaEpisode episode={item} programName="もうパパ！　＃７" canOverride={canOverride} />
      </MantineProvider>
    </RelayEnvironmentProvider>,
  );
}

describe('dramaEpisodeLabel', () => {
  test.each([
    { name: 'シーズンとエピソードを並べる', season: 7, number: 7, want: 'シーズン7 第7話' },
    { name: 'シーズン 0 は特別編', season: 0, number: 1, want: '特別編 第1話' },
    { name: 'エピソードがなければ出さない', season: null, number: null, want: null },
  ])('$name', ({ season, number, want }) => {
    expect(dramaEpisodeLabel(t, episode({ seasonNumber: season, episodeNumber: number }))).toBe(
      want,
    );
  });
});

describe('isDramaMatchTarget は、照合する番組だけを選ぶ (設計書 3.9)', () => {
  const program = {
    archived: false,
    startAt: '2026-10-10T12:00:00Z',
    endAt: '2026-10-10T12:10:00Z',
    endUndecided: false,
    genres: [{ lv1: 0x3 }],
    dramaTitleKey: 'もうパパ',
  };

  test.each([
    { name: '10 分ちょうどのドラマ', change: {}, want: true },
    { name: '10 分より短い', change: { endAt: '2026-10-10T12:09:59Z' }, want: false },
    {
      name: '終わりが未定',
      change: { endAt: program.startAt, endUndecided: true },
      want: true,
    },
    { name: 'ジャンルがない', change: { genres: [] }, want: false },
    {
      name: 'ドラマが 2 つ目のジャンル',
      change: { genres: [{ lv1: 0x0 }, { lv1: 0x3 }] },
      want: false,
    },
    { name: '作品名を読めない', change: { dramaTitleKey: '' }, want: false },
    { name: 'アーカイブに移した', change: { archived: true }, want: false },
  ])('$name', ({ change, want }) => {
    expect(isDramaMatchTarget({ ...program, ...change })).toBe(want);
  });
});

describe('parseTMDBSeriesId', () => {
  test.each([
    { name: 'ID', value: '331304', want: 331304 },
    {
      name: '作品のページの URL',
      value: 'https://www.themoviedb.org/tv/331304-mou-papa',
      want: 331304,
    },
    {
      name: 'エピソードのページの URL',
      value: 'https://www.themoviedb.org/tv/202396/season/7/episode/7',
      want: 202396,
    },
    { name: '映画の URL は読まない', value: 'https://www.themoviedb.org/movie/603', want: null },
    { name: '0 は ID ではない', value: '0', want: null },
    { name: '大きすぎる', value: '99999999999', want: null },
    { name: '空', value: ' ', want: null },
  ])('$name', ({ value, want }) => {
    expect(parseTMDBSeriesId(value)).toBe(want);
  });
});

describe('DramaEpisode', () => {
  test('作品名、シーズンとエピソード、エピソードの名前を出し、TMDB のエピソードのページをメニューに置く', async () => {
    renderEpisode(episode(), false);

    expect(screen.getByText('もうパパ！')).toBeDefined();
    expect(screen.getByText('シーズン1 第7話')).toBeDefined();
    expect(screen.getByText('「第7話の名前」')).toBeDefined();
    fireEvent.click(screen.getByRole('button', { name: 'もうパパ！の操作' }));
    const link = await screen.findByRole('menuitem', { name: 'TMDB' });
    expect(link.getAttribute('href')).toBe(
      'https://www.themoviedb.org/tv/331304/season/1/episode/7',
    );
    expect(link.getAttribute('rel')).toBe('noopener noreferrer');
    // 帰属の表示は、このアプリについての画面 (/about) にだけ出す。
    expect(screen.queryByText(TMDB_NOTICE)).toBeNull();
    expect(screen.queryByRole('menuitem', { name: '作品を変更' })).toBeNull();
  });

  test('エピソードを決められなければ、メニューから作品のページを開く', async () => {
    renderEpisode(
      episode({
        seasonNumber: null,
        episodeNumber: null,
        episodeName: null,
        url: 'https://www.themoviedb.org/tv/331304',
      }),
      false,
    );

    expect(screen.queryByText(/シーズン/)).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'もうパパ！の操作' }));
    const link = await screen.findByRole('menuitem', { name: 'TMDB' });
    expect(link.getAttribute('href')).toBe('https://www.themoviedb.org/tv/331304');
  });

  test('エピソードの名前が話数だけの仮の名前なら、その名前を出さない', () => {
    renderEpisode(episode({ episodeName: '第7話' }), false);

    expect(screen.getByText('シーズン1 第7話')).toBeDefined();
    expect(screen.queryByText('「第7話」')).toBeNull();
  });

  test('日本語の名前がなく、英語の仮の名前になったエピソードも、その名前を出さない', () => {
    renderEpisode(episode({ episodeName: 'Episode 7' }), false);

    expect(screen.queryByText('「Episode 7」')).toBeNull();
  });

  test('画面の言語が英語でも、日本語の仮の名前を出さない', async () => {
    await i18next.changeLanguage('en');
    try {
      renderEpisode(episode({ episodeName: '第7話' }), false);

      expect(screen.queryByText('「第7話」')).toBeNull();
    } finally {
      await i18next.changeLanguage('ja');
    }
  });

  test('エピソードの名前が別の話数の形なら、仮の名前とみなさずに出す', () => {
    renderEpisode(episode({ episodeName: '第8話' }), false);

    expect(screen.getByText('「第8話」')).toBeDefined();
  });

  // openOverride は、管理者として item の作品を変えるダイアログを開く。送った入力を sent に足し、fails なら保存を拒否する。
  async function openOverride(item: DramaEpisodeItem, fails = false) {
    const sent: unknown[] = [];
    render(
      <RelayEnvironmentProvider
        environment={createTestEnvironment((_request, variables) => {
          sent.push(variables['input']);

          return fails
            ? new Error('unavailable')
            : { data: { updateDramaTitleOverride: [{ titleKey: 'もうパパ!' }] } };
        })}
      >
        <MantineProvider env="test">
          <DramaEpisode episode={item} programName="もうパパ！　＃７" canOverride />
        </MantineProvider>
      </RelayEnvironmentProvider>,
    );
    fireEvent.click(screen.getByRole('button', { name: 'もうパパ！の操作' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: '作品を変更' }));

    return { sent, dialog: await screen.findByRole('dialog', { name: '作品を変更' }) };
  }

  test('管理者は、メニューから開いたダイアログで、番組名の作品を TMDB の URL で直せる', async () => {
    const { sent, dialog } = await openOverride(episode({}));
    const save = within(dialog).getByRole<HTMLButtonElement>('button', { name: '結びつける' });
    expect(save.disabled).toBe(true);
    // 管理者が指定していない作品には、戻す先がない。
    expect(within(dialog).queryByRole('button', { name: '検索に戻す' })).toBeNull();

    fireEvent.change(within(dialog).getByRole('textbox', { name: 'TMDBの作品のIDかURL' }), {
      target: { value: 'https://www.themoviedb.org/tv/123-name' },
    });
    await act(async () => fireEvent.click(save));

    expect(sent).toEqual([{ programName: 'もうパパ！　＃７', tmdbSeriesId: 123 }]);
    await waitFor(() => expect(dialog.isConnected).toBe(false));
  });

  test('管理者が指定した作品にはマークを付け、検索に戻せる', async () => {
    const { sent, dialog } = await openOverride(episode({ seriesSource: 'OVERRIDE' }));
    expect(screen.getByText('管理者が指定')).toBeDefined();

    await act(async () =>
      fireEvent.click(within(dialog).getByRole('button', { name: '検索に戻す' })),
    );

    expect(sent).toEqual([{ programName: 'もうパパ！　＃７', reset: true }]);
    await waitFor(() => expect(dialog.isConnected).toBe(false));
  });

  test('作品を直せなければ、ダイアログを開いたまま理由を示す', async () => {
    const { dialog } = await openOverride(episode({}), true);

    await act(async () =>
      fireEvent.click(within(dialog).getByRole('button', { name: '結びつけない' })),
    );

    expect(within(dialog).getByRole('alert')).toBeDefined();
  });

  test('結びついていなければ、何も出さない', () => {
    const { container } = renderEpisode(null, true);

    expect(container.querySelector('[data-testid="drama-episode"]')).toBeNull();
  });
});

describe('DramaEpisode の視聴管理 (#1652)', () => {
  // renderTracked は、ログイン中のユーザーの状態を引いた詳細を出し、送った mutation の変数を requests に足す。
  function renderTracked(
    item: DramaEpisodeItem,
    requests: Record<string, unknown>[],
    statusAfterWatched: string | null = 'WATCHING',
  ) {
    return render(
      <RelayEnvironmentProvider
        environment={createTestEnvironment((request, variables) => {
          requests.push({ name: request.name, ...variables });

          if (request.name === 'DramaWatchControlsStatusMutation') {
            return {
              data: {
                setDramaWatchStatus: { tmdbId: 331304, watchStatus: variables['status'] ?? null },
              },
            };
          }
          // 見たことを変えた後に読み直す作品の状態。最後のエピソードを見たことにすると、サーバーが見たにする。
          if (request.name === 'DramaEpisodeWatchStatusQuery') {
            return { data: { dramaWatchStatus: statusAfterWatched } };
          }

          return { data: { setDramaEpisodeWatched: variables['watched'] } };
        })}
      >
        <MantineProvider env="test" theme={theme}>
          <DramaEpisode episode={item} programName="もうパパ！　＃７" canOverride={false} />
        </MantineProvider>
      </RelayEnvironmentProvider>,
    );
  }

  test('状態を引かなければ、視聴管理の操作を出さない', () => {
    renderEpisode(episode(), false);

    expect(screen.queryByRole('button', { name: '視聴管理に追加' })).toBeNull();
  });

  test('作品を見ている作品に足し、エピソードを見たことにして、取り消せる', async () => {
    const user = userEvent.setup();
    const requests: Record<string, unknown>[] = [];
    renderTracked(
      episode({ watched: false, series: { ...episode().series, watchStatus: null } }),
      requests,
    );

    await user.click(screen.getByRole('button', { name: '視聴管理に追加' }));
    await user.click(await screen.findByRole('menuitem', { name: '見ている' }));
    expect(await screen.findByRole('button', { name: '見ている' })).toBeDefined();

    await user.click(screen.getByRole('button', { name: '見たことにする' }));
    expect(await screen.findByRole('button', { name: 'このエピソードは見た' })).toBeDefined();
    await user.click(screen.getByRole('button', { name: 'このエピソードは見た' }));
    expect(await screen.findByRole('button', { name: '見たことにする' })).toBeDefined();

    const episodeKey = { seriesId: 331304, seasonNumber: 1, episodeNumber: 7 };
    // 見たことを変えるたびに、作品の状態を読み直す。
    const reread = { name: 'DramaEpisodeWatchStatusQuery', seriesId: 331304 };
    expect(requests).toEqual([
      { name: 'DramaWatchControlsStatusMutation', seriesId: 331304, status: 'WATCHING' },
      { name: 'DramaWatchControlsWatchedMutation', ...episodeKey, watched: true },
      reread,
      { name: 'DramaWatchControlsWatchedMutation', ...episodeKey, watched: false },
      reread,
    ]);
  });

  test('見終えた作品は、状態のメニューから「見た」にできる', async () => {
    const user = userEvent.setup();
    const requests: Record<string, unknown>[] = [];
    renderTracked(
      episode({ watched: false, series: { ...episode().series, watchStatus: 'WATCHING' } }),
      requests,
    );

    await user.click(screen.getByRole('button', { name: '見ている' }));
    await user.click(await screen.findByRole('menuitem', { name: '見た' }));

    expect(await screen.findByRole('button', { name: '見た' })).toBeDefined();
    expect(requests).toEqual([
      { name: 'DramaWatchControlsStatusMutation', seriesId: 331304, status: 'COMPLETED' },
    ]);
  });

  test('最後のエピソードを見たことにすると、読み直した作品の状態 (見た) を出す', async () => {
    const user = userEvent.setup();
    const requests: Record<string, unknown>[] = [];
    renderTracked(
      episode({ watched: false, series: { ...episode().series, watchStatus: 'WATCHING' } }),
      requests,
      'COMPLETED',
    );

    await user.click(screen.getByRole('button', { name: '見たことにする' }));

    expect(await screen.findByRole('button', { name: '見た' })).toBeDefined();
    expect(requests.map((request) => request.name)).toEqual([
      'DramaWatchControlsWatchedMutation',
      'DramaEpisodeWatchStatusQuery',
    ]);
  });
});
