// ブラウザの中で詰め替える経路 (設計書 7.2) の、HEVC のビットストリーム (ITU-T H.265) を読む部分。
// 映像はデコードせず、fMP4 に書くのに要る、NAL ユニットの区切りと種類、SPS の大きさ、プロファイル、色だけを読む。

// nalTypes は、nal_unit_type のうち、扱うもの (H.265 Table 7-1)。
export const nalTypes = {
  raslN: 8,
  raslR: 9,
  blaWLP: 16,
  blaWRADL: 17,
  blaNLP: 18,
  idrWRADL: 19,
  idrNLP: 20,
  cra: 21,
  // lastIRAP は、IRAP に予約された番号の終わり。
  lastIRAP: 23,
  vps: 32,
  sps: 33,
  pps: 34,
  aud: 35,
  eos: 36,
  eob: 37,
  filler: 38,
} as const;

// lastSubLayerNonReference は、VCL の種類のうち、同じ層のほかのフレームから参照されないものの番号の終わり。
// この番号までの偶数が、参照されないもの (H.265 7.4.2.2)。
const lastSubLayerNonReference = 14;
// lastVCL は、映像のスライスを載せる種類の番号の終わり。
const lastVCL = 31;

export function nalType(nal: Uint8Array): number {
  return (nal[0]! >> 1) & 0x3f;
}

export function isVCL(type: number): boolean {
  return type <= lastVCL;
}

// isIRAP は、その前のフレームがなくてもデコードを始められるフレームか。
export function isIRAP(type: number): boolean {
  return type >= nalTypes.blaWLP && type <= nalTypes.lastIRAP;
}

// isRASL は、直前の IRAP より前のフレームを参照する、IRAP より先に映るフレームか。IRAP から読み始めたときはデコードできない。
export function isRASL(type: number): boolean {
  return type === nalTypes.raslN || type === nalTypes.raslR;
}

// isSubLayerNonReference は、同じ層のほかのフレームから参照されないフレームか。
export function isSubLayerNonReference(type: number): boolean {
  return type <= lastSubLayerNonReference && type % 2 === 0;
}

// splitNals は、Annex B のバイト列を、NAL ユニット (start code を除いたもの) に分ける。
// 返すものは data の一部を指すので、data を書き換えない。
export function splitNals(data: Uint8Array): Uint8Array[] {
  const nals: Uint8Array[] = [];
  let start = -1;
  let i = 0;
  while (i + 2 < data.length) {
    // 3 バイト目が 2 以上なら、そこまでに start code は始まらない。
    if (data[i + 2]! > 1) {
      i += 3;
      continue;
    }
    if (data[i] === 0 && data[i + 1] === 0 && data[i + 2] === 1) {
      if (start >= 0) {
        pushNal(nals, data, start, i);
      }
      start = i + 3;
      i += 3;
      continue;
    }
    i += 1;
  }
  if (start >= 0) {
    pushNal(nals, data, start, data.length);
  }

  return nals;
}

// pushNal は、data の from から to までの NAL ユニットを足す。後ろの 0 は、次の start code の一部か詰め物なので外す。
// NAL ユニットのヘッダー (2 バイト) に満たないものは足さない。
function pushNal(nals: Uint8Array[], data: Uint8Array, from: number, to: number): void {
  let end = to;
  while (end > from && data[end - 1] === 0) {
    end -= 1;
  }
  if (end - from >= 2) {
    nals.push(data.subarray(from, end));
  }
}

// unescapeNal は、NAL ユニットから、start code と見分けるために挟んだ 0x03 を外す。
export function unescapeNal(nal: Uint8Array): Uint8Array {
  const out = new Uint8Array(nal.length);
  let length = 0;
  let zeros = 0;
  for (const byte of nal) {
    if (zeros >= 2 && byte === 3) {
      zeros = 0;
      continue;
    }
    out[length] = byte;
    length += 1;
    zeros = byte === 0 ? zeros + 1 : 0;
  }

  return out.subarray(0, length);
}

// BitReader は、バイト列をビットごとに読む。終わりを越えて読んだら投げる。
class BitReader {
  private readonly data: Uint8Array;
  private position = 0;

  constructor(data: Uint8Array) {
    this.data = data;
  }

  bit(): number {
    const byte = this.data[this.position >> 3];
    if (byte === undefined) {
      throw new Error('the parameter set is truncated');
    }
    const bit = (byte >> (7 - (this.position & 7))) & 1;
    this.position += 1;

    return bit;
  }

  bits(count: number): number {
    let value = 0;
    for (let i = 0; i < count; i++) {
      value = value * 2 + this.bit();
    }

    return value;
  }

  skip(count: number): void {
    this.position += count;
  }

  // ue は、符号なしの指数ゴロム符号を読む。
  ue(): number {
    let zeros = 0;
    while (this.bit() === 0) {
      zeros += 1;
      if (zeros > 32) {
        throw new Error('the parameter set has an invalid code');
      }
    }

    return 2 ** zeros - 1 + this.bits(zeros);
  }

  // se は、符号ありの指数ゴロム符号を読む。
  se(): number {
    const value = this.ue();

    return value % 2 === 1 ? (value + 1) / 2 : -value / 2;
  }
}

// HevcColor は、映像の色の表し方 (ITU-T H.273 の番号)。
export type HevcColor = {
  primaries: number;
  transfer: number;
  matrix: number;
  fullRange: boolean;
};

// HevcSps は、SPS から読んだもの。
export type HevcSps = {
  width: number;
  height: number;
  profileSpace: number;
  tier: number;
  profileIdc: number;
  // compatibility は、general_profile_compatibility_flags の 32 ビット。
  compatibility: number;
  // constraints は、続く 48 ビットの制約のフラグ。
  constraints: Uint8Array;
  level: number;
  chromaFormat: number;
  bitDepthLuma: number;
  bitDepthChroma: number;
  temporalLayers: number;
  temporalIdNested: boolean;
  // color は、色の表し方。書いていないか、読めなければ null。
  color: HevcColor | null;
};

// parseSps は、SPS の NAL ユニット (ヘッダーを含む) を読む。読めなければ投げる。
export function parseSps(nal: Uint8Array): HevcSps {
  const data = unescapeNal(nal);
  // NAL ユニットのヘッダーの 2 バイトを飛ばす。
  const reader = new BitReader(data.subarray(2));
  reader.skip(4); // sps_video_parameter_set_id
  const maxSubLayersMinus1 = reader.bits(3);
  const temporalIdNested = reader.bit() === 1;
  const profileSpace = reader.bits(2);
  const tier = reader.bit();
  const profileIdc = reader.bits(5);
  const compatibility = reader.bits(32);
  const constraints = new Uint8Array(6);
  for (let i = 0; i < constraints.length; i++) {
    constraints[i] = reader.bits(8);
  }
  const level = reader.bits(8);
  skipSubLayers(reader, maxSubLayersMinus1);
  reader.ue(); // sps_seq_parameter_set_id
  const chromaFormat = reader.ue();
  const separatePlanes = chromaFormat === 3 && reader.bit() === 1;
  let width = reader.ue();
  let height = reader.ue();
  if (reader.bit() === 1) {
    // 切り抜きの量は、色差の画素の単位で書いてある。
    const unitX = !separatePlanes && (chromaFormat === 1 || chromaFormat === 2) ? 2 : 1;
    const unitY = !separatePlanes && chromaFormat === 1 ? 2 : 1;
    const left = reader.ue();
    const right = reader.ue();
    const top = reader.ue();
    const bottom = reader.ue();
    width -= unitX * (left + right);
    height -= unitY * (top + bottom);
  }
  const bitDepthLuma = 8 + reader.ue();
  const bitDepthChroma = 8 + reader.ue();

  return {
    width,
    height,
    profileSpace,
    tier,
    profileIdc,
    compatibility,
    constraints,
    level,
    chromaFormat,
    bitDepthLuma,
    bitDepthChroma,
    temporalLayers: maxSubLayersMinus1 + 1,
    temporalIdNested,
    color: readColor(reader, maxSubLayersMinus1),
  };
}

// skipSubLayers は、profile_tier_level のうち、層ごとのプロファイルとレベルを飛ばす。
function skipSubLayers(reader: BitReader, maxSubLayersMinus1: number): void {
  const present: { profile: boolean; level: boolean }[] = [];
  for (let i = 0; i < maxSubLayersMinus1; i++) {
    present.push({ profile: reader.bit() === 1, level: reader.bit() === 1 });
  }
  if (maxSubLayersMinus1 > 0) {
    reader.skip(2 * (8 - maxSubLayersMinus1));
  }
  for (const layer of present) {
    reader.skip((layer.profile ? 88 : 0) + (layer.level ? 8 : 0));
  }
}

// readColor は、bit_depth_chroma_minus8 の続きから VUI まで読み進め、色の表し方を返す。
// 色がなくても再生はできるので、読めなければ null を返す。
function readColor(reader: BitReader, maxSubLayersMinus1: number): HevcColor | null {
  try {
    const pocBits = reader.ue() + 4;
    const orderingInfo = reader.bit() === 1;
    for (let i = orderingInfo ? 0 : maxSubLayersMinus1; i <= maxSubLayersMinus1; i++) {
      reader.ue();
      reader.ue();
      reader.ue();
    }
    // 符号化ブロックと変換ブロックの大きさと、変換の階層の深さ。
    for (let i = 0; i < 6; i++) {
      reader.ue();
    }
    if (reader.bit() === 1 && reader.bit() === 1) {
      skipScalingLists(reader);
    }
    reader.skip(2); // amp_enabled_flag、sample_adaptive_offset_enabled_flag
    if (reader.bit() === 1) {
      reader.skip(8); // PCM のビット数
      reader.ue();
      reader.ue();
      reader.skip(1);
    }
    skipReferenceSets(reader);
    if (reader.bit() === 1) {
      const count = reader.ue();
      for (let i = 0; i < count; i++) {
        reader.skip(pocBits + 1);
      }
    }
    reader.skip(2); // sps_temporal_mvp_enabled_flag、strong_intra_smoothing_enabled_flag
    if (reader.bit() === 0) {
      return null;
    }
    // ここから VUI。
    if (reader.bit() === 1 && reader.bits(8) === 255) {
      reader.skip(32);
    }
    if (reader.bit() === 1) {
      reader.skip(1);
    }
    if (reader.bit() === 0) {
      return null;
    }
    reader.skip(3); // video_format
    const fullRange = reader.bit() === 1;
    if (reader.bit() === 0) {
      return null;
    }

    return {
      primaries: reader.bits(8),
      transfer: reader.bits(8),
      matrix: reader.bits(8),
      fullRange,
    };
  } catch {
    return null;
  }
}

// skipScalingLists は、scaling_list_data (H.265 7.3.4) を飛ばす。
function skipScalingLists(reader: BitReader): void {
  for (let size = 0; size < 4; size++) {
    for (let matrix = 0; matrix < 6; matrix += size === 3 ? 3 : 1) {
      if (reader.bit() === 0) {
        reader.ue();
        continue;
      }
      if (size > 1) {
        reader.se();
      }
      for (let i = 0; i < Math.min(64, 1 << (4 + (size << 1))); i++) {
        reader.se();
      }
    }
  }
}

// maxReferenceSets は、SPS に書ける short_term_ref_pic_set の数の上限 (H.265 7.4.3.2.1)。
const maxReferenceSets = 64;

// skipReferenceSets は、SPS の short_term_ref_pic_set (H.265 7.3.7) を飛ばす。
// 前の組からの差で書いた組は、前の組のフレームの数が分からないと長さが決まらないので、数だけ数える。
function skipReferenceSets(reader: BitReader): void {
  const count = reader.ue();
  if (count > maxReferenceSets) {
    throw new Error('the parameter set has too many reference picture sets');
  }
  let previous = 0;
  for (let i = 0; i < count; i++) {
    if (i > 0 && reader.bit() === 1) {
      reader.skip(1); // delta_rps_sign
      reader.ue();
      let pictures = 0;
      for (let j = 0; j <= previous; j++) {
        // used_by_curr_pic_flag が 0 のときだけ、use_delta_flag が続く。どちらかが 1 なら、その組に入る。
        if (reader.bit() === 1 || reader.bit() === 1) {
          pictures += 1;
        }
      }
      previous = pictures;
      continue;
    }
    const negative = reader.ue();
    const positive = reader.ue();
    if (negative + positive > maxReferenceSets) {
      throw new Error('the parameter set has too many reference pictures');
    }
    for (let j = 0; j < negative + positive; j++) {
      reader.ue();
      reader.skip(1);
    }
    previous = negative + positive;
  }
}

// hevcCodec は、SPS から、MSE に渡す codecs の文字列を作る (ISO/IEC 14496-15 附属書 E)。
export function hevcCodec(sps: HevcSps): string {
  const space = ['', 'A', 'B', 'C'][sps.profileSpace] ?? '';
  let reversed = 0;
  for (let i = 0; i < 32; i++) {
    if (Math.floor(sps.compatibility / 2 ** i) % 2 === 1) {
      reversed += 2 ** (31 - i);
    }
  }
  // 制約のフラグは、後ろの 0 のバイトを省く。
  let length = sps.constraints.length;
  while (length > 0 && sps.constraints[length - 1] === 0) {
    length -= 1;
  }
  const constraints = [...sps.constraints.subarray(0, length)].map(
    (byte) => `.${byte.toString(16).toUpperCase()}`,
  );

  return [
    `hvc1.${space}${sps.profileIdc}`,
    reversed.toString(16).toUpperCase(),
    `${sps.tier === 1 ? 'H' : 'L'}${sps.level}${constraints.join('')}`,
  ].join('.');
}
