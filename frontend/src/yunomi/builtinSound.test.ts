import { describe, expect, test } from 'vitest';

import { builtinSoundTones } from './builtinSound';

describe('builtinSoundTones', () => {
  test.each([
    { name: '速報チャイム 1 は、2 つの音', sound: 0, count: 2 },
    { name: '速報チャイム 5 は、4 つの音', sound: 4, count: 4 },
    { name: 'ボタン操作音 1 は、1 つの音', sound: 5, count: 1 },
    { name: 'ボタン操作音 8 は、1 つの音', sound: 12, count: 1 },
    { name: 'アラート音は、3 回鳴らす', sound: 13, count: 3 },
    { name: '知らない番号は、鳴らさない', sound: 14, count: 0 },
    { name: '負の番号は、鳴らさない', sound: -1, count: 0 },
  ])('$name', ({ sound, count }) => {
    expect(builtinSoundTones(sound)).toHaveLength(count);
  });

  test('速報チャイム 1〜5 は、聞き分けられるよう、どれも違う音にする', () => {
    const patterns = [0, 1, 2, 3, 4].map((sound) =>
      JSON.stringify(builtinSoundTones(sound).map((tone) => tone.frequency)),
    );
    expect(new Set(patterns).size).toBe(5);
  });
});
