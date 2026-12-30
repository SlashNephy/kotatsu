import { describe, expect, test } from 'vitest';

import { clampLines, textLines, titleHeight, type CellText } from './cellText';

const text = (title: string, options: Partial<CellText> = {}): CellText => ({
  title,
  marks: [],
  icons: 0,
  ...options,
});

describe('textLines', () => {
  test.each([
    { name: '短い番組名は 1 行', cell: text('天気予報'), width: 168, want: 1 },
    {
      name: '長い番組名は折り返す',
      cell: text('ニュースと気象情報 関東・甲信越'),
      width: 168,
      want: 2,
    },
    { name: '枠が狭いと、行が増える', cell: text('天気予報'), width: 84, want: 2 },
    {
      name: 'マークの分も数える',
      cell: text('こたつ通信', { marks: ['字', '再'] }),
      width: 168,
      want: 2,
    },
    { name: '時刻の前のマークの分も数える', cell: text('みかんの国だより'), width: 168, want: 1 },
    {
      name: '時刻の前のマークで折り返す',
      cell: text('みかんの国だより', { icons: 2 }),
      width: 168,
      want: 2,
    },
  ])('$name', ({ cell, width, want }) => {
    expect(textLines(cell, width)).toBe(want);
  });
});

describe('titleHeight', () => {
  test.each([
    { name: '1 行なら、押しやすい最小の高さ', cell: text('天気予報'), want: 24 },
    { name: '2 行', cell: text('ニュースと気象情報 関東・甲信越'), want: 38 },
    { name: '3 行を超えても、3 行の高さ', cell: text('鍋'.repeat(80)), want: 54 },
    {
      name: 'マークがあれば、その枠の分だけ高い',
      cell: text('こたつ通信', { marks: ['字', '再'] }),
      want: 44,
    },
  ])('$name', ({ cell, want }) => {
    expect(titleHeight(cell, 168)).toBe(want);
  });

  test('求めた高さの枠には、文字がすべて収まる', () => {
    for (const cell of [
      text('ニュースと気象情報 関東・甲信越'),
      text('鍋料理', { marks: ['字', '再', '終'], icons: 2 }),
    ]) {
      expect(clampLines(cell, 168, titleHeight(cell, 168))).toBeUndefined();
    }
  });
});

describe('clampLines', () => {
  test.each([
    { name: '収まる番組名は省略しない', title: '天気予報', height: 24, want: undefined },
    { name: '低い枠でも 1 行は出す', title: '鍋'.repeat(80), height: 10, want: 1 },
    { name: '半端な行は出さない', title: '鍋'.repeat(80), height: 53, want: 2 },
    { name: '3 行の高さなら 3 行', title: '鍋'.repeat(80), height: 54, want: 3 },
  ])('$name', ({ title, height, want }) => {
    expect(clampLines(text(title), 168, height)).toBe(want);
  });
});
