import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderRoute } from '../test/route';
import { Route } from './setup';

afterEach(() => {
  cleanup();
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
  const submit = await screen.findByRole('button', { name: '管理者を作る' });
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
