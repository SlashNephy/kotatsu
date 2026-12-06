import { afterEach, describe, expect, test, vi } from 'vitest';

import { base64urlToBytes, PushPermissionError, subscribe } from './push';

describe('base64urlToBytes', () => {
  test.each([
    { name: '詰め物のない base64url', value: 'AQID_-8', want: [1, 2, 3, 255, 239] },
    { name: '4 の倍数の長さ', value: 'AAEC', want: [0, 1, 2] },
  ])('$name', ({ value, want }) => {
    expect([...base64urlToBytes(value)]).toEqual(want);
  });
});

describe('subscribe', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  test.each([
    { name: '拒否されたら、拒否として失敗する', permission: 'denied' as const },
    { name: '許可を求めて閉じられたら、閉じられたとして失敗する', permission: 'default' as const },
  ])('$name', async ({ permission }) => {
    vi.stubGlobal('Notification', { requestPermission: () => Promise.resolve(permission) });

    const error = await subscribe('AQID').catch((e: unknown) => e);

    expect(error).toBeInstanceOf(PushPermissionError);
    expect((error as PushPermissionError).permission).toBe(permission);
  });
});
