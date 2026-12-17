import { renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import useWatchPositionSaverLibraryMutation from './__generated__/useWatchPositionSaverLibraryMutation.graphql';
import useWatchPositionSaverMutation from './__generated__/useWatchPositionSaverMutation.graphql';
import { useLibraryPositionSaver, useWatchPositionSaver } from './useWatchPositionSaver';

// saved は、モックの mutation に渡った再生位置 (ミリ秒)。
const saved: number[] = [];

vi.mock('react-relay', () => ({
  graphql: () => ({}),
  useMutation: () => [
    ({ variables }: { variables: { positionMs: number } }) => {
      saved.push(variables.positionMs);
    },
    false,
  ],
}));

beforeEach(() => vi.useFakeTimers());
afterEach(() => {
  saved.length = 0;
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('useWatchPositionSaver', () => {
  test('開いた直後は保存せず、再生中はしばらくごとに、止めたらその位置を保存する', () => {
    let position = 0;
    const { rerender } = renderHook(
      ({ playing }) => useWatchPositionSaver('rec', () => position, playing),
      {
        initialProps: { playing: false },
      },
    );
    // 開いた直後は、まだ位置が決まっていないので保存しない。
    expect(saved).toEqual([]);

    rerender({ playing: true });
    position = 20;
    vi.advanceTimersByTime(15_000);
    expect(saved).toEqual([20_000]);

    // 1 秒も動いていなければ、保存し直さない。
    position = 20.4;
    rerender({ playing: false });
    expect(saved).toEqual([20_000]);

    rerender({ playing: true });
    position = 33;
    rerender({ playing: false });
    expect(saved).toEqual([20_000, 33_000]);
  });
});

describe('タブを閉じるときの保存', () => {
  test('録画は、録画の mutation を keepalive で送る', () => {
    const fetch = vi.fn(() => Promise.resolve(new Response('{}')));
    vi.stubGlobal('fetch', fetch);
    renderHook(() => useWatchPositionSaver('rec', () => 50, true));

    window.dispatchEvent(new Event('pagehide'));
    expect(fetch).toHaveBeenCalledTimes(1);
    const [, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
    expect(init.keepalive).toBe(true);
    expect(JSON.parse(init.body as string)).toEqual({
      documentId: useWatchPositionSaverMutation.params.id,
      variables: { id: 'rec', positionMs: 50_000 },
    });
  });
});

describe('useLibraryPositionSaver', () => {
  test('ライブラリのファイルも、止めたら保存し、タブを閉じるときはライブラリの mutation を keepalive で送る', () => {
    const fetch = vi.fn(() => Promise.resolve(new Response('{}')));
    vi.stubGlobal('fetch', fetch);
    let position = 0;
    const { rerender } = renderHook(
      ({ playing }) => useLibraryPositionSaver('file', () => position, playing),
      { initialProps: { playing: true } },
    );
    position = 42;
    rerender({ playing: false });
    expect(saved).toEqual([42_000]);

    position = 50;
    window.dispatchEvent(new Event('pagehide'));
    expect(fetch).toHaveBeenCalledTimes(1);
    const [, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
    expect(init.keepalive).toBe(true);
    expect(JSON.parse(init.body as string)).toEqual({
      documentId: useWatchPositionSaverLibraryMutation.params.id,
      variables: { id: 'file', positionMs: 50_000 },
    });
  });
});
