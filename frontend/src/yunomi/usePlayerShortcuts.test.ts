import { cleanup, render, renderHook } from '@testing-library/react';
import { createElement, type ReactNode } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { PlayerTileContext } from './playerTile';
import { usePlayerShortcuts } from './usePlayerShortcuts';
import { WatchHostProvider } from './WatchHost';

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

// 画面の部品にフォーカスがあるときの、スペースの扱い。jsdom は :focus-visible を入力の方法で決めないので、Chromium で計測したとおりに返す。
// Chromium は、マウスで押した部品では当てないが、その後で何かのキーを押すと、フォーカスを移さなくても当てる。
describe('部品にフォーカスがあるときのスペース', () => {
  // place は、文書 doc に部品 tag を置く。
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
      // focus は、マウスで押すか、キーボードの Tab で、部品にフォーカスを移す。
      focus: (by: 'mouse' | 'keyboard') => {
        focusVisible = by === 'keyboard';
        const from = doc.activeElement ?? doc.body;
        if (by === 'mouse') {
          element.dispatchEvent(new Event('pointerdown', { bubbles: true }));
        } else {
          from.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true }));
        }
        element.focus();
        if (by === 'keyboard') {
          element.dispatchEvent(new KeyboardEvent('keyup', { key: 'Tab', bubbles: true }));
        }
      },
      // refocus は、ダイアログを閉じたときや、ほかのウィンドウから戻ったときのように、利用者が部品を選ばずに、フォーカスを移す。
      // 直前にキーを使っていれば、Chromium は、マウスで押した部品にも :focus-visible を当てる。
      refocus: () => {
        focusVisible = true;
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
        element.dispatchEvent(new KeyboardEvent('keyup', { key, bubbles: true }));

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

  // 局を替えると、プレイヤーを作り直す。ヘッダーのボタンなど、プレイヤーの外の部品には、フォーカスが残る。
  test('プレイヤーを作り直しても、ボタンにマウスとキーボードのどちらでフォーカスを移したかを忘れない', () => {
    const togglePlay = vi.fn();
    const first = renderHook(() => usePlayerShortcuts({ togglePlay }));
    const button = place('button');
    button.focus('mouse');
    button.press('b');
    first.unmount();
    const second = renderHook(() => usePlayerShortcuts({ togglePlay }));

    expect(button.press(' ').defaultPrevented).toBe(true);
    expect(togglePlay).toHaveBeenCalledOnce();

    const other = place('button');
    other.focus('keyboard');
    second.unmount();
    renderHook(() => usePlayerShortcuts({ togglePlay }));

    expect(other.press(' ').defaultPrevented).toBe(false);
    expect(togglePlay).toHaveBeenCalledOnce();
  });

  // ライブ視聴と録画の再生を行き来する間など、プレイヤーのない画面で移したフォーカスも見分ける。
  test('プレイヤーのない間に移したフォーカスも、マウスとキーボードのどちらで移したかを見分ける', () => {
    const togglePlay = vi.fn();
    render(createElement(WatchHostProvider, null, null));
    const live = renderHook(() => usePlayerShortcuts({ togglePlay }));
    const button = place('button');
    const other = place('button');
    button.focus('keyboard');
    live.unmount();
    other.focus('mouse');
    button.focus('mouse');
    button.press('x');
    const recording = renderHook(() => usePlayerShortcuts({ togglePlay }));

    expect(button.press(' ').defaultPrevented).toBe(true);
    expect(togglePlay).toHaveBeenCalledOnce();

    recording.unmount();
    other.focus('mouse');
    button.focus('keyboard');
    renderHook(() => usePlayerShortcuts({ togglePlay }));

    expect(button.press(' ').defaultPrevented).toBe(false);
    expect(togglePlay).toHaveBeenCalledOnce();
  });

  test('プレイヤーと画面の根元を外したら、ウィンドウに付けた listener をすべて外す', () => {
    const listening = new Map<unknown, string>();
    const add = vi.spyOn(window, 'addEventListener');
    const remove = vi.spyOn(window, 'removeEventListener');
    const host = render(createElement(WatchHostProvider, null, null));
    const player = renderHook(() => usePlayerShortcuts({ togglePlay: vi.fn() }));
    const types = ['focusin', 'pointerdown', 'keydown', 'keyup'];
    for (const [type, listener] of add.mock.calls) {
      if (types.includes(type)) {
        listening.set(listener, type);
      }
    }
    expect(new Set(listening.values())).toEqual(new Set(types));
    player.unmount();
    host.unmount();
    for (const [, listener] of remove.mock.calls) {
      listening.delete(listener);
    }

    expect([...listening.values()]).toEqual([]);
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

  // ほかのウィンドウから戻ると、ブラウザは同じ部品にフォーカスを移し直す。
  test.each([{ key: 'x' }, { key: 'ArrowUp' }])(
    'マウスで押して $key を押した後に、ほかのウィンドウへ移って戻っても、再生と一時停止に使う',
    ({ key }) => {
      const togglePlay = vi.fn();
      renderHook(() => usePlayerShortcuts({ togglePlay }));
      const button = place('button');
      button.focus('mouse');
      button.press(key);
      const hasFocus = vi.spyOn(document, 'hasFocus').mockReturnValue(false);
      button.element.blur();
      hasFocus.mockReturnValue(true);
      button.refocus();

      expect(button.press(' ').defaultPrevented).toBe(true);
      expect(togglePlay).toHaveBeenCalledOnce();
    },
  );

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

  // ダイアログやメニューを閉じると、フォーカスは、開く前にフォーカスのあったボタンに戻る。
  describe.each([
    { closedBy: 'Esc', close: (button: ReturnType<typeof place>) => void button.press('Escape') },
    { closedBy: 'マウス', close: (button: ReturnType<typeof place>) => button.click() },
  ])('ダイアログを $closedBy で閉じて、フォーカスが戻ったボタン', ({ close }) => {
    test.each([
      { by: 'mouse' as const, name: 'マウスで押していたら、再生と一時停止に使う', played: true },
      { by: 'keyboard' as const, name: 'キーボードで移していたら、譲る', played: false },
    ])('$name', ({ by, played }) => {
      vi.spyOn(document, 'hasFocus').mockReturnValue(true);
      const togglePlay = vi.fn();
      renderHook(() => usePlayerShortcuts({ togglePlay }));
      const opener = place('button');
      const closer = place('button');
      opener.focus(by);
      opener.press('?');
      closer.refocus();
      close(closer);
      opener.refocus();

      expect(opener.press(' ').defaultPrevented).toBe(played);
      expect(togglePlay).toHaveBeenCalledTimes(played ? 1 : 0);
    });
  });

  test('キーで開いたダイアログのボタンには譲る', () => {
    const togglePlay = vi.fn();
    renderHook(() => usePlayerShortcuts({ togglePlay }));
    const opener = place('button');
    const closer = place('button');
    opener.focus('mouse');
    opener.press('?');
    closer.refocus();

    expect(closer.press(' ').defaultPrevented).toBe(false);
    expect(togglePlay).not.toHaveBeenCalled();
  });
});
