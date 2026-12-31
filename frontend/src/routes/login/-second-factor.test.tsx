import { cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderRoute } from '../../test/route';
import { Route } from './second-factor';

afterEach(() => {
  cleanup();
});

// open はパスワードを確認した応答の methods を付けて、第二要素の画面を開く。methods が undefined なら、画面を直接開く。
async function open(methods: string[] | undefined) {
  const search =
    methods === undefined
      ? ''
      : `?${new URLSearchParams({ methods: JSON.stringify(methods) }).toString()}`;
  await renderRoute(
    Route,
    '/login/second-factor',
    `/login/second-factor${search}`,
    createTestEnvironment(() => undefined),
  );
  await screen.findByRole('button', { name: 'ログイン' });
}

describe('ログインの第二要素 (#2341)', () => {
  test.each([
    {
      name: 'リカバリーコードが残っていれば、切り替えのボタンを出す',
      methods: ['totp', 'recovery_code'],
      shown: true,
    },
    {
      name: 'リカバリーコードを使い切っていれば、切り替えのボタンを出さない',
      methods: ['totp'],
      shown: false,
    },
    {
      name: '画面を直接開いたときは、切り替えのボタンを出す',
      methods: undefined,
      shown: true,
    },
  ])('$name', async ({ methods, shown }) => {
    await open(methods);

    expect(screen.queryByRole('button', { name: 'リカバリーコードを使う' }) !== null).toBe(shown);
  });
});

describe('認証アプリのコードの欄 (#2626)', () => {
  test('パスキーがなければ最初の欄へフォーカスを移し、欄のグループに上の説明を結び付け、欄には何桁目かの名前を付ける', async () => {
    await open(['totp']);

    const group = screen.getByRole('group', { name: '認証アプリのコード' });
    const description = screen.getByText(/認証アプリに表示されている/);
    expect(group.getAttribute('aria-describedby')).toBe(description.id);
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: '1桁目' }));
    expect(screen.getByRole('textbox', { name: '6桁目' })).toBeTruthy();
    expect(screen.queryByRole('textbox', { name: 'PinInput' })).toBeNull();
  });

  test('6 桁の数字がそろっている間だけ、ログインのボタンを押せる (#3114)', async () => {
    await open(['totp']);
    const digit = (n: number) => screen.getByRole('textbox', { name: `${n}桁目` });
    const disabled = () =>
      screen.getByRole('button', { name: 'ログイン' }).hasAttribute('disabled');

    for (const n of [1, 2, 3, 4, 5]) {
      fireEvent.change(digit(n), { target: { value: String(n) } });
    }
    expect(disabled()).toBe(true);
    fireEvent.change(digit(6), { target: { value: '6' } });
    expect(disabled()).toBe(false);

    // 途中の桁を消しても、後ろの桁は残る。
    fireEvent.change(digit(3), { target: { value: '' } });
    expect(disabled()).toBe(true);
    fireEvent.change(digit(3), { target: { value: '3' } });
    expect(disabled()).toBe(false);
  });
});

test('パスキーがあれば、コードの欄へフォーカスを移さない (#2626)', async () => {
  await open(['passkey', 'totp']);

  expect(screen.getByRole('textbox', { name: '1桁目' })).toBeTruthy();
  expect(document.activeElement).not.toBe(screen.getByRole('textbox', { name: '1桁目' }));
});
