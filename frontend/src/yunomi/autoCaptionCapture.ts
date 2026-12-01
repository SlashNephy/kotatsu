// 自動生成した字幕 (#1682) を、キャプチャ (設計書 7.5) に描く (#2396)。
// 自動生成した字幕は canvas ではなく画面の要素で描くので、出している文を読み、canvas に描き直す。
// 帯、マーク、文の大きさと位置は、AutoCaptionOverlay.module.css に合わせる。

// ShownAutoCaption は、出している自動生成の字幕の、マークと文。
export type ShownAutoCaption = { badge: string; text: string };

// AutoCaptionCanvasSize は、描く canvas の大きさ。fontSize は、描く文の文字の大きさ。
// scale は、画面の 1px を、描く canvas の何 px にするか。枠の線、角の丸み、文字の影に使う。
export type AutoCaptionCanvasSize = {
  width: number;
  height: number;
  fontSize: number;
  scale: number;
};

type Rect = { x: number; y: number; width: number; height: number };

// AutoCaptionLayout は、帯、マーク、文の各行の位置。lineHeight は、文の 1 行の高さ。
export type AutoCaptionLayout = {
  box: Rect;
  badge: Rect;
  badgeFontSize: number;
  lines: string[];
  textX: number;
  textY: number;
  lineHeight: number;
};

// 帯 (.box) と、マーク (.badge) の、文字の大きさ (em) に対する寸法。
const boxMaxWidth = 0.86;
const boxBottom = 0.05;
const boxPaddingX = 0.7;
const boxPaddingY = 0.35;
const boxGap = 0.6;
const lineHeightRatio = 1.45;
const badgeFontRatio = 0.55;
const badgeMarginTop = 0.3;
const badgePaddingX = 0.45;
const badgePaddingY = 0.1;
const badgeBorder = 1;

// graphemes は、文を、絵文字や結合文字を分けない文字の単位に分ける。
const graphemes = new Intl.Segmenter('ja', { granularity: 'grapheme' });

// wrapLines は、text を、改行と、maxWidth に収まらない所で折り返す。
// 画面 (white-space: pre-line) と同じく、続く空白は 1 つに詰め、行の端の空白は除く。
// 日本語の文なので、どの文字の間でも折り返す。文字は絵文字や結合文字を分けない単位で数える。
function wrapLines(text: string, maxWidth: number, measure: (text: string) => number): string[] {
  const lines: string[] = [];
  for (const paragraph of text.split('\n')) {
    let line = '';
    const collapsed = paragraph.replace(/[ \t]+/g, ' ').trim();
    for (const { segment: char } of graphemes.segment(collapsed)) {
      if (line !== '' && measure(line + char) > maxWidth) {
        lines.push(line.trimEnd());
        line = char === ' ' ? '' : char;
      } else {
        line += char;
      }
    }
    lines.push(line);
  }

  return lines;
}

// autoCaptionLayout は、caption を、size の canvas に描くときの位置を返す。measure は、文字の大きさ fontSize で書いた text の幅を返す。
export function autoCaptionLayout(
  caption: ShownAutoCaption,
  size: AutoCaptionCanvasSize,
  measure: (text: string, fontSize: number) => number,
): AutoCaptionLayout {
  const { width, height, fontSize, scale } = size;
  const badgeFontSize = fontSize * badgeFontRatio;
  const badgeWidth =
    measure(caption.badge, badgeFontSize) +
    badgeFontSize * badgePaddingX * 2 +
    badgeBorder * 2 * scale;
  const badgeHeight =
    badgeFontSize * lineHeightRatio + badgeFontSize * badgePaddingY * 2 + badgeBorder * 2 * scale;
  const paddingX = fontSize * boxPaddingX;
  const paddingY = fontSize * boxPaddingY;
  const gap = fontSize * boxGap;
  const lineHeight = fontSize * lineHeightRatio;
  const textMaxWidth = width * boxMaxWidth - paddingX * 2 - badgeWidth - gap;
  const lines = wrapLines(caption.text, textMaxWidth, (text) => measure(text, fontSize));
  const textWidth = Math.max(0, ...lines.map((line) => measure(line, fontSize)));
  const contentHeight = Math.max(
    lines.length * lineHeight,
    badgeFontSize * badgeMarginTop + badgeHeight,
  );
  const box = {
    width: paddingX * 2 + badgeWidth + gap + textWidth,
    height: paddingY * 2 + contentHeight,
    x: 0,
    y: 0,
  };
  // 下の余白 (padding-bottom: 5%) は、CSS の決まりで、枠の高さではなく幅に対する割合。
  box.x = (width - box.width) / 2;
  box.y = height - width * boxBottom - box.height;

  return {
    box,
    badge: {
      x: box.x + paddingX,
      y: box.y + paddingY + badgeFontSize * badgeMarginTop,
      width: badgeWidth,
      height: badgeHeight,
    },
    badgeFontSize,
    lines,
    textX: box.x + paddingX + badgeWidth + gap,
    textY: box.y + paddingY,
    lineHeight,
  };
}

// shownAutoCaption は、frame の中で出している自動生成の字幕の要素から、マーク、文、文字の書体と大きさを読む。出していなければ null。
// fontRatio は、文字の大きさの、字幕を重ねる枠の高さに対する割合。画面から読めなければ null。
export function shownAutoCaption(root: HTMLElement): {
  caption: ShownAutoCaption;
  font: { family: string; weight: string };
  fontRatio: number | null;
  scale: number | null;
} | null {
  const badge = root.querySelector<HTMLElement>('[data-auto-caption="badge"]');
  const text = root.querySelector<HTMLElement>('[data-auto-caption="text"]');
  if (text === null) {
    return null;
  }
  const style = getComputedStyle(text);
  const fontSize = Number.parseFloat(style.fontSize);
  const rootHeight = root.clientHeight;
  const known = rootHeight > 0 && Number.isFinite(fontSize) && fontSize > 0;

  return {
    caption: { badge: badge?.textContent ?? '', text: text.textContent ?? '' },
    font: { family: style.fontFamily || 'sans-serif', weight: style.fontWeight || 'normal' },
    fontRatio: known ? fontSize / rootHeight : null,
    scale: rootHeight > 0 ? 1 / rootHeight : null,
  };
}

// drawAutoCaption は、root (data-overlay="auto-captions" の要素) で出している自動生成の字幕を、
// width x height の透明な canvas に、画面と同じ比率で描いて返す。出していなければ null。
export function drawAutoCaption(
  root: HTMLElement,
  width: number,
  height: number,
): HTMLCanvasElement | null {
  const shown = shownAutoCaption(root);
  if (shown === null) {
    return null;
  }
  const canvas = document.createElement('canvas');
  canvas.width = width;
  canvas.height = height;
  canvas.dataset['overlay'] = 'auto-captions';
  const context = canvas.getContext('2d');
  if (context === null) {
    return null;
  }
  // 画面から大きさを読めなければ、CSS の式 (max(4.2cqh, 12px)) を、描く canvas を画面とみなして当てる。
  const fontSize =
    shown.fontRatio === null ? Math.max(height * 0.042, 12) : height * shown.fontRatio;
  const scale = shown.scale === null ? 1 : height * shown.scale;
  const fontOf = (size: number) => `${shown.font.weight} ${size}px ${shown.font.family}`;
  const layout = autoCaptionLayout(
    shown.caption,
    { width, height, fontSize, scale },
    (text, size) => {
      context.font = fontOf(size);

      return context.measureText(text).width;
    },
  );

  const { box, badge } = layout;
  context.fillStyle = 'rgb(0 0 0 / 65%)';
  context.beginPath();
  context.roundRect(box.x, box.y, box.width, box.height, 6 * scale);
  context.fill();

  context.textBaseline = 'middle';
  context.textAlign = 'left';
  const border = badgeBorder * scale;
  context.strokeStyle = 'rgb(255 255 255 / 70%)';
  context.lineWidth = border;
  context.beginPath();
  context.roundRect(
    badge.x + border / 2,
    badge.y + border / 2,
    badge.width - border,
    badge.height - border,
    4 * scale,
  );
  context.stroke();
  context.fillStyle = '#fff';
  context.font = fontOf(layout.badgeFontSize);
  context.fillText(
    shown.caption.badge,
    badge.x + border + layout.badgeFontSize * badgePaddingX,
    badge.y + badge.height / 2,
  );

  context.font = fontOf(fontSize);
  context.shadowColor = '#000';
  context.shadowBlur = 3 * scale;
  layout.lines.forEach((line, i) => {
    context.fillText(line, layout.textX, layout.textY + layout.lineHeight * (i + 0.5));
  });

  return canvas;
}
