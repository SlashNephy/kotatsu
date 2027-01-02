import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderRoute } from '../../test/route';
import { fetchQuery } from 'react-relay';

import { formatBytes } from '../../futon';
import storageQueryNode from './__generated__/storageQuery.graphql';
import { Route } from './storage';

afterEach(cleanup);

const gb = 1e9;

// serve は、空き容量が 100 GB、閾値が 10 GB のプールを返し、プールの保存を sent に積む環境を作る。
// 見つからない録画などの欄の問い合わせには、応えずに待たせる。
// saved.minFree は、保存してある閾値。書き換えて画面を読み直すと、ほかの管理者が変えたときの値になる。
function serve() {
  const saved = { minFree: 10 * gb };
  const sent: unknown[] = [];
  const environment = createTestEnvironment((request, variables) => {
    if (request.name === 'storagePoolMutation') {
      sent.push(variables.input);

      return {
        data: {
          updateStoragePool: {
            id: 'main',
            priority: 0,
            minFreeBytes: 10 * gb,
            deletionOrder: 'OLDEST_FIRST',
          },
        },
      };
    }
    if (request.name === 'storageCaptureMutation') {
      sent.push(variables.input);

      return { data: { updateSystemSettings: { captureMinFreeBytes: 5 * gb } } };
    }
    if (request.name !== 'storageQuery') {
      return undefined;
    }

    return {
      data: {
        systemSettings: { captureMinFreeBytes: gb },
        systemStatus: {
          pools: [
            {
              id: 'main',
              path: '/rec',
              priority: 0,
              minFreeBytes: saved.minFree,
              deletionOrder: 'OLDEST_FIRST',
              freeBytes: 100 * gb,
              totalBytes: 1000 * gb,
            },
          ],
        },
      },
    };
  });

  return { environment, sent, saved };
}

describe('保存先プールの空き容量の閾値 (#1740)', () => {
  test('今の空き容量までなら、欄を離れたらすぐ保存する', async () => {
    const { environment, sent } = serve();
    await renderRoute(Route, '/admin/storage', '/admin/storage', environment);
    const minFree = await screen.findByRole('textbox', { name: /容量の閾値/ });
    fireEvent.change(minFree, { target: { value: '50' } });

    await act(async () => fireEvent.blur(minFree));
    await screen.findByRole('status');

    expect(sent).toEqual([{ minFreeBytes: 50 * gb }]);
  });

  test('今の空き容量を超えるなら、確かめてから保存し、やめたら保存してある値に戻す', async () => {
    const { environment, sent } = serve();
    await renderRoute(Route, '/admin/storage', '/admin/storage', environment);
    const minFree = await screen.findByRole('textbox', { name: /容量の閾値/ });
    fireEvent.change(minFree, { target: { value: '200' } });

    await act(async () => fireEvent.blur(minFree));

    expect(sent).toEqual([]);
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'キャンセル' })));
    expect(screen.getByRole('textbox', { name: /容量の閾値/ })).toHaveProperty('value', '10');

    fireEvent.change(screen.getByRole('textbox', { name: /容量の閾値/ }), {
      target: { value: '200' },
    });
    await act(async () => fireEvent.blur(screen.getByRole('textbox', { name: /容量の閾値/ })));
    await act(async () => fireEvent.click(screen.getByRole('button', { name: '保存する' })));
    await screen.findByRole('status');

    expect(sent).toEqual([{ minFreeBytes: 200 * gb }]);
  });

  // ask は、今の空き容量を超える閾値を入れ、確認を出す。
  const ask = async () => {
    const minFree = await screen.findByRole('textbox', { name: /容量の閾値/ });
    fireEvent.change(minFree, { target: { value: '200' } });
    await act(async () => fireEvent.keyDown(minFree, { key: 'Enter' }));
    expect(screen.getByRole('button', { name: '保存する' })).toBeTruthy();

    return minFree;
  };

  test('書き換えずに欄を離れても、確認は残る', async () => {
    const { environment, sent } = serve();
    await renderRoute(Route, '/admin/storage', '/admin/storage', environment);
    const minFree = await ask();

    await act(async () => fireEvent.blur(minFree));
    await act(async () => fireEvent.click(screen.getByRole('button', { name: '保存する' })));

    expect(sent).toEqual([{ minFreeBytes: 200 * gb }]);
  });

  test('確認の間にほかの管理者が閾値を変えたら、確認を取り下げ、変わった値を出す', async () => {
    const { environment, sent, saved } = serve();
    await renderRoute(Route, '/admin/storage', '/admin/storage', environment);
    const minFree = await ask();

    saved.minFree = 20 * gb;
    await act(async () => {
      await fetchQuery(environment, storageQueryNode, {}).toPromise();
    });

    expect(minFree).toHaveProperty('value', '20');
    await waitFor(() => expect(screen.queryByRole('button', { name: '保存する' })).toBeNull());
    expect(sent).toEqual([]);
  });
});

describe('「再読み込み」の途中と失敗 (#2555)', () => {
  test('読み直している間はボタンを読み込み中にし、失敗したら前の値を残して失敗を示し、もう一度押せば読み直す', async () => {
    // 1 回目は空き容量 100 GB、2 回目 (読み直し) は止めておいて失敗させ、3 回目は 200 GB を返す。
    let calls = 0;
    let failSecond: (error: Error) => void = () => undefined;
    const pool = (freeBytes: number) => ({
      data: {
        systemSettings: { captureMinFreeBytes: gb },
        systemStatus: {
          pools: [
            {
              id: 'main',
              path: '/rec',
              priority: 0,
              minFreeBytes: 10 * gb,
              deletionOrder: 'OLDEST_FIRST',
              freeBytes,
              totalBytes: 1000 * gb,
            },
          ],
        },
      },
    });
    const environment = createTestEnvironment((request) => {
      if (request.name !== 'storageQuery') {
        return undefined;
      }
      calls++;
      if (calls === 2) {
        return new Promise<Error>((resolve) => {
          failSecond = resolve;
        });
      }

      return pool(calls === 1 ? 100 * gb : 200 * gb);
    });
    await renderRoute(Route, '/admin/storage', '/admin/storage', environment);
    expect(await screen.findByText(new RegExp(formatBytes(100 * gb)))).toBeTruthy();
    const button = screen.getByRole('button', { name: '再読み込み' });

    fireEvent.click(button);
    expect(button.getAttribute('aria-busy')).toBe('true');
    // 読み直している間は、続けて押せない。
    expect(button.hasAttribute('disabled') || button.getAttribute('data-loading') === 'true').toBe(
      true,
    );

    await act(async () => failSecond(new Error('failed')));
    expect(
      await screen.findByText('読み直せませんでした。表示しているのは、前に読んだ値です'),
    ).toBeTruthy();
    expect(screen.getByText(new RegExp(formatBytes(100 * gb)))).toBeTruthy();
    expect(button.getAttribute('aria-busy')).not.toBe('true');

    fireEvent.click(button);
    expect(await screen.findByText(new RegExp(formatBytes(200 * gb)))).toBeTruthy();
    expect(
      screen.queryByText('読み直せませんでした。表示しているのは、前に読んだ値です'),
    ).toBeNull();
  });

  // serveSequence は、storageQuery の n 回目の問い合わせに respond(n) で応える環境を作る。
  function serveSequence(respond: (call: number) => unknown) {
    let calls = 0;
    return createTestEnvironment((request) => {
      if (request.name !== 'storageQuery') {
        return undefined;
      }
      calls++;

      return respond(calls) as never;
    });
  }
  const pools = (freeBytes: number) => ({
    data: {
      systemSettings: { captureMinFreeBytes: gb },
      systemStatus: {
        pools: [
          {
            id: 'main',
            path: '/rec',
            priority: 0,
            minFreeBytes: 10 * gb,
            deletionOrder: 'OLDEST_FIRST',
            freeBytes,
            totalBytes: 1000 * gb,
          },
        ],
      },
    },
  });
  const failedText = '読み直せませんでした。表示しているのは、前に読んだ値です';

  test('失敗した後に、ほかの経路で新しい値が出たら、失敗の表示を消す', async () => {
    const environment = serveSequence((call) =>
      call === 2 ? new Error('failed') : pools(call === 1 ? 100 * gb : 300 * gb),
    );
    await renderRoute(Route, '/admin/storage', '/admin/storage', environment);
    await screen.findByText(new RegExp(formatBytes(100 * gb)));
    fireEvent.click(screen.getByRole('button', { name: '再読み込み' }));
    expect(await screen.findByText(failedText)).toBeTruthy();

    // データの変更の通知などで、画面のクエリが読み直されたことにする。
    await act(() => fetchQuery(environment, storageQueryNode, {}).toPromise());

    expect(await screen.findByText(new RegExp(formatBytes(300 * gb)))).toBeTruthy();
    expect(screen.queryByText(failedText)).toBeNull();
  });
});

describe('録画を削除する順 (#3274)', () => {
  test('選んだ順だけを保存する', async () => {
    const { environment, sent } = serve();
    await renderRoute(Route, '/admin/storage', '/admin/storage', environment);
    fireEvent.click(await screen.findByRole('combobox', { name: /録画を削除する順/ }));

    await act(async () =>
      fireEvent.click(await screen.findByRole('option', { name: '視聴済みから' })),
    );
    await screen.findByRole('status');

    expect(sent).toEqual([{ deletionOrder: 'WATCHED_FIRST' }]);
  });

  test('録画を自動で削除しないプールでは出さない', async () => {
    const { environment, saved } = serve();
    saved.minFree = 0;
    await renderRoute(Route, '/admin/storage', '/admin/storage', environment);
    await screen.findByRole('textbox', { name: /容量の閾値/ });

    expect(screen.queryByRole('combobox', { name: /録画を削除する順/ })).toBeNull();
  });
});

describe('キャプチャを残さなくする空き容量 (#2826)', () => {
  test('GB で入力し、バイトで保存する', async () => {
    const { environment, sent } = serve();
    await renderRoute(Route, '/admin/storage', '/admin/storage', environment);
    const minFree = await screen.findByRole('textbox', {
      name: /キャプチャを残さなくする空き容量/,
    });
    expect(minFree).toHaveProperty('value', '1');
    fireEvent.change(minFree, { target: { value: '5' } });

    await act(async () => fireEvent.blur(minFree));
    await screen.findByRole('status');

    expect(sent).toEqual([{ captureMinFreeBytes: 5 * gb }]);
  });
});
