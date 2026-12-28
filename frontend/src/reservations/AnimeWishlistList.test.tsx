import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createTestEnvironment, renderWithRouter } from '../test/route';
import { AnimeWishlistList } from './AnimeWishlistList';

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

// setup は、放送が 1 つある作品 1 つの見たいリストを返し、failing に名前を入れた操作を失敗させる環境を作る。
function setup(failing: ReadonlySet<string>, onRequest?: (name: string) => void) {
  return createTestEnvironment((request) => {
    onRequest?.(request.name);
    if (failing.has(request.name)) {
      return new Error('failed');
    }
    switch (request.name) {
      case 'AnimeWishlistListCreateRuleMutation':
        return { data: { createAnimeWishlistRule: { id: 'Rule:1', name: '灯台の地図' } } };
      case 'AnimeWishlistListReserveMutation':
        return { data: { createProgramReservation: { id: 'Reservation:1' } } };
      case 'AnimeWishlistListRefreshMutation':
        return { data: { refreshAnimeWishlist: true } };
      case 'AnimeWishlistListQuery':
        return {
          data: {
            viewer: { id: 'User:1', role: 'MEMBER' },
            animeWishlist: {
              enabled: true,
              imports: [
                {
                  destination: 'ANNICT',
                  importedAt: '2026-11-22T00:00:00Z',
                  error: null,
                  entryCount: 1,
                },
              ],
              works: [
                {
                  tid: 6776,
                  title: '灯台の地図',
                  reservedBroadcasts: 0,
                  covered: false,
                  sources: [],
                  broadcasts: [
                    {
                      preferred: true,
                      program: {
                        id: 'Program:1',
                        name: '灯台の地図 #5',
                        startAt: '2026-11-23T12:00:00Z',
                        endAt: '2026-11-23T12:30:00Z',
                        service: {
                          id: 'Service:1',
                          name: 'こたつテスト1',
                          logoUrl: null,
                          channelType: { id: 'ChannelType:GR', type: 'GR' },
                        },
                      },
                    },
                  ],
                },
              ],
            },
          },
        };
      default:
        return undefined;
    }
  });
}

const ruleCreated = /^ルール「灯台の地図」を作りました/;
const refreshStarted = '取り込みを始めました。少し待つと、一覧が新しくなります';

// operations は、操作のボタンと、成功と失敗の表示。
const operations = [
  {
    button: 'ルールを作成',
    mutation: 'AnimeWishlistListCreateRuleMutation',
    failure: 'ルールを作れませんでした。時間をおいてやり直してください。',
  },
  {
    button: '灯台の地図 #5を録画予約',
    mutation: 'AnimeWishlistListReserveMutation',
    failure: '予約できませんでした。時間をおいてやり直してください。',
  },
  {
    button: '再取り込み',
    mutation: 'AnimeWishlistListRefreshMutation',
    failure: '取り込み直せませんでした。時間をおいてやり直してください。',
  },
];

// press は、操作 button を押す。「再取り込み」は、見出しのメニューから選ぶ。
async function press(button: string) {
  if (button === '再取り込み') {
    fireEvent.click(await screen.findByRole('button', { name: '見たいリストの操作' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: button }));

    return;
  }
  fireEvent.click(await screen.findByRole('button', { name: button }));
}

describe('見たいリスト (#928) の操作の結果の表示', () => {
  test.each(operations)(
    'ルールを作った後、「$button」が失敗したら、ルールを作った表示を消す',
    async ({ button, mutation, failure }) => {
      const failing = new Set<string>();
      await renderWithRouter(<AnimeWishlistList />, setup(failing));
      fireEvent.click(await screen.findByRole('button', { name: 'ルールを作成' }));
      await screen.findByText(ruleCreated);

      failing.add(mutation);
      await press(button);

      expect(await screen.findByText(failure)).toBeTruthy();
      expect(screen.queryByText(ruleCreated)).toBeNull();
    },
  );

  test.each(operations)(
    '取り込み直しを頼んだ後、「$button」が失敗したら、取り込みを始めた表示を消す',
    async ({ button, mutation, failure }) => {
      const failing = new Set<string>();
      await renderWithRouter(<AnimeWishlistList />, setup(failing));
      await press('再取り込み');
      await screen.findByText(refreshStarted);

      failing.add(mutation);
      await press(button);

      expect(await screen.findByText(failure)).toBeTruthy();
      expect(screen.queryByText(refreshStarted)).toBeNull();
    },
  );

  test('取り込みを始めた表示を次の操作で消しても、少し待って一覧を読み直す', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let loads = 0;
    const environment = setup(new Set(['AnimeWishlistListReserveMutation']), (name) => {
      if (name === 'AnimeWishlistListQuery') {
        loads++;
      }
    });
    await renderWithRouter(<AnimeWishlistList />, environment);
    await press('再取り込み');
    await screen.findByText(refreshStarted);
    fireEvent.click(screen.getByRole('button', { name: '灯台の地図 #5を録画予約' }));
    await screen.findByText('予約できませんでした。時間をおいてやり直してください。');
    const before = loads;

    await act(async () => vi.advanceTimersByTime(3_000));

    await waitFor(() => expect(loads).toBe(before + 1));
  });
});
