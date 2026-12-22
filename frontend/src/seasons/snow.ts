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

export type SnowField = {
  width: number;
  height: number;
  flakes: Flake[];
  // pile は、カラムごとの積もった高さ。limit は、カラムごとの積もる高さの上限で、なだらかな起伏を付ける。
  pile: Float32Array;
  limit: Float32Array;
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
