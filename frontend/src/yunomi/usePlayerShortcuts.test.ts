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
        createElement(PlayerTileContext.Provider, { value: { active, tune: () => {} } }, children);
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

// 画面の部品にフォーカスがあるときの、スペースの扱い。jsdom は :focus-visible を入力の方法で決めないので、Chromium で計測したとおりに返す。
// Chromium は、マウスで押した部品では当てないが、その後で何かのキーを押すと、フォーカスを移さなくても当てる。
describe('部品にフォーカスがあるときのスペース', () => {
  // place は、文書 doc に部品 tag を置く。focus は、focusVisible が当たるかどうかを決めてからフォーカスを移す。
  function place(tag: string, doc = document) {
    const element = doc.createElement(tag);
    element.tabIndex = 0;
    doc.body.append(element);
    let focusVisible = false;
    vi.spyOn(element, 'matches').mockImplementation(
      (selector) => selector === ':focus-visible' && focusVisible,
    );

    return {
      element,
      focus: (by: 'mouse' | 'keyboard') => {
        focusVisible = by === 'keyboard';
        element.focus();
      },
      // click は、フォーカスのある部品を、マウスで押す。
      click: () => {
        element.dispatchEvent(new Event('pointerdown', { bubbles: true }));
      },
      // press は、部品がキーを受けたことにする。
      press: (key: string) => {
        focusVisible = true;
        const event = new KeyboardEvent('keydown', { key, cancelable: true, bubbles: true });
        element.dispatchEvent(event);

        return event;
      },
    };
  }

  afterEach(() => {
    vi.restoreAllMocks();
    document.body.replaceChildren();
  });

  test('キーボードでフォーカスを移したボタンでは、ボタンに譲る', () => {
    const togglePlay = vi.fn();
    renderHook(() => usePlayerShortcuts({ togglePlay }));
    const button = place('button');
    button.focus('keyboard');

    expect(button.press(' ').defaultPrevented).toBe(false);
    expect(togglePlay).not.toHaveBeenCalled();
    // ボタンを押すキーではないので、譲らない。
    expect(button.press('k').defaultPrevented).toBe(true);
    expect(togglePlay).toHaveBeenCalledOnce();
  });

  test('別のウィンドウのボタンにも譲る', () => {
    const iframe = document.createElement('iframe');
    document.body.append(iframe);
    const pip = iframe.contentWindow!;
    const togglePlay = vi.fn();
    renderHook(() => usePlayerShortcuts({ togglePlay }, pip));
    const button = place('button', pip.document);
    button.focus('keyboard');

    expect(button.press(' ').defaultPrevented).toBe(false);
    expect(togglePlay).not.toHaveBeenCalled();
  });

  test('画面を開く前からキーボードのフォーカスがあったボタンにも譲る', () => {
    const togglePlay = vi.fn();
    const button = place('button');
    button.focus('keyboard');
    renderHook(() => usePlayerShortcuts({ togglePlay }));

    expect(button.press(' ').defaultPrevented).toBe(false);
    expect(togglePlay).not.toHaveBeenCalled();
  });

  test('キーボードでフォーカスを移したボタンも、マウスで押し直した後は、再生と一時停止に使う', () => {
    const togglePlay = vi.fn();
    renderHook(() => usePlayerShortcuts({ togglePlay }));
    const button = place('button');
    button.focus('keyboard');
    button.click();

    expect(button.press(' ').defaultPrevented).toBe(true);
    expect(togglePlay).toHaveBeenCalledOnce();
  });

  test('別のウィンドウを開いても、元のウィンドウのボタンをマウスで押したことを忘れない', () => {
    const iframe = document.createElement('iframe');
    document.body.append(iframe);
    const pip = iframe.contentWindow!;
    const togglePlay = vi.fn();
    const { rerender } = renderHook(({ view }) => usePlayerShortcuts({ togglePlay }, view), {
      initialProps: { view: null as Window | null },
    });
    const button = place('button');
    button.focus('mouse');
    button.press('x');
    rerender({ view: pip });
    const other = place('button', pip.document);
    other.focus('keyboard');

    expect(button.press(' ').defaultPrevented).toBe(true);
    expect(togglePlay).toHaveBeenCalledOnce();
    expect(other.press(' ').defaultPrevented).toBe(false);
    expect(togglePlay).toHaveBeenCalledOnce();
  });

  test('マウスで押したボタンでは、ほかのキーを押した後も、再生と一時停止に使う', () => {
    const togglePlay = vi.fn();
    renderHook(() => usePlayerShortcuts({ togglePlay }));
    const button = place('button');
    button.focus('mouse');
    button.press('x');

    expect(button.press(' ').defaultPrevented).toBe(true);
    expect(togglePlay).toHaveBeenCalledOnce();
  });

  test('スペースで押せない部品では、キーボードでフォーカスを移しても、再生と一時停止に使う', () => {
    const togglePlay = vi.fn();
    renderHook(() => usePlayerShortcuts({ togglePlay }));
    const slider = place('div');
    slider.focus('keyboard');

    expect(slider.press(' ').defaultPrevented).toBe(true);
    expect(togglePlay).toHaveBeenCalledOnce();
  });

  // ほかのウィンドウから戻ると、ブラウザは同じ部品にフォーカスを移し直す。直前にキーを使っていると、マウスで押した部品にも当てる。
  test('マウスで押した後に、ほかのウィンドウへ移って戻っても、再生と一時停止に使う', () => {
    const togglePlay = vi.fn();
    renderHook(() => usePlayerShortcuts({ togglePlay }));
    const button = place('button');
    button.focus('mouse');
    const hasFocus = vi.spyOn(document, 'hasFocus').mockReturnValue(false);
    button.element.blur();
    hasFocus.mockReturnValue(true);
    button.focus('keyboard');

    expect(button.press(' ').defaultPrevented).toBe(true);
    expect(togglePlay).toHaveBeenCalledOnce();
  });

  test('マウスで押したボタンから離れ、キーボードで戻ったら、ボタンに譲る', () => {
    const togglePlay = vi.fn();
    renderHook(() => usePlayerShortcuts({ togglePlay }));
    const button = place('button');
    button.focus('mouse');
    vi.spyOn(document, 'hasFocus').mockReturnValue(true);
    button.element.blur();
    button.focus('keyboard');

    expect(button.press(' ').defaultPrevented).toBe(false);
    expect(togglePlay).not.toHaveBeenCalled();
  });
});
