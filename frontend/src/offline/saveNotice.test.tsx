import { MantineProvider } from '@mantine/core';
import { Notifications, notifications } from '@mantine/notifications';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import i18next from '../i18n';
import { saveWithNotice } from './saveNotice';
import { cancelSave, type SaveResult, type SaveSource } from './store';

// 保存そのものは store.test.ts で確認するので、ここでは結果だけを差し替える。
const { finish, saveRecording } = vi.hoisted(() => {
  const finish: { current: (result: unknown) => void } = { current: () => {} };

  return {
    finish,
    saveRecording: vi.fn(
      () =>
        new Promise((resolve) => {
          finish.current = resolve;
        }),
    ),
  };
});
vi.mock('./store', () => ({
  saveRecording,
  cancelSave: vi.fn(),
  useOfflineRecordings: () => ({
    states: new Map([['rec-1', { kind: 'saving', received: 1_000_000, total: 4_000_000 }]]),
  }),
}));

const source = { id: 'rec-1', name: 'こたつの時間' } as SaveSource;

const start = async () => {
  await act(async () => {
    void saveWithNotice(i18next.t, source);
    await Promise.resolve();
  });
};
const settle = async (result: SaveResult) => {
  await act(async () => {
    finish.current(result);
    await Promise.resolve();
  });
};

beforeEach(() => {
  render(
    <MantineProvider env="test">
      <Notifications />
    </MantineProvider>,
  );
});

afterEach(() => {
  act(() => {
    notifications.clean();
  });
  cleanup();
});

describe('saveWithNotice', () => {
  test('進み具合の通知から中止でき、中止したら通知を消す', async () => {
    await start();

    expect(await screen.findByText('こたつの時間')).toBeTruthy();
    expect(screen.getByText('端末に保存しています（1.0 MB / 4.0 MB）')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '中止' }));
    expect(cancelSave).toHaveBeenCalledWith('rec-1');
    await settle({ kind: 'canceled' });
    await vi.waitFor(() => expect(screen.queryByText('こたつの時間')).toBeNull());
  });

  test.each<{ name: string; result: SaveResult; want: string }>([
    {
      name: '保存し終えたら、大きさを出す',
      result: { kind: 'saved', size: 4_000_000 },
      want: '端末に保存しました（4.0 MB）',
    },
    {
      name: '空きが足りなければ、理由を出す',
      result: { kind: 'error', reason: 'quota' },
      want: '端末の空きが足りないため、保存できませんでした',
    },
  ])('$name', async ({ result, want }) => {
    await start();
    await settle(result);

    // 進み具合の通知を積まずに、差し替える。
    expect(await screen.findByText(want)).toBeTruthy();
    expect(screen.getAllByText('こたつの時間')).toHaveLength(1);
    expect(screen.queryByRole('button', { name: '中止' })).toBeNull();
  });

  test('進み具合の通知を閉じても、結果は出し直す', async () => {
    await start();
    fireEvent.click(await screen.findByRole('button', { name: '閉じる' }));
    await vi.waitFor(() => expect(screen.queryByText('こたつの時間')).toBeNull());
    await settle({ kind: 'error', reason: 'failed' });

    expect(
      await screen.findByText('保存できませんでした。時間をおいてやり直してください'),
    ).toBeTruthy();
  });
});
