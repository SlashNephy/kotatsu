import { describe, expect, test } from 'vitest';

import { fitText, textLines, titleHeight, type CellText } from './cellText';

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
    // 英単語は語の途中で折り返さないので、行の終わりが大きく空く。1 行目 "NHK WORLD"、2 行目 "Championship"、3 行目 "Documentary"。
    {
      name: '英単語は、語の途中で折り返さない',
      cell: text('NHK WORLD Championship Documentary'),
      width: 168,
      want: 3,
    },
    {
      name: '行に収まらない語は、途中で折り返す',
      cell: text('KOTATSU'.repeat(5)),
      width: 168,
      want: 3,
    },
    {
      name: 'マークは、まとめて次の行へ送る',
      cell: text('みかんの国だより', { marks: ['新', '字', 'デ', '二'] }),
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
    {
      name: 'マークを省略する番組名では、マークの枠の分を足さない',
      cell: text('鍋'.repeat(80), { marks: ['字'] }),
      want: 54,
    },
  ])('$name', ({ cell, want }) => {
    expect(titleHeight(cell, 168)).toBe(want);
  });

  test('求めた高さの枠には、番組名もマークもすべて収まる', () => {
    const plain = text('ニュースと気象情報 関東・甲信越');
    const marked = text('鍋料理', { marks: ['字', '再', '終'], icons: 2 });

    expect(fitText(plain, 168, titleHeight(plain, 168)).lines).toBe(textLines(plain, 168));
    expect(fitText(marked, 168, titleHeight(marked, 168))).toEqual({
      lines: undefined,
      marks: true,
    });
  });
});

describe('fitText', () => {
  test.each([
    { name: '1 行の高さ', cell: text('天気予報'), height: 24, want: { lines: 1, marks: false } },
    {
      name: '低い枠でも 1 行は出す',
      cell: text('天気予報'),
      height: 10,
      want: { lines: 1, marks: false },
    },
    {
      name: '半端な行は出さない',
      cell: text('天気予報'),
      height: 53,
      want: { lines: 2, marks: false },
    },
    { name: '3 行の高さ', cell: text('天気予報'), height: 54, want: { lines: 3, marks: false } },
    {
      name: '収まるマークは出す',
      cell: text('天気予報', { marks: ['字'] }),
      height: 28,
      want: { lines: undefined, marks: true },
    },
    {
      name: '収まらないマークは出さない',
      cell: text('天気予報', { marks: ['字'] }),
      height: 27,
      want: { lines: 1, marks: false },
    },
  ])('$name', ({ cell, height, want }) => {
    expect(fitText(cell, 168, height)).toEqual(want);
  });
});
