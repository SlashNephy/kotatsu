import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { fetchQuery } from 'react-relay';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderWithRouter } from '../test/route';
import listQuery from './__generated__/NotificationListQuery.graphql';
import { NotificationList } from './NotificationList';

afterEach(cleanup);

// notification は、番号 n の既読の通知。番号が大きいほど新しい。
function notification(n: number) {
  return {
    node: {
      __typename: 'Notification',
      id: `Notification:${n}`,
      kind: 'RECORDING_FINISHED',
      occurredAt: new Date(Date.UTC(2026, 11, 1) + n * 60_000).toISOString(),
      message: `通知${n}`,
      payload: '{}',
      url: null,
      externalUrl: null,
      readAt: '2026-12-06T00:00:00Z',
    },
  };
}

// range は、from から to まで (どちらも含む) の通知を、新しい順に返す。
function range(from: number, to: number) {
  return Array.from({ length: from - to + 1 }, (_, i) => notification(from - i));
}

// shown は、一覧に出している通知の番号。
function shown(): number[] {
  return screen
    .getAllByText(/^通知\d+$/)
    .map((element) => Number(element.textContent?.replace('通知', '')));
}

describe('通知のページの続き (#2544)', () => {
  test('さらに読み込むと古い通知を足し、新しい通知が届いて先頭が読み直されても、抜けも重なりもない', async () => {
    // newest は、いま最も新しい通知の番号。先頭のページは、newest から 100 件を返す。
    let newest = 150;
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'NotificationListQuery') {
        return {
          data: {
            unreadNotificationCount: 0,
            notifications: {
              edges: range(newest, newest - 99),
              pageInfo: { hasNextPage: true, endCursor: `before:${newest - 99}` },
            },
          },
        };
      }
      if (request.name === 'NotificationListMoreQuery') {
        // カーソルは、そのページの最も古い通知の番号。その次からの 20 件を返す。
        const after = Number(String(variables.after).replace('before:', '')) - 1;

        return {
          data: {
            notifications: {
              edges: range(after, after - 19),
              pageInfo: { hasNextPage: after - 19 > 1, endCursor: `before:${after - 19}` },
            },
          },
        };
      }

      return undefined;
    });
    await renderWithRouter(<NotificationList first={100} pageable />, environment);
    expect(
      await screen.findByText('新しい100件の通知を出しています。古い通知が続きます'),
    ).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));
    expect(
      await screen.findByText('新しい120件の通知を出しています。古い通知が続きます'),
    ).toBeTruthy();

    // 新しい通知が 1 件届き、先頭のページを読み直す。通知51は先頭のページから外れる。
    newest = 151;
    await act(() => fetchQuery(environment, listQuery, { first: 100 }).toPromise());

    const numbers = shown();
    expect(numbers).toEqual(
      range(151, 31).map(({ node }) => Number(node.message.replace('通知', ''))),
    );
    expect(new Set(numbers).size).toBe(numbers.length);
  });

  test('続きがなければ、件数だけを出し、さらに読み込むを出さない', async () => {
    const environment = createTestEnvironment((request) =>
      request.name === 'NotificationListQuery'
        ? {
            data: {
              unreadNotificationCount: 0,
              notifications: {
                edges: range(3, 1),
                pageInfo: { hasNextPage: false, endCursor: null },
              },
            },
          }
        : undefined,
    );
    await renderWithRouter(<NotificationList first={100} pageable />, environment);

    expect(await screen.findByText('3件の通知を出しています')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'さらに読み込む' })).toBeNull();
  });
});
