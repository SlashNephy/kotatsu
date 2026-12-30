// ブラウザ内でデコードする経路 (#1516) の、worker の OffscreenCanvas に WebGL2 でフレームを描く部分。
// デコードしたフレームの Y、U、V の 3 面を R8 のテクスチャ 3 枚に上げ (JS 側で複製せずに、WASM のメモリから直に)、
// インタレースのフレームはフィールドごとに描く。描くフィールドの行はそのまま使い、抜けた行は、もう片方のフィールドの値 o と、
// 上下の行を縁の向きに沿って補間した値を、動きの度合いで混ぜる。動きは、前後のフレームの同じ行との差で見分ける。
// 止まっている画素は o を使う (縁取りのある字や細い横線が、フィールドごとに上下に揺れないように)。
// 色差 (4:2:0) も同じ規則で埋め、止まっている度合いは輝度で決めたものを使う。
// 画素の縦横比を掛けて横に引き伸ばすときは (地上波は 1440 から 1920)、横に隣り合う 2 つの画素の間を線形に補間する。縦はそのまま使う。
// 映像を拡大するとき (#1654、#2276) は、解除したフレームを、元の (符号化された) 大きさのテクスチャに描き、拡大 (pictureUpscaler) に
// 渡して canvas へ描かせる。拡大は、yadif に渡すときと同じ PictureScaler の約束で呼ぶ。擬似 HDR (#1656) も、同じ処理が
// canvas へ描く最後のステップで描く。拡大せずに擬似 HDR で描くときは、映す大きさのテクスチャに描いて渡す。
// どちらもしないときは、今までどおり canvas へ直に描く。
// フレームの補間 (#1655、#2276) は、前後の 2 フレームを scaler に渡す大きさのテクスチャに描いてから、補間の処理 (interpolator) で
// その間の時刻のフレームを作る。拡大か擬似 HDR で描くなら、作ったフレームを scaler に渡し、そうでなければ canvas へ直に描く。

import type { PictureScaler } from '@mpeg2toh264/yadif';

import { hdrOutputSupported } from './hdrDrawing';
import { createInterpolator, type Interpolator } from './interpolator';
import type { Reference } from './pictureQueue';
import { maxDimension, type Size } from './pictureUpscaler';

// ColorMatrix は、YUV から RGB への変換の規格。どちらも限定レンジ。
export type ColorMatrix = 'bt709' | 'bt601';

// PictureSlot は、1 フレーム分のテクスチャ。
export type PictureSlot = {
  y: WebGLTexture;
  u: WebGLTexture;
  v: WebGLTexture;
  width: number;
  height: number;
};

// PlanePointer は、WASM のメモリの中の 1 面の位置と、1 行のバイト数。
export type PlanePointer = { pointer: number; stride: number };

// Neighbors は、映すフレームの前後のフレームと、そのうちどちらと抜けた行を比較するか。フレームは、なければ null。
export type Neighbors = {
  previous: PictureSlot | null;
  next: PictureSlot | null;
  reference: Reference;
};

// DrawRequest は、描くフレームとフィールド。
export type DrawRequest = {
  slot: PictureSlot;
  // bottom は、2:3 プルダウンから組み直したフレーム (#2276) で、下のフィールドの行を取るフレーム。上のフィールドの行は slot から取り、
  // 解除せずにそのまま並べる。組み直したフレームでなければ null。
  bottom: PictureSlot | null;
  // neighbors は、インタレ解除で比較する前後のフレーム。比較しなければ null。
  neighbors: Neighbors | null;
  interlaced: boolean;
  // parity は、描くフィールドが画像の上 (0) か下 (1) か。
  parity: 0 | 1;
  matrix: ColorMatrix;
};

const vertexShader = `#version 300 es
void main() {
  // 画面全体を覆う 1 つの三角形。
  vec2 p = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2);
  gl_Position = vec4(p * 2.0 - 1.0, 0.0, 1.0);
}`;

const fragmentShader = `#version 300 es
precision highp float;
precision highp int;
uniform highp sampler2D uY;
uniform highp sampler2D uU;
uniform highp sampler2D uV;
uniform highp sampler2D uPrevY;
uniform highp sampler2D uNextY;
uniform highp sampler2D uBottomY;
uniform highp sampler2D uBottomU;
uniform highp sampler2D uBottomV;
uniform int uWeave;
uniform int uField;
uniform int uInterlaced;
uniform int uHasPrev;
uniform int uHasNext;
uniform int uReference;
uniform int uSteady;
uniform vec2 uSource;
uniform vec2 uOutput;
uniform mat3 uMatrix;
out vec4 fragColor;

// gu は、描く画素の横の位置 (0〜1)。Y、U、V のテクスチャは線形で補間して読むので、画素の縦横比を掛けて横に引き伸ばすときは
// (地上波は 1440 から 1920)、横に隣り合う 2 つの画素の間を補間した値になる。最も近い画素を取ると、横の 3 画素のうち
// 1 画素を 2 回描くことになり、字の縁がぎざぎざになり、線の太さがそろわない。行は画素の中心を読むので、縦は補間しない
// (フィールドの行を混ぜない)。横の位置は、読む画素によらず同じなので、引数の x は使わない。
float gu;
float rowOf(int row, float height) { return (float(clamp(row, 0, int(height) - 1)) + 0.5) / height; }
float y(ivec2 p) { return texture(uY, vec2(gu, rowOf(p.y, uSource.y))).r; }
vec2 c(ivec2 p) {
  vec2 at = vec2(gu, rowOf(p.y, floor(uSource.y / 2.0)));
  return vec2(texture(uU, at).r, texture(uV, at).r);
}
float by(ivec2 p) { return texture(uBottomY, vec2(gu, rowOf(p.y, uSource.y))).r; }
vec2 bc(ivec2 p) {
  vec2 at = vec2(gu, rowOf(p.y, floor(uSource.y / 2.0)));
  return vec2(texture(uBottomU, at).r, texture(uBottomV, at).r);
}

// at は、行 row の輝度を、描く画素から横に dx 画素ずらして読む。
float at(highp sampler2D plane, int row, float dx) {
  return texture(plane, vec2(gu + dx / uSource.x, rowOf(row, uSource.y))).r;
}

// ramp は、low 以下で 0、high 以上で 1 になる、なだらかな度合い。low と high は 0〜255 の輝度で渡す。
float ramp(float low, float high, float value) {
  return smoothstep(low / 255.0, high / 255.0, value);
}

// keepAt は、このフィールドにない輝度の行 row で、もう片方のフィールドの値をそのまま使う度合いを返す。
// 止まっていれば 1。動いていても、動きが小さく、上下の行から飛び出していなければ (くしが出ていなければ) 半分まで使う。
// 比較するフレームがなければ、上下の行から飛び出した量だけで決める。
float keepAt(int row) {
  float a = at(uY, row - 1, 0.0);
  float b = at(uY, row + 1, 0.0);
  float o = at(uY, row, 0.0);
  float inside = 1.0 - ramp(4.0, 24.0, max(0.0, max(o - max(a, b), min(a, b) - o)));
  if (uReference == 0) return inside;
  float sides = 0.0;
  float before = o;
  float after = o;
  if (uHasPrev == 1) {
    before = at(uPrevY, row, 0.0);
    sides = max(abs(a - at(uPrevY, row - 1, 0.0)), abs(b - at(uPrevY, row + 1, 0.0)));
  }
  if (uHasNext == 1) {
    after = at(uNextY, row, 0.0);
    sides = max(sides, max(abs(a - at(uNextY, row - 1, 0.0)), abs(b - at(uNextY, row + 1, 0.0))));
  }
  float motion = abs(o - (uReference == 1 ? before : after));
  // 横に隣り合う画素も比較する。細かい模様が動くと、違う模様の画素がたまたま同じ値になり、止まって見えることがあるためである。
  for (float dx = -1.0; dx <= 1.0; dx += 2.0) {
    float other = uReference == 1 ? at(uPrevY, row, dx) : at(uNextY, row, dx);
    motion = max(motion, abs(at(uY, row, dx) - other));
  }
  // 前後のどちらのフレームとも同じ値なら、上下の行の動きは弱めて数える。動く背景の上で止まっている細い線まで、動いていると
  // みなさないためである。片方とだけ同じなら、動いた画素がたまたま同じ値に戻ったことがあるので、弱めない。
  float weight = uSteady == 1 ? mix(0.25, 1.0, ramp(3.0, 16.0, max(abs(o - before), abs(o - after)))) : 1.0;
  motion = max(motion, weight * sides);
  return max(1.0 - ramp(3.0, 16.0, motion), 0.5 * inside * (1.0 - ramp(60.0, 160.0, motion)));
}

// spatialAt は、抜けた行 row の輝度を、上下の行だけから補間する。縦にまっすぐ補間した値より、斜めに向かい合う画素のほうが
// はっきり似ていれば、その向きに沿って補間する。向きは、縦から 1 画素ずつ傾け、似ている度合いが上がり続ける間だけ探す
// (離れた所にたまたま似た画素があっても、つながない)。
float spatialAt(int row) {
  float a[11];
  float b[11];
  for (int i = 4; i <= 6; i++) {
    a[i] = at(uY, row - 1, float(i - 5));
    b[i] = at(uY, row + 1, float(i - 5));
  }
  float value = (9.0 * (a[5] + b[5]) - at(uY, row - 3, 0.0) - at(uY, row + 3, 0.0)) / 16.0;
  float vertical = (abs(a[4] - b[4]) + abs(a[5] - b[5]) + abs(a[6] - b[6])) / 3.0;
  float best = vertical * 0.6 - 2.0 / 255.0;
  if (best > 0.0) {
    for (int i = 0; i < 4; i++) {
      a[i] = at(uY, row - 1, float(i - 5));
      b[i] = at(uY, row + 1, float(i - 5));
      a[i + 7] = at(uY, row - 1, float(i + 2));
      b[i + 7] = at(uY, row + 1, float(i + 2));
    }
    for (int side = -1; side <= 1; side += 2) {
      float last = vertical;
      for (int d = 1; d <= 4; d++) {
        int s = side * d;
        float cost = (abs(a[4 + s] - b[4 - s]) + abs(a[5 + s] - b[5 - s]) + abs(a[6 + s] - b[6 - s])) / 3.0
          + float(d) / 255.0;
        if (cost > last) break;
        last = cost;
        if (cost < best) {
          best = cost;
          value = (a[5 + s] + b[5 - s]) * 0.5;
        }
      }
    }
  }
  float room = 8.0 / 255.0;
  return clamp(value, min(a[5], b[5]) - room, max(a[5], b[5]) + room);
}

void main() {
  // 描く先は行を下から数え、元の画像は上から数える。
  vec2 uv = vec2(gl_FragCoord.x / uOutput.x, 1.0 - gl_FragCoord.y / uOutput.y);
  gu = uv.x;
  ivec2 p = ivec2(uv * uSource);
  ivec2 q = ivec2(uv * uSource * 0.5);
  float luma;
  vec2 chroma;
  if (uWeave == 1) {
    // 組み直したフレーム。上のフィールドの行 (偶数) は uY、下のフィールドの行 (奇数) は uBottomY から取る。
    // 4:2:0 のインタレースでは、色差の行もフィールドごとに交互に並ぶ。
    luma = (p.y & 1) == 0 ? y(p) : by(p);
    chroma = (q.y & 1) == 0 ? c(q) : bc(q);
  } else if (uInterlaced == 0) {
    luma = y(p);
    chroma = c(q);
  } else {
    // 度合いは、p と同じ 2 行の組の中で、このフィールドにない輝度の行で決める。p がその行なら p 自身。
    // 色差の行は 2 行の輝度の組に 1 行で、輝度の行がこのフィールドにあっても、色差の行は抜けていることがある。
    // そのときも、組の中の抜けた輝度の行で、動いているかを計測する。
    // どちらの行もこのフィールドにあれば、度合いは要らない。
    bool complete = (p.y & 1) == uField && (q.y & 1) == uField;
    float keep = complete ? 1.0 : keepAt((p.y & ~1) | (1 - uField));
    if ((p.y & 1) == uField) {
      luma = y(p);
    } else {
      luma = keep >= 1.0 ? y(p) : mix(spatialAt(p.y), y(p), keep);
    }
    // 色差の行も、フィールドごとに交互に並ぶ。抜けた行は、輝度で決めた度合いで、上下の平均ともう片方の値を混ぜる。
    if ((q.y & 1) == uField) {
      chroma = c(q);
    } else {
      vec2 ca = c(q - ivec2(0, 1));
      vec2 cb = c(q + ivec2(0, 1));
      chroma = mix((ca + cb) * 0.5, c(q), keep);
    }
  }
  // 限定レンジ (Y は 16〜235、C は 16〜240 で中心 128) を伸ばす。
  vec3 yuv = vec3(
    (luma - 16.0 / 255.0) * (255.0 / 219.0),
    (chroma.x - 128.0 / 255.0) * (255.0 / 224.0),
    (chroma.y - 128.0 / 255.0) * (255.0 / 224.0)
  );
  fragColor = vec4(clamp(uMatrix * yuv, 0.0, 1.0), 1.0);
}`;

// matrices は、YUV (Y、Cb、Cr) から RGB への変換。WebGL の mat3 はカラムごとに並べる。
const matrices: Record<ColorMatrix, Float32Array> = {
  bt709: new Float32Array([1, 1, 1, 0, -0.1873, 1.8556, 1.5748, -0.4681, 0]),
  bt601: new Float32Array([1, 1, 1, 0, -0.3441, 1.772, 1.402, -0.7141, 0]),
};

const uniformNames = [
  'uY',
  'uU',
  'uV',
  'uPrevY',
  'uNextY',
  'uBottomY',
  'uBottomU',
  'uBottomV',
  'uWeave',
  'uField',
  'uInterlaced',
  'uHasPrev',
  'uHasNext',
  'uReference',
  'uSteady',
  'uSource',
  'uOutput',
  'uMatrix',
] as const;

type Uniforms = Record<(typeof uniformNames)[number], WebGLUniformLocation | null>;

// keepAspect は、拡大して描く大きさ output を、映す大きさ picture の縦横比に広げて返す。広げると limit (GPU が描ける一辺の上限) を
// 超えるなら、比率を保って縮める。拡大の処理は片方の向きだけ拡大するときや、横に引き伸ばす切り抜き (#824) で、映像と違う比率の
// 大きさを返す。canvas は CSS (object-fit: contain) で枠に収めるので、比率が違うと絵が縦か横に縮む。データ放送へ移すときも
// object-fit: contain で広げる (mediaFit.ts) ので、canvas を置き直すのではなく、描く大きさの比率を映像にそろえる。
export function keepAspect(output: Size, picture: Size, limit: number): Size {
  const aspect = picture.width / picture.height;
  const width = Math.max(output.width, Math.round(output.height * aspect));
  const height = Math.max(output.height, Math.round(output.width / aspect));
  const fit = Math.min(1, limit / width, limit / height);

  return { width: Math.floor(width * fit), height: Math.floor(height * fit) };
}

// Target は、拡大する前のフレームを描くテクスチャと、それを描き先にする framebuffer。
type Target = {
  framebuffer: WebGLFramebuffer;
  texture: WebGLTexture;
  width: number;
  height: number;
};

// PictureRenderer は、OffscreenCanvas に WebGL2 でフレームを描く。
export class PictureRenderer {
  private readonly gl: WebGL2RenderingContext;
  private readonly program: WebGLProgram;
  private readonly uniforms: Uniforms;
  // free は、使い終えたテクスチャの組。大きさが同じなら使い回す。
  private readonly free: PictureSlot[] = [];
  // picture は、映す大きさ (画素の縦横比を掛けた後)。拡大しないときは、canvas もこの大きさにする。
  private picture: Size = { width: 0, height: 0 };
  // frame は、フレームの元の (符号化された) 大きさ。拡大するときはこの大きさで解除してから拡大する。
  // 地上波の 1440×1080 を、映す大きさ (1920×1080) に伸ばしてから拡大すると、1080p の画面では拡大しなくなり、
  // 大きな画面でも、横に補間して伸ばした画素を拡大することになる。
  private frame: Size = { width: 0, height: 0 };
  // scaler は、フレームを拡大か擬似 HDR で描く処理。どちらもしなければ null。box は、絵を映す矩形の端末の画素での大きさ。
  private scaler: PictureScaler | null = null;
  private box: Size | null = null;
  // upscale は、拡大するか。拡大するなら元の大きさ、擬似 HDR だけなら映す大きさのフレームを scaler に渡す。
  private upscale = false;
  // source は、scaler に渡すフレームの大きさ。
  private source: Size = { width: 0, height: 0 };
  // output は、拡大して描く大きさ (canvas の大きさ)。拡大しなければ null。
  private output: Size | null = null;
  // target は、拡大する前のフレームを描く先。拡大するときだけ作る。
  private target: Target | null = null;
  // interpolator は、フレームの補間の処理。最初に補間するときに作る。作れないか、途中で失敗したら、interpolationBroken にし、以後は補間しない。
  private interpolator: Interpolator | null = null;
  private interpolationBroken = false;
  // pair は、補間する前後のフレームと、それを描いたテクスチャ。前後のフレームが同じなら、描き直さずに使う。
  private pair: { previous: DrawRequest; next: DrawRequest; from: Target; to: Target } | null =
    null;
  // spare は、pair が使っていない、前後のフレームを描くテクスチャ。
  private spare: Target[] = [];

  constructor(private readonly canvas: OffscreenCanvas) {
    const gl = canvas.getContext('webgl2', {
      // 擬似 HDR (#1656) で描画先の形式を変えるには、alpha のあるコンテキストが要る。どのフレームも不透明に描くので、
      // 見え方は変わらない。WebGL の HDR の出力を持たないブラウザでは、今までどおり alpha なしで作る。
      alpha: hdrOutputSupported(),
      antialias: false,
      depth: false,
      stencil: false,
      preserveDrawingBuffer: false,
      // ソフトウェアの描画 (SwiftShader) では、1 フレームの描画がその持ち時間を超えるおそれがあるので使わない。
      failIfMajorPerformanceCaveat: true,
    });
    if (gl === null) {
      throw new Error('WebGL2 is not available');
    }
    this.gl = gl;
    this.program = compile(gl);
    this.uniforms = Object.fromEntries(
      uniformNames.map((name) => [name, gl.getUniformLocation(this.program, name)]),
    ) as Uniforms;
  }

  // resize は、映す大きさ picture (画素の縦横比を掛けた後) と、フレームの元の大きさ frame を変え、描く先の大きさを決め直す。
  resize(picture: Size, frame: Size): void {
    this.picture = picture;
    this.frame = frame;
    this.layout();
  }

  // setScaler は、拡大か擬似 HDR で描く処理と、絵を映す矩形の端末の画素での大きさと、拡大するかを変え、描く先の大きさを
  // 決め直す。大きさの決め方は設定にもよるので、設定を変えたときにも呼ぶ。描き直す必要があれば true を返す。
  // canvas の大きさが変わると描いたものは消え、scaler で描いている間は鮮鋭化の強さなどを描くときに読むためである。
  setScaler(scaler: PictureScaler | null, box: Size | null, upscale: boolean): boolean {
    this.scaler = scaler;
    this.box = box;
    this.upscale = upscale;

    return this.layout() || this.output !== null;
  }

  // layout は、拡大して描く大きさを拡大の処理に決めさせ、canvas をその大きさ (拡大しなければ映す大きさ) にする。
  // 拡大しないなら、拡大する前のフレームを描く先を片付ける。canvas の大きさか拡大して描く大きさを変えたら true を返す。
  private layout(): boolean {
    const { picture, frame, scaler, box, gl } = this;
    const before = this.output;
    let source = this.upscale ? frame : picture;
    let size =
      scaler === null || picture.width <= 0 || source.width <= 0 || (this.upscale && box === null)
        ? null
        : scaler.size(gl, source.width, source.height, box?.width ?? 0, box?.height ?? 0);
    // 拡大しないが擬似 HDR で描くとき、scaler はフレームの大きさをそのまま返す (拡大する大きさは、元の大きさより必ず大きい)。
    // 元の大きさのまま映像の比率に広げると、拡大の処理を通ってしまうので、映す大きさのフレームをそのままコピーさせる。
    if (size !== null && size.width === source.width && size.height === source.height) {
      source = picture;
      size = picture;
    }
    this.source = source;
    this.output = size === null ? null : keepAspect(size, picture, maxDimension(gl));
    if (this.output === null) {
      this.releaseTarget();
    }
    const canvas = this.output ?? picture;
    const resized = this.canvas.width !== canvas.width || this.canvas.height !== canvas.height;
    if (resized) {
      this.canvas.width = canvas.width;
      this.canvas.height = canvas.height;
    }

    return (
      resized || before?.width !== this.output?.width || before?.height !== this.output?.height
    );
  }

  // releaseTarget は、拡大する前のフレームを描く先を消す。
  private releaseTarget(): void {
    if (this.target !== null) {
      this.deleteTarget(this.target);
      this.target = null;
    }
  }

  // acquire は、width × height のフレームを上げるテクスチャの組を返す。使い終えたら release に返す。
  acquire(width: number, height: number): PictureSlot {
    const index = this.free.findIndex((slot) => slot.width === width && slot.height === height);
    if (index >= 0) {
      return this.free.splice(index, 1)[0]!;
    }
    const { gl } = this;

    return {
      y: texture(gl, width, height),
      u: texture(gl, width >> 1, height >> 1),
      v: texture(gl, width >> 1, height >> 1),
      width,
      height,
    };
  }

  // release は、使い終えたテクスチャの組を返す。大きさの違うものが溜まらないよう、違う大きさの組は消す。
  release(slot: PictureSlot): void {
    // 返した組は、次のフレームに使い回すので、補間する前後のフレームとして保持したものは破棄する。
    if (this.pair !== null && [this.pair.previous, this.pair.next].some((r) => usesSlot(r, slot))) {
      this.dropPair();
    }
    for (const other of this.free.filter(
      (free) => free.width !== slot.width || free.height !== slot.height,
    )) {
      this.destroy(other);
    }
    const kept = this.free.filter(
      (free) => free.width === slot.width && free.height === slot.height,
    );
    this.free.length = 0;
    this.free.push(...kept, slot);
  }

  // upload は、WASM のメモリ heap にある 3 面を、slot のテクスチャへ上げる。JS 側では複製しない。
  upload(
    slot: PictureSlot,
    heap: Uint8Array,
    planes: readonly [PlanePointer, PlanePointer, PlanePointer],
  ): void {
    const { gl } = this;
    gl.pixelStorei(gl.UNPACK_ALIGNMENT, 1);
    const targets = [
      [slot.y, slot.width, slot.height],
      [slot.u, slot.width >> 1, slot.height >> 1],
      [slot.v, slot.width >> 1, slot.height >> 1],
    ] as const;
    targets.forEach(([target, width, height], i) => {
      const plane = planes[i]!;
      // 行の右の詰め物は、1 行のバイト数を渡して飛ばす。
      gl.pixelStorei(gl.UNPACK_ROW_LENGTH, plane.stride);
      gl.bindTexture(gl.TEXTURE_2D, target);
      gl.texSubImage2D(
        gl.TEXTURE_2D,
        0,
        0,
        0,
        width,
        height,
        gl.RED,
        gl.UNSIGNED_BYTE,
        heap,
        plane.pointer,
      );
    });
    gl.pixelStorei(gl.UNPACK_ROW_LENGTH, 0);
  }

  // draw は、request のフレームとフィールドを描く。拡大か擬似 HDR で描くなら、元の大きさ (擬似 HDR だけなら映す大きさ) の
  // テクスチャに描いてから、scaler に canvas へ描かせる。描けなければ (作れない、途中で失敗した)、PictureScaler の約束のとおり、
  // 以後は scaler を使わずに映す大きさで描く。
  draw(request: DrawRequest): void {
    const { gl, scaler, output } = this;
    const { width, height } = this.source;
    if (scaler === null || output === null) {
      this.drawPicture(request, null, this.canvas.width, this.canvas.height);

      return;
    }
    const target = this.ensureTarget(width, height);
    this.drawPicture(request, target.framebuffer, width, height);
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    if (scaler.draw(gl, target.texture, false, width, height, output.width, output.height)) {
      return;
    }
    this.scaler = null;
    this.layout();
    this.drawPicture(request, null, this.canvas.width, this.canvas.height);
  }

  // canInterpolate は、補間できるか (作れなかったか、途中で失敗していないか)。
  get canInterpolate(): boolean {
    return !this.interpolationBroken;
  }

  // drawBetween は、previous と next の間の、時刻 t (0〜1) のフレームを作って描く。描けなければ false を返す
  // (呼ぶ側は previous をそのまま描く)。補間できなければ、onUnavailable を呼び、以後は補間しない。
  drawBetween(
    previous: DrawRequest,
    next: DrawRequest,
    t: number,
    onUnavailable?: (error: unknown) => void,
  ): boolean {
    if (this.interpolationBroken) {
      return false;
    }
    const { gl, scaler, output } = this;
    const { width, height } = this.source;
    try {
      this.interpolator ??= createInterpolator(gl);
      this.preparePair(previous, next, width, height);
      if (scaler !== null && output !== null) {
        const target = this.ensureTarget(width, height);
        this.interpolator.compose(t, target.framebuffer, width, height);
        if (scaler.draw(gl, target.texture, false, width, height, output.width, output.height)) {
          return true;
        }
        this.scaler = null;
        this.layout();
      }
      this.interpolator.compose(t, null, this.canvas.width, this.canvas.height);

      return true;
    } catch (error) {
      // 以後は補間しないので、前後のフレームを描くテクスチャも消す。
      this.interpolationBroken = true;
      this.dropPair();
      try {
        for (const target of this.spare.splice(0)) {
          this.deleteTarget(target);
        }
        this.interpolator?.destroy();
      } catch {
        // コンテキストを失っていれば、片付けられなくてもよい。
      }
      this.interpolator = null;
      onUnavailable?.(error);

      return false;
    }
  }

  // preparePair は、補間する前後のフレームを width × height のテクスチャに描き、動きを推し量らせる。
  // 前の組の後ろのフレームが、今の組の前のフレームなら、描いたテクスチャをそのまま使う。
  private preparePair(
    previous: DrawRequest,
    next: DrawRequest,
    width: number,
    height: number,
  ): void {
    const current = this.pair;
    if (
      current !== null &&
      sameFrame(current.previous, previous) &&
      sameFrame(current.next, next) &&
      current.from.width === width &&
      current.from.height === height
    ) {
      return;
    }
    const reuse =
      current !== null &&
      sameFrame(current.next, previous) &&
      current.to.width === width &&
      current.to.height === height;
    if (current !== null) {
      this.spare.push(...(reuse ? [current.from] : [current.from, current.to]));
      this.pair = null;
    }
    // 途中で投げても、取ったテクスチャを spare に戻し、消せるようにする。
    const taken: Target[] = [];
    try {
      const from = reuse ? current.to : this.takeSpare(width, height);
      taken.push(from);
      if (!reuse) {
        this.drawPicture({ ...previous, neighbors: null }, from.framebuffer, width, height);
      }
      const to = this.takeSpare(width, height);
      taken.push(to);
      this.drawPicture({ ...next, neighbors: null }, to.framebuffer, width, height);
      this.gl.bindFramebuffer(this.gl.FRAMEBUFFER, null);
      this.interpolator!.estimate(from.texture, to.texture, width, height);
      this.pair = { previous, next, from, to };
    } catch (error) {
      this.spare.push(...taken);
      throw error;
    }
  }

  // takeSpare は、width × height の、前後のフレームを描くテクスチャを返す。大きさの違うものは消す。
  private takeSpare(width: number, height: number): Target {
    const index = this.spare.findIndex((t) => t.width === width && t.height === height);
    if (index >= 0) {
      return this.spare.splice(index, 1)[0]!;
    }
    for (const other of this.spare.splice(0)) {
      this.deleteTarget(other);
    }

    return createTarget(this.gl, width, height);
  }

  // dropPair は、補間する前後のフレームを忘れ、テクスチャを spare に戻す。
  private dropPair(): void {
    if (this.pair !== null) {
      this.spare.push(this.pair.from, this.pair.to);
      this.pair = null;
    }
  }

  private deleteTarget(target: Target): void {
    this.gl.deleteFramebuffer(target.framebuffer);
    this.gl.deleteTexture(target.texture);
  }

  // ensureTarget は、width × height の、拡大する前のフレームを描く先を返す。大きさが変われば作り直す。
  private ensureTarget(width: number, height: number): Target {
    const current = this.target;
    if (current !== null && current.width === width && current.height === height) {
      return current;
    }
    this.releaseTarget();
    this.target = createTarget(this.gl, width, height);

    return this.target;
  }

  // drawPicture は、request のフレームとフィールドを、framebuffer (null なら canvas) へ width × height で描く。
  // 描く先の行は下から数える (framebuffer の向き) ので、拡大に渡すテクスチャも行を下から持つ。
  private drawPicture(
    request: DrawRequest,
    framebuffer: WebGLFramebuffer | null,
    width: number,
    height: number,
  ): void {
    const { gl, uniforms } = this;
    const { slot, neighbors } = request;
    gl.bindFramebuffer(gl.FRAMEBUFFER, framebuffer);
    gl.viewport(0, 0, width, height);
    gl.useProgram(this.program);
    const bind = (unit: number, target: WebGLTexture, location: WebGLUniformLocation | null) => {
      gl.activeTexture(gl.TEXTURE0 + unit);
      gl.bindTexture(gl.TEXTURE_2D, target);
      gl.uniform1i(location, unit);
    };
    bind(0, slot.y, uniforms.uY);
    bind(1, slot.u, uniforms.uU);
    bind(2, slot.v, uniforms.uV);
    // 前後のフレームは、大きさが同じときだけ比較する (選局した直後と、大きさが変わった直後は、そのフレームの中だけで決める)。
    // 比較しないときも、同じフレームを当てておく (どのテクスチャ単位も、何かを指すようにする)。
    const sameSize = (other: PictureSlot | null | undefined) =>
      other?.width === slot.width && other.height === slot.height ? other : null;
    const previous = sameSize(neighbors?.previous);
    const next = sameSize(neighbors?.next);
    const reference = neighbors?.reference ?? null;
    const compared = reference?.side === 'next' ? next : previous;
    bind(3, (previous ?? slot).y, uniforms.uPrevY);
    bind(7, (next ?? slot).y, uniforms.uNextY);
    gl.uniform1i(uniforms.uHasPrev, previous === null ? 0 : 1);
    gl.uniform1i(uniforms.uHasNext, next === null ? 0 : 1);
    // uReference は、0 なら比較しない、1 なら前、2 なら次のフレームと比較する。
    gl.uniform1i(
      uniforms.uReference,
      reference === null || compared === null ? 0 : reference.side === 'previous' ? 1 : 2,
    );
    // uSteady は、前後のどちらのフレームとも同じ値の画素を、止まっているとみなしやすくするか。前後のどちらかがないか、
    // 比較する時刻の間が空いていれば、動いた画素がたまたま同じ値に戻ることが増えるので、しない。
    gl.uniform1i(
      uniforms.uSteady,
      previous !== null && next !== null && reference?.adjacent === true ? 1 : 0,
    );
    // 組み直したフレームでなければ、使わない口にも同じフレームを当てておく。
    const bottom =
      request.bottom !== null &&
      request.bottom.width === slot.width &&
      request.bottom.height === slot.height
        ? request.bottom
        : null;
    bind(4, (bottom ?? slot).y, uniforms.uBottomY);
    bind(5, (bottom ?? slot).u, uniforms.uBottomU);
    bind(6, (bottom ?? slot).v, uniforms.uBottomV);
    gl.uniform1i(uniforms.uWeave, bottom === null ? 0 : 1);
    gl.uniform1i(uniforms.uField, request.parity);
    gl.uniform1i(uniforms.uInterlaced, request.interlaced ? 1 : 0);
    gl.uniform2f(uniforms.uSource, slot.width, slot.height);
    gl.uniform2f(uniforms.uOutput, width, height);
    gl.uniformMatrix3fv(uniforms.uMatrix, false, matrices[request.matrix]);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
  }

  // dispose は、持っているテクスチャと program を消す。
  dispose(): void {
    for (const slot of this.free.splice(0)) {
      this.destroy(slot);
    }
    this.releaseTarget();
    this.dropPair();
    for (const target of this.spare.splice(0)) {
      this.deleteTarget(target);
    }
    try {
      this.interpolator?.destroy();
    } catch {
      // コンテキストを失っていれば、片付けられなくてもよい。
    }
    this.interpolator = null;
    this.gl.deleteProgram(this.program);
  }

  private destroy(slot: PictureSlot): void {
    this.gl.deleteTexture(slot.y);
    this.gl.deleteTexture(slot.u);
    this.gl.deleteTexture(slot.v);
  }
}

// sameFrame は、2 つの描く求めが、同じフレーム (同じテクスチャの組) を指すか。
function sameFrame(a: DrawRequest, b: DrawRequest): boolean {
  return a.slot === b.slot && a.bottom === b.bottom;
}

// usesSlot は、描く求め request が slot を使うか。
function usesSlot(request: DrawRequest, slot: PictureSlot): boolean {
  return request.slot === slot || request.bottom === slot;
}

// createTarget は、width × height の RGBA8 のテクスチャと、それを描き先にする framebuffer を作る。
function createTarget(gl: WebGL2RenderingContext, width: number, height: number): Target {
  const texture = gl.createTexture();
  gl.bindTexture(gl.TEXTURE_2D, texture);
  gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA8, width, height);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
  const framebuffer = gl.createFramebuffer();
  gl.bindFramebuffer(gl.FRAMEBUFFER, framebuffer);
  gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, texture, 0);
  gl.bindFramebuffer(gl.FRAMEBUFFER, null);

  return { framebuffer, texture, width, height };
}

function texture(gl: WebGL2RenderingContext, width: number, height: number): WebGLTexture {
  const target = gl.createTexture();
  gl.bindTexture(gl.TEXTURE_2D, target);
  gl.texStorage2D(gl.TEXTURE_2D, 1, gl.R8, width, height);
  // 横に引き伸ばすときに隣り合う画素の間を補間するよう、線形で読む (シェーダーの gu)。行は画素の中心を読むので、縦は混ざらない。
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);

  return target;
}

function compile(gl: WebGL2RenderingContext): WebGLProgram {
  const shader = (type: number, source: string) => {
    const created = gl.createShader(type);
    if (created === null) {
      throw new Error('failed to create a shader');
    }
    gl.shaderSource(created, source);
    gl.compileShader(created);
    if (!gl.getShaderParameter(created, gl.COMPILE_STATUS)) {
      throw new Error(`failed to compile a shader: ${gl.getShaderInfoLog(created) ?? ''}`);
    }

    return created;
  };
  const program = gl.createProgram();
  gl.attachShader(program, shader(gl.VERTEX_SHADER, vertexShader));
  gl.attachShader(program, shader(gl.FRAGMENT_SHADER, fragmentShader));
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
    throw new Error(`failed to link the program: ${gl.getProgramInfoLog(program) ?? ''}`);
  }

  return program;
}
