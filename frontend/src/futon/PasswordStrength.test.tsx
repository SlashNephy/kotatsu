import { cleanup, renderHook, waitFor } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';

import { usePasswordStrength } from './PasswordStrength';

// 判定の辞書を読み込めない (デプロイの後に古いチャンクを読みにいった、など) ことにする。
vi.mock('../password/zxcvbn', () => {
  throw new Error('failed to load');
});

afterEach(cleanup);

test('判定の辞書を読み込めなければ、送るのを止めず、サーバーに判定を任せる', async () => {
  const { result } = renderHook(() => usePasswordStrength('password', []));

  await waitFor(() => expect(result.current.acceptable).toBe(true));
  expect(result.current.strength).toBeNull();
});

test('判定の辞書を読み込めなくても、空のパスワードは送れない', async () => {
  const { result, rerender } = renderHook(({ password }) => usePasswordStrength(password, []), {
    initialProps: { password: 'password' },
  });
  await waitFor(() => expect(result.current.acceptable).toBe(true));

  rerender({ password: '' });

  expect(result.current.acceptable).toBe(false);
});
