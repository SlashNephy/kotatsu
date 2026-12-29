import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { fetchQuery } from 'react-relay';
import type { GraphQLResponse } from 'relay-runtime';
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

  test('続きがなければ、件数も、さらに読み込むも出さない', async () => {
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

    expect(await screen.findByText('通知3')).toBeTruthy();
    expect(screen.queryByText(/件の通知を出しています/)).toBeNull();
    expect(screen.queryByRole('button', { name: 'さらに読み込む' })).toBeNull();
  });

  test('続きに出した未読の通知は、開いても既読にせず、まとめて既読にできる。既読にしたら新着のマークを消す', async () => {
    // 先頭の 100 件は既読、それより古い 20 件 (通知20〜1) は未読。
    let marked = false;
    const requests: { name: string; variables: Record<string, unknown> }[] = [];
    const unread = (n: number) => ({
      node: { ...notification(n).node, readAt: marked ? '2026-12-06T00:00:00Z' : null },
    });
    const environment = createTestEnvironment((request, variables) => {
      requests.push({ name: request.name, variables });
      if (request.name === 'NotificationListQuery') {
        return {
          data: {
            unreadNotificationCount: marked ? 0 : 20,
            notifications: {
              edges: range(120, 21),
              pageInfo: { hasNextPage: true, endCursor: 'before:21' },
            },
          },
        };
      }
      if (request.name === 'NotificationListMoreQuery') {
        return {
          data: {
            notifications: {
              edges: Array.from({ length: 20 }, (_, i) => unread(20 - i)),
              pageInfo: { hasNextPage: false, endCursor: null },
            },
          },
        };
      }
      if (request.name === 'NotificationListMarkAllMutation') {
        marked = true;

        return { data: { markAllNotificationsRead: true } };
      }

      return undefined;
    });
    await renderWithRouter(<NotificationList first={100} pageable markRestAction />, environment);
    expect(await screen.findByText('この一覧に出ていない未読の通知が20件あります')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));
    await screen.findByText('通知1');

    // 続きに出しても既読にしないので、まとめて既読にするボタンは残す。
    expect(screen.getByText('新しい100件より古い未読の通知が20件あります')).toBeTruthy();
    expect(requests.some(({ name }) => name === 'NotificationListMarkReadMutation')).toBe(false);
    expect(screen.getAllByText('新着')).toHaveLength(20);

    fireEvent.click(screen.getByRole('button', { name: 'すべて既読にする' }));

    await waitFor(() => expect(screen.queryAllByText('新着')).toHaveLength(0));
    expect(screen.queryByRole('button', { name: 'すべて既読にする' })).toBeNull();
  });

  test('続きを読み込む間にすべて既読にしたら、読み込んだ後も、新着のマークを出さない', async () => {
    // 1 件ずつ返す。通知3 は既読、通知2 と通知1 は未読で、通知1 の応答は、すべて既読にした後に届く。
    const unread = (n: number) => ({ node: { ...notification(n).node, readAt: null } });
    let release: (response: GraphQLResponse) => void = () => undefined;
    let marked = false;
    const page = (edge: object, endCursor: string | null) =>
      ({ edges: [edge], pageInfo: { hasNextPage: endCursor !== null, endCursor } }) as const;
    const environment = createTestEnvironment((request, variables) => {
      switch (request.name) {
        case 'NotificationListQuery':
          return {
            data: {
              unreadNotificationCount: marked ? 0 : 2,
              notifications: page(notification(3), 'before:3'),
            },
          };
        case 'NotificationListMoreQuery':
          return variables.after === 'before:3'
            ? { data: { notifications: page(unread(2), 'before:2') } }
            : new Promise<GraphQLResponse>((resolve) => {
                release = resolve;
              });
        case 'NotificationListMarkAllMutation':
          marked = true;

          return { data: { markAllNotificationsRead: true } };
        default:
          return undefined;
      }
    });
    await renderWithRouter(<NotificationList first={1} pageable markRestAction />, environment);
    fireEvent.click(await screen.findByRole('button', { name: 'さらに読み込む' }));
    await screen.findByText('通知2');
    expect(screen.getAllByText('新着')).toHaveLength(1);

    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));
    fireEvent.click(screen.getByRole('button', { name: 'すべて既読にする' }));
    await waitFor(() => expect(screen.queryAllByText('新着')).toHaveLength(0));
    await act(async () => release({ data: { notifications: page(unread(1), null) } }));

    await screen.findByText('通知1');
    expect(shown()).toEqual([3, 2, 1]);
    expect(screen.queryAllByText('新着')).toHaveLength(0);
  });

  test('すべて既読にするのに失敗した後、やり直して成功したら、失敗の表示を消す', async () => {
    let failing = true;
    let marked = false;
    const environment = createTestEnvironment((request) => {
      if (request.name === 'NotificationListMarkAllMutation') {
        if (failing) {
          return new Error('failed');
        }
        marked = true;

        return { data: { markAllNotificationsRead: true } };
      }

      return {
        data: {
          unreadNotificationCount: marked ? 0 : 20,
          notifications: {
            edges: range(120, 21),
            pageInfo: { hasNextPage: true, endCursor: 'before:21' },
          },
        },
      };
    });
    await renderWithRouter(<NotificationList first={100} pageable markRestAction />, environment);
    fireEvent.click(await screen.findByRole('button', { name: 'すべて既読にする' }));
    await screen.findByRole('alert');

    failing = false;
    fireEvent.click(screen.getByRole('button', { name: 'すべて既読にする' }));

    await waitFor(() =>
      expect(screen.queryByRole('button', { name: 'すべて既読にする' })).toBeNull(),
    );
    expect(screen.queryByRole('alert')).toBeNull();
  });
});

describe('通知の行のリンク', () => {
  const external = 'https://anime.example.com/works/1';

  test.each([
    {
      name: '示す画面があれば、その画面を開く',
      url: '/recordings/1',
      externalUrl: null,
      want: '/recordings/1',
    },
    {
      name: '外部のページだけなら、そのページを開く',
      url: null,
      externalUrl: external,
      want: external,
    },
    {
      name: '両方あれば、画面を開く',
      url: '/recordings/1',
      externalUrl: external,
      want: '/recordings/1',
    },
    {
      name: 'ほかのオリジンの画面と、https でないページは開かない',
      url: '//other.example.com',
      externalUrl: 'http://insecure.example.com',
      want: null,
    },
    { name: '示す先がなければ、押せない', url: null, externalUrl: null, want: null },
  ])('$name', async ({ url, externalUrl, want }) => {
    const environment = createTestEnvironment((request) =>
      request.name === 'NotificationListQuery'
        ? {
            data: {
              unreadNotificationCount: 0,
              notifications: {
                edges: [{ node: { ...notification(1).node, url, externalUrl } }],
                pageInfo: { hasNextPage: false, endCursor: null },
              },
            },
          }
        : undefined,
    );
    await renderWithRouter(<NotificationList first={10} />, environment);

    const message = await screen.findByText('通知1');
    expect(message.closest('a')?.getAttribute('href') ?? null).toBe(want);
  });
});
