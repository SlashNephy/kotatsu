import { describe, expect, test } from 'vitest';

import { columnsFor, noTiles, parseServices, tilesFor } from './multiView';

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

describe('tilesFor (#2925)', () => {
  test.each([
    { name: '枚を足す', before: ['a', 'b'], after: ['a', 'b', 'c'], keys: [0, 1, 2] },
    { name: '同じ局の枚を足す', before: ['a', 'b'], after: ['a', 'b', 'a'], keys: [0, 1, 2] },
    { name: '前の枚を外す', before: ['a', 'b', 'c'], after: ['b', 'c'], keys: [1, 2] },
    { name: '間の枚を外す', before: ['a', 'b', 'c'], after: ['a', 'c'], keys: [0, 2] },
    {
      name: '同じ局のうち、前の枚を外す',
      before: ['a', 'b', 'a'],
      after: ['b', 'a'],
      keys: [1, 2],
    },
    { name: 'すべて外す', before: ['a'], after: [], keys: [] },
    { name: '1 枚の局を替える', before: ['a', 'b', 'c'], after: ['a', 'd', 'c'], keys: [0, 1, 2] },
    { name: '並んでいる局に替える', before: ['a', 'b'], after: ['b', 'b'], keys: [0, 1] },
    { name: '並べ替える', before: ['a', 'b'], after: ['b', 'a'], keys: [1, 0] },
    { name: 'すべて別の局にする', before: ['a', 'b'], after: ['c', 'd'], keys: [2, 3] },
  ])('$name', ({ before, after, keys }) => {
    expect(tilesFor(tilesFor(noTiles, before), after).keys).toEqual(keys);
  });

  test('外した枚の key を、後で足した枚に使わない', () => {
    const removed = tilesFor(tilesFor(noTiles, ['a', 'b']), ['a']);

    expect(tilesFor(removed, ['a', 'b']).keys).toEqual([0, 2]);
  });
});
