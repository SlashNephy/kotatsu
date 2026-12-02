import { describe, expect, test } from 'vitest';

import { playFromStart } from './playFrom';

describe('playFromStart', () => {
  test.each([
    { name: '撮った位置の 5 秒前から', position: 754, want: 749 },
    { name: '秒の端数は切り捨てる', position: 754.9, want: 749 },
    { name: '5 秒戻すと録画の始まりより前になるなら、始まりから', position: 3.2, want: 0 },
    { name: '録画の始まりで撮ったもの', position: 0, want: 0 },
  ])('$name', ({ position, want }) => {
    expect(playFromStart(position)).toBe(want);
  });
});
