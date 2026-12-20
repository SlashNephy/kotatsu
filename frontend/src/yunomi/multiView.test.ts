import { describe, expect, test } from 'vitest';

import { columnsFor, parseServices, tileKeysOf } from './multiView';

describe('columnsFor (#2925)', () => {
  test.each([
    [0, 1],
    [1, 1],
    [2, 2],
    [4, 2],
    [5, 3],
    [9, 3],
    [10, 4],
  ])('%i 枚なら %i カラム', (count, columns) => {
    expect(columnsFor(count)).toBe(columns);
  });
});

describe('parseServices (#2925)', () => {
  test.each([
    [undefined, []],
    ['', []],
    ['a', ['a']],
    ['a,b,a', ['a', 'b', 'a']],
    ['a,,b', ['a', 'b']],
  ])('%j', (value, services) => {
    expect(parseServices(value)).toEqual(services);
  });
});

describe('tileKeysOf (#2925)', () => {
  test('前の枚を外しても、ほかの局の枚の key は変わらない', () => {
    const before = tileKeysOf(['a', 'b', 'c']);
    const after = tileKeysOf(['b', 'c']);

    expect(after).toEqual(before.slice(1));
  });

  test('同じ局を何枚並べても、key は重ならない', () => {
    expect(tileKeysOf(['a', 'b', 'a'])).toEqual(['a#0', 'b#0', 'a#1']);
  });
});
