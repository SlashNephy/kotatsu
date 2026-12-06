import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderRoute } from '../../test/route';
import { formatBytes } from '../../futon';
import { Route } from './storage';

afterEach(cleanup);

const gb = 1e9;

// serve は、空き容量が 100 GB、閾値が 10 GB のプールを返し、プールの保存を sent に積む環境を作る。
// 見つからない録画などの欄の問い合わせには、応えずに待たせる。
function serve() {
  const sent: unknown[] = [];
  const environment = createTestEnvironment((request, variables) => {
    if (request.name === 'storagePoolMutation') {
      sent.push(variables.input);

      return {
        data: { updateStoragePool: { id: 'main', priority: 0, minFreeBytes: 10 * gb } },
      };
    }
    if (request.name !== 'storageQuery') {
      return undefined;
    }

    return {
      data: {
        systemStatus: {
          pools: [
            {
              id: 'main',
              path: '/rec',
              priority: 0,
              minFreeBytes: 10 * gb,
              freeBytes: 100 * gb,
              totalBytes: 1000 * gb,
            },
          ],
        },
      },
    };
  });

  return { environment, sent };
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
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'やめる' })));
    expect(screen.getByRole('textbox', { name: /容量の閾値/ })).toHaveProperty('value', '10');

    fireEvent.change(screen.getByRole('textbox', { name: /容量の閾値/ }), {
      target: { value: '200' },
    });
    await act(async () => fireEvent.blur(screen.getByRole('textbox', { name: /容量の閾値/ })));
    await act(async () => fireEvent.click(screen.getByRole('button', { name: '保存する' })));
    await screen.findByRole('status');

    expect(sent).toEqual([{ minFreeBytes: 200 * gb }]);
  });
});

describe('「読み直す」の途中と失敗 (#2555)', () => {
  test('読み直している間はボタンを読み込み中にし、失敗したら前の値を残して失敗を示し、もう一度押せば読み直す', async () => {
    // 1 回目は空き容量 100 GB、2 回目 (読み直し) は止めておいて失敗させ、3 回目は 200 GB を返す。
    let calls = 0;
    let failSecond: (error: Error) => void = () => undefined;
    const pool = (freeBytes: number) => ({
      data: {
        systemStatus: {
          pools: [
            {
              id: 'main',
              path: '/rec',
              priority: 0,
              minFreeBytes: 10 * gb,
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
    const button = screen.getByRole('button', { name: '読み直す' });

    fireEvent.click(button);
    expect(button.getAttribute('aria-busy')).toBe('true');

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
});
