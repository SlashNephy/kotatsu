import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderWithRouter } from '../test/route';
import { NextRecordedEpisode } from './NextRecordedEpisode';

afterEach(() => {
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
}: {
  next?: object | null;
  episodes?: object[];
  role?: string;
}) {
  const environment = createTestEnvironment((operation) =>
    operation.name === 'NextEpisodesReserveMutation'
      ? { data: { createProgramReservation: { id: 'Reservation:1' } } }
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

  return renderWithRouter(
    <>
      <NextRecordedEpisode recordingId="Recording:3" />
      <p>読み込み済み</p>
    </>,
    environment,
  );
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

  test('視聴済みのエピソードも出し、視聴済みであることを示す', async () => {
    await open({ next: { ...recorded, watched: true } });

    expect(await screen.findByText('視聴済み')).toBeTruthy();
    expect(screen.getByRole('link', { name: '再生する' })).toBeTruthy();
  });

  test('「やめる」で、案内を消す', async () => {
    await open({ next: recorded });

    fireEvent.click(await screen.findByRole('button', { name: 'やめる' }));
    expect(screen.queryByRole('region', { name: '次のエピソード' })).toBeNull();
  });

  test('録ってある録画がなければ、続きの放送を予約できる', async () => {
    await open({ episodes: [upcoming] });

    expect(await screen.findByRole('region', { name: '続きの放送' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /霧笛の港 #5/ }));
    expect(await screen.findByText('録画予約済み')).toBeTruthy();
  });

  test.each([
    { name: '次のエピソードも続きの放送もない', episodes: [], role: 'MEMBER' },
    { name: '予約できない視聴者で、続きの放送しかない', episodes: [upcoming], role: 'VIEWER' },
  ])('$name ときは、何も出さない', async ({ episodes, role }) => {
    await open({ episodes, role });

    expect(await screen.findByText('読み込み済み')).toBeTruthy();
    expect(screen.queryByRole('region')).toBeNull();
    expect(screen.queryByRole('button', { name: 'やめる' })).toBeNull();
  });
});
