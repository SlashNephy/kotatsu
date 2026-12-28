import { useSyncExternalStore } from 'react';

import defaultTable from '../../vendor/libaribcaption/drcs.json';
import { smoothDRCS, type DRCSShape } from './drcsSmooth';
import { drcsVariantDigests } from './drcsVariants';
import { md5 } from './md5';

// 字幕の外字 (DRCS) を文字に置き換えるテーブルと、置き換えられなかった外字の一覧 (#825、設計書 7.4)。
// aribb24.js は、描くたびに、レンダラーに渡した Map を読むので、ページの中で 1 つの Map を共有し、内容だけを入れ替える。
// こうすると、テーブルを読み直したり外字を登録したりしても、字幕のレンダラーを作り直さずに、次の字幕から効く。

// defaultReplacements は、同梱の既定のテーブル (vendor/libaribcaption/SOURCE の commit から作る)。
const defaultReplacements = Object.entries<string>(defaultTable.replacements);

// drcsReplacements は、外字の画像の MD5 (小文字の 16 進) から、置き換える文字へのテーブル。
// 字幕のレンダラーには、このテーブルではなく、変形した画像でも検索する drcsTextReplacements と drcsRenderReplacements を渡す (#2608)。
// 既定のテーブルから始めるので、管理者のテーブルを読めなくても、よく使う外字は置き換わる。
export const drcsReplacements = new Map<string, string>(defaultReplacements);

// DRCSGlyph は、字幕に出た外字。画像は、1 画素あたり depth ビットで、左上から行の順に詰めてある。
export type DRCSGlyph = {
  md5: string;
  width: number;
  height: number;
  depth: number;
  binary: ArrayBuffer;
};

// maxUnknown は、保持しておく、置き換えられなかった外字の数の上限。番組をまたいで見続けても、膨らみすぎないようにする。
const maxUnknown = 100;

// seen は、字幕に出た外字。MD5 で引き、新しく出たものほど後ろに置く。
const seen = new Map<string, DRCSGlyph>();
const listeners = new Set<() => void>();
// unknownSnapshot は、seen のうち、テーブルに無いもの。新しい順に並べる。変わるたびに作り直し、useSyncExternalStore に渡す。
let unknownSnapshot: readonly DRCSGlyph[] = [];

// variants は、テーブルに無い外字の画像の MD5 から、少し変形した画像の MD5 で当たった文字へのテーブル (#2608)。
// 変形しても当たらなかった外字は null を保持し、字幕を描くたびに変形し直さない。テーブルを入れ替えたら作り直す。
const variants = new Map<string, string | null>();

// replacementOf は、外字の画像の MD5 が key の外字を置き換える文字を返す。テーブルにも、変形した画像にも当たらなければ undefined を返す。
const replacementOf = (key: string): string | undefined =>
  drcsReplacements.get(key) ?? variants.get(key) ?? undefined;

// resolveVariant は、テーブルに無い外字 glyph (画像の MD5 は key) を、少し変形した画像の MD5 で検索し、当たった文字を保持する。
function resolveVariant(key: string, glyph: Omit<DRCSGlyph, 'md5'>) {
  if (drcsReplacements.has(key) || variants.has(key)) {
    return;
  }
  const hit = drcsVariantDigests(glyph).find((digest) => drcsReplacements.has(digest));
  variants.set(key, hit === undefined ? null : drcsReplacements.get(hit)!);
}

const notify = () => {
  unknownSnapshot = [...seen.values()]
    .filter((glyph) => replacementOf(glyph.md5) === undefined)
    .reverse();
  for (const listener of listeners) {
    listener();
  }
};

// maxDRCSText は、外字を置き換える文字の長さ (文字数) の上限。サーバーと同じ値にする。
// aribb24.js は、置き換えた文字を外字の 1 文字の枠に縮めて描くので、長いと読めない。
export const maxDRCSText = 4;

// validDRCSText は、外字を置き換える文字として使えるかを返す。サーバーと同じく、コードポイントで数える。
export function validDRCSText(text: string): boolean {
  const length = Array.from(text).length;

  return length > 0 && length <= maxDRCSText;
}

// restoreDefaults は、テーブルを既定のテーブルだけに戻す。
function restoreDefaults() {
  drcsReplacements.clear();
  for (const [key, text] of defaultReplacements) {
    drcsReplacements.set(key, text);
  }
}

// resolveSeenVariants は、テーブルを入れ替えた後に、保持している外字を、変形した画像の MD5 で検索し直す。
function resolveSeenVariants() {
  variants.clear();
  for (const glyph of seen.values()) {
    resolveVariant(glyph.md5, glyph);
  }
}

// setDRCSReplacements は、外字の置き換えのテーブルを、既定のテーブルに管理者の登録 (rows) を重ねたものに入れ替える。登録を優先する。
export function setDRCSReplacements(rows: readonly { md5: string; text: string }[]) {
  restoreDefaults();
  for (const { md5: key, text } of rows) {
    drcsReplacements.set(key.toLowerCase(), text);
  }
  resolveSeenVariants();
  // 登録した外字は文字で描くので、私用領域の割り当てを外す。
  for (const key of privateUse.keys()) {
    if (replacementOf(key) !== undefined) {
      privateUse.delete(key);
    }
  }
  notify();
}

// 置き換えられない外字は、なめらかにした形で描く (#1518)。aribb24.js の canvas のレンダラーは、外字を文字に置き換えた後、
// 文字を path に置き換えるテーブル (replace.glyph) を引いてから描くので、外字に私用領域の 1 文字を割り当て、その文字の path を登録する。
// 割り当ては、drcsReplacements に足さず、映像に重ねるレンダラーにだけ渡す。字幕の文 (TextRenderer) では「〓」のままにし、
// 置き換えられなかった外字の一覧にも残すためである。

// GlyphPath は、aribb24.js の replace.glyph に登録する形。viewBox の広さが、字の枠 (fontsize) に縮めて描かれる。
type GlyphPath = { viewBox: [number, number, number, number]; path: string };

// privateUseFirst と privateUseLast は、割り当てる私用領域の範囲。
// aribb24.js は、usePUA を付けると ARIB の追加記号を U+E0D8〜U+E39C に置くので、そこを避けて U+E400 から使う。
const privateUseFirst = 0xe400;
const privateUseLast = 0xf8ff;
// maxSmoothed は、なめらかにした結果を保持しておく件数の上限。溢れたら、割り当てと登録した path ごと破棄して作り直す。
// 1 つの番組に出る置き換えられない外字は、多くても数十種類なので、番組をまたいでも作り直しはまれである。
// path は 1 件あたり数 KB なので、上限まで溜まっても 1 MB ほどに収まる。
const maxSmoothed = 256;

// smoothed は、なめらかにした結果。キーは、元の画像の MD5、幅と高さ、1 画素のビット数の組。MD5 は画素の並びしか見ないので、大きさも含める。
// 読めない画像は null を保持し、手を加えずに描く。
const smoothed = new Map<string, DRCSShape | null>();
// privateUse は、外字の画像の MD5 から、割り当てた私用領域の文字へのテーブル。
const privateUse = new Map<string, string>();
let nextPrivateUse = privateUseFirst;

// drcsGlyphs は、私用領域の文字から、なめらかにした外字の path へのテーブル。映像に重ねるレンダラーの replace.glyph に渡す。
export const drcsGlyphs = new Map<string, GlyphPath>();

// RenderReplacements は、drcsReplacements、変形した画像で当たった文字、私用領域の割り当てを、この順に検索するテーブル。aribb24.js は get だけを呼ぶので、
// get と has だけを重ねる。内容を並べる操作 (size や反復) は、空のテーブルとして振る舞う。
class RenderReplacements extends Map<string, string> {
  override get(key: string): string | undefined {
    return replacementOf(key) ?? privateUse.get(key);
  }

  override has(key: string): boolean {
    return replacementOf(key) !== undefined || privateUse.has(key);
  }
}

// TextReplacements は、drcsReplacements と、変形した画像で当たった文字の両方を検索するテーブル。RenderReplacements と同じく、
// get と has だけを重ねる。
class TextReplacements extends Map<string, string> {
  override get(key: string): string | undefined {
    return replacementOf(key);
  }

  override has(key: string): boolean {
    return replacementOf(key) !== undefined;
  }
}

// drcsTextReplacements は、字幕の文を取り出すレンダラーに渡す外字のテーブル。
export const drcsTextReplacements: Map<string, string> = new TextReplacements();

// drcsRenderReplacements は、映像に重ねるレンダラーに渡す外字のテーブル。管理者の登録と既定のテーブルを、割り当てより優先する。
export const drcsRenderReplacements: Map<string, string> = new RenderReplacements();

function forgetSmoothed() {
  smoothed.clear();
  privateUse.clear();
  drcsGlyphs.clear();
  nextPrivateUse = privateUseFirst;
}

// prepareDRCS は、レンダラーが描く直前に呼び、置き換えられない外字に私用領域の文字を割り当て、なめらかにした path を登録する。
// fontsize は、描き始めの字の大きさ (aribb24.js の initialState の fontsize)。tokens は、レンダラーが受け取る部品の並び。
// aribb24.js は、path を、元の画像の大きさではなく字の大きさに縮めて描くので、viewBox を広げて、元の外字と同じ大きさにする。
export function prepareDRCS(fontsize: readonly [number, number], tokens: readonly unknown[]) {
  // 描いている途中で破棄すると、その字幕の外字が引けなくなるので、破棄するのは描き始める前にする。
  if (smoothed.size >= maxSmoothed || nextPrivateUse > privateUseLast) {
    forgetSmoothed();
  }
  let size = fontsize;
  for (const token of tokens) {
    if (isCompositionToken(token)) {
      // 字の大きさを変える指定 (SSM)。aribb24.js も、ここで字の大きさを変える。
      size = [token.horizontal, token.vertical];
      continue;
    }
    if (!isDRCSToken(token)) {
      continue;
    }
    // 置き換えテーブルは、元の画像の MD5 で検索し、当たらなければ、少し変形した画像の MD5 でも検索する。
    const key = md5(token.binary);
    resolveVariant(key, token);
    if (replacementOf(key) !== undefined) {
      continue;
    }
    const cacheKey = `${key}:${token.width}x${token.height}:${token.depth}`;
    let shape = smoothed.get(cacheKey);
    if (shape === undefined) {
      shape = smoothDRCS(token);
      smoothed.set(cacheKey, shape);
    }
    if (shape === null) {
      continue;
    }
    let character = privateUse.get(key);
    if (character === undefined) {
      if (nextPrivateUse > privateUseLast) {
        continue;
      }
      character = String.fromCodePoint(nextPrivateUse++);
      privateUse.set(key, character);
    }
    const glyph: GlyphPath = {
      viewBox: [
        0,
        0,
        (shape.width * size[0]) / token.width,
        (shape.height * size[1]) / token.height,
      ],
      path: shape.path,
    };
    drcsGlyphs.set(character, glyph);
    // 結合する文字 (combining) があると、aribb24.js は、それを足した文字列で path を検索する。
    // 外字の描画でも結合する文字は描かないので、同じ path を登録する。
    const combining = (token as { combining?: unknown }).combining;
    if (typeof combining === 'string' && combining !== '') {
      drcsGlyphs.set(character + combining, glyph);
    }
  }
}

function isCompositionToken(
  token: unknown,
): token is { tag: 'CharacterCompositionDotDesignation'; horizontal: number; vertical: number } {
  return (
    typeof token === 'object' &&
    token !== null &&
    (token as { tag?: unknown }).tag === 'CharacterCompositionDotDesignation'
  );
}

// recordDRCS は、字幕の部品のうち外字を、出たものとして保持する。テーブルに無い外字は、管理者が登録できるよう一覧に出す。
// tokens は、aribb24.js のレンダラーが受け取る部品の並び。外字のほかは読まない。
export function recordDRCS(tokens: readonly unknown[]) {
  let changed = false;
  for (const token of tokens) {
    if (!isDRCSToken(token)) {
      continue;
    }
    const key = md5(token.binary);
    if (seen.has(key)) {
      // 出た順を新しくする。
      const glyph = seen.get(key)!;
      seen.delete(key);
      seen.set(key, glyph);
      changed ||= replacementOf(key) === undefined;
      continue;
    }
    resolveVariant(key, token);
    seen.set(key, {
      md5: key,
      width: token.width,
      height: token.height,
      depth: token.depth,
      binary: token.binary,
    });
    if (seen.size > maxUnknown) {
      seen.delete(seen.keys().next().value!);
    }
    changed = true;
  }
  if (changed) {
    notify();
  }
}

// reported は、サーバーに送る外字の MD5。ページを開いている間、同じ外字は 1 回だけ送る (#2926)。
const reported = new Set<string>();
// pendingReports は、置き換えられなかった外字のうち、まだサーバーに送っていないもの。出た順に並べる。
const pendingReports = new Map<string, DRCSGlyph>();
// maxPendingReports は、送れずに保持しておく外字の数の上限。送れない間に膨らみすぎないようにする。
const maxPendingReports = 100;

// maxReportedSize は、サーバーに送る外字の幅と高さの上限 (画素)。サーバーが受け付ける大きさと同じにする。
const maxReportedSize = 64;

// reportable は、サーバーが受け付ける外字かを返す。幅と高さが 1〜64 画素で、1 画素あたり 1 か 2 ビット (2 階調か 4 階調) のものだけを送る。
// 受け付けない外字を混ぜると、一緒に送ったほかの外字まで拒まれる。
function reportable(glyph: Omit<DRCSGlyph, 'md5'>): boolean {
  return (
    glyph.width >= 1 &&
    glyph.width <= maxReportedSize &&
    glyph.height >= 1 &&
    glyph.height <= maxReportedSize &&
    (glyph.depth === 1 || glyph.depth === 2)
  );
}

// reportDRCS は、字幕と文字スーパーの部品のうち、テーブルで置き換えられなかった外字を、サーバーに送るものとして保持する (#2926)。
// 管理者が /admin/captions でまとめて登録できるよう、サーバーが集める。字幕の履歴の一覧 (recordDRCS) と違い、文字スーパーの外字も送る。
export function reportDRCS(tokens: readonly unknown[]) {
  for (const token of tokens) {
    if (!isDRCSToken(token)) {
      continue;
    }
    if (!reportable(token)) {
      continue;
    }
    const key = md5(token.binary);
    if (reported.has(key)) {
      continue;
    }
    resolveVariant(key, token);
    if (replacementOf(key) !== undefined) {
      continue;
    }
    reported.add(key);
    pendingReports.set(key, {
      md5: key,
      width: token.width,
      height: token.height,
      depth: token.depth,
      binary: token.binary,
    });
    if (pendingReports.size > maxPendingReports) {
      pendingReports.delete(pendingReports.keys().next().value!);
    }
  }
}

// takeReports は、サーバーに送る外字を、出た順に max 個まで取り出す。送れなければ、returnReports で戻す。
export function takeReports(max: number): DRCSGlyph[] {
  const taken = [...pendingReports.values()].slice(0, max);
  for (const glyph of taken) {
    pendingReports.delete(glyph.md5);
  }

  return taken;
}

// returnReports は、送れなかった外字を、次に送るものとして戻す。
export function returnReports(glyphs: readonly DRCSGlyph[]) {
  for (const glyph of glyphs) {
    if (pendingReports.size < maxPendingReports) {
      pendingReports.set(glyph.md5, glyph);
    }
  }
}

function isDRCSToken(token: unknown): token is Omit<DRCSGlyph, 'md5'> {
  return (
    typeof token === 'object' &&
    token !== null &&
    (token as { tag?: unknown }).tag === 'DRCS' &&
    (token as { binary?: unknown }).binary instanceof ArrayBuffer
  );
}

// useUnknownDRCS は、字幕に出たがテーブルに無い外字を、新しい順に返す。
export function useUnknownDRCS(): readonly DRCSGlyph[] {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);

      return () => listeners.delete(listener);
    },
    () => unknownSnapshot,
  );
}

// drcsPixels は、外字の画像の各画素の濃さ (0〜1) を、左上から行の順に返す。
export function drcsPixels(
  glyph: Pick<DRCSGlyph, 'width' | 'height' | 'depth' | 'binary'>,
): number[] {
  const bytes = new Uint8Array(glyph.binary);
  const max = 2 ** glyph.depth - 1;
  const pixels: number[] = [];
  for (let i = 0; i < glyph.width * glyph.height; i++) {
    let value = 0;
    for (let bit = 0; bit < glyph.depth; bit++) {
      const index = i * glyph.depth + bit;
      value = (value << 1) | (((bytes[index >> 3] ?? 0) >> (7 - (index & 7))) & 1);
    }
    pixels.push(max === 0 ? 0 : value / max);
  }

  return pixels;
}

// drcsImage は、外字の画像を、PNG の data URL にする。画面の色に合わせて描けるよう、濃さを透明度にし、色は color で塗る。
export function drcsImage(glyph: DRCSGlyph, color: string): string {
  const canvas = document.createElement('canvas');
  canvas.width = glyph.width;
  canvas.height = glyph.height;
  const context = canvas.getContext('2d');
  if (context === null) {
    return '';
  }
  context.fillStyle = color;
  drcsPixels(glyph).forEach((alpha, i) => {
    if (alpha > 0) {
      context.globalAlpha = alpha;
      context.fillRect(i % glyph.width, Math.floor(i / glyph.width), 1, 1);
    }
  });

  return canvas.toDataURL();
}

// resetDRCSForTest は、保持した外字を忘れ、テーブルを既定のテーブルに戻す。テストのためだけに使う。
export function resetDRCSForTest() {
  seen.clear();
  reported.clear();
  pendingReports.clear();
  variants.clear();
  restoreDefaults();
  forgetSmoothed();
  notify();
}
