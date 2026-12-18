import { describe, expect, test } from 'vitest';

import { latestPosition, shouldJumpToLatest } from './latestPosition';

describe('latestPosition', () => {
  test.each([
    { name: '端の 10 秒手前にする', duration: 600, want: 590 },
    { name: '録り始めたばかりで 10 秒に満たなければ、頭にする', duration: 4, want: 0 },
  ])('$name', ({ duration, want }) => {
    expect(latestPosition(duration)).toBe(want);
  });
});

describe('shouldJumpToLatest', () => {
  test.each([
    { name: '端から離れていれば移る', position: 120, duration: 600, want: true },
    { name: '最新の位置より先にいれば、戻さない', position: 595, duration: 600, want: false },
    { name: 'ちょうど最新の位置にいれば、移らない', position: 590, duration: 600, want: false },
  ])('$name', ({ position, duration, want }) => {
    expect(shouldJumpToLatest(position, duration)).toBe(want);
  });
});
