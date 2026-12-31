import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { GraphQLResponse } from 'relay-runtime';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createTestEnvironment, renderRoute } from '../../test/route';
import { Route } from './jobs';

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

// job は、ID が id の完了したジョブ。
function job(id: number) {
  return {
    __typename: 'Job',
    id: `${id}`,
    kind: 'thumbnail',
    state: 'COMPLETED',
    queue: 'default',
    attempt: 1,
    maxAttempts: 3,
    createdAt: '2026-12-06T00:00:00Z',
    scheduledAt: '2026-12-06T00:00:00Z',
    attemptedAt: '2026-12-06T00:00:00Z',
    finalizedAt: '2026-12-06T00:01:00Z',
    retryable: false,
    cancellable: false,
    errors: [],
    recording: null,
    progress: null,
  };
}

// serve は、完了のジョブが 150 件ある環境を作る。先頭のページは 150 から 51 まで、続きは 50 から 1 までを返す。
// more が失敗を返すなら、続きのページの問い合わせを失敗させる。送った問い合わせの名前を requests に積む。
function serve(requests: string[], more: () => Error | null = () => null) {
  return createTestEnvironment((request, variables) => {
    requests.push(request.name);
    if (request.name === 'jobsQuery') {
      return {
        data: {
          jobCounts: [{ state: 'COMPLETED', count: 150 }],
          jobs: {
            nodes: Array.from({ length: 100 }, (_, i) => job(150 - i)),
            endCursor: 'page2',
          },
        },
      };
    }
    if (request.name === 'jobsMoreQuery') {
      expect(variables).toMatchObject({ state: 'COMPLETED', after: 'page2' });
      const failed = more();

      return (
        failed ?? {
          data: {
            jobs: { nodes: Array.from({ length: 50 }, (_, i) => job(50 - i)), endCursor: null },
          },
        }
      );
    }

    return undefined;
  });
}

// openCompleted は、ジョブの画面を開いて、完了のタブを選ぶ。
async function openCompleted(environment: ReturnType<typeof createTestEnvironment>) {
  await renderRoute(Route, '/admin/jobs', '/admin/jobs', environment);
  fireEvent.click(await screen.findByRole('tab', { name: /完了/ }));
  await screen.findByText('100件を出しています（この状態のジョブは全150件）');
}

describe('ジョブの一覧の続き (#2544)', () => {
  test('さらに読み込むと、100 件より先を出し、続きがなくなったらボタンを消す', async () => {
    const requests: string[] = [];
    await openCompleted(serve(requests));

    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));

    expect(
      await screen.findByText('150件を出しています（この状態のジョブは全150件）'),
    ).toBeTruthy();
    const table = screen.getByRole('table');
    expect(within(table).getByRole('button', { name: 'ジョブ 1 の詳細' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'さらに読み込む' })).toBeNull();
  });

  test('続きを読んでいる間は 5 秒ごとに読み直さず、最新に戻すと先頭のページに戻って再開する', async () => {
    // 読み直しの間隔だけを偽物にし、時計は手で進める。
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    const requests: string[] = [];
    await openCompleted(serve(requests));
    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));
    await screen.findByText('150件を出しています（この状態のジョブは全150件）');
    // 読み直しのタイマーは、続きを描いた後の effect で止まる。止まる前に時計を進めると読み直すので、止まったことを確認してから、止めている間を見る。
    await vi.waitFor(() => expect(vi.getTimerCount()).toBe(0), 10_000);
    const before = requests.filter((name) => name === 'jobsQuery').length;

    await act(async () => vi.advanceTimersByTime(12_000));
    expect(requests.filter((name) => name === 'jobsQuery')).toHaveLength(before);

    fireEvent.click(screen.getByRole('button', { name: '最新に戻す' }));
    expect(
      await screen.findByText('100件を出しています（この状態のジョブは全150件）'),
    ).toBeTruthy();
    // 最新に戻すと、その場で 1 回読み直す。その分を数え終え、タイマーが動き出してから、間隔での読み直しを見る。
    await vi.waitFor(() => {
      expect(requests.filter((name) => name === 'jobsQuery')).toHaveLength(before + 1);
      expect(vi.getTimerCount()).toBe(1);
    }, 10_000);
    await act(async () => vi.advanceTimersByTime(6_000));
    expect(requests.filter((name) => name === 'jobsQuery')).toHaveLength(before + 2);
  });

  test('続きの読み込みに失敗したら示し、同じボタンでやり直せる', async () => {
    let failing = true;
    const requests: string[] = [];
    await openCompleted(serve(requests, () => (failing ? new Error('failed') : null)));

    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));
    expect(
      await screen.findByText('続きを読み込めませんでした。「さらに読み込む」でやり直せます'),
    ).toBeTruthy();

    failing = false;
    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));
    expect(
      await screen.findByText('150件を出しています（この状態のジョブは全150件）'),
    ).toBeTruthy();
  });

  test('続きを読む途中で最新に戻したら、遅れて届いた続きを出さず、読み直しを止めない', async () => {
    // 2 ページ目 (50〜26) はすぐに返し、3 ページ目 (25〜1) は止めておく。
    let release: () => void = () => undefined;
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'jobsQuery') {
        return {
          data: {
            jobCounts: [{ state: 'COMPLETED', count: 150 }],
            jobs: {
              nodes: Array.from({ length: 100 }, (_, i) => job(150 - i)),
              endCursor: 'page2',
            },
          },
        };
      }
      if (request.name === 'jobsMoreQuery' && variables.after === 'page2') {
        return {
          data: {
            jobs: { nodes: Array.from({ length: 25 }, (_, i) => job(50 - i)), endCursor: 'page3' },
          },
        };
      }
      if (request.name === 'jobsMoreQuery') {
        return new Promise((resolve) => {
          release = () =>
            resolve({
              data: {
                jobs: { nodes: Array.from({ length: 25 }, (_, i) => job(25 - i)), endCursor: null },
              },
            });
        });
      }

      return undefined;
    });
    await openCompleted(environment);
    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));
    await screen.findByText('125件を出しています（この状態のジョブは全150件）');
    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));

    fireEvent.click(screen.getByRole('button', { name: '最新に戻す' }));
    await screen.findByText('100件を出しています（この状態のジョブは全150件）');
    await act(async () => release());

    expect(screen.getByText('100件を出しています（この状態のジョブは全150件）')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '最新に戻す' })).toBeNull();
  });

  test('続きを読み込む間に再試行したジョブは、読み込んだ後の一覧に出さない', async () => {
    let retried = false;
    let release: (response: GraphQLResponse) => void = () => undefined;
    const environment = createTestEnvironment((request) => {
      switch (request.name) {
        case 'jobsQuery':
          return {
            data: {
              jobCounts: [{ state: 'COMPLETED', count: 150 }],
              jobs: {
                nodes: Array.from({ length: 100 }, (_, i) => ({
                  ...job(150 - i),
                  retryable: i === 0,
                })).slice(retried ? 1 : 0),
                endCursor: 'page2',
              },
            },
          };
        case 'jobsMoreQuery':
          return new Promise<GraphQLResponse>((resolve) => {
            release = resolve;
          });
        case 'jobsRetryMutation':
          retried = true;

          return { data: { retryJob: { __typename: 'Job', id: '150', state: 'AVAILABLE' } } };
        default:
          return undefined;
      }
    });
    await openCompleted(environment);
    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));
    fireEvent.click(screen.getByRole('button', { name: 'ジョブ 150 の詳細' }));
    fireEvent.click(screen.getByRole('button', { name: /150.*の操作$/ }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'すぐに再試行する' }));
    // 再試行したジョブは、先頭のページを読み直すと一覧から外れ、開いていた詳細も消える。
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: 'ジョブ 150 の詳細' })).toBeNull(),
    );

    await act(async () =>
      release({
        data: {
          jobs: { nodes: Array.from({ length: 50 }, (_, i) => job(50 - i)), endCursor: null },
        },
      }),
    );

    await screen.findByText(/^149件を出しています/);
  });

  test('再試行した後の読み直しが終わる前に続きを読み込んでも、再試行したジョブを出さない', async () => {
    let reload: (() => void) | null = null;
    const first = (from: number) => ({
      data: {
        jobCounts: [{ state: 'COMPLETED', count: 150 }],
        jobs: {
          nodes: Array.from({ length: 100 }, (_, i) => ({
            ...job(150 - i),
            retryable: i === 0,
          })).slice(from),
          endCursor: 'page2',
        },
      },
    });
    let retried = false;
    const environment = createTestEnvironment((request) => {
      switch (request.name) {
        case 'jobsQuery':
          return retried
            ? new Promise<GraphQLResponse>((resolve) => {
                reload = () => resolve(first(1));
              })
            : first(0);
        case 'jobsMoreQuery':
          return {
            data: {
              jobs: { nodes: Array.from({ length: 50 }, (_, i) => job(50 - i)), endCursor: null },
            },
          };
        case 'jobsRetryMutation':
          retried = true;

          return { data: { retryJob: { __typename: 'Job', id: '150', state: 'AVAILABLE' } } };
        default:
          return undefined;
      }
    });
    await openCompleted(environment);
    fireEvent.click(screen.getByRole('button', { name: 'ジョブ 150 の詳細' }));
    fireEvent.click(screen.getByRole('button', { name: /150.*の操作$/ }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'すぐに再試行する' }));
    await waitFor(() => expect(reload).not.toBeNull());
    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));
    await screen.findByRole('button', { name: 'ジョブ 1 の詳細' });

    await act(async () => reload?.());

    await screen.findByText(/^149件を出しています/);
    expect(screen.queryByRole('button', { name: 'ジョブ 150 の詳細' })).toBeNull();
  });
});

describe('ジョブの操作のメニュー', () => {
  // openRunning は、実行中のジョブ patch だけがある画面を開く。送った操作の名前と ID を sent に積む。
  async function openRunning(patch: object) {
    const sent: { name: string; id: unknown }[] = [];
    const running = { ...job(7), state: 'RUNNING', finalizedAt: null, ...patch };
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'jobsQuery') {
        return {
          data: {
            jobCounts: [{ state: 'RUNNING', count: 1 }],
            jobs: { nodes: [running], endCursor: null },
          },
        };
      }
      sent.push({ name: request.name, id: variables.id });

      return {
        data: {
          cancelJob: { __typename: 'Job', id: '7', state: 'CANCELLED' },
          retryJob: { __typename: 'Job', id: '7', state: 'AVAILABLE' },
        },
      };
    });
    await renderRoute(Route, '/admin/jobs', '/admin/jobs', environment);
    const toggle = await screen.findByRole('button', { name: 'ジョブ 7 の詳細' });

    return { sent, toggle };
  }

  const menu = () => screen.queryByRole('button', { name: /（7）の操作$/ });

  test('取り消しは、確認してから送る。行は開かない', async () => {
    const { sent, toggle } = await openRunning({ cancellable: true });

    fireEvent.click(menu()!);
    fireEvent.click(await screen.findByRole('menuitem', { name: '取り消す' }));
    const dialog = await screen.findByRole('dialog', { name: 'ジョブを取り消す' });
    expect(sent).toEqual([]);
    expect(screen.queryByRole('menuitem', { name: 'すぐに再試行する' })).toBeNull();

    await act(async () =>
      fireEvent.click(within(dialog).getByRole('button', { name: 'ジョブを取り消す' })),
    );
    expect(sent).toEqual([{ name: 'jobsCancelMutation', id: '7' }]);
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
  });

  test('再試行は、確認せずに送る', async () => {
    const { sent } = await openRunning({ retryable: true });

    fireEvent.click(menu()!);
    await act(async () =>
      fireEvent.click(await screen.findByRole('menuitem', { name: 'すぐに再試行する' })),
    );

    expect(sent).toEqual([{ name: 'jobsRetryMutation', id: '7' }]);
  });

  test('使える操作がなければ、メニューを出さない', async () => {
    await openRunning({});

    expect(menu()).toBeNull();
  });
});
