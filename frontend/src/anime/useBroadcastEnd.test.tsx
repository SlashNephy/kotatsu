import { act, cleanup, screen, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';

import { DramaLibrary } from '../drama/DramaLibrary';
import { createDemoEnvironment, renderWithRouter } from '../test/route';
import { AnimeLibrary } from './AnimeLibrary';

const now = Date.parse('2026-12-01T12:00:00Z');
const minuteMs = 60_000;

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true, now });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

// broadcast は、今から startIn 分後に始まる 20 分の放送。
function broadcast(id: number, startIn: number) {
  return {
    countStart: id,
    countEnd: id,
    seasonNumber: 1,
    episodeNumber: id,
    rerun: false,
    last: false,
    program: {
      __typename: 'Program',
      id: `Program:${id}`,
      name: 'こたつの番組',
      startAt: new Date(now + startIn * minuteMs).toISOString(),
      endAt: new Date(now + (startIn + 20) * minuteMs).toISOString(),
      reservation: null,
      service: {
        __typename: 'Service',
        id: 'Service:1',
        name: 'こたつテレビ',
        logoUrl: null,
        channelType: { type: 'GR' },
      },
    },
  };
}

// remaining は、サーバーと同じく、まだ終わっていない放送だけを返す。1 つは放送中で、もう 1 つは 2 時間後に始まる。
// lagMs は、サーバーの時計が端末より遅れている時間。
function remaining(lagMs: number) {
  return [broadcast(1, -10), broadcast(2, 120)].filter(
    ({ program }) => Date.parse(program.endAt) > Date.now() - lagMs,
  );
}

const animeWork = {
  id: 'AnimeLibraryWork:1',
  tid: 1,
  title: 'こたつの作品',
  imageUrl: null,
  status: 'WATCHING',
  progress: 0,
  episodesCount: 12,
  seasonYear: 2026,
  season: null,
  sources: [],
  nextEpisode: { number: 1, numberText: null, title: null },
  recentMaxEpisode: null,
  recentBroadcasts: [],
  recordedEpisodes: [],
};
const dramaWork = {
  id: 'DramaLibraryWork:1',
  status: 'WATCHING',
  series: { tmdbId: 1, name: 'こたつのドラマ', originalName: 'こたつのドラマ', url: '' },
  lastWatched: null,
  nextEpisode: null,
  recentBroadcast: null,
  recordedEpisodes: [],
};

const imported = {
  destination: 'ANNICT',
  importedAt: '2026-11-11T00:00:00Z',
  error: null,
  entryCount: 1,
};

const libraries: { name: string; element: ReactNode }[] = [
  {
    name: 'アニメ',
    element: (
      <AnimeLibrary
        filters={{
          status: 'WATCHING',
          season: undefined,
          excludeReruns: false,
          period: undefined,
          weekday: undefined,
        }}
        streaming={[]}
      />
    ),
  },
  {
    name: 'ドラマ',
    element: (
      <DramaLibrary filters={{ status: 'WATCHING', period: undefined, weekday: undefined }} />
    ),
  },
];

test.each(
  libraries.flatMap((library) => [
    { ...library, clock: 'サーバーと同じ時計', lagMs: 0 },
    { ...library, clock: 'サーバーより 2 秒進んだ時計', lagMs: 2000 },
  ]),
)('$name ($clock): 開いたまま放送が終わったら、次の放送に進める', async ({ element, lagMs }) => {
  const environment = createDemoEnvironment(
    {
      animeLibrary: () => ({
        enabled: true,
        imports: [imported],
        works: [{ ...animeWork, broadcasts: remaining(lagMs) }],
      }),
      animeWishlist: () => ({ works: [] }),
      dramaLibrary: () => ({
        enabled: true,
        works: [{ ...dramaWork, nextBroadcast: remaining(lagMs)[0] ?? null }],
      }),
    },
    { now },
  );
  await renderWithRouter(element, environment);
  expect(await screen.findByText('放送中')).toBeTruthy();

  // 終わった直後に読み直すところと、その後を分けて進める。
  await act(() => vi.advanceTimersByTimeAsync(10 * minuteMs));
  await act(() => vi.advanceTimersByTimeAsync(2 * minuteMs));

  await waitFor(() => expect(screen.queryByText('放送中')).toBeNull());
  expect(screen.getByText('あと1時間')).toBeTruthy();
});
