import { act, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import type { AutoCaption } from './AutoCaptionOverlay';
import { maxCaptions } from './captionHistory';
import { useAutoCaptionEntries, useRecordedCaptions } from './useRecordedCaptions';

// 外字のテーブルはサーバーから読むので、テストでは読まない。
vi.mock('./useDRCSReplacements', () => ({ useDRCSReplacements: () => ({ canRegister: false }) }));

afterEach(() => {
  vi.useRealTimers();
});

describe('useRecordedCaptions', () => {
  test.each([
    {
      name: '字幕の文が出たら、キャプチャに書き込む文にする',
      text: 'こんばんは',
      want: 'こんばんは',
    },
    { name: '字幕を消したら (空の文)、キャプチャに書き込む文をなくす', text: '', want: null },
  ])('$name', ({ text, want }) => {
    const { result } = renderHook(() => useRecordedCaptions(() => 12));

    act(() => result.current.onCaptionText('前の字幕'));
    act(() => result.current.onCaptionText(text));

    expect(result.current.currentCaption()).toBe(want);
  });
});

// captions は、10 秒ごとに始まる字幕。
const captions = (count: number): AutoCaption[] =>
  Array.from({ length: count }, (_, index) => ({
    from: index * 10,
    to: index * 10 + 5,
    text: `字幕${index}`,
  }));

describe('useAutoCaptionEntries', () => {
  test('再生の位置までに始まった字幕を並べ、進めば足し、戻れば減らす', () => {
    vi.useFakeTimers();
    let position = 25;
    const list = captions(5);
    const { result } = renderHook(() => useAutoCaptionEntries(list, () => position, true));
    const texts = () => result.current?.map((entry) => entry.text);

    // 途中から再生しても、それまでの字幕を並べる。
    act(() => void vi.advanceTimersByTime(1));
    expect(texts()).toEqual(['字幕0', '字幕1', '字幕2']);
    position = 30;
    act(() => void vi.advanceTimersByTime(300));
    expect(texts()).toEqual(['字幕0', '字幕1', '字幕2', '字幕3']);
    position = 5;
    act(() => void vi.advanceTimersByTime(300));
    expect(texts()).toEqual(['字幕0']);
  });

  test('上限を超えたら、新しいほうを残す', () => {
    vi.useFakeTimers();
    const list = captions(maxCaptions + 20);
    const { result } = renderHook(() => useAutoCaptionEntries(list, () => Infinity, true));
    act(() => void vi.advanceTimersByTime(1));

    expect(result.current).toHaveLength(maxCaptions);
    expect(result.current?.[0]?.text).toBe('字幕20');
    expect(result.current?.at(-1)?.text).toBe(`字幕${maxCaptions + 19}`);
  });

  test('「自動生成」を選んでいなければ、null を返す', () => {
    const list = captions(1);
    const { result } = renderHook(() => useAutoCaptionEntries(list, () => 0, false));

    expect(result.current).toBeNull();
  });
});
