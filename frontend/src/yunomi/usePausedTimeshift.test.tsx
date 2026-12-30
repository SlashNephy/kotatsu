import { act, renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { RelayEnvironmentProvider } from 'react-relay';
import { Environment, Network, RecordSource, Store } from 'relay-runtime';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { mediaOf } from './playerMedia';
import { extendIntervalMs, pausedLimitMs, usePausedTimeshift } from './usePausedTimeshift';

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

// open は、ライブ視聴を開く。requests は、録り続けるよう求めたサービス。extended は、その応答。
function open(extended = true) {
  const requests: string[] = [];
  const environment = new Environment({
    network: Network.create((_, variables) => {
      requests.push(variables['serviceId'] as string);

      return Promise.resolve({ data: { extendTimeshiftWatch: extended } });
    }),
    store: new Store(new RecordSource()),
  });
  const video = document.createElement('video');
  const media = mediaOf(video);
  const { unmount } = renderHook(() => usePausedTimeshift('Service:1', media), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <RelayEnvironmentProvider environment={environment}>{children}</RelayEnvironmentProvider>
    ),
  });
  const fire = (type: string) => act(() => void video.dispatchEvent(new Event(type)));
  const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

  return { requests, video, unmount, fire, advance };
}

describe('usePausedTimeshift', () => {
  test('一時停止している間だけ、決めた間隔で録り続けるよう求める', async () => {
    const { requests, fire, advance } = open();
    await advance(extendIntervalMs * 2);
    expect(requests).toEqual([]);

    fire('pause');
    await advance(extendIntervalMs * 2);
    expect(requests).toEqual(['Service:1', 'Service:1']);

    fire('play');
    await advance(extendIntervalMs * 2);
    expect(requests).toHaveLength(2);
  });

  test('上限の時間を過ぎたら求めるのをやめ、もう一度止めたら数え直す', async () => {
    const { requests, fire, advance } = open();
    fire('pause');
    await advance(pausedLimitMs * 2);
    expect(requests).toHaveLength(pausedLimitMs / extendIntervalMs);

    fire('play');
    fire('pause');
    await advance(extendIntervalMs);
    expect(requests).toHaveLength(pausedLimitMs / extendIntervalMs + 1);
  });

  test('録っていないサービスでは、1 回で求めるのをやめる', async () => {
    const { requests, fire, advance } = open(false);
    fire('pause');
    await advance(extendIntervalMs * 3);

    expect(requests).toHaveLength(1);
  });

  test('画面を閉じたら、求めるのをやめる', async () => {
    const { requests, unmount, fire, advance } = open();
    fire('pause');
    unmount();
    await advance(extendIntervalMs * 3);

    expect(requests).toEqual([]);
  });
});
