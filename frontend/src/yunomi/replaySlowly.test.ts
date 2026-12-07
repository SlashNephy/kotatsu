import { act, renderHook } from '@testing-library/react';
import { describe, expect, test } from 'vitest';

import { replayRate, replaying, useReplaySlowly } from './replaySlowly';

describe('replaying', () => {
  test.each([
    { name: '区間がなければ、聞き直さない', range: null, position: 100, want: false },
    {
      name: '戻した位置では、聞き直す',
      range: { from: 96, until: 99, entered: false },
      position: 96,
      want: true,
    },
    {
      name: 'シークが少し手前に着いても、聞き直す',
      range: { from: 96, until: 99, entered: false },
      position: 95.2,
      want: true,
    },
    {
      name: '区間の終わりの手前では、聞き直す',
      range: { from: 96, until: 99, entered: false },
      position: 98.9,
      want: true,
    },
    {
      name: '区間の終わりに着いたら、聞き直しを終える',
      range: { from: 96, until: 99, entered: false },
      position: 99,
      want: false,
    },
    {
      name: '戻した位置より 1 秒を超えて手前では、聞き直さない',
      range: { from: 96, until: 99, entered: false },
      position: 94.9,
      want: false,
    },
    {
      name: '戻る前の位置では、聞き直さない',
      range: { from: 96, until: 99, entered: false },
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
  // render は、再生位置を変えながらフックを描く。
  const render = (initial: number) =>
    renderHook(({ position }) => useReplaySlowly(position), {
      initialProps: { position: initial },
    });

  test('戻った位置から 3 秒を、聞き直しの区間にする', () => {
    const { result } = render(100);
    expect(result.current.range).toBeNull();

    act(() => result.current.start(96));
    expect(result.current.range).toMatchObject({ from: 96, until: 99 });
  });

  test('聞き直しの間にもう一度始めると、区間を数え直す', () => {
    const { result, rerender } = render(100);
    act(() => result.current.start(96));
    rerender({ position: 97 });
    act(() => result.current.start(93));
    expect(result.current.range).toMatchObject({ from: 93, until: 96 });
  });

  test('戻るシークが着くまでは、区間を残す', () => {
    const { result, rerender } = render(100);
    act(() => result.current.start(96));
    // 再生位置は、まだ戻る前の所にある。
    rerender({ position: 100.2 });
    expect(result.current.range).toMatchObject({ from: 96, until: 99 });
  });

  test('区間を過ぎたらなくし、後で同じ所を通っても聞き直さない', () => {
    const { result, rerender } = render(100);
    act(() => result.current.start(96));
    rerender({ position: 96 });
    expect(replaying(result.current.range, 96)).toBe(true);

    rerender({ position: 99 });
    expect(result.current.range).toBeNull();

    // 読み直しで、少し手前から再生し直したとき。
    rerender({ position: 98.5 });
    expect(replaying(result.current.range, 98.5)).toBe(false);
  });

  test('やめると、区間をなくす', () => {
    const { result } = render(100);
    act(() => result.current.start(96));
    act(() => result.current.cancel());
    expect(result.current.range).toBeNull();
  });
});
