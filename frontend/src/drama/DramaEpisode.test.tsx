import { MantineProvider } from '@mantine/core';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { RelayEnvironmentProvider } from 'react-relay';
import { afterEach, describe, expect, test } from 'vitest';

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
      <MantineProvider env="test">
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
  test('作品名、シーズンとエピソード、エピソードの名前と、TMDB のエピソードのページを出す', () => {
    renderEpisode(episode(), false);

    expect(screen.getByText('もうパパ！')).toBeDefined();
    expect(screen.getByText('シーズン1 第7話')).toBeDefined();
    expect(screen.getByText('「第7話の名前」')).toBeDefined();
    const link = screen.getByRole('link', { name: 'TMDB' });
    expect(link.getAttribute('href')).toBe(
      'https://www.themoviedb.org/tv/331304/season/1/episode/7',
    );
    expect(link.getAttribute('rel')).toBe('noopener noreferrer');
    // 帰属の表示は、このアプリについての画面 (/about) にだけ出す。
    expect(screen.queryByText(TMDB_NOTICE)).toBeNull();
    expect(screen.queryByRole('button', { name: '作品を直す' })).toBeNull();
  });

  test('エピソードを決められなければ、作品のページだけを出す', () => {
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
    expect(screen.getByRole('link', { name: 'TMDB' }).getAttribute('href')).toBe(
      'https://www.themoviedb.org/tv/331304',
    );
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

  test('管理者には、作品を直す操作を出し、管理者が指定した作品には印を付ける', () => {
    renderEpisode(episode({ seriesSource: 'OVERRIDE' }), true);

    expect(screen.getByRole('button', { name: '作品を直す' })).toBeDefined();
    expect(screen.getByText('管理者が指定')).toBeDefined();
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
        <MantineProvider env="test">
          <DramaEpisode episode={item} programName="もうパパ！　＃７" canOverride={false} />
        </MantineProvider>
      </RelayEnvironmentProvider>,
    );
  }

  test('状態を引かなければ、視聴管理の操作を出さない', () => {
    renderEpisode(episode(), false);

    expect(screen.queryByRole('button', { name: '視聴管理に足す' })).toBeNull();
  });

  test('作品を見ている作品に足し、エピソードを見たことにして、取り消せる', async () => {
    const user = userEvent.setup();
    const requests: Record<string, unknown>[] = [];
    renderTracked(
      episode({ watched: false, series: { ...episode().series, watchStatus: null } }),
      requests,
    );

    await user.click(screen.getByRole('button', { name: '視聴管理に足す' }));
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
