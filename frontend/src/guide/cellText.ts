// 番組表の枠の中の文字が、何行になるかを見積もる (設計書 10.3、#3256)。
// 描いてから計測すると、目盛りが決まるまで番組を並べられないので、文字の種類ごとの幅から求める。

import { minProgramHeight } from './layout';

// maxTitleLines は、短い番組の枠を、番組名に合わせて広げる行の数の上限。長い番組名のために、時間帯の全体を広げすぎないようにする。
export const maxTitleLines = 3;
// lineHeight は、枠の中の 1 行の高さ (xs の 12px × 行の高さ 1.35)。
const lineHeight = 12 * 1.35;
// paddingY は、上下の余白 (2px ずつ) と下の罫線 (1px)。
const paddingY = 5;
// markExtraHeight は、囲み文字のマーク (字、新など) の枠が、1 行の高さより高い分。
const markExtraHeight = 6;
// paddingX は、左右の余白 (6px ずつ) と左の罫線 (1px)。
const paddingX = 13;
// 文字の幅。番組名の全角の文字は 12px、半角の文字は広めに見積もる。時刻は太字の 5 文字と、右の余白 4px。
const fullWidth = 12;
const halfWidth = 7;
const timeWidth = 40;
// iconWidth は、時刻の前に出すマーク (視聴予約、録画あり) の 1 つ分の幅。
const iconWidth = 13;
// markPaddingX は、囲み文字のマークの、文字のほかの幅 (左右の余白、枠、間)。
const markPaddingX = 16;

// slack は、1 行に収まるとみなすときに残す余り。幅の広い半角の文字 (W や括弧) が並んでも、折り返しを見落とさないようにする。
const slack = 6;

// CellText は、枠の中に描くもの。
export type CellText = {
  // title は、囲み文字を外した番組名。
  title: string;
  marks: readonly string[];
  // icons は、時刻の前に出すマークの数。
  icons: number;
};

function textWidth(text: string): number {
  let width = 0;
  for (const char of text) {
    width += char.codePointAt(0)! < 0x100 ? halfWidth : fullWidth;
  }

  return width;
}

// textLines は、幅が width (px) の枠で、時刻、番組名、マークをすべて出すのに要る行の数を見積もる。
export function textLines(text: CellText, width: number): number {
  const marks = text.marks.reduce((sum, mark) => sum + textWidth(mark) + markPaddingX, 0);
  const total = text.icons * iconWidth + timeWidth + textWidth(text.title) + marks;
  if (total <= width - paddingX - slack) {
    return 1;
  }

  // 行の終わりでは、次の文字が入りきらずに、1 文字まで余る。
  return Math.ceil(total / Math.max(width - paddingX - fullWidth, fullWidth));
}

// titleHeight は、番組名を maxTitleLines 行まで出すのに要る、枠の高さ (px) を返す。押しやすさのための最小の高さは下回らない。
export function titleHeight(text: CellText, width: number): number {
  const lines = Math.min(textLines(text, width), maxTitleLines);
  const extra = text.marks.length > 0 ? markExtraHeight : 0;

  return Math.max(Math.ceil(lines * lineHeight + paddingY + extra), minProgramHeight);
}

// clampLines は、幅が width (px)、高さが height (px) の枠に文字が収まらないとき、番組名を省略せずに出せる行の数を返す。
// 収まるなら undefined を返す。
export function clampLines(text: CellText, width: number, height: number): number | undefined {
  const extra = text.marks.length > 0 ? markExtraHeight : 0;
  if (textLines(text, width) * lineHeight + paddingY + extra <= height) {
    return undefined;
  }

  return Math.max(Math.floor((height - paddingY) / lineHeight), 1);
}
