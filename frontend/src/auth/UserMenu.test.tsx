import { MantineProvider } from '@mantine/core';
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { Suspense } from 'react';
import { RelayEnvironmentProvider } from 'react-relay';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import { countOfflineRecordings, removeAllOfflineRecordings } from '../offline/store';
import { createTestEnvironment } from '../test/route';
import { authApi } from './api';
import { UserMenu } from './UserMenu';

vi.mock('../offline/store', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../offline/store')>()),
  countOfflineRecordings: vi.fn(),
  removeAllOfflineRecordings: vi.fn(),
}));

beforeEach(() => {
  // ログインの画面へ移さないよう、応答を返さずに待たせる。
  vi.spyOn(authApi, 'logout').mockReturnValue(new Promise(() => {}));
  vi.mocked(removeAllOfflineRecordings).mockResolvedValue();
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  vi.restoreAllMocks();
});

// requestLogout は、端末に置いた録画が counts のときに、メニューの「ログアウト」を押す。
async function requestLogout(counts: { saved: number; saving: number }) {
  vi.mocked(countOfflineRecordings).mockResolvedValue(counts);
  const environment = createTestEnvironment(() => ({
    data: {
      viewer: { id: 'VXNlcjox', displayName: 'みかん', username: 'mikan', avatarUrl: null },
      version: { version: '2026.12.1', revision: null, modified: false, latestRelease: null },
    },
  }));
  const router = createRouter({
    routeTree: createRootRoute({ component: UserMenu }),
    history: createMemoryHistory(),
  });
  render(
    <MantineProvider env="test">
      <RelayEnvironmentProvider environment={environment}>
        <Suspense>
          <RouterProvider router={router} />
        </Suspense>
      </RelayEnvironmentProvider>
    </MantineProvider>,
  );
  fireEvent.click(await screen.findByRole('button', { name: 'みかん' }));
  const item = await screen.findByRole('menuitem', { name: 'ログアウト' });
  await act(async () => fireEvent.click(item));
}

describe('UserMenu のログアウト', () => {
  test('端末に録画がなければ、尋ねずにログアウトする', async () => {
    await requestLogout({ saved: 0, saving: 0 });

    await waitFor(() => expect(authApi.logout).toHaveBeenCalledOnce());
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  test('保存している途中のものだけでも、ログアウトの前に尋ねる', async () => {
    await requestLogout({ saved: 0, saving: 2 });

    const dialog = await screen.findByRole('dialog');
    expect(dialog.textContent).toContain('2件の録画を保存している途中です');
    expect(dialog.textContent).not.toContain('録画が保存されています');
    expect(authApi.logout).not.toHaveBeenCalled();
  });

  test('保存し終えたものと途中のものがあれば、両方の件数を出す', async () => {
    await requestLogout({ saved: 3, saving: 1 });

    const dialog = await screen.findByRole('dialog');
    expect(dialog.textContent).toContain('3件の録画が保存されています');
    expect(dialog.textContent).toContain('1件の録画を保存している途中です');
  });

  test('「消してログアウト」は、端末の録画を消し終えてからログアウトする', async () => {
    let removed = () => {};
    vi.mocked(removeAllOfflineRecordings).mockReturnValue(
      new Promise((resolve) => {
        removed = resolve;
      }),
    );
    await requestLogout({ saved: 0, saving: 1 });

    fireEvent.click(await screen.findByRole('button', { name: '消してログアウト' }));
    await waitFor(() => expect(removeAllOfflineRecordings).toHaveBeenCalledOnce());
    expect(authApi.logout).not.toHaveBeenCalled();
    await act(async () => removed());

    await waitFor(() => expect(authApi.logout).toHaveBeenCalledOnce());
  });

  test('「残してログアウト」は、端末の録画に触れずにログアウトする', async () => {
    await requestLogout({ saved: 0, saving: 1 });

    fireEvent.click(await screen.findByRole('button', { name: '残してログアウト' }));

    await waitFor(() => expect(authApi.logout).toHaveBeenCalledOnce());
    expect(removeAllOfflineRecordings).not.toHaveBeenCalled();
  });
});
