import { act, cleanup, fireEvent, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import type { DemoRoot } from '../../demo';
import { createDemoEnvironment, createFailingEnvironment, renderRoute } from '../../test/route';
import { Route } from './$serviceId';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('TimeshiftPage', () => {
  test('エラーの後に別のサービスへ移ると、エラーの表示を消して読み直す (#1453)', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    // 1 つ目は読み込みに失敗する。2 つ目は、応答を返さず読み込み中のままにする。
    const { environment, requested } = createFailingEnvironment('Service:1');
    const { router } = await renderRoute(
      Route,
      '/timeshift/$serviceId',
      '/timeshift/Service:1',
      environment,
    );
    expect(
      await screen.findByText('読み込めませんでした。時間をおいてやり直してください。'),
    ).toBeTruthy();

    await act(() =>
      router.navigate({ to: '/timeshift/$serviceId', params: { serviceId: 'Service:2' } }),
    );

    expect(screen.queryByText('読み込めませんでした。時間をおいてやり直してください。')).toBeNull();
    expect(requested.some((variables) => variables.includes('Service:2'))).toBe(true);
  });
});

describe('録画に残す (設計書 5.7)', () => {
  const startAt = '2026-12-24T10:00:00.000Z';

  // open は、番組が 1 つあるバッファの一覧を開き、「録画に残す」を押す。昇格した番組の始まりの時刻を requested に入れる。
  const open = async (endAt: string | null) => {
    const requested: unknown[] = [];
    const environment = createDemoEnvironment((root: DemoRoot) => ({
      node: async (args: { id: string }) => {
        const field = root['node'];
        const node: unknown = typeof field === 'function' ? await field(args) : field;

        return {
          ...(node as object),
          timeshiftPrograms: () => [
            { name: '朝のニュース', startAt, endAt, fromStart: true, promoting: false },
          ],
        };
      },
      promoteTimeshiftProgram: (args: { startAt: unknown }) => {
        requested.push(args.startAt);

        return { recording: { id: 'Recording:1' }, reservation: null };
      },
    }));
    await renderRoute(Route, '/timeshift/$serviceId', '/timeshift/Service:1024', environment);
    fireEvent.click(await screen.findByRole('button', { name: '録画に残す' }));

    return { requested, dialog: within(await screen.findByRole('dialog')) };
  };

  test('確認するまで昇格せず、キャンセルすれば何もしない', async () => {
    const { requested, dialog } = await open('2026-12-24T11:00:00.000Z');
    expect(requested).toEqual([]);

    fireEvent.click(dialog.getByRole('button', { name: 'キャンセル' }));

    expect(screen.queryByRole('dialog')).toBeNull();
    expect(requested).toEqual([]);
    expect(screen.getByRole('button', { name: '録画に残す' })).toBeTruthy();
  });

  test('確認すると昇格し、ボタンの代わりに録画中と出す', async () => {
    const { requested, dialog } = await open('2026-12-24T11:00:00.000Z');

    fireEvent.click(dialog.getByRole('button', { name: '録画に残す' }));

    expect(await screen.findByText('録画中')).toBeTruthy();
    expect(requested).toHaveLength(1);
    expect(screen.queryByRole('button', { name: '録画に残す' })).toBeNull();
  });

  test('放送中の番組では、予約を作ることを示す', async () => {
    const { dialog } = await open(null);

    expect(dialog.getByText('予約を作成し、放送の終わりまで録画します。')).toBeTruthy();
  });
});
