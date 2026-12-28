// 雪の動きと積もり方。描画から分けて、時間を渡して進める。座標は CSS のピクセルで、左上が原点。

// columnWidth は、積もった雪の高さを持つカラムの幅。画面を縦の細い帯 (カラム) に分け、帯ごとに高さを持つ。
export const columnWidth = 4;
// maxPileHeight は、積もる高さの上限。画面の下の内容を隠しすぎない高さにする。
export const maxPileHeight = 28;
// maxFlakes は、同時に降らせる雪の数の上限。
const maxFlakes = 140;
// minFlakes は、狭い画面でも降らせる雪の数。
const minFlakes = 30;
// areaPerFlake は、雪 1 つあたりの画面の広さ。
const areaPerFlake = 20_000;
// depositKernel は、落ちた雪を左右のカラムに分ける割合。狭い幅に積むと、とがった山が並ぶので、広くなだらかに分ける。
const depositKernel = [0.08, 0.2, 0.4, 0.6, 0.72, 0.6, 0.4, 0.2, 0.08];
// depositScale は、雪の半径に掛けて、1 つの雪で積もる高さを決める倍率。
const depositScale = 0.6;
// maxLedgeHeight は、カードの上に積もる高さの上限。カードの上の内容に掛かりすぎない高さにする。
export const maxLedgeHeight = 10;
// ledgeTaper は、カードの端から、積もる高さを上限まで上げていく幅。
const ledgeTaper = 10;
// ledgeInset は、角の丸みのうち、雪を積もらせない端の割合。角の端は縦に近く、雪が載らない。
const ledgeInset = 0.3;
// landingRatio は、カードの上に積もる雪 (手前を降る雪) の割合。残りは、カードを通り過ぎて画面の下に積もる。
const landingRatio = 0.6;
// broomRadius は、ポインタで雪を掃く範囲の半径。中心から離れるほど弱く掃き、跡の端をなだらかに残す。
const broomRadius = 22;
// broomStrength は、ポインタが columnWidth だけ動く間に、範囲の中心で掃く雪の割合。
const broomStrength = 0.36;
// maxPowder は、同時に舞わせる粉雪の数の上限。
export const maxPowder = 220;
// snowPerPowder は、粉雪 1 つあたりの、掃いた雪の量 (カラムごとの高さの合計)。
const snowPerPowder = 4;
// puffRatio は、粉雪のうち、大きく薄い雪煙にする割合。粒だけでは玉が散ったように見えるので、煙を混ぜて柔らかく見せる。
const puffRatio = 0.35;
// minSweptHeight は、掃いた後に残す高さの下限。これより薄く残すと細い筋に見えるので、残さず掃く。
const minSweptHeight = 0.8;
// maxThrowSpeed は、粉雪を舞わせるときに使う、ポインタの速さの上限 (ピクセル毎秒)。
const maxThrowSpeed = 900;
// powderDrag は、粉雪が空気の抵抗で勢いを失う速さ (毎秒)。大きくして、舞い上がった後はゆっくり漂わせる。
const powderDrag = 3.2;
// powderFall は、勢いを失った粉雪が落ちる速さ (ピクセル毎秒)。
const powderFall = 30;

export type Flake = {
  x: number;
  y: number;
  radius: number;
  // fall は、落ちる速さ (ピクセル毎秒)。
  fall: number;
  // sway は、左右に揺れる速さの最大 (ピクセル毎秒)。swayRate と phase で、雪ごとに揺れ方をずらす。
  sway: number;
  swayRate: number;
  phase: number;
  opacity: number;
  // lands は、カードの上に積もるかどうか。手前を降る雪だけが積もり、奥を降る雪はカードを通り過ぎる。
  lands: boolean;
  // passes は、積もる前に通り過ぎる辺の数。上の辺だけに雪が集まらないよう、下の辺へも届かせる。
  passes: number;
};

// Ledge は、雪が積もるカードの上の辺。left と top は、画面の中の辺の左端。pile と limit は、SnowField と同じくカラムごとに持つ。
export type Ledge = {
  left: number;
  top: number;
  width: number;
  // radius は、上の左右の角の丸みの半径。雪の土台を、角の丸みに沿って下げる。
  radius: number;
  // height は、積もる高さの上限。
  height: number;
  pile: Float32Array;
  limit: Float32Array;
};

// Powder は、掃かれて舞い上がった粉雪。漂いながら薄れて消え、積もらない。
export type Powder = {
  x: number;
  y: number;
  // vx と vy は、速さ (ピクセル毎秒)。
  vx: number;
  vy: number;
  radius: number;
  // opacity は、舞い上がった直後の不透明度。
  opacity: number;
  // phase は、左右の揺れのずれ。
  phase: number;
  // age は、舞い上がってからの秒。life は、消えるまでの秒。
  age: number;
  life: number;
};

export type Point = { x: number; y: number };

export type SnowField = {
  width: number;
  height: number;
  flakes: Flake[];
  // pile は、カラムごとの積もった高さ。limit は、カラムごとの積もる高さの上限で、なだらかな起伏を付ける。
  pile: Float32Array;
  limit: Float32Array;
  // powder は、舞っている粉雪。loose は、掃いた雪のうち、まだ粉雪にしていない量。
  powder: Powder[];
  loose: number;
  // time は、降り始めてからの秒。
  time: number;
};

function newFlake(width: number, y: number, random: () => number): Flake {
  const radius = 1.4 + random() * 2.8;

  return {
    x: random() * width,
    y,
    radius,
    // 大きい雪ほど、手前にあるように速く落とす。ふわりと見えるよう、ゆっくり落とし、大きく揺らす。
    fall: 22 + radius * 9 + random() * 10,
    sway: 10 + random() * 22,
    swayRate: 0.3 + random() * 0.7,
    phase: random() * Math.PI * 2,
    opacity: 0.6 + random() * 0.4,
    lands: random() < landingRatio,
    // 半分は最初の辺に積もり、残りの半分は次の辺に、と半分ずつ下へ届く。
    passes: Math.min(3, Math.floor(-Math.log2(1 - random()))),
  };
}

function newLimit(columns: number, random: () => number): Float32Array {
  const limit = new Float32Array(columns);
  const first = random() * Math.PI * 2;
  const second = random() * Math.PI * 2;
  for (let column = 0; column < columns; column++) {
    const wave =
      0.5 +
      0.3 * Math.sin(column * columnWidth * 0.011 + first) +
      0.2 * Math.sin(column * columnWidth * 0.037 + second);
    limit[column] = maxPileHeight * (0.45 + 0.55 * wave);
  }

  return limit;
}

// createSnowField は、width × height の画面に降る雪を作る。大きさのない画面では、雪を作らない。
export function createSnowField(
  width: number,
  height: number,
  random: () => number = Math.random,
): SnowField {
  if (width <= 0 || height <= 0) {
    return {
      width: 0,
      height: 0,
      flakes: [],
      pile: new Float32Array(0),
      limit: new Float32Array(0),
      powder: [],
      loose: 0,
      time: 0,
    };
  }
  const columns = Math.ceil(width / columnWidth);
  // 開いてすぐに降っているよう、最初の雪は画面の全体に散らす。
  const flakes = Array.from({ length: flakeCount(width, height) }, () =>
    newFlake(width, random() * height, random),
  );

  return {
    width,
    height,
    flakes,
    pile: new Float32Array(columns),
    limit: newLimit(columns, random),
    powder: [],
    loose: 0,
    time: 0,
  };
}

// flakeCount は、width × height の画面に降らせる雪の数を返す。
function flakeCount(width: number, height: number): number {
  return Math.min(maxFlakes, Math.max(minFlakes, Math.round((width * height) / areaPerFlake)));
}

// resample は、カラムごとの値 values を、columns 個のカラムに引き伸ばす (縮める)。幅の割合が同じ位置の、隣り合う 2 つのカラムの間の値を取る。
// 近い 1 つのカラムの値をそのまま取ると、幅を繰り返し変えたときに山が削れていく。
function resample(values: Float32Array, columns: number): Float32Array {
  const next = new Float32Array(columns);
  for (let column = 0; column < columns; column++) {
    const position = ((column + 0.5) / columns) * values.length - 0.5;
    const low = Math.min(values.length - 1, Math.max(0, Math.floor(position)));
    const high = Math.min(values.length - 1, low + 1);
    const ratio = Math.min(1, Math.max(0, position - low));
    next[column] = (values[low] ?? 0) * (1 - ratio) + (values[high] ?? 0) * ratio;
  }

  return next;
}

// resizeSnowField は、画面の大きさが変わったときに、降っている雪と積もった雪を残して大きさを合わせる。
// 大きさが同じなら、field をそのまま返す。ウィンドウの端を動かす間や、スマートフォンでアドレスバーが出入りする間に、
// 雪が飛んだり、積もった雪が減ったりしないようにする。
export function resizeSnowField(
  field: SnowField,
  width: number,
  height: number,
  random: () => number = Math.random,
): SnowField {
  if (field.width === width && field.height === height) {
    return field;
  }
  if (width <= 0 || height <= 0 || field.width <= 0 || field.height <= 0) {
    return createSnowField(width, height, random);
  }
  const columns = Math.ceil(width / columnWidth);
  const sameColumns = columns === field.pile.length;
  // 幅が変わったら、右の外に出た雪を幅の中に入れ直す。低くなった画面の下に出た雪は、上から降り直す。
  const flakes = field.flakes
    .slice(0, flakeCount(width, height))
    .map((flake) =>
      flake.y > height
        ? newFlake(width, -flake.radius - random() * 40, random)
        : { ...flake, x: flake.x % width },
    );
  while (flakes.length < flakeCount(width, height)) {
    flakes.push(newFlake(width, -random() * height, random));
  }

  return {
    width,
    height,
    flakes,
    pile: sameColumns ? field.pile : resample(field.pile, columns),
    limit: sameColumns ? field.limit : resample(field.limit, columns),
    powder: field.powder,
    loose: field.loose,
    time: field.time,
  };
}

// ledgeDrop は、辺の左端から offset の位置で、角の丸みの分だけ土台が辺より下がる高さを返す。角の外では 0 を返す。
export function ledgeDrop(ledge: Pick<Ledge, 'width' | 'radius'>, offset: number): number {
  const radius = Math.max(0, Math.min(ledge.radius, ledge.width / 2));
  const fromEdge = Math.min(offset, ledge.width - offset);
  if (fromEdge >= radius) {
    return 0;
  }
  const inside = radius - Math.max(0, fromEdge);

  return radius - Math.sqrt(radius * radius - inside * inside);
}

// createLedge は、(left, top) から幅 width の、カードの上の辺を作る。radius は、上の角の丸みの半径。height は、積もる高さの上限。
export function createLedge(
  left: number,
  top: number,
  width: number,
  random: () => number = Math.random,
  radius = 0,
  height = maxLedgeHeight,
): Ledge {
  const columns = Math.max(0, Math.ceil(width / columnWidth));
  const limit = new Float32Array(columns);
  const phase = random() * Math.PI * 2;
  const inset = Math.min(radius, width / 2) * ledgeInset;
  for (let column = 0; column < columns; column++) {
    const center = (column + 0.5) * columnWidth;
    const fromEdge = Math.min(center, width - center);
    const taper = Math.min(1, Math.max(0, fromEdge - inset) / ledgeTaper);
    const wave = 0.8 + 0.2 * Math.sin(center * 0.045 + phase);
    limit[column] = height * taper * wave;
  }

  return { left, top, width, radius, height, pile: new Float32Array(columns), limit };
}

// resizeLedge は、幅の変わったカードの上の辺を、積もった雪を残して作り直す。幅が同じなら、ledge をそのまま返す。
// 上限も引き伸ばして引き継ぐ。作り直すと、幅を変えるたびに起伏が変わり、積もった雪が削れる。
export function resizeLedge(ledge: Ledge, width: number): Ledge {
  if (ledge.width === width) {
    return ledge;
  }
  const columns = Math.max(0, Math.ceil(width / columnWidth));
  if (ledge.pile.length === 0 || columns === 0) {
    return createLedge(ledge.left, ledge.top, width, Math.random, ledge.radius, ledge.height);
  }

  return {
    left: ledge.left,
    top: ledge.top,
    width,
    radius: ledge.radius,
    height: ledge.height,
    pile: resample(ledge.pile, columns),
    limit: resample(ledge.limit, columns),
  };
}

function deposit(pile: Float32Array, limit: Float32Array, column: number, radius: number): void {
  const half = (depositKernel.length - 1) / 2;
  for (const [index, weight] of depositKernel.entries()) {
    const target = column + index - half;
    if (target < 0 || target >= pile.length) {
      continue;
    }
    pile[target] = Math.min(
      limit[target] ?? 0,
      (pile[target] ?? 0) + radius * depositScale * weight,
    );
  }
}

// landOnLedge は、下の端が before から after へ落ちた雪 flake が、カードの上の辺に届いていれば、そこに積もらせて true を返す。
function landOnLedge(
  flake: Flake,
  before: number,
  after: number,
  ledges: readonly Ledge[],
): boolean {
  for (const ledge of ledges) {
    const offset = flake.x - ledge.left;
    if (offset < 0 || offset >= ledge.width) {
      continue;
    }
    const column = Math.min(ledge.pile.length - 1, Math.floor(offset / columnWidth));
    const surface = ledge.top + ledgeDrop(ledge, offset) - (ledge.pile[column] ?? 0);
    if (before <= surface && after >= surface) {
      if (flake.passes > 0) {
        flake.passes--;
        continue;
      }
      deposit(ledge.pile, ledge.limit, column, flake.radius);

      return true;
    }
  }

  return false;
}

// stepSnowField は、雪を seconds 秒だけ進める。積もった面に届いた雪は、そこに積もり、上から降り直す。
// ledges を渡すと、手前を降る雪は、その上にも積もる。
export function stepSnowField(
  field: SnowField,
  seconds: number,
  random: () => number = Math.random,
  ledges: readonly Ledge[] = [],
): void {
  if (field.width <= 0 || field.height <= 0) {
    return;
  }
  field.time += seconds;
  stepPowder(field, seconds);
  // 風は、ゆっくり向きと強さを変える。雪の全体が、同じ向きにゆるく流れる。
  const wind = 7 * Math.sin(field.time * 0.11) + 4 * Math.sin(field.time * 0.29 + 1.3);
  for (const flake of field.flakes) {
    const before = flake.y + flake.radius;
    flake.y += flake.fall * seconds;
    // 大きい雪 (手前の雪) ほど、風で大きく流す。
    const drift = wind * (0.5 + flake.radius / 4);
    flake.x += (Math.sin(field.time * flake.swayRate + flake.phase) * flake.sway + drift) * seconds;
    // 左右の端から出た雪は、反対の端から入れる。
    flake.x = ((flake.x % field.width) + field.width) % field.width;
    const after = flake.y + flake.radius;
    const column = Math.min(field.pile.length - 1, Math.floor(flake.x / columnWidth));
    const onLedge = flake.lands && landOnLedge(flake, before, after, ledges);
    const onGround = !onLedge && after >= field.height - (field.pile[column] ?? 0);
    if (onGround) {
      deposit(field.pile, field.limit, column, flake.radius);
    }
    if (onLedge || onGround) {
      Object.assign(flake, newFlake(field.width, -flake.radius - random() * 40, random));
    }
  }
}

// stepPowder は、粉雪を seconds 秒だけ進め、消える時間になったものを除く。
function stepPowder(field: SnowField, seconds: number): void {
  const keep = Math.exp(-powderDrag * seconds);
  for (const grain of field.powder) {
    grain.age += seconds;
    grain.vx *= keep;
    grain.vy = powderFall + (grain.vy - powderFall) * keep;
    grain.x += (grain.vx + Math.sin(grain.age * 3 + grain.phase) * 9) * seconds;
    grain.y += grain.vy * seconds;
  }
  field.powder = field.powder.filter((grain) => grain.age < grain.life);
}

// powderOpacity は、粉雪の不透明度を返す。舞い上がった直後から、少しずつ薄れる。
export function powderOpacity(grain: Pick<Powder, 'age' | 'life' | 'opacity'>): number {
  const rest = Math.max(0, 1 - grain.age / grain.life);

  return grain.opacity * rest * (2 - rest);
}

// Pile は、掃く対象になる積もった雪。left は左端、baseOf は、左端からの位置ごとの土台の高さ。
type Pile = { heights: Float32Array; left: number; baseOf: (offset: number) => number };

// sweepSnow は、ポインタが seconds 秒で from から to へ動いたときに、触れた雪を掃く。画面の下の雪と、ledges の雪が対象。
// 掃いた雪は減らし、動かした向きへ粉雪として舞わせる。動いていなければ掃かない。
// 1 度に遠くまで動いても間の雪を飛ばさないよう、カラムの幅ごとに区切って掃く。
export function sweepSnow(
  field: SnowField,
  ledges: readonly Ledge[],
  from: Point,
  to: Point,
  seconds: number,
  random: () => number = Math.random,
): void {
  const distance = Math.hypot(to.x - from.x, to.y - from.y);
  if (field.width <= 0 || field.height <= 0 || distance === 0) {
    return;
  }
  const piles: Pile[] = [
    { heights: field.pile, left: 0, baseOf: () => field.height },
    ...ledges.map((ledge) => ({
      heights: ledge.pile,
      left: ledge.left,
      baseOf: (offset: number) => ledge.top + ledgeDrop(ledge, offset),
    })),
  ];
  const speed = Math.min(maxThrowSpeed, distance / Math.max(seconds, 0.001));
  const thrown = {
    x: ((to.x - from.x) / distance) * speed,
    y: ((to.y - from.y) / distance) * speed,
  };
  const steps = Math.ceil(distance / columnWidth);
  // 区切りの幅が columnWidth より狭いときは、その分だけ弱く掃く。細かく動かしても、同じ距離なら同じだけ減る。
  const strength = 1 - (1 - broomStrength) ** (distance / steps / columnWidth);
  for (let step = 1; step <= steps; step++) {
    const at = {
      x: from.x + ((to.x - from.x) * step) / steps,
      y: from.y + ((to.y - from.y) * step) / steps,
    };
    for (const pile of piles) {
      sweepPile(field, pile, at, strength, thrown, random);
    }
  }
}

// sweepPile は、at にあるポインタに触れた雪を、pile から掃く。
function sweepPile(
  field: SnowField,
  { heights, left, baseOf }: Pile,
  at: Point,
  strength: number,
  thrown: Point,
  random: () => number,
): void {
  const first = Math.max(0, Math.floor((at.x - left - broomRadius) / columnWidth));
  const last = Math.min(heights.length - 1, Math.floor((at.x - left + broomRadius) / columnWidth));
  for (let column = first; column <= last; column++) {
    const height = heights[column] ?? 0;
    if (height <= 0) {
      continue;
    }
    const offset = (column + 0.5) * columnWidth;
    const base = baseOf(offset);
    // 雪の柱 (base - height から base まで) の、ポインタに一番近い点までの距離で、掃く強さを決める。
    const nearest = Math.min(base, Math.max(base - height, at.y));
    const near = 1 - Math.hypot(left + offset - at.x, nearest - at.y) / broomRadius;
    if (near <= 0) {
      continue;
    }
    const rest = height * (1 - strength * near * near * (3 - 2 * near));
    const swept = rest < minSweptHeight ? height : height - rest;
    heights[column] = height - swept;
    field.loose += swept;
    while (field.loose >= snowPerPowder) {
      field.loose -= snowPerPowder;
      if (field.powder.length < maxPowder) {
        field.powder.push(newPowder(left + offset, base - height * random(), thrown, random));
      }
    }
  }
}

// newPowder は、(x, y) から舞い上がる粉雪を作る。thrown は、ポインタの速さ (ピクセル毎秒)。
function newPowder(x: number, y: number, thrown: Point, random: () => number): Powder {
  const puff = random() < puffRatio;

  return {
    x,
    y,
    // ポインタの勢いの一部を受けて流れ、少し上へふわりと浮く。
    vx: thrown.x * (0.1 + random() * 0.3) + (random() - 0.5) * 50,
    vy: thrown.y * (0.05 + random() * 0.15) - 25 - random() * 65,
    radius: puff ? 4 + random() * 5 : 0.6 + random() * 1.3,
    opacity: puff ? 0.16 + random() * 0.16 : 0.5 + random() * 0.4,
    phase: random() * Math.PI * 2,
    age: 0,
    life: 0.8 + random() * 1,
  };
}
