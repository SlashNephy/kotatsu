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

  // stubPushManager は、購読を 1 つだけ持つブラウザの代わりをする。仕様のとおり、公開鍵の違う購読が残っていると、subscribe は失敗する。
  function stubPushManager(existing: BufferSource | null) {
    const bytes = (key: BufferSource) => String(new Uint8Array(key as ArrayBuffer));
    let count = 0;
    const create = (key: BufferSource) => {
      const endpoint = `https://push.example/${++count}`;

      return {
        endpoint,
        options: { applicationServerKey: new Uint8Array(key as ArrayBuffer).buffer },
        toJSON: () => ({ endpoint, keys: { p256dh: 'p256dh', auth: 'auth' } }),
        unsubscribe: () => {
          current = null;

          return Promise.resolve(true);
        },
      };
    };
    let current: ReturnType<typeof create> | null = existing === null ? null : create(existing);
    const pushManager = {
      getSubscription: () => Promise.resolve(current),
      subscribe: ({ applicationServerKey }: { applicationServerKey: BufferSource }) => {
        if (
          current !== null &&
          bytes(current.options.applicationServerKey) !== bytes(applicationServerKey)
        ) {
          return Promise.reject(new DOMException('different key', 'InvalidStateError'));
        }
        current ??= create(applicationServerKey);

        return Promise.resolve(current);
      },
    };
    vi.stubGlobal('Notification', { requestPermission: () => Promise.resolve('granted') });
    vi.stubGlobal('navigator', { serviceWorker: { ready: Promise.resolve({ pushManager }) } });
  }

  test.each([
    { name: '購読がなければ、新しく購読する', existing: null, want: 'https://push.example/1' },
    {
      name: '同じ公開鍵の購読が残っていれば、それを使う',
      existing: new Uint8Array([1, 2, 3]),
      want: 'https://push.example/1',
    },
    {
      name: 'サーバーの公開鍵が変わる前の購読が残っていれば、解除して購読し直す',
      existing: new Uint8Array([9, 9, 9]),
      want: 'https://push.example/2',
    },
  ])('$name', async ({ existing, want }) => {
    stubPushManager(existing);

    await expect(subscribe('AQID')).resolves.toEqual({
      endpoint: want,
      p256dh: 'p256dh',
      auth: 'auth',
    });
  });
});
