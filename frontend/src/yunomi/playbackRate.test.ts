import { describe, expect, test } from 'vitest';

import { loadPlaybackRate, savePlaybackRate, stepPlaybackRate } from './playbackRate';

// memoryStorage は、localStorage の代わり。
function memoryStorage(initial: Record<string, string> = {}) {
  const items = new Map(Object.entries(initial));

  return {
    getItem: (key: string) => items.get(key) ?? null,
    setItem: (key: string, value: string) => {
      items.set(key, value);
    },
  };
}

const throwing = {
  getItem: () => {
    throw new Error('denied');
  },
  setItem: () => {
    throw new Error('denied');
  },
};

describe('stepPlaybackRate', () => {
  test.each([
    { name: '等速から 1 つ速くする', rate: 1, direction: 1 as const, want: 1.25 },
    { name: '等速から 1 つ遅くする', rate: 1, direction: -1 as const, want: 0.75 },
    { name: '1.5 倍から 1 つ速くする', rate: 1.5, direction: 1 as const, want: 2 },
    { name: 'いちばん速い所では、そのままにする', rate: 2, direction: 1 as const, want: 2 },
    { name: 'いちばん遅い所では、そのままにする', rate: 0.75, direction: -1 as const, want: 0.75 },
    {
      name: '選択肢にない速さから速くすると、等速にする',
      rate: 0.5,
      direction: 1 as const,
      want: 1,
    },
    {
      name: '選択肢にない速さから遅くすると、等速にする',
      rate: 3,
      direction: -1 as const,
      want: 1,
    },
  ])('$name', ({ rate, direction, want }) => {
    expect(stepPlaybackRate(rate, direction)).toBe(want);
  });
});

describe('loadPlaybackRate', () => {
  test.each([
    { name: '保存していなければ等速', storage: memoryStorage(), want: 1 },
    {
      name: '保存した速さを返す',
      storage: memoryStorage({ 'kotatsu.player.playbackRate': '1.5' }),
      want: 1.5,
    },
    {
      name: '選択肢にない速さは、等速にする',
      storage: memoryStorage({ 'kotatsu.player.playbackRate': '0.5' }),
      want: 1,
    },
    {
      name: '数として読めない値は、等速にする',
      storage: memoryStorage({ 'kotatsu.player.playbackRate': 'fast' }),
      want: 1,
    },
    {
      name: '空の値は、等速にする',
      storage: memoryStorage({ 'kotatsu.player.playbackRate': '' }),
      want: 1,
    },
    { name: '読めなければ等速', storage: throwing, want: 1 },
    { name: 'localStorage がなければ等速', storage: null, want: 1 },
  ])('$name', ({ storage, want }) => {
    expect(loadPlaybackRate(storage)).toBe(want);
  });
});

describe('savePlaybackRate', () => {
  test('保存した速さを、読み直せる', () => {
    const storage = memoryStorage();
    savePlaybackRate(storage, 1.25);
    expect(loadPlaybackRate(storage)).toBe(1.25);
  });

  test('書けなくても、例外を投げない', () => {
    expect(() => savePlaybackRate(throwing, 2)).not.toThrow();
  });
});
