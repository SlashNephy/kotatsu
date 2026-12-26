import { renderHook } from '@testing-library/react';
import { describe, expect, test } from 'vitest';

import '../i18n';
import { useNumberError } from './AutoSaveFields';

describe('useNumberError', () => {
  const range = { min: 0, max: 100, integer: true };

  test.each([
    { name: '下限と同じ', draft: 0, range, want: null },
    { name: '上限と同じ', draft: 100, range, want: null },
    {
      name: '下限より小さい',
      draft: -1,
      range,
      want: '値が小さすぎます。0〜100 の整数を入力してください',
    },
    {
      name: '上限より大きい',
      draft: 101,
      range,
      want: '値が大きすぎます。0〜100 の整数を入力してください',
    },
    { name: '小数', draft: 1.5, range, want: '小数は使えません。0〜100 の整数を入力してください' },
    {
      name: '数として読めない',
      draft: '-',
      range,
      want: '数として読めません。0〜100 の整数を入力してください',
    },
    {
      name: '小数を使える欄の小数',
      draft: 1.5,
      range: { min: 0, max: undefined, integer: false },
      want: null,
    },
    {
      name: '下限だけの欄で、下限より小さい',
      draft: -1,
      range: { min: 0, max: undefined, integer: false },
      want: '値が小さすぎます。0 以上の数を入力してください',
    },
  ])('$name', ({ draft, range: fieldRange, want }) => {
    const { result } = renderHook(() => useNumberError());

    expect(result.current(draft, fieldRange)).toBe(want);
  });
});
