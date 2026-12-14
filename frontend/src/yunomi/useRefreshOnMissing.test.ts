import { renderHook } from '@testing-library/react';
import { describe, expect, test, vi } from 'vitest';

import { useRefreshOnMissing } from './useRefreshOnMissing';

describe('useRefreshOnMissing', () => {
  // steps は、描き直すたびの [番組がないか, 番組を読んだ時刻]。
  test.each([
    {
      name: '読み直していない間になくなったら、1 回だけ読み直す',
      steps: [
        [false, 1],
        [true, 1],
        [true, 1],
      ],
      want: 1,
    },
    {
      name: '読み直した結果でなくなったときは、読み直さない',
      steps: [
        [false, 1],
        [true, 2],
      ],
      want: 0,
    },
    {
      name: '描き始めからなければ、読み直さない',
      steps: [
        [true, 1],
        [true, 1],
      ],
      want: 0,
    },
    {
      name: '戻ってからまたなくなったら、もう一度読み直す',
      steps: [
        [false, 1],
        [true, 1],
        [false, 2],
        [true, 2],
      ],
      want: 2,
    },
  ] as const)('$name', ({ steps, want }) => {
    const refresh = vi.fn();
    const [[firstMissing, firstKey], ...rest] = steps;
    const { rerender } = renderHook(
      ({ missing, key }) => useRefreshOnMissing(missing, key, refresh),
      { initialProps: { missing: firstMissing as boolean, key: firstKey as number } },
    );
    for (const [missing, key] of rest) {
      rerender({ missing, key });
    }
    expect(refresh).toHaveBeenCalledTimes(want);
  });
});
