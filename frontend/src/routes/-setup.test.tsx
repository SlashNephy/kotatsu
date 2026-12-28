import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { authApi } from '../auth/api';
import { createTestEnvironment, renderRoute } from '../test/route';
import { Route } from './setup';

beforeEach(() => {
  vi.spyOn(authApi, 'setupStatus').mockResolvedValue({ required: true });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const fields = {
  token: 'セットアップトークン',
  username: 'ユーザー名',
  displayName: '表示名',
  password: 'パスワード',
} as const;

const strongPassword = 'みかんと猫とこたつの冬休み';

// open は初回セットアップの画面を開き、filled の欄を埋め、accept なら同意のチェックを入れる。
// パスワードの欄には password を入れる。
async function open(filled: (keyof typeof fields)[], accept: boolean, password = strongPassword) {
  await renderRoute(
    Route,
    '/setup',
    '/setup',
    createTestEnvironment(() => undefined),
  );
  const submit = await screen.findByRole('button', { name: '管理者を作成' });
  for (const key of filled) {
    fireEvent.change(screen.getByLabelText(new RegExp(`^${fields[key]}`)), {
      target: { value: key === 'password' ? password : 'value' },
    });
  }
  if (accept) {
    fireEvent.click(screen.getByRole('checkbox', { name: /免責事項に同意します/ }));
  }
  if (filled.includes('password')) {
    // 強度の判定を読み込んで、判定し終えるまで待つ。
    await screen.findByText(/^パスワードの強さ/);
  }
  return submit;
}

const all = Object.keys(fields) as (keyof typeof fields)[];

describe('初回セットアップの送るボタン', () => {
  test.each([
    { name: 'すべて埋めて同意すれば、押せる', filled: all, accept: true, disabled: false },
    { name: '同意していなければ、押せない', filled: all, accept: false, disabled: true },
    ...all.map((key) => ({
      name: `${fields[key]}が空なら、押せない`,
      filled: all.filter((k) => k !== key),
      accept: true,
      disabled: true,
    })),
  ])('$name', async ({ filled, accept, disabled }) => {
    const submit = await open(filled, accept);

    await waitFor(() => expect((submit as HTMLButtonElement).disabled).toBe(disabled));
  });

  test('パスワードが弱すぎれば、押せない', async () => {
    const submit = await open(all, true, 'password');

    await screen.findByText('このパスワードは弱すぎるので使えません');
    expect((submit as HTMLButtonElement).disabled).toBe(true);
  });
});

describe('初回セットアップの画面を開いたとき (設計書 9.2)', () => {
  test.each([
    {
      name: 'セットアップが要れば、画面を出す',
      status: () => Promise.resolve({ required: true }),
      path: '/setup',
    },
    {
      name: '管理者を作り終えていれば、ホームへ移る',
      status: () => Promise.resolve({ required: false }),
      path: '/',
    },
    {
      name: '要るかを確認できなければ、画面を出す',
      status: () => Promise.reject(new Error('offline')),
      path: '/setup',
    },
  ])('$name', async ({ status, path }) => {
    vi.spyOn(authApi, 'setupStatus').mockImplementation(status);

    const { router } = await renderRoute(
      Route,
      '/setup',
      '/setup',
      createTestEnvironment(() => undefined),
    );

    await waitFor(() => expect(router.state.location.pathname).toBe(path));
    expect(screen.queryByRole('button', { name: '管理者を作成' }) !== null).toBe(path === '/setup');
  });
});

describe('ユーザー名と表示名 (サーバーの validName と同じ条件)', () => {
  test.each([
    {
      name: '前後に空白がある',
      value: ' admin',
      error: '前後に空白が入っています。空白を削除してください',
    },
    {
      name: '64文字を超える',
      value: 'a'.repeat(65),
      error: '長すぎます。64文字までにしてください',
    },
    {
      name: '制御文字を含む',
      value: 'ad\tmin',
      error: '改行やタブなどの制御文字が入っています。制御文字を削除してください',
    },
  ])('$name なら、理由を出して押せなくする', async ({ value, error }) => {
    for (const key of ['username', 'displayName'] as const) {
      const submit = await open(all, true);
      fireEvent.change(screen.getByLabelText(new RegExp(`^${fields[key]}`)), {
        target: { value },
      });

      expect(await screen.findByText(error)).toBeTruthy();
      expect((submit as HTMLButtonElement).disabled).toBe(true);
      cleanup();
    }
  });

  test('64文字ちょうどなら、押せる', async () => {
    const submit = await open(all, true);
    fireEvent.change(screen.getByLabelText(/^ユーザー名/), { target: { value: 'あ'.repeat(64) } });

    await waitFor(() => expect((submit as HTMLButtonElement).disabled).toBe(false));
  });
});
