import { act, renderHook } from '@testing-library/react';
import { replaceDRCS } from 'aribb24.js';
import { afterEach, describe, expect, test } from 'vitest';

import {
  drcsGlyphs,
  drcsPixels,
  drcsRenderReplacements,
  drcsReplacements,
  drcsTextReplacements,
  prepareDRCS,
  recordDRCS,
  reportDRCS,
  resetDRCSForTest,
  returnReports,
  setDRCSReplacements,
  takeReports,
  useUnknownDRCS,
  validDRCSText,
} from './drcs';
import { drcsScale, foldDRCS, scale2x, type DRCSImage } from './drcsSmooth';

// glyph は、外字の部品。画像は、2 画素 × 2 画素で、1 画素あたり 2 ビット。
const glyph = (bytes: number[]) => ({
  tag: 'DRCS',
  width: 2,
  height: 2,
  depth: 2,
  binary: new Uint8Array(bytes).buffer,
  combining: '',
});

afterEach(() => {
  resetDRCSForTest();
});

describe('drcsPixels', () => {
  test('reads each pixel from the most significant bit', () => {
    // 0b11_10_01_00: 左上から 3, 2, 1, 0。
    expect(drcsPixels(glyph([0b11100100]))).toEqual([1, 2 / 3, 1 / 3, 0]);
  });
});

describe('default replacements', () => {
  // libaribcaption の定義に、U+82A6 (芦) として載っている外字。
  const bundled = '012665f146f9c4dfbfe65c41c8b30c19';

  test('replaces glyphs from the bundled table before anything is registered', () => {
    expect(drcsReplacements.get(bundled)).toBe('芦');
  });

  test('prefers a registered replacement and returns to the bundled one when it is removed', () => {
    act(() => setDRCSReplacements([{ md5: bundled, text: '「' }]));
    expect(drcsReplacements.get(bundled)).toBe('「');
    act(() => setDRCSReplacements([]));
    expect(drcsReplacements.get(bundled)).toBe('芦');
  });
});

describe('recordDRCS', () => {
  test('lists glyphs missing from the table, newest first', () => {
    const { result } = renderHook(() => useUnknownDRCS());
    expect(result.current).toEqual([]);

    act(() => recordDRCS([{ tag: 'Character' }, glyph([0x01]), glyph([0x02])]));
    // 0x02 と 0x01 の 1 バイトの MD5 (md5sum で求めた値)。
    expect(result.current.map((item) => item.md5)).toEqual([
      '9e688c58a5487b8eaf69c9e1005ad0bf',
      '55a54008ad1ba589aa210d2629c1df41',
    ]);

    // テーブルに登録すると、一覧から消える。大文字の MD5 でも小文字にそろえて引く。
    act(() => setDRCSReplacements([{ md5: '55A54008AD1BA589AA210D2629C1DF41', text: '♪' }]));
    expect(drcsReplacements.get('55a54008ad1ba589aa210d2629c1df41')).toBe('♪');
    expect(result.current.map((item) => item.md5)).toEqual(['9e688c58a5487b8eaf69c9e1005ad0bf']);
  });
});

describe('reportDRCS (#2926)', () => {
  test('テーブルに無い外字を、ページを開いている間に 1 回だけ、出た順に送るものとして保持する', () => {
    // 0x01 の外字 (MD5 は 55a5…) は、テーブルにあるので送らない。
    act(() => setDRCSReplacements([{ md5: '55a54008ad1ba589aa210d2629c1df41', text: '♪' }]));
    reportDRCS([{ tag: 'Character' }, glyph([0x01]), glyph([0x02]), glyph([0x01])]);
    reportDRCS([glyph([0x02]), glyph([0x03])]);

    const first = takeReports(2);
    expect(first.map((item) => new Uint8Array(item.binary)[0])).toEqual([0x02, 0x03]);
    // 送れなかったら戻し、次に送る。
    returnReports(first);
    expect(takeReports(20)).toHaveLength(2);
    expect(takeReports(20)).toEqual([]);
  });

  test('サーバーが受け付けない外字 (16 階調、大きすぎるもの) は送らない', () => {
    reportDRCS([{ ...glyph([0x01]), depth: 4 }, { ...glyph([0x02]), width: 65 }, glyph([0x03])]);

    expect(takeReports(20).map((item) => new Uint8Array(item.binary)[0])).toEqual([0x03]);
  });
});

describe('drcsReplacements', () => {
  // aribb24.js が置き換えに使うキーと、ここで求める MD5 が同じであることを、aribb24.js の置き換えで確認する。
  test('replaces glyphs in aribb24.js by the MD5 we compute', () => {
    const binary = new Uint8Array(Array.from({ length: 72 }, (_, i) => (i * 37) & 0xff)).buffer;
    const token = { ...glyph([]), width: 16, height: 18, binary };
    recordDRCS([token]);
    const { result } = renderHook(() => useUnknownDRCS());
    const key = result.current[0]!.md5;
    act(() => setDRCSReplacements([{ md5: key, text: '♪' }]));

    expect(replaceDRCS([token as never], drcsReplacements)).toEqual([
      { tag: 'Character', character: '♪', non_spacing: false },
    ]);
  });
});

describe('validDRCSText', () => {
  test.each([
    ['', false],
    ['♪', true],
    ['[字]', true],
    ['12345', false],
    // サロゲートペアは、サーバーと同じく 1 文字と数える。
    ['😀😀😀😀', true],
  ])('%j', (text, want) => {
    expect(validDRCSText(text)).toBe(want);
  });
});

// image は、行ごとの文字列 (# が塗り、. が空き) から、濃さの画像を作る。
const image = (rows: string[]): DRCSImage => ({
  width: rows[0]!.length,
  height: rows.length,
  pixels: Uint8Array.from(rows.join(''), (c) => (c === '#' ? 255 : 0)),
});

// rows は、濃さの画像を、行ごとの文字列に戻す。
const rows = ({ width, pixels }: DRCSImage): string[] =>
  Array.from({ length: pixels.length / width }, (_, y) =>
    Array.from(pixels.subarray(y * width, (y + 1) * width), (v) => (v >= 128 ? '#' : '.')).join(''),
  );

// enlarge は、画像を縦横 n 倍に水増しする。放送が小さい字を整数倍して送るのをまねる。
const enlarge = (source: string[], n: number): string[] =>
  source.flatMap((row) => {
    const wide = row.replace(/./g, (c) => c.repeat(n));

    return Array.from({ length: n }, () => wide);
  });

// glyph18 は、18x18 の外字。斜めの線と、縦横の線と、塗りつぶした領域を含める。
const glyph18 = Array.from({ length: 18 }, (_, y) =>
  Array.from({ length: 18 }, (_, x) =>
    x === y || x === 3 || y === 15 || (x >= 12 && y <= 4) ? '#' : '.',
  ).join(''),
);

describe('foldDRCS', () => {
  test.each([
    {
      name: '18x18 を縦横 2 倍にした 36x36 は、18x18 に畳む',
      source: enlarge(glyph18, 2),
      want: glyph18,
    },
    { name: '4 倍の 72x72 も、18x18 に畳む', source: enlarge(glyph18, 4), want: glyph18 },
    // 横幅は 3 画素で奇数なので横方向は畳まず、縦方向だけを畳む。
    {
      name: '奇数の幅は、列を畳まない',
      source: ['##.', '##.', '..#', '..#'],
      want: ['##.', '..#'],
    },
    { name: '水増しでない画像は、そのまま', source: glyph18, want: glyph18 },
  ])('$name', ({ source, want }) => {
    expect(rows(foldDRCS(image(source)))).toEqual(want);
  });
});

describe('scale2x', () => {
  test.each([
    {
      name: '縦の線は、同じ太さのまっすぐな線で残る',
      source: ['.##..', '.##..', '.##..', '.##..'],
      want: Array.from({ length: 8 }, () => '..####....'),
    },
    {
      name: '横の線は、同じ太さのまっすぐな線で残る',
      source: ['....', '####', '....'],
      want: ['........', '........', '########', '########', '........', '........'],
    },
    {
      // 斜めに接する 2 点の間 (階段の角) を埋める。
      name: '斜めの 1 画素の階段の間に点が埋まる',
      source: ['....', '.#..', '..#.', '....'],
      want: [
        '........',
        '........',
        '..##....',
        '..###...',
        '...###..',
        '....##..',
        '........',
        '........',
      ],
    },
    {
      // 画像の外を空きと見ると、左上の角が欠ける。縁で折り返すので欠けない。
      name: '縁に接した塗りの角が欠けない',
      source: ['##.', '##.', '...'],
      want: ['####..', '####..', '####..', '###...', '......', '......'],
    },
  ])('$name', ({ source, want }) => {
    expect(rows(scale2x(image(source)))).toEqual(want);
  });
});

describe('drcsScale', () => {
  test.each([
    // 目標の一辺より小さい s は、s × k が目標に届く最小の 2 の冪にする。
    { size: 18, target: 72, limit: 256, want: 4 },
    { size: 16, target: 72, limit: 256, want: 8 },
    { size: 36, target: 72, limit: 256, want: 2 },
    // 目標の一辺ちょうどの s は、拡大しない。
    { size: 72, target: 72, limit: 256, want: 1 },
    // 2 倍にすると上限を越える s は、目標に届かなくても、そこで止める。
    { size: 40, target: 72, limit: 100, want: 2 },
    { size: 60, target: 72, limit: 100, want: 1 },
  ])('s = $size, target = $target, limit = $limit', ({ size, target, limit, want }) => {
    const k = drcsScale(size, target, limit);
    expect(k).toBe(want);
    expect(size * k).toBeLessThanOrEqual(Math.max(size, limit));
  });
});

describe('prepareDRCS', () => {
  // unknown は、置き換えテーブルに無い外字。36x36 で、1 画素あたり 1 ビット。
  const unknown = {
    tag: 'DRCS',
    width: 36,
    height: 36,
    depth: 1,
    binary: new Uint8Array(Array.from({ length: 162 }, (_, i) => (i * 53) & 0xff)).buffer,
    combining: '',
  };

  test('私用領域の文字は、映像に重ねる描画器の表にだけ足し、字幕の文の表には足さない', () => {
    const { result } = renderHook(() => useUnknownDRCS());
    act(() => recordDRCS([unknown]));
    const key = result.current[0]!.md5;
    prepareDRCS([36, 36], [unknown]);

    // 映像に重ねるレンダラーでは、私用領域の文字にし、その path を登録する。
    const [drawn] = replaceDRCS([unknown as never], drcsRenderReplacements);
    expect(drawn?.tag).toBe('Character');
    const character = (drawn as { character: string }).character;
    expect(character.codePointAt(0)).toBeGreaterThanOrEqual(0xe000);
    expect(character.codePointAt(0)).toBeLessThanOrEqual(0xf8ff);
    expect(drcsGlyphs.get(character)?.path).not.toBe('');

    // 字幕の文のテーブルは変えないので、外字のまま (aribb24.js の TextRenderer は「〓」にする) で、一覧にも残る。
    expect(replaceDRCS([unknown as never], drcsReplacements)[0]?.tag).toBe('DRCS');
    expect(drcsReplacements.has(key)).toBe(false);
    expect(result.current.map((item) => item.md5)).toEqual([key]);

    // 管理者が登録したら、登録した文字で描く。
    act(() => setDRCSReplacements([{ md5: key, text: '♪' }]));
    expect(drcsRenderReplacements.get(key)).toBe('♪');
  });

  test.each([
    // aribb24.js は、viewBox を字の大きさ (fontsize) に縮めて描く。元の外字と同じ大きさに描けるよう、
    // 字の大きさに対する外字の大きさの分だけ、viewBox を path より広げる。左上の 1 点だけを空けた外字で、path が占める広さを確認する。
    // 一様に塗ると水増しとして畳まれるので、1 点を空ける。
    {
      name: '字の大きさと同じ外字は、字の枠いっぱいに描く',
      fontsize: [36, 36] as const,
      width: 36,
      height: 36,
      // 36 の辺は、k = 2 と超標本化の 2 で、144 にする。
      extent: [144, 144],
      viewBox: [0, 0, 144, 144],
    },
    {
      name: '中型の外字 (18x36) は、字の枠の左半分に描く',
      fontsize: [36, 36] as const,
      width: 18,
      height: 36,
      // 長い辺 36 で k = 2 に決めるので、幅は 18 × 4 = 72 にする。
      extent: [72, 144],
      viewBox: [0, 0, 144, 144],
    },
    {
      name: '字の大きさを 24 にした所の 24x24 の外字は、字の枠いっぱいに描く',
      fontsize: [36, 36] as const,
      width: 24,
      height: 24,
      composition: { tag: 'CharacterCompositionDotDesignation', horizontal: 24, vertical: 24 },
      // 24 の辺は、k = 4 と超標本化の 2 で、192 にする。
      extent: [192, 192],
      viewBox: [0, 0, 192, 192],
    },
  ])('$name', ({ fontsize, width, height, composition, extent, viewBox }) => {
    const bytes = new Uint8Array((width * height) / 8).fill(0xff);
    bytes[0] = 0x7f;
    const token = { ...unknown, width, height, binary: bytes.buffer };
    prepareDRCS(fontsize, composition === undefined ? [token] : [composition, token]);
    const [drawn] = replaceDRCS([token as never], drcsRenderReplacements);
    const glyph = drcsGlyphs.get((drawn as { character: string }).character)!;
    expect(glyph.viewBox).toEqual(viewBox);
    // path は H と V だけで書くので、その座標の最大が、path の右端と下端になる。
    const coordinates = (command: string) =>
      [...glyph.path.matchAll(new RegExp(`${command}(\\d+)`, 'g'))].map((match) =>
        Number(match[1]),
      );
    expect([Math.max(...coordinates('H')), Math.max(...coordinates('V'))]).toEqual(extent);
  });
});

// 少し変形した画像の MD5 での検索 (#2608)。画像と MD5 は drcsVariants.test.ts と同じもの。
describe('variants of a DRCS image', () => {
  // shifted は、8 画素 × 4 画素で 4 階調の、両端が黒の外字。
  const shifted = {
    tag: 'DRCS',
    width: 8,
    height: 4,
    depth: 2,
    binary: new Uint8Array([0x06, 0x70, 0x01, 0x60, 0x0b, 0xf0, 0x02, 0xf0]).buffer,
    combining: '',
  };
  const original = 'cab52ebb44bb07f75e4f0de1b734bb4d';
  const movedRight = 'cef3190229aa88a52cfdf9b52caa2d89';

  test('replaces a glyph whose shifted image is in the table', () => {
    const { result } = renderHook(() => useUnknownDRCS());
    act(() => {
      setDRCSReplacements([{ md5: movedRight, text: '★' }]);
      recordDRCS([shifted]);
      prepareDRCS([36, 36], [shifted]);
    });

    expect(drcsTextReplacements.get(original)).toBe('★');
    expect(drcsRenderReplacements.get(original)).toBe('★');
    // 文字で描くので、なめらかにした形は登録しない。置き換えられなかった外字の一覧にも出さない。
    expect(drcsGlyphs.size).toBe(0);
    expect(result.current).toEqual([]);
  });

  test('prefers the image itself over its shifted image', () => {
    act(() => {
      setDRCSReplacements([
        { md5: movedRight, text: '★' },
        { md5: original, text: '◆' },
      ]);
      recordDRCS([shifted]);
    });

    expect(drcsTextReplacements.get(original)).toBe('◆');
  });

  test('looks the glyph up again after the table changes', () => {
    const { result } = renderHook(() => useUnknownDRCS());
    act(() => {
      recordDRCS([shifted]);
    });
    expect(result.current.map((glyph) => glyph.md5)).toEqual([original]);

    act(() => {
      setDRCSReplacements([{ md5: movedRight, text: '★' }]);
    });
    expect(result.current).toEqual([]);
    expect(drcsTextReplacements.get(original)).toBe('★');

    act(() => {
      setDRCSReplacements([]);
    });
    expect(result.current.map((glyph) => glyph.md5)).toEqual([original]);
    expect(drcsTextReplacements.get(original)).toBeUndefined();
  });

  test('drops the private use character once the shifted image is in the table', () => {
    act(() => {
      prepareDRCS([36, 36], [shifted]);
      recordDRCS([shifted]);
    });
    const assigned = drcsRenderReplacements.get(original);
    expect(assigned).toBeDefined();
    expect(drcsGlyphs.has(assigned!)).toBe(true);

    act(() => {
      setDRCSReplacements([{ md5: movedRight, text: '★' }]);
    });
    expect(drcsRenderReplacements.get(original)).toBe('★');

    // 登録を消すと、割り当ても形も残っていないので、次に描くまでは置き換えない。
    act(() => {
      setDRCSReplacements([]);
    });
    expect(drcsRenderReplacements.get(original)).toBeUndefined();
  });
});
