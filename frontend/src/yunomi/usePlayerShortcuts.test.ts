import { cleanup, renderHook } from '@testing-library/react';
import { createElement, type ReactNode } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { PlayerTileContext } from './playerTile';
import { usePlayerShortcuts } from './usePlayerShortcuts';

afterEach(() => {
  cleanup();
});

function press(key: string): KeyboardEvent {
  const event = new KeyboardEvent('keydown', { key, cancelable: true });
  window.dispatchEvent(event);

  return event;
}

describe('usePlayerShortcuts', () => {
  test('今使える操作は、キーで呼び、ブラウザの既定の動きを止める', () => {
    const togglePlay = vi.fn();
    renderHook(() => usePlayerShortcuts({ togglePlay }));

    const event = press(' ');
    expect(togglePlay).toHaveBeenCalledOnce();
    expect(event.defaultPrevented).toBe(true);
  });

  // #2925: 並べた画面では、アクティブな枚だけがキーを受ける。
  test.each([
    { active: true, called: true },
    { active: false, called: false },
  ])(
    '並べた画面の枚は、アクティブなときだけキーを受ける (active: $active)',
    ({ active, called }) => {
      const togglePlay = vi.fn();
      const wrapper = ({ children }: { children: ReactNode }) =>
        createElement(
          PlayerTileContext.Provider,
          { value: { active, tune: () => {}, fullscreenTarget: null } },
          children,
        );
      renderHook(() => usePlayerShortcuts({ togglePlay }), { wrapper });

      const event = press(' ');
      expect(togglePlay).toHaveBeenCalledTimes(called ? 1 : 0);
      expect(event.defaultPrevented).toBe(called);
    },
  );

  test('今使えない操作のキーは、ブラウザに任せる', () => {
    // データ放送を出している間のライブのように、シークを使えない画面。
    const togglePlay = vi.fn();
    renderHook(() => usePlayerShortcuts({ togglePlay }));

    const event = press('ArrowLeft');
    expect(togglePlay).not.toHaveBeenCalled();
    expect(event.defaultPrevented).toBe(false);
  });

  test('描き直して使える操作が変わったら、新しい操作を呼ぶ', () => {
    const seekBackward = vi.fn();
    const { rerender } = renderHook(({ commands }) => usePlayerShortcuts(commands), {
      initialProps: { commands: {} as Parameters<typeof usePlayerShortcuts>[0] },
    });
    rerender({ commands: { seekBackward } });

    press('ArrowLeft');
    expect(seekBackward).toHaveBeenCalledOnce();
  });

  // #2395: Document Picture-in-Picture では、プレイヤーを別のウィンドウへ移すので、そのウィンドウに来たキーも受ける。
  test('別のウィンドウに来たキーも受け、そのウィンドウの文字の欄のキーは受けない', () => {
    const iframe = document.createElement('iframe');
    document.body.append(iframe);
    const pip = iframe.contentWindow as Window & typeof globalThis;
    const input = pip.document.createElement('input');
    pip.document.body.append(input);
    const toggleMute = vi.fn();
    renderHook(() => usePlayerShortcuts({ toggleMute }, pip));

    const event = new pip.KeyboardEvent('keydown', { key: 'm', cancelable: true });
    pip.dispatchEvent(event);
    input.dispatchEvent(
      new pip.KeyboardEvent('keydown', { key: 'm', cancelable: true, bubbles: true }),
    );

    expect(toggleMute).toHaveBeenCalledOnce();
    expect(event.defaultPrevented).toBe(true);
    iframe.remove();
  });

  test('別のウィンドウを閉じた後は、元のウィンドウのキーだけを受ける', () => {
    const iframe = document.createElement('iframe');
    document.body.append(iframe);
    const pip = iframe.contentWindow as Window & typeof globalThis;
    const toggleMute = vi.fn();
    const { rerender } = renderHook(({ view }) => usePlayerShortcuts({ toggleMute }, view), {
      initialProps: { view: pip as Window | null },
    });
    rerender({ view: null });

    pip.dispatchEvent(new pip.KeyboardEvent('keydown', { key: 'm', cancelable: true }));
    press('m');

    expect(toggleMute).toHaveBeenCalledOnce();
    iframe.remove();
  });
});
