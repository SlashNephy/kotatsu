import { describe, expect, test } from 'vitest';

import { latestPosition } from './latestPosition';

describe('latestPosition', () => {
  test.each([
    { name: '端の 10 秒手前にする', duration: 600, want: 590 },
    { name: '録り始めたばかりで 10 秒に満たなければ、頭にする', duration: 4, want: 0 },
    { name: '長さがまだなければ、頭にする', duration: 0, want: 0 },
  ])('$name', ({ duration, want }) => {
    expect(latestPosition(duration)).toBe(want);
  });
});
