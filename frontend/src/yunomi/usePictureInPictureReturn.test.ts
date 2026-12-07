import { cleanup, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { usePictureInPictureReturn } from './usePictureInPictureReturn';

afterEach(cleanup);

describe('usePictureInPictureReturn', () => {
  test.each([
    { name: '出していなければ呼ばない', steps: [false, false], want: 0 },
    { name: '出しただけでは呼ばない', steps: [false, true, true], want: 0 },
    { name: '戻ったら 1 回呼ぶ', steps: [false, true, false, false], want: 1 },
    { name: '出したまま開いた画面でも、戻ったら呼ぶ', steps: [true, false], want: 1 },
    { name: '出して戻すたびに呼ぶ', steps: [false, true, false, true, false], want: 2 },
  ])('$name', ({ steps, want }) => {
    const onReturn = vi.fn<() => void>();
    const [first = false, ...rest] = steps;
    const { rerender } = renderHook(({ open }) => usePictureInPictureReturn(open, onReturn), {
      initialProps: { open: first },
    });
    for (const open of rest) {
      rerender({ open });
    }

    expect(onReturn).toHaveBeenCalledTimes(want);
  });

  test('戻ったときは、最後に渡した onReturn を呼ぶ', () => {
    const stale = vi.fn<() => void>();
    const latest = vi.fn<() => void>();
    const { rerender } = renderHook(
      ({ open, onReturn }) => usePictureInPictureReturn(open, onReturn),
      { initialProps: { open: true, onReturn: stale } },
    );
    rerender({ open: true, onReturn: latest });
    rerender({ open: false, onReturn: latest });

    expect(stale).not.toHaveBeenCalled();
    expect(latest).toHaveBeenCalledTimes(1);
  });

  test('一時停止したまま戻ったら、再生を始めるまで待つ', () => {
    const onReturn = vi.fn<() => void>();
    const video = document.createElement('video');
    const { rerender } = renderHook(
      ({ open }) => usePictureInPictureReturn(open, onReturn, video),
      { initialProps: { open: true } },
    );
    rerender({ open: false });
    expect(onReturn).not.toHaveBeenCalled();

    video.dispatchEvent(new Event('play'));
    video.dispatchEvent(new Event('play'));
    expect(onReturn).toHaveBeenCalledTimes(1);
  });

  test('再生を始める前にまた出したら、待つのをやめる', () => {
    const onReturn = vi.fn<() => void>();
    const video = document.createElement('video');
    const { rerender } = renderHook(
      ({ open }) => usePictureInPictureReturn(open, onReturn, video),
      { initialProps: { open: true } },
    );
    rerender({ open: false });
    rerender({ open: true });
    video.dispatchEvent(new Event('play'));

    expect(onReturn).not.toHaveBeenCalled();
  });

  test('再生したまま戻ったら、待たずに呼ぶ', () => {
    const onReturn = vi.fn<() => void>();
    const video = document.createElement('video');
    Object.defineProperty(video, 'paused', { value: false });
    const { rerender } = renderHook(
      ({ open }) => usePictureInPictureReturn(open, onReturn, video),
      { initialProps: { open: true } },
    );
    rerender({ open: false });

    expect(onReturn).toHaveBeenCalledTimes(1);
  });
});
