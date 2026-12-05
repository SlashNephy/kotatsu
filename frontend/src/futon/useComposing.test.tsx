import { act, renderHook } from '@testing-library/react';
import { describe, expect, test } from 'vitest';

import { useComposing } from './useComposing';

describe('useComposing', () => {
  test.each([
    { name: '変換を始めると true', events: ['compositionstart'], want: true },
    {
      name: '変換を確定すると false に戻る',
      events: ['compositionstart', 'compositionend'],
      want: false,
    },
    {
      name: '変換の途中でフォーカスが外れたら false に戻る',
      events: ['compositionstart', 'focusout'],
      want: false,
    },
    { name: '変換していなければ false', events: [], want: false },
  ])('$name', ({ events, want }) => {
    const input = document.createElement('input');
    document.body.append(input);
    const { result } = renderHook(() => useComposing());
    act(() => {
      for (const type of events) {
        input.dispatchEvent(
          type === 'focusout'
            ? new FocusEvent(type, { bubbles: true })
            : new CompositionEvent(type, { bubbles: true }),
        );
      }
    });

    expect(result.current).toBe(want);
    input.remove();
  });
});
