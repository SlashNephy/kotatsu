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
// 文字の幅。番組名の全角の文字は 12px、半角の文字は、大文字、小文字ほか、空白の順に狭くなる。どれも広めに見積もる。
const fullWidth = 12;
const upperWidth = 9.5;
const halfWidth = 7;
const spaceWidth = 4;
// timeWidth は、太字の時刻の 5 文字と、右の余白 4px。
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
    width +=
      char === ' '
        ? spaceWidth
        : /[A-Z@&%]/.test(char)
          ? upperWidth
          : char.codePointAt(0)! < 0x100
            ? halfWidth
            : fullWidth;
  }

  return width;
}

// units は、番組名を、途中で折り返さない単位に分ける。半角の文字は空白までの語、全角の文字は 1 文字ずつを単位とし、
// 行の始めに置かない閉じ括弧や長音は、前の文字に付ける。
function units(title: string): string[] {
  return (
    title.match(/ +|[\u0021-\u00ff]+|[^ ][」』）】、。ーッャュョぁ-ぉっゃゅょァ-ォ…！？]*/gu) ?? []
  );
}

// textLines は、幅が width (px) の枠で、時刻、番組名、マークをすべて出すのに要る行の数を、先頭から順に行へ置いて見積もる。
export function textLines(text: CellText, width: number): number {
  const inner = Math.max(width - paddingX - slack, fullWidth);
  let lines = 1;
  let used = 0;
  // place は、途中で折り返さない幅 size のものを置く。今の行に入らなければ次の行へ送り、1 行に入りきらなければ途中で折り返す。
  const place = (size: number) => {
    if (used + size <= inner) {
      used += size;

      return;
    }
    const rows = Math.ceil(size / inner);
    lines += used === 0 ? rows - 1 : rows;
    used = size - (rows - 1) * inner;
  };

  for (let i = 0; i < text.icons; i++) {
    place(iconWidth);
  }
  // 時刻と番組名の間には空白がないので、半角で始まる番組名の最初の語は、時刻から折り返さない。
  const [first = '', ...rest] = units(text.title);
  if (/^[\u0021-\u00ff]/u.test(first)) {
    place(timeWidth + textWidth(first));
  } else {
    place(timeWidth);
    place(textWidth(first));
  }
  for (const unit of rest) {
    if (unit.startsWith(' ')) {
      // 行の終わりの空白は、折り返さない。
      used = Math.min(used + textWidth(unit), inner);
    } else {
      place(textWidth(unit));
    }
  }
  // マークは 1 つの箱に並べるので、入りきらなければ箱ごと次の行へ送る。
  if (text.marks.length > 0) {
    place(text.marks.reduce((sum, mark) => sum + textWidth(mark) + markPaddingX, 0));
  }

  return lines;
}

// titleHeight は、番組名を maxTitleLines 行まで出すのに要る、枠の高さ (px) を返す。押しやすさのための最小の高さは下回らない。
export function titleHeight(text: CellText, width: number): number {
  const lines = textLines(text, width);
  // 収まらない番組名では、マークを出さない。
  const extra = text.marks.length > 0 && lines <= maxTitleLines ? markExtraHeight : 0;

  return Math.max(
    Math.ceil(Math.min(lines, maxTitleLines) * lineHeight + paddingY + extra),
    minProgramHeight,
  );
}

// CellFit は、枠への収め方。lines は、番組名を省略せずに出せる行の数で、制限しなければ undefined。marks は、マークを出すか。
export type CellFit = { lines: number | undefined; marks: boolean };

// fitText は、幅が width (px)、高さが height (px) の枠への、文字の収め方を返す。
// マークのない番組名は、見積もりより多く折り返しても文字の途中で切れないよう、収まる見込みでも行の数を制限する。
// マークの枠は行からはみ出して描くので、行の数を制限すると下の線が切れる。マークを出すときは制限しない。
export function fitText(text: CellText, width: number, height: number): CellFit {
  const marks =
    text.marks.length > 0 &&
    textLines(text, width) * lineHeight + paddingY + markExtraHeight <= height;

  return {
    lines: marks ? undefined : Math.max(Math.floor((height - paddingY) / lineHeight), 1),
    marks,
  };
}
