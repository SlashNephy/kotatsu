import { useComputedColorScheme } from '@mantine/core';
import { useMediaQuery } from '@mantine/hooks';
import { useRouterState } from '@tanstack/react-router';
import { useEffect, useRef, useState } from 'react';

import { useTimeZone } from '../futon';
import { startFrameLoop } from '../yunomi/frameLoop';
import classes from './SeasonalOverlay.module.css';
import { seasonAt } from './season';
import { useSeasonalEffects } from './seasonalEffects';
import {
  columnWidth,
  createLedge,
  createSnowField,
  maxLedgeHeight,
  ledgeDrop,
  powderOpacity,
  resizeLedge,
  resizeSnowField,
  stepSnowField,
  sweepSnow,
  type Ledge,
  type Point,
  type SnowField,
} from './snow';

// maxPixelRatio は、canvas の解像度の倍率の上限。高精細の画面で、描く画素を増やしすぎない。
const maxPixelRatio = 2;
// ledgeSelector は、上の辺に雪を積もらせる要素。カードのほか、data-snow-ledge を付けた要素 (テーブル、番組表の枠、空の状態) にも積もらせる。
const ledgeSelector = '.mantine-Card-root, [data-snow-ledge]';
// thinLedgeHeight は、data-snow-ledge="thin" の要素に積もる高さの上限。枠のない要素では、すぐ上の内容に掛からないよう薄くする。
const thinLedgeHeight = 4;
// minLedgeWidth は、雪を積もらせる要素の幅の下限。狭い要素には積もらせない。
const minLedgeWidth = 48;
// measureInterval は、カードの位置を読み直す間隔 (ミリ秒)。スクロールの間は、フレームごとに読み直す。
const measureInterval = 250;
// spriteSize は、雪の 1 つの絵の大きさ。ぼかした丸を 1 度だけ描き、雪ごとに大きさを変えて描く。
const spriteSize = 64;
// minDrawnHeight は、雪として描く高さの下限。これより薄いカラムは、積もっていないものとして描かない。
const minDrawnHeight = 0.3;
// maxStepSeconds は、1 フレームで進める時間の上限。タブを隠して戻ったときに、雪が一度に進まないようにする。
const maxStepSeconds = 0.05;
// strokeGap は、ポインタの動きをひと続きとみなす、イベントの間隔の上限 (ミリ秒)。
// 画面の外へ出て別の場所から戻ったときに、その間の雪を掃かないようにする。
const strokeGap = 150;
// frontSelector は、雪より手前に描く要素 (ダイアログ、メニュー、小さなプレイヤー)。この上でポインタを動かしても、後ろの雪は掃かない。
const frontSelector = '[data-portal], [data-mini]';

// SeasonalOverlay は、季節に合わせた飾りを画面の全体に重ねる。冬は雪を降らせ、画面の下とカードの上に積もらせる。
// 積もった雪はマウスでなでると掃ける。
// 設定で切っているとき、動きを減らす設定と強制配色のとき、視聴の画面とマルチビューでは出さない。
// ほかの画面の中の映像には、その位置だけ雪を描かない。
export function SeasonalOverlay() {
  const [enabled] = useSeasonalEffects();
  const zone = useTimeZone();
  // 季節は、開いたときの時刻で決める。開いている間に月が替わっても、開き直すまで変えない。
  const [openedAt] = useState(() => new Date());
  const reducedMotion = useMediaQuery('(prefers-reduced-motion: reduce)', false, {
    getInitialValueInEffect: false,
  });
  const forcedColors = useMediaQuery('(forced-colors: active)', false, {
    getInitialValueInEffect: false,
  });
  // 映像を出す画面 (視聴の画面とマルチビュー) では、映像に雪を重ねない。
  const watching = useRouterState({
    select: (state) =>
      state.location.pathname.startsWith('/play/') || state.location.pathname === '/live/multi',
  });
  if (!enabled || reducedMotion || forcedColors || watching) {
    return null;
  }

  return seasonAt(openedAt, zone) === 'winter' ? <Snow /> : null;
}

// snowField は、降っている雪と積もった雪。配色を切り替えても、視聴の画面を開いて戻っても、積もった雪を残すよう、
// コンポーネントの外に持つ。画面を読み込み直すと、積もり直す。
let snowField: SnowField | null = null;
// ledgeByElement は、カードごとの、上の辺に積もった雪。雪を出していない間も要素を抱え続けないよう、弱い参照で持つ。カードが画面からなくなったら、雪も一緒に消える。
const ledgeByElement = new WeakMap<Element, Ledge>();

// remeasure は、次のフレームでカードの位置を読み直すかどうか。スクロールしたときと、画面を移ったときに立てる。
let remeasure = true;

type Rect = { left: number; top: number; width: number; height: number };
type Surroundings = {
  // ledges は、雪を積もらせるカードの上の辺。videos は、雪を重ねない映像の位置。
  ledges: Ledge[];
  videos: Rect[];
};

// measure は、画面に見えているカードの上の辺と、映像の位置を読む。
// ヘッダーや引き出しなど、ほかの要素の下に隠れた辺と、画面の外の辺は返さない。積もった雪は残し、見える位置に戻ったらまた描く。
// 隠れているかは、辺の中央のすぐ下にある一番上の要素が、そのカードの中かどうかで決める。canvas は操作を通すので、当たらない。
function measure(canvas: HTMLCanvasElement): Surroundings {
  const view = canvas.ownerDocument;
  const floor = canvas.clientHeight;
  const ledges: Ledge[] = [];
  for (const element of view.querySelectorAll(ledgeSelector)) {
    const rect = element.getBoundingClientRect();
    const width = Math.round(rect.width);
    if (width < minLedgeWidth || rect.height === 0 || rect.top < 0 || rect.top > floor) {
      continue;
    }
    const top = view.elementFromPoint(rect.left + rect.width / 2, rect.top + 2);
    if (top === null || !element.contains(top)) {
      continue;
    }
    const known = ledgeByElement.get(element);
    const radius = Number.parseFloat(getComputedStyle(element).borderTopLeftRadius) || 0;
    const ledge =
      known === undefined
        ? createLedge(
            rect.left,
            rect.top,
            width,
            Math.random,
            radius,
            element.getAttribute('data-snow-ledge') === 'thin' ? thinLedgeHeight : maxLedgeHeight,
          )
        : resizeLedge(known, width);
    ledge.left = rect.left;
    ledge.top = rect.top;
    ledge.radius = radius;
    ledgeByElement.set(element, ledge);
    ledges.push(ledge);
  }
  const videos = [...view.querySelectorAll('video')].map((video) => {
    const { left, top, width, height } = video.getBoundingClientRect();

    return { left, top, width, height };
  });

  return { ledges, videos };
}

// withAlpha は、getComputedStyle の色 color に、不透明度 alpha を掛けた色を返す。読めない色は、白として扱う。
function withAlpha(color: string, alpha: number): string {
  const parts =
    /^rgba?\(([^)]+)\)$/
      .exec(color)?.[1]
      ?.split(/[\s,/]+/)
      .map(Number) ?? [];
  const [red = 255, green = 255, blue = 255, opacity = 1] = parts;

  return `rgba(${red}, ${green}, ${blue}, ${opacity * alpha})`;
}

// makeSprite は、雪の 1 つの絵を作る。ふちをぼかした丸で、下に影の色 edge を薄く広げる。
// ライトでは地が生成りで白い雪が見えにくいので、影で形を出す。ダークでは edge が透明で、影は出ない。
function makeSprite(view: Document, fill: string, edge: string): HTMLCanvasElement {
  const sprite = view.createElement('canvas');
  sprite.width = spriteSize;
  sprite.height = spriteSize;
  const context = sprite.getContext('2d');
  if (context === null) {
    return sprite;
  }
  const center = spriteSize / 2;
  // 影は雪より下にずらし、上から光が当たった玉に見せる。同じ位置に重ねると、輪に見える。
  const shade = context.createRadialGradient(center, center + 6, 0, center, center + 6, center - 6);
  shade.addColorStop(0, withAlpha(edge, 0.7));
  shade.addColorStop(0.6, withAlpha(edge, 0.5));
  shade.addColorStop(1, withAlpha(edge, 0));
  context.fillStyle = shade;
  context.fillRect(0, 0, spriteSize, spriteSize);
  const snow = context.createRadialGradient(center, center - 3, 0, center, center - 3, center - 7);
  snow.addColorStop(0, withAlpha(fill, 1));
  snow.addColorStop(0.5, withAlpha(fill, 0.95));
  snow.addColorStop(1, withAlpha(fill, 0));
  context.fillStyle = snow;
  context.fillRect(0, 0, spriteSize, spriteSize);

  return sprite;
}

type Paint = {
  sprite: HTMLCanvasElement;
  fill: string;
  // halo は、積もった雪のふちをぼかす色。ライトでは影の色、ダークでは雪の色。
  halo: string;
  ratio: number;
};

function Snow() {
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const scheme = useComputedColorScheme('light');
  // 画面を移ったら、前の画面のカードの位置に雪を描き続けないよう、すぐ読み直す。
  const pathname = useRouterState({ select: (state) => state.location.pathname });
  useEffect(() => {
    remeasure = true;
  }, [pathname]);

  useEffect(() => {
    const canvas = canvasRef.current;
    const context = canvas?.getContext('2d') ?? null;
    if (canvas === null || context === null) {
      return;
    }
    const style = getComputedStyle(canvas);
    const fill = style.color;
    const edge = style.outlineColor;
    const paint: Paint = {
      sprite: makeSprite(canvas.ownerDocument, fill, edge),
      fill,
      halo: withAlpha(edge, 1) === withAlpha(edge, 0) ? fill : edge,
      ratio: 1,
    };
    const fit = () => {
      const width = canvas.clientWidth;
      const height = canvas.clientHeight;
      paint.ratio = Math.min(window.devicePixelRatio || 1, maxPixelRatio);
      canvas.width = Math.round(width * paint.ratio);
      canvas.height = Math.round(height * paint.ratio);
      snowField =
        snowField === null
          ? createSnowField(width, height)
          : resizeSnowField(snowField, width, height);
      // 幅が変わるとカードも動くので、次のフレームで位置を読み直す。
      remeasure = true;
    };
    fit();
    const observer = new ResizeObserver(fit);
    observer.observe(canvas);

    // カードはスクロールで動くので、スクロールの間はフレームごとに位置を読み直す。止まっている間は、間隔を空ける。
    let measureAt = 0;
    let around: Surroundings = { ledges: [], videos: [] };
    const onScroll = () => {
      remeasure = true;
    };
    window.addEventListener('scroll', onScroll, { capture: true, passive: true });

    // マウスでなでた雪を掃く。canvas は操作を通すので、動きは window で受け取り、掃くのは次のフレームで行う。
    // タッチはスクロールやタップのたびに掃いてしまうので、対象にしない。
    let pointer: (Point & { at: number }) | null = null;
    let strokes: { from: Point; to: Point; seconds: number }[] = [];
    const onPointerMove = (event: PointerEvent) => {
      if (
        event.pointerType === 'touch' ||
        (event.target instanceof Element && event.target.closest(frontSelector) !== null)
      ) {
        pointer = null;

        return;
      }
      const to = { x: event.clientX, y: event.clientY, at: event.timeStamp };
      if (pointer !== null && to.at - pointer.at <= strokeGap) {
        strokes.push({ from: pointer, to, seconds: (to.at - pointer.at) / 1000 });
      }
      pointer = to;
    };
    window.addEventListener('pointermove', onPointerMove, { capture: true, passive: true });

    let last: number | null = null;
    const stop = startFrameLoop(canvas, (now) => {
      const field = snowField;
      if (field === null) {
        return;
      }
      if (remeasure || now >= measureAt) {
        around = measure(canvas);
        measureAt = now + measureInterval;
        remeasure = false;
      }
      const seconds = last === null ? 0 : Math.min((now - last) / 1000, maxStepSeconds);
      last = now;
      for (const stroke of strokes) {
        sweepSnow(field, around.ledges, stroke.from, stroke.to, stroke.seconds);
      }
      strokes = [];
      stepSnowField(field, seconds, Math.random, around.ledges);
      draw(context, field, around, paint);
    });

    return () => {
      stop();
      observer.disconnect();
      window.removeEventListener('scroll', onScroll, { capture: true });
      window.removeEventListener('pointermove', onPointerMove, { capture: true });
    };
    // scheme が変わったら、雪の色を読み直す。
  }, [scheme]);

  return <canvas ref={canvasRef} className={classes.canvas} aria-hidden data-seasonal="snow" />;
}

// tracePile は、(left, base) から右へ並ぶカラムの高さ pile を、なめらかな山の形で path に足す。
// drop を渡すと、土台を左端からの位置ごとに下げる。丸い角のカードで、雪を角の丸みに沿わせる。
// 雪のあるカラムの範囲だけを、上の面と土台の同じ曲線で囲む。雪のない端まで囲むと、2 つの線のずれが細い筋になって見える。
function tracePile(
  context: CanvasRenderingContext2D,
  pile: Float32Array,
  left: number,
  base: number,
  drop: (offset: number) => number = () => 0,
): void {
  const first = pile.findIndex((height) => height > minDrawnHeight);
  if (first === -1) {
    return;
  }
  const last = pile.findLastIndex((height) => height > minDrawnHeight);
  const width = pile.length * columnWidth;
  // 雪の両端は、1 つ外のカラムの位置で土台に下ろす。
  const offsetOf = (column: number) => Math.min(width, Math.max(0, (column + 0.5) * columnWidth));
  const heightOf = (column: number) => (column < first || column > last ? 0 : (pile[column] ?? 0));
  // 各点を制御点にし、隣の点との中間を通すと、角のない曲線になる。上の面は右へ、土台は左へたどる。
  let previousX = left + offsetOf(first - 1);
  let previousY = base + drop(offsetOf(first - 1));
  context.moveTo(previousX, previousY);
  const curveTo = (column: number, snow: boolean) => {
    const offset = offsetOf(column);
    const x = left + offset;
    const y = base + drop(offset) - (snow ? heightOf(column) : 0);
    context.quadraticCurveTo(previousX, previousY, (previousX + x) / 2, (previousY + y) / 2);
    previousX = x;
    previousY = y;
  };
  for (let column = first; column <= last + 1; column++) {
    curveTo(column, true);
  }
  context.lineTo(previousX, previousY);
  for (let column = last; column >= first - 1; column--) {
    curveTo(column, false);
  }
  context.closePath();
}

function draw(
  context: CanvasRenderingContext2D,
  field: SnowField,
  { ledges, videos }: Surroundings,
  paint: Paint,
): void {
  context.setTransform(paint.ratio, 0, 0, paint.ratio, 0, 0);
  context.clearRect(0, 0, field.width, field.height);

  // 積もった雪は、画面の下とカードの上を 1 つの path にまとめ、ふちをぼかして 1 度で塗る。
  context.beginPath();
  tracePile(context, field.pile, 0, field.height);
  for (const ledge of ledges) {
    // カードの枠に 1 ピクセル重ねて、雪とカードの間にすき間を作らない。
    tracePile(context, ledge.pile, ledge.left, ledge.top + 1, (offset) => ledgeDrop(ledge, offset));
  }
  context.globalAlpha = 0.96;
  context.fillStyle = paint.fill;
  context.shadowColor = paint.halo;
  context.shadowBlur = 4 * paint.ratio;
  context.shadowOffsetY = -0.5 * paint.ratio;
  context.fill();
  context.shadowColor = 'transparent';
  context.shadowBlur = 0;
  context.shadowOffsetY = 0;

  // 降っている雪は、積もった雪の手前に描く。
  for (const flake of field.flakes) {
    const size = flake.radius * 3.4;
    context.globalAlpha = flake.opacity;
    context.drawImage(paint.sprite, flake.x - size / 2, flake.y - size / 2, size, size);
  }
  // 掃かれた粉雪は、漂いながら広がって薄れる。
  for (const grain of field.powder) {
    const size = grain.radius * (3 + (2.5 * grain.age) / grain.life);
    context.globalAlpha = powderOpacity(grain);
    context.drawImage(paint.sprite, grain.x - size / 2, grain.y - size / 2, size, size);
  }
  context.globalAlpha = 1;

  // 映像の上には、雪を重ねない (録画の詳細の中の映像など)。
  for (const video of videos) {
    context.clearRect(video.left, video.top, video.width, video.height);
  }
}
