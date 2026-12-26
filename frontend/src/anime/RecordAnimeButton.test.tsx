import { notifications } from '@mantine/notifications';
import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createTestEnvironment, renderWithRouter } from '../test/route';
import { RecordAnimeButton } from './RecordAnimeButton';

afterEach(() => {
  vi.useRealTimers();
  act(() => notifications.clean());
  cleanup();
});

// record は、記録先が destination を返すボタンを押し、出た通知の文 message を待ってから、10 秒進める。
async function record(destination: object, message: string | RegExp) {
  await renderWithRouter(
    <RecordAnimeButton input={{ tid: 1, episode: 5, title: 'こたつの作品' }} label="第5話を記録" />,
    createTestEnvironment(() => ({
      data: {
        recordAnimeEpisodesNow: {
          destinations: [
            {
              destination: 'ANNICT',
              recorded: 0,
              failed: 0,
              queued: 0,
              reason: null,
              ...destination,
            },
          ],
        },
      },
    })),
  );
  const button = await screen.findByRole('button', { name: '第5話を記録' });
  vi.useFakeTimers();
  await act(async () => {
    fireEvent.click(button);
    await vi.advanceTimersByTimeAsync(100);
  });
  expect(screen.getByText(message)).toBeDefined();
  await act(async () => vi.advanceTimersByTimeAsync(10_000));
}

describe('RecordAnimeButton の結果の通知', () => {
  test('記録できなかった理由は、閉じるまで残す', async () => {
    await record({ failed: 1, reason: 'こたつの理由' }, /こたつの理由/);

    expect(screen.getByText(/こたつの理由/)).toBeDefined();
  });

  test('記録したことは、しばらくすると閉じる', async () => {
    await record({ recorded: 1 }, /記録しました/);

    expect(screen.queryByText(/記録しました/)).toBeNull();
  });
});
