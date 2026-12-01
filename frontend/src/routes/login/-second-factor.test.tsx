import { cleanup, screen } from '@testing-library/react';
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
