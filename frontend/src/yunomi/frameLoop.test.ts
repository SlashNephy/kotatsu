import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { startFrameLoop } from './frameLoop';

// frames は、ウィンドウの requestAnimationFrame を差し替え、予約した callback を手で走らせる。
function frames(view: Window) {
  const pending = new Map<number, FrameRequestCallback>();
  let next = 0;
  const request = vi
    .spyOn(view, 'requestAnimationFrame')
    .mockImplementation((callback: FrameRequestCallback) => {
      next += 1;
      pending.set(next, callback);

      return next;
    });
  const cancel = vi.spyOn(view, 'cancelAnimationFrame').mockImplementation((handle: number) => {
    pending.delete(handle);
  });
  const flush = (now: number) => {
    const callbacks = [...pending.values()];
    pending.clear();
    for (const callback of callbacks) {
      callback(now);
    }
  };

  return { pending, request, cancel, flush };
}

// openWindow は、Document Picture-in-Picture の別のウィンドウの代わりに、同じオリジンの iframe のウィンドウを開く。
function openWindow(): Window {
  const iframe = document.createElement('iframe');
  document.body.append(iframe);

  return iframe.contentWindow!;
}

describe('startFrameLoop', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
    document.body.replaceChildren();
  });

  test('要素を映しているウィンドウの requestAnimationFrame で、画面の書き換えごとに呼ぶ', () => {
    const pip = openWindow();
    const main = frames(window);
    const other = frames(pip);
    const element = pip.document.createElement('canvas');
    pip.document.body.append(element);
    const callback = vi.fn();

    const stop = startFrameLoop(element, callback);
    other.flush(16);
    other.flush(32);

    expect(callback.mock.calls).toEqual([[16], [32]]);
    expect(main.request).not.toHaveBeenCalled();
    stop();
  });

  // #2334: 元のタブを隠すと、元のウィンドウの requestAnimationFrame は止まる。別のウィンドウへ移した要素は、移った先で描き続ける。
  test('要素を別のウィンドウへ移したら、元のウィンドウが止まっていても、移った先で予約し直す', () => {
    const pip = openWindow();
    const main = frames(window);
    const other = frames(pip);
    const element = document.createElement('canvas');
    document.body.append(element);
    const callback = vi.fn();

    const stop = startFrameLoop(element, callback);
    expect(main.pending.size).toBe(1);
    pip.document.body.append(element);
    vi.advanceTimersByTime(500);

    expect(main.cancel).toHaveBeenCalledOnce();
    expect(main.pending.size).toBe(0);
    other.flush(16);
    expect(callback).toHaveBeenCalledWith(16);
    stop();
  });

  test('別のウィンドウから戻したら、元のウィンドウで予約し直す', () => {
    const pip = openWindow();
    const main = frames(window);
    const other = frames(pip);
    const element = pip.document.createElement('canvas');
    pip.document.body.append(element);
    const callback = vi.fn();

    const stop = startFrameLoop(element, callback);
    document.body.append(element);
    vi.advanceTimersByTime(500);
    main.flush(16);

    expect(other.cancel).toHaveBeenCalledOnce();
    expect(callback).toHaveBeenCalledWith(16);
    stop();
  });

  test('止めたら、予約したウィンドウで取り消し、もう呼ばない', () => {
    const pip = openWindow();
    frames(window);
    const other = frames(pip);
    const element = pip.document.createElement('canvas');
    pip.document.body.append(element);
    const callback = vi.fn();

    const stop = startFrameLoop(element, callback);
    stop();
    other.flush(16);
    vi.advanceTimersByTime(500);

    expect(other.cancel).toHaveBeenCalledOnce();
    expect(other.pending.size).toBe(0);
    expect(callback).not.toHaveBeenCalled();
  });

  test('呼んだ中で止めたら、次を予約しない', () => {
    const main = frames(window);
    const element = document.createElement('canvas');
    document.body.append(element);
    let stop = () => {};
    const callback = vi.fn(() => stop());

    stop = startFrameLoop(element, callback);
    main.flush(16);

    expect(callback).toHaveBeenCalledOnce();
    expect(main.pending.size).toBe(0);
  });
});
