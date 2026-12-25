import { describe, expect, test } from 'vitest';

import { loadSeasonalEffects, saveSeasonalEffects } from './seasonalEffects';

function memoryStorage() {
  const values = new Map<string, string>();

  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => void values.set(key, value),
    removeItem: (key: string) => void values.delete(key),
  };
}

describe('loadSeasonalEffects', () => {
  test('保存していなければ、飾りを出す', () => {
    expect(loadSeasonalEffects(memoryStorage())).toBe(true);
  });

  test('端末に保存できなくても、飾りを出す', () => {
    expect(loadSeasonalEffects(null)).toBe(true);
    expect(
      loadSeasonalEffects({
        getItem: () => {
          throw new Error('denied');
        },
      }),
    ).toBe(true);
  });
});

describe('saveSeasonalEffects', () => {
  test('切ったら、次に読んだときも切れている', () => {
    const storage = memoryStorage();
    saveSeasonalEffects(storage, false);
    expect(loadSeasonalEffects(storage)).toBe(false);
  });

  test('切った後に戻したら、飾りを出す', () => {
    const storage = memoryStorage();
    saveSeasonalEffects(storage, false);
    saveSeasonalEffects(storage, true);
    expect(loadSeasonalEffects(storage)).toBe(true);
  });
});
