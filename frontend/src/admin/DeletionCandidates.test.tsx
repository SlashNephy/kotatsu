import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { Route } from '../routes/admin/storage';
import { createTestEnvironment, renderRoute } from '../test/route';

afterEach(cleanup);

const gb = 1e9;

// serve は、削除候補の録画を count 件持つプール main を返す環境を作る。保護した録画は、候補から外れる。
// server.minFree は閾値、server.failing は、失敗させる問い合わせの名前。requested に、削除候補を求めた件数を積む。
function serve(count: number, minFree = 10 * gb) {
  const isProtected = new Set<string>();
  const requested: number[] = [];
  const server = { failing: '' };
  const environment = createTestEnvironment((request, variables) => {
    if (request.name === server.failing) {
      return new Error('failed');
    }
    switch (request.name) {
      case 'storageQuery':
        return {
          data: {
            systemSettings: { captureMinFreeBytes: gb },
            systemStatus: {
              pools: [
                {
                  id: 'main',
                  path: '/rec',
                  priority: 0,
                  minFreeBytes: minFree,
                  deletionOrder: 'OLDEST_FIRST',
                  freeBytes: 100 * gb,
                  totalBytes: 1000 * gb,
                },
              ],
            },
          },
        };
      case 'DeletionCandidatesQuery': {
        expect(variables['poolId']).toBe('main');
        requested.push(Number(variables['first']));

        return {
          data: {
            deletionCandidates: Array.from({ length: count }, (_, i) => `録画${i + 1}`)
              .filter((name) => !isProtected.has(name))
              .slice(0, Number(variables['first']))
              .map((name) => ({
                recording: { id: name, name, recordedFrom: '2026-12-01T12:00:00Z' },
                size: 2 * gb,
              })),
          },
        };
      }
      case 'DeletionCandidatesProtectMutation':
        isProtected.add(String(variables['id']));

        return { data: { setRecordingProtected: { id: variables['id'], protected: true } } };
      default:
        return undefined;
    }
  });

  return { environment, requested, server };
}

const open = (environment: ReturnType<typeof createTestEnvironment>) =>
  renderRoute(Route, '/admin/storage', '/admin/storage', environment);

const names = () =>
  within(screen.getByRole('list', { name: '削除候補' }))
    .getAllByRole('link')
    .map((link) => link.textContent);

describe('削除候補 (#3274)', () => {
  test('消す順に 3 件を出し、「もっと見る」で続きを出す', async () => {
    const { environment } = serve(5);
    await open(environment);

    const more = await screen.findByRole('button', { name: 'もっと見る' });
    expect(names()).toEqual(['録画1', '録画2', '録画3']);

    fireEvent.click(more);
    await waitFor(() => expect(names()).toHaveLength(5));
    expect(screen.queryByRole('button', { name: 'もっと見る' })).toBeNull();
  });

  test('続きを読めなければ、出している件数と「もっと見る」を残し、もう一度押せば続きを出す', async () => {
    const { environment, server } = serve(5);
    await open(environment);
    const more = await screen.findByRole('button', { name: 'もっと見る' });

    server.failing = 'DeletionCandidatesQuery';
    fireEvent.click(more);
    expect(await screen.findByText(/^削除候補を読み込めませんでした/)).toBeTruthy();
    expect(names()).toEqual(['録画1', '録画2', '録画3']);

    server.failing = '';
    fireEvent.click(screen.getByRole('button', { name: 'もっと見る' }));
    await waitFor(() => expect(names()).toHaveLength(5));
    expect(screen.queryByText(/^削除候補を読み込めませんでした/)).toBeNull();
  });

  test('続きは、一度に読める 50 件まで出す', async () => {
    const { environment, requested } = serve(60);
    await open(environment);

    for (const shown of [3, 13, 23, 33, 43]) {
      await waitFor(() => expect(names()).toHaveLength(shown));
      fireEvent.click(screen.getByRole('button', { name: 'もっと見る' }));
    }
    await waitFor(() => expect(names()).toHaveLength(50));
    expect(screen.queryByRole('button', { name: 'もっと見る' })).toBeNull();
    expect(Math.max(...requested)).toBe(50);
  });

  test('保護すると一覧から外れ、次の候補が繰り上がる', async () => {
    const { environment } = serve(4);
    await open(environment);

    fireEvent.click(await screen.findByRole('button', { name: '録画1 を保護' }));

    await waitFor(() => expect(names()).toEqual(['録画2', '録画3', '録画4']));
  });

  test('保護できなければ、一覧を残して失敗を示す', async () => {
    const { environment, server } = serve(2);
    server.failing = 'DeletionCandidatesProtectMutation';
    await open(environment);

    fireEvent.click(await screen.findByRole('button', { name: '録画1 を保護' }));

    expect(await screen.findByText(/^保護できませんでした/)).toBeTruthy();
    expect(names()).toEqual(['録画1', '録画2']);
  });

  test('読み込めなければ失敗を示し、「再読み込み」で読み直す', async () => {
    const { environment, server } = serve(1);
    server.failing = 'DeletionCandidatesQuery';
    await open(environment);
    expect(await screen.findByText(/^削除候補を読み込めませんでした/)).toBeTruthy();

    server.failing = '';
    fireEvent.click(screen.getByRole('button', { name: '再読み込み' }));

    await waitFor(() => expect(names()).toEqual(['録画1']));
    expect(screen.queryByText(/^削除候補を読み込めませんでした/)).toBeNull();
  });

  test('消せる録画がなければ、そのことを示す', async () => {
    const { environment } = serve(0);
    await open(environment);

    expect(await screen.findByText('削除できる録画はありません。')).toBeTruthy();
  });

  test('閾値が 0 のプールでは、録画を自動で消さないので、読みもせず出しもしない', async () => {
    const { environment, requested } = serve(3, 0);
    await open(environment);

    await screen.findByRole('textbox', { name: /容量の閾値/ });
    expect(screen.queryByText('削除候補')).toBeNull();
    expect(requested).toEqual([]);
  });
});
