import { act, renderHook } from '@testing-library/react';
import { describe, expect, test } from 'vitest';

import { replayRate, replaying, useReplaySlowly } from './replaySlowly';

describe('replaying', () => {
  test.each([
    { name: '区間がなければ、聞き直さない', range: null, position: 100, want: false },
    { name: '戻した位置では、聞き直す', range: { from: 96, until: 99 }, position: 96, want: true },
    {
      name: 'シークが少し手前に着いても、聞き直す',
      range: { from: 96, until: 99 },
      position: 95.2,
      want: true,
    },
    {
      name: '区間の終わりの手前では、聞き直す',
      range: { from: 96, until: 99 },
      position: 98.9,
      want: true,
    },
    {
      name: '区間の終わりに着いたら、聞き直しを終える',
      range: { from: 96, until: 99 },
      position: 99,
      want: false,
    },
    {
      name: '戻る前の位置では、聞き直さない',
      range: { from: 96, until: 99 },
      position: 100,
      want: false,
    },
  ])('$name', ({ range, position, want }) => {
    expect(replaying(range, position)).toBe(want);
  });
});

describe('replayRate', () => {
  test.each([
    { name: '等速では、0.5 倍にする', rate: 1, want: 0.5 },
    { name: '倍速でも、0.5 倍にする', rate: 2, want: 0.5 },
    { name: '0.5 倍より遅い速さは、そのままにする', rate: 0.25, want: 0.25 },
  ])('$name', ({ rate, want }) => {
    expect(replayRate(rate)).toBe(want);
  });
});

describe('useReplaySlowly', () => {
  test('4 秒戻した位置から 3 秒を、聞き直しの区間にする', () => {
    const { result } = renderHook(() => useReplaySlowly());
    expect(result.current.range).toBeNull();

    let target = 0;
    act(() => {
      target = result.current.start(100);
    });
    expect(target).toBe(96);
    expect(result.current.range).toEqual({ from: 96, until: 99 });
  });

  test('聞き直しの間にもう一度始めると、そのときの位置から区間を数え直す', () => {
    const { result } = renderHook(() => useReplaySlowly());
    act(() => {
      result.current.start(100);
    });
    let target = 0;
    act(() => {
      target = result.current.start(97);
    });
    expect(target).toBe(93);
    expect(result.current.range).toEqual({ from: 93, until: 96 });
  });

  test('録画の始まりより手前へは戻さない', () => {
    const { result } = renderHook(() => useReplaySlowly());
    let target = -1;
    act(() => {
      target = result.current.start(2.5);
    });
    expect(target).toBe(0);
    expect(result.current.range).toEqual({ from: 0, until: 3 });
  });

  test('やめると、区間をなくす', () => {
    const { result } = renderHook(() => useReplaySlowly());
    act(() => {
      result.current.start(100);
    });
    act(() => result.current.cancel());
    expect(result.current.range).toBeNull();
  });
});
