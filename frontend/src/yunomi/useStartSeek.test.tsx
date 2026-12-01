import { renderHook } from '@testing-library/react';
import { describe, expect, test, vi } from 'vitest';

import { useStartSeek } from './useStartSeek';

// renderStartSeek は、URL の位置 initial で開いたプレイヤーに useStartSeek を描く。
function renderStartSeek(initial: number | undefined) {
  const seek = vi.fn();
  const hook = renderHook(({ start }: { start: number | undefined }) => useStartSeek(start, seek), {
    initialProps: { start: initial },
  });

  return { seek, ...hook };
}

describe('useStartSeek', () => {
  test.each([
    { name: '位置を渡されて開いても、開いたときはシークしない', initial: 120, next: [] },
    { name: '位置を渡されずに開いても、開いたときはシークしない', initial: undefined, next: [] },
    {
      name: '開いたままで別の位置を渡されたら、その位置へシークする (#2393)',
      initial: 120,
      next: [300],
      want: [300],
    },
    {
      name: '位置を渡されずに開いた後で位置を渡されたら、その位置へシークする',
      initial: undefined,
      next: [300],
      want: [300],
    },
    { name: '同じ位置のままなら、シークしない', initial: 120, next: [120] },
    { name: '位置がなくなっても、シークしない', initial: 120, next: [undefined] },
    {
      name: '位置がなくなった後で、開いたときの位置を渡されたら、その位置へシークする',
      initial: 120,
      next: [undefined, 120],
      want: [120],
    },
  ])('$name', ({ initial, next, want = [] }) => {
    const { seek, rerender } = renderStartSeek(initial);
    for (const start of next) {
      rerender({ start });
    }

    expect(seek.mock.calls.map(([seconds]) => seconds)).toEqual(want);
  });
});
