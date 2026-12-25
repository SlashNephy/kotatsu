import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createDemoEnvironment, renderWithRouter } from '../test/route';
import { AnimeLibrary } from './AnimeLibrary';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const workImage = 'https://example.com/work.jpg';
const thumbnail = '/internal/media/thumbnails/1.jpg';

// library は、作品の画像 imageUrl と、録画の代表画像を 1 つ持つ作品だけのライブラリ。
function library(imageUrl: string | null, recorded = true) {
  return {
    enabled: true,
    imports: [
      { destination: 'ANNICT', importedAt: '2026-11-11T00:00:00Z', error: null, entryCount: 1 },
    ],
    works: [
      {
        id: 'AnimeLibraryWork:1',
        tid: 1,
        title: 'こたつの作品',
        imageUrl,
        status: 'WATCHING',
        progress: 0,
        episodesCount: 12,
        seasonYear: 2026,
        season: null,
        sources: [],
        nextEpisode: null,
        broadcasts: [],
        recentBroadcasts: [],
        recordedEpisodes: recorded
          ? [
              {
                countStart: 1,
                countEnd: 1,
                subtitle: null,
                recordingCount: 1,
                watched: false,
                recording: { __typename: 'Recording', id: 'Recording:1', thumbnailUrl: thumbnail },
                recordings: [recording('Recording:1', 'こたつテレビ')],
              },
            ]
          : [],
      },
    ],
  };
}

async function renderLibrary(imageUrl: string | null, recorded = true) {
  const environment = createDemoEnvironment({
    animeLibrary: () => library(imageUrl, recorded),
    animeWishlist: () => ({ works: [] }),
  });
  const { container } = await renderWithRouter(
    <AnimeLibrary
      filters={{
        status: 'WATCHING',
        season: undefined,
        excludeReruns: false,
        period: undefined,
        weekday: undefined,
      }}
      streaming={[]}
    />,
    environment,
  );
  await screen.findByText('こたつの作品');

  return container;
}

// failImage は、作品のカードの画像の読み込みを失敗させ、失敗の後に出した画像の src を返す。
async function failImage(container: HTMLElement): Promise<string | null> {
  // ぼかして敷いた画像ではなく、左の枠の画像の読み込みを失敗させる。
  const image = container.querySelector('section img:not([aria-hidden])');
  if (image === null) {
    return null;
  }
  await act(async () => fireEvent.error(image));

  return container.querySelector('section img:not([aria-hidden])')?.getAttribute('src') ?? null;
}

describe('AnimeLibrary の作品の画像 (#1433)', () => {
  test('作品の画像が読めなければ、録画の代表画像に替え、それも読めなければ画像の枠を消す', async () => {
    const container = await renderLibrary(workImage);
    expect(container.querySelector('section img:not([aria-hidden])')?.getAttribute('src')).toBe(
      workImage,
    );

    expect(await failImage(container)).toBe(thumbnail);
    expect(await failImage(container)).toBeNull();
  });

  test('作品の画像がなく、録画の代表画像も読めなければ、画像の枠を消す', async () => {
    const container = await renderLibrary(null);
    expect(container.querySelector('section img:not([aria-hidden])')?.getAttribute('src')).toBe(
      thumbnail,
    );

    expect(await failImage(container)).toBeNull();
  });

  test('録画がなく、作品の画像が読めなければ、画像の枠を消す', async () => {
    const container = await renderLibrary(workImage, false);
    expect(container.querySelector('section img:not([aria-hidden])')?.getAttribute('src')).toBe(
      workImage,
    );

    expect(await failImage(container)).toBeNull();
  });
});

// renderWork は、patch で項目を変えた 1 つの作品だけのライブラリを描く。
async function renderWork(patch: object, streaming: string[] = []) {
  const work = { ...library(null, false).works[0]!, ...patch };
  const environment = createDemoEnvironment({
    animeLibrary: () => ({ ...library(null, false), works: [work] }),
    animeWishlist: () => ({ works: [] }),
  });
  await renderWithRouter(
    <AnimeLibrary
      filters={{
        status: 'WATCHING',
        season: undefined,
        excludeReruns: false,
        period: undefined,
        weekday: undefined,
      }}
      streaming={streaming as never}
    />,
    environment,
  );
  await screen.findByText('こたつの作品');
}

// recordedEpisode は、まだ見ていない第 count 話の録画。
function recordedEpisode(count: number) {
  return {
    countStart: count,
    countEnd: count,
    subtitle: null,
    recordingCount: 1,
    watched: false,
    recording: { __typename: 'Recording', id: `Recording:${count}`, thumbnailUrl: null },
    recordings: [recording(`Recording:${count}`, 'こたつテレビ')],
  };
}

// recording は、局 service で録った録画。
function recording(id: string, service: string) {
  return {
    __typename: 'Recording',
    id,
    service: { __typename: 'Service', id: `Service:${service}`, name: service, logoUrl: null },
  };
}

// broadcast は、第 count 話の放送。startAt に始まる。
function broadcast(count: number, startAt: string) {
  return {
    countStart: count,
    countEnd: count,
    rerun: false,
    last: false,
    program: {
      __typename: 'Program',
      id: `Program:${count}`,
      name: `こたつの作品 #${count}`,
      startAt,
      endAt: new Date(Date.parse(startAt) + 30 * 60_000).toISOString(),
      reservation: null,
      service: {
        __typename: 'Service',
        id: 'Service:1',
        name: 'こたつテレビ',
        logoUrl: null,
        channelType: { __typename: 'ChannelType', id: 'ChannelType:GR', type: 'GR' },
      },
    },
  };
}

describe('AnimeLibrary の作品のカード (#2629〜#2633)', () => {
  test('まだ見ていない録画は、最も古いエピソードの 1 件だけを出し、残りは数で示す (#2631)', async () => {
    await renderWork({ recordedEpisodes: [3, 1, 2].map(recordedEpisode) });

    expect(screen.getByRole('link', { name: /第1話/ })).toBeTruthy();
    expect(screen.queryByRole('link', { name: /第2話/ })).toBeNull();
    expect(screen.queryByRole('link', { name: /第3話/ })).toBeNull();
    expect(screen.getByText('ほか2話')).toBeTruthy();
  });

  test('1 局で複数回録ったエピソードは、1 つのボタンに数を添える', async () => {
    await renderWork({ recordedEpisodes: [{ ...recordedEpisode(1), recordingCount: 2 }] });

    expect(screen.getByRole('link', { name: '第1話（2件）' })).toBeTruthy();
  });

  test('2 局で録ったエピソードは、局ごとに再生のボタンを出す', async () => {
    await renderWork({
      recordedEpisodes: [
        {
          ...recordedEpisode(1),
          recordingCount: 3,
          recordings: [
            recording('Recording:a', 'こたつテレビ'),
            recording('Recording:b', 'こたつBS'),
          ],
        },
      ],
    });

    expect(screen.getByRole('link', { name: /第1話.*こたつテレビ/ }).getAttribute('href')).toBe(
      '/play/recording/Recording%3Aa',
    );
    expect(screen.getByRole('link', { name: /第1話.*こたつBS/ }).getAttribute('href')).toBe(
      '/play/recording/Recording%3Ab',
    );
    expect(screen.queryByText(/3件/)).toBeNull();
  });

  // hours は次のエピソードの放送の始まりまでの時間 (null なら放送がない)、range は放送の話数の範囲、recent はこの 1 週間に始まった放送の話数のうち最も大きいもの。
  test.each([
    {
      name: '次のエピソードの放送がこれからなら出さない',
      hours: 3,
      range: [5, 5],
      recent: null,
      recorded: false,
      want: false,
    },
    {
      name: '次のエピソードの放送が始まっていれば出す',
      hours: -1,
      range: [5, 5],
      recent: null,
      recorded: false,
      want: true,
    },
    {
      name: '次のエピソードの録画があれば出す',
      hours: 3,
      range: [5, 5],
      recent: null,
      recorded: true,
      want: true,
    },
    {
      name: '次のエピソードを含む放送が始まっていれば出す',
      hours: -1,
      range: [4, 5],
      recent: null,
      recorded: false,
      want: true,
    },
    {
      name: '次のエピソードの放送が番組表になければ出す',
      hours: null,
      range: [5, 5],
      recent: null,
      recorded: false,
      want: true,
    },
    {
      name: '次のエピソードがほかの局で放送済みなら、これからの放送があっても出す',
      hours: 3,
      range: [5, 5],
      recent: 5,
      recorded: false,
      want: true,
    },
    {
      name: '放送済みなのが前のエピソードだけなら出さない',
      hours: 3,
      range: [5, 5],
      recent: 4,
      recorded: false,
      want: false,
    },
  ])(
    '見たことを記録するボタン: $name (#2630)',
    async ({ hours, range, recent, recorded, want }) => {
      const [countStart, countEnd] = range as [number, number];
      await renderWork({
        nextEpisode: { number: 5, numberText: null, title: null },
        broadcasts:
          hours === null
            ? []
            : [
                {
                  ...broadcast(5, new Date(Date.now() + hours * 60 * 60_000).toISOString()),
                  countStart,
                  countEnd,
                },
              ],
        recentMaxEpisode: recent,
        recordedEpisodes: recorded ? [recordedEpisode(5)] : [],
      });

      expect(screen.queryByRole('button', { name: '第5話を見たことを記録する' }) !== null).toBe(
        want,
      );
    },
  );

  test('配信で探すのと、Annict と AniList のページは、タイトルの右のメニューにまとめる (#2633)', async () => {
    await renderWork(
      {
        sources: [
          {
            destination: 'ANNICT',
            workId: '1',
            status: 'WATCHING',
            url: 'https://annict.com/works/1',
          },
        ],
      },
      ['netflix'],
    );
    // カードにはリンクのバッジを並べない。
    expect(screen.queryByRole('link', { name: 'Annictで見てる' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'こたつの作品のメニュー' }));

    expect(
      (await screen.findByRole('menuitem', { name: 'Annictで見てる' })).getAttribute('href'),
    ).toBe('https://annict.com/works/1');
    expect(screen.getAllByRole('menuitem')).toHaveLength(2);
  });
});

describe('AnimeLibrary を開いたときの見たいリストの取り込み直し (#2298)', () => {
  // renderWith は、連携した記録先の取り込みの様子 imports のライブラリを描き、取り込み直しを頼んだときの引数を返す。
  async function renderWith(imports: object[], waitFor: string) {
    const requests: unknown[] = [];
    const environment = createDemoEnvironment({
      animeLibrary: () => ({ ...library(null, false), imports }),
      animeWishlist: () => ({ works: [] }),
      refreshAnimeWishlist: (args: unknown) => {
        requests.push(args);

        return true;
      },
    });
    await renderWithRouter(
      <AnimeLibrary
        filters={{
          status: 'WATCHING',
          season: undefined,
          excludeReruns: false,
          period: undefined,
          weekday: undefined,
        }}
        streaming={[]}
      />,
      environment,
    );
    await screen.findByText(waitFor);

    return requests;
  }

  test('記録先と連携していれば、時間がたった連携だけの取り込み直しを 1 度だけ頼む', async () => {
    const requests = await renderWith(library(null).imports, 'こたつの作品');

    await vi.waitFor(() => expect(requests).toEqual([{ force: false }]));
  });

  test('記録先と連携していなければ、頼まない', async () => {
    const requests = await renderWith([], 'AnnictかAniListと連携していません');

    expect(requests).toEqual([]);
  });
});
