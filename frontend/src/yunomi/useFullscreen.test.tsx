import { act, renderHook } from '@testing-library/react';
import { createElement, type ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { saveFullscreenLandscape } from './landscapeLock';
import { PlayerTileContext } from './playerTile';
import { useFullscreen } from './useFullscreen';
import { unfillWindow } from './windowFill';

const lock = vi.fn((_orientation: string) => Promise.resolve());
const unlock = vi.fn();
let fullscreenElement: Element | null = null;

// setFullscreen は、全画面の要素を変え、ブラウザと同じく fullscreenchange を送る。
function setFullscreen(element: Element | null) {
  fullscreenElement = element;
  document.dispatchEvent(new Event('fullscreenchange'));
}

beforeEach(() => {
  vi.stubGlobal('screen', { orientation: { lock, unlock } });
  Object.defineProperty(document, 'fullscreenElement', {
    configurable: true,
    get: () => fullscreenElement,
  });
  localStorage.clear();
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
  fullscreenElement = null;
});

// renderFullscreen は、全画面にできる要素を包んだ useFullscreen を描く。
function renderFullscreen() {
  const box = document.createElement('div');
  box.requestFullscreen = vi.fn(() => {
    setFullscreen(box);

    return Promise.resolve();
  });

  return renderHook(() => useFullscreen({ current: box }));
}

describe('useFullscreen の横向きの固定 (#1599)', () => {
  test('全画面にしたら横向きに固定し、抜けたら外す', async () => {
    const { result } = renderFullscreen();

    await act(async () => result.current.toggle());
    expect(result.current.active).toBe(true);
    expect(lock).toHaveBeenCalledWith('landscape');

    act(() => setFullscreen(null));
    expect(result.current.active).toBe(false);
    expect(unlock).toHaveBeenCalledOnce();
  });

  test('設定で切っていれば、固定しない', async () => {
    saveFullscreenLandscape(localStorage, false);
    const { result } = renderFullscreen();

    await act(async () => result.current.toggle());
    expect(result.current.active).toBe(true);
    expect(lock).not.toHaveBeenCalled();
  });

  test('全画面のまま画面を離れても、固定を外す', async () => {
    const { result, unmount } = renderFullscreen();
    await act(async () => result.current.toggle());

    unmount();
    expect(unlock).toHaveBeenCalledOnce();
  });
});

// renderInFrame は、視聴の画面の外枠 (frame) の中のプレイヤー (box) を描く。inside が false なら、外枠の外に置く。
function renderInFrame(inside = true) {
  const frame = document.createElement('div');
  const box = document.createElement('div');
  (inside ? frame : document.body).append(box);
  document.body.append(frame);
  for (const element of [frame, box]) {
    element.requestFullscreen = vi.fn(() => {
      setFullscreen(element);

      return Promise.resolve();
    });
  }
  const view = renderHook(() => useFullscreen({ current: box }, frame));

  return { ...view, frame, box };
}

describe('useFullscreen の全画面にする要素 (#2812)', () => {
  afterEach(() => {
    document.body.replaceChildren();
  });

  test.each([
    { name: '外枠の中のプレイヤーは、外枠を全画面にする', inside: true, want: 'frame' },
    { name: '外枠の外のプレイヤーは、プレイヤーを全画面にする', inside: false, want: 'box' },
  ])('$name', async ({ inside, want }) => {
    const { result, frame, box } = renderInFrame(inside);

    await act(async () => result.current.toggle());
    expect(fullscreenElement).toBe(want === 'frame' ? frame : box);
  });

  test('外枠がなければ、プレイヤーを全画面にする', async () => {
    const { result } = renderFullscreen();

    await act(async () => result.current.toggle());
    expect(fullscreenElement).not.toBeNull();
    expect(result.current.active).toBe(true);
  });

  test('作り直したプレイヤーは、全画面のまま描き始める', () => {
    fullscreenElement = document.createElement('div');
    const { result } = renderHook(() => useFullscreen({ current: null }));

    expect(result.current.active).toBe(true);
  });

  test('外枠が全画面のままプレイヤーを作り直しても、横向きの固定を外さない', async () => {
    const { result, unmount } = renderInFrame();
    await act(async () => result.current.toggle());

    unmount();
    expect(unlock).not.toHaveBeenCalled();
  });
});

describe('useFullscreen の別のウィンドウ (#2812)', () => {
  test('プレイヤーを移したウィンドウの全画面を見る', () => {
    const other = document.implementation.createHTMLDocument('pip');
    let otherFullscreen: Element | null = null;
    Object.defineProperty(other, 'fullscreenElement', {
      configurable: true,
      get: () => otherFullscreen,
    });
    const { result } = renderHook(() => useFullscreen({ current: null }, null, other));
    expect(result.current.active).toBe(false);

    act(() => {
      otherFullscreen = other.createElement('div');
      other.dispatchEvent(new Event('fullscreenchange'));
    });
    expect(result.current.active).toBe(true);
  });
});

describe('useFullscreen の全画面の代わり (#2775)', () => {
  test('全画面の API が使えなければ、ウィンドウいっぱいに広げ、もう一度押すか Esc で戻す', async () => {
    // 外枠が画面から外れたら戻すので、文書に入れておく。
    const box = document.createElement('div');
    document.body.append(box);
    box.style.cssText = 'color: red;';
    const { result } = renderHook(() => useFullscreen({ current: box }));

    await act(async () => result.current.toggle());
    expect(result.current.active).toBe(true);
    expect(box.style.position).toBe('fixed');

    act(() => {
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    });
    expect(result.current.active).toBe(false);
    expect(box.style.cssText).toBe('color: red;');

    await act(async () => result.current.toggle());
    await act(async () => result.current.toggle());
    expect(result.current.active).toBe(false);
    expect(box.style.position).toBe('');
  });

  test('全画面を拒まれたら、理由をコンソールに出し、ウィンドウいっぱいに広げる', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
    const box = document.createElement('div');
    document.body.append(box);
    box.requestFullscreen = vi.fn(() => Promise.reject(new TypeError('not allowed')));
    const { result } = renderHook(() => useFullscreen({ current: box }));

    await act(async () => result.current.toggle());
    expect(warn).toHaveBeenCalledOnce();
    expect(result.current.active).toBe(true);
    expect(box.style.position).toBe('fixed');
    warn.mockRestore();
    await act(async () => result.current.toggle());
    expect(box.style.position).toBe('');
  });

  test('広げたままプレイヤーを作り直しても (局を替えたとき)、広げたままにし、外枠が外れたら戻す', async () => {
    const frame = document.createElement('div');
    document.body.append(frame);
    const first = renderHook(() => useFullscreen({ current: frame }));
    await act(async () => first.result.current.toggle());
    first.unmount();
    await act(async () => new Promise((resolve) => setTimeout(resolve, 0)));

    const second = renderHook(() => useFullscreen({ current: frame }));
    expect(second.result.current.active).toBe(true);
    expect(frame.style.position).toBe('fixed');

    frame.remove();
    second.unmount();
    await act(async () => new Promise((resolve) => setTimeout(resolve, 0)));
    expect(frame.style.position).toBe('');
  });
});

describe('useFullscreen の並べた画面 (#2925)', () => {
  // tile は、並べた画面の 1 枚の全画面を描く。
  function tile() {
    const box = document.createElement('div');
    document.body.append(box);
    box.requestFullscreen = vi.fn(() => {
      setFullscreen(box);

      return Promise.resolve();
    });
    const wrapper = ({ children }: { children: ReactNode }) =>
      createElement(
        PlayerTileContext.Provider,
        { value: { active: true, tune: () => {}, fullscreenTarget: null } },
        children,
      );

    return renderHook(() => useFullscreen({ current: box }), { wrapper });
  }

  afterEach(() => {
    document.body.replaceChildren();
  });

  test('ほかの枚を全画面にしている間、この枚は全画面とみなさない', async () => {
    const first = tile();
    const second = tile();

    await act(async () => first.result.current.toggle());
    expect(first.result.current.active).toBe(true);
    expect(second.result.current.active).toBe(false);
  });

  test('ほかの枚を広げている間に押したら、その枚を戻して、この枚を広げる', async () => {
    Object.defineProperty(document, 'fullscreenEnabled', { configurable: true, value: false });
    const first = tile();
    const second = tile();

    await act(async () => first.result.current.toggle());
    expect(first.result.current.active).toBe(true);
    expect(second.result.current.active).toBe(false);
    await act(async () => second.result.current.toggle());
    expect(first.result.current.active).toBe(false);
    expect(second.result.current.active).toBe(true);
    await act(async () => second.result.current.toggle());
    expect(second.result.current.active).toBe(false);
    Object.defineProperty(document, 'fullscreenEnabled', { configurable: true, value: true });
  });
});

describe('useFullscreen のウィンドウいっぱいの表示 (#3327)', () => {
  // renderFillable は、全画面の API が使える端末で、文書に入れたプレイヤーを描く。
  function renderFillable(doc?: Document) {
    const box = document.createElement('div');
    document.body.append(box);
    const requestFullscreen = vi.fn(() => {
      setFullscreen(box);

      return Promise.resolve();
    });
    box.requestFullscreen = requestFullscreen;
    const view = renderHook(() => useFullscreen({ current: box }, null, doc));

    return { ...view, box, requestFullscreen };
  }

  beforeEach(() => {
    Object.defineProperty(document, 'fullscreenEnabled', { configurable: true, value: true });
    Object.defineProperty(document, 'exitFullscreen', {
      configurable: true,
      value: vi.fn(() => {
        setFullscreen(null);

        return Promise.resolve();
      }),
    });
  });

  afterEach(() => {
    // 途中で失敗しても、広げた表示を次のテストに残さない。
    unfillWindow();
    Reflect.deleteProperty(document, 'fullscreenEnabled');
    Reflect.deleteProperty(document, 'exitFullscreen');
    document.body.replaceChildren();
  });

  test('全画面にせずに広げ、もう一度押すか Esc で戻す', async () => {
    const { result, box, requestFullscreen } = renderFillable();

    await act(async () => result.current.toggleWindowFill?.());
    expect(result.current).toMatchObject({ active: true, windowFilled: true });
    expect(requestFullscreen).not.toHaveBeenCalled();
    expect(box.style.position).toBe('fixed');

    await act(async () => result.current.toggleWindowFill?.());
    expect(result.current).toMatchObject({ active: false, windowFilled: false });

    await act(async () => result.current.toggleWindowFill?.());
    act(() => {
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    });
    expect(result.current).toMatchObject({ active: false, windowFilled: false });
    expect(box.style.position).toBe('');
  });

  test('広げている間は、ページのスクロールバーを隠し、戻したら元に戻す', async () => {
    document.documentElement.style.overflow = 'clip';
    const { result } = renderFillable();

    await act(async () => result.current.toggleWindowFill?.());
    expect(document.documentElement.style.overflow).toBe('hidden');
    await act(async () => result.current.toggleWindowFill?.());
    expect(document.documentElement.style.overflow).toBe('clip');
    document.documentElement.style.overflow = '';
  });

  test('広げている間に全画面を押したら、広げた表示を戻して全画面にする', async () => {
    const { result, box } = renderFillable();

    await act(async () => result.current.toggleWindowFill?.());
    await act(async () => result.current.toggle());
    expect(fullscreenElement).toBe(box);
    expect(result.current).toMatchObject({ active: true, windowFilled: false });
    expect(box.style.position).toBe('');
  });

  test('全画面の間に押したら、全画面を抜けて広げる', async () => {
    const { result, box } = renderFillable();

    await act(async () => result.current.toggle());
    await act(async () => result.current.toggleWindowFill?.());
    expect(fullscreenElement).toBeNull();
    expect(result.current).toMatchObject({ active: true, windowFilled: true });
    expect(box.style.position).toBe('fixed');
  });

  test('全画面の API が使えなければ、全画面の操作と同じになるので、操作を出さない', () => {
    Object.defineProperty(document, 'fullscreenEnabled', { configurable: true, value: false });
    const { result } = renderFillable();

    expect(result.current.toggleWindowFill).toBeNull();
  });

  test('広げたまま別のウィンドウに出したら、元のウィンドウの表示を戻す', async () => {
    const box = document.createElement('div');
    document.body.append(box);
    const { result, rerender } = renderHook(
      ({ doc }: { doc: Document }) => useFullscreen({ current: box }, box, doc),
      { initialProps: { doc: document } },
    );
    await act(async () => result.current.toggleWindowFill?.());
    expect(result.current.windowFilled).toBe(true);

    rerender({ doc: document.implementation.createHTMLDocument('pip') });
    expect(result.current).toMatchObject({ active: false, windowFilled: false });
    expect(box.style.position).toBe('');
    expect(document.documentElement.style.overflow).toBe('');
  });

  test('全画面を拒まれて広げている間に押したら、縮めず、利用者が選んだ表示にする', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
    const { result, box, requestFullscreen } = renderFillable();
    requestFullscreen.mockImplementationOnce(() => Promise.reject(new TypeError('not allowed')));
    await act(async () => result.current.toggle());
    expect(result.current).toMatchObject({ active: true, windowFilled: false });

    await act(async () => result.current.toggleWindowFill?.());
    expect(result.current).toMatchObject({ active: true, windowFilled: true });
    expect(box.style.position).toBe('fixed');
    warn.mockRestore();
  });

  test('全画面を抜ける間にプレイヤーが外れたら、広げない', async () => {
    const { result, box } = renderFillable();
    await act(async () => result.current.toggle());

    await act(async () => {
      result.current.toggleWindowFill?.();
      box.remove();
    });
    expect(result.current.windowFilled).toBe(false);
    expect(document.documentElement.style.overflow).toBe('');
  });

  test('別のウィンドウに出している間は、操作を出さない', () => {
    const { result } = renderFillable(document.implementation.createHTMLDocument('pip'));

    expect(result.current.toggleWindowFill).toBeNull();
  });
});
