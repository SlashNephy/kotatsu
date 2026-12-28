// ブラウザの中で詰め替える経路 (設計書 7.2) の、fMP4 (ISO/IEC 14496-12) を書く部分。
// 映像と音声は、別の SourceBuffer に入れるので、トラックを 1 つだけ持つ初期化セグメントとメディアセグメントを作る。
import { type HevcSps, nalTypes } from './hevcBitstream';

// HevcConfig は、映像の設定。パラメーターセットは、start code を除いた NAL ユニット。
export type HevcConfig = {
  sps: HevcSps;
  vpsNals: readonly Uint8Array[];
  spsNals: readonly Uint8Array[];
  ppsNals: readonly Uint8Array[];
};

// AacConfig は、音声の設定。objectType は、AudioObjectType (AAC LC は 2)。
export type AacConfig = {
  objectType: number;
  sampleRate: number;
  sampleRateIndex: number;
  channels: number;
};

// Mp4Sample は、メディアセグメントの 1 サンプル。時間の単位は、トラックの timescale。
export type Mp4Sample = {
  duration: number;
  // offset は、デコードの時刻から映す時刻までの差。
  offset: number;
  keyframe: boolean;
  data: readonly Uint8Array[];
  size: number;
};

const trackId = 1;

function u8(value: number): number[] {
  return [value & 0xff];
}

function u16(value: number): number[] {
  return [(value >>> 8) & 0xff, value & 0xff];
}

function u32(value: number): number[] {
  return [
    Math.floor(value / 2 ** 24) & 0xff,
    Math.floor(value / 2 ** 16) & 0xff,
    Math.floor(value / 2 ** 8) & 0xff,
    (value % 256) & 0xff,
  ];
}

function u64(value: number): number[] {
  return [...u32(Math.floor(value / 2 ** 32)), ...u32(value % 2 ** 32)];
}

function ascii(text: string): number[] {
  return Array.from({ length: text.length }, (_, index) => text.charCodeAt(index));
}

function box(type: string, ...parts: readonly ArrayLike<number>[]): Uint8Array {
  const size = parts.reduce((sum, part) => sum + part.length, 8);
  const out = new Uint8Array(size);
  out.set(u32(size));
  out.set(ascii(type), 4);
  let offset = 8;
  for (const part of parts) {
    out.set(part, offset);
    offset += part.length;
  }

  return out;
}

function fullBox(
  type: string,
  version: number,
  flags: number,
  ...parts: readonly ArrayLike<number>[]
): Uint8Array {
  return box(type, u32(version * 2 ** 24 + flags), ...parts);
}

// matrix は、映像を回さず、拡大もしない変換の行列。
const matrix = [0x1_0000, 0, 0, 0, 0x1_0000, 0, 0, 0, 0x4000_0000].flatMap(u32);

type Track = {
  timescale: number;
  handler: 'vide' | 'soun';
  width: number;
  height: number;
  mediaHeader: Uint8Array;
  sampleEntry: Uint8Array;
};

function initSegment(track: Track): Uint8Array {
  const zeros = (count: number) => new Uint8Array(count);
  const ftyp = box('ftyp', ascii('iso6'), u32(1), ascii('iso6'), ascii('mp41'));
  const mvhd = fullBox(
    'mvhd',
    0,
    0,
    zeros(8),
    u32(track.timescale),
    zeros(4),
    u32(0x1_0000),
    u16(0x100),
    zeros(10),
    matrix,
    zeros(24),
    u32(trackId + 1),
  );
  const tkhd = fullBox(
    'tkhd',
    0,
    // track_enabled と track_in_movie。
    3,
    zeros(8),
    u32(trackId),
    zeros(16),
    zeros(4),
    u16(track.handler === 'soun' ? 0x100 : 0),
    zeros(2),
    matrix,
    u32(track.width * 0x1_0000),
    u32(track.height * 0x1_0000),
  );
  const mdhd = fullBox(
    'mdhd',
    0,
    0,
    zeros(8),
    u32(track.timescale),
    zeros(4),
    // 言語は指定しない (und)。
    u16(0x55c4),
    zeros(2),
  );
  const hdlr = fullBox('hdlr', 0, 0, zeros(4), ascii(track.handler), zeros(12), zeros(1));
  const dinf = box('dinf', fullBox('dref', 0, 0, u32(1), fullBox('url ', 0, 1)));
  const stbl = box(
    'stbl',
    fullBox('stsd', 0, 0, u32(1), track.sampleEntry),
    fullBox('stts', 0, 0, u32(0)),
    fullBox('stsc', 0, 0, u32(0)),
    fullBox('stsz', 0, 0, u32(0), u32(0)),
    fullBox('stco', 0, 0, u32(0)),
  );
  const mdia = box('mdia', mdhd, hdlr, box('minf', track.mediaHeader, dinf, stbl));
  const mvex = box('mvex', fullBox('trex', 0, 0, u32(trackId), u32(1), u32(0), u32(0), u32(0)));

  return concat([ftyp, box('moov', mvhd, box('trak', tkhd, mdia), mvex)]);
}

// hvcC は、HEVCDecoderConfigurationRecord (ISO/IEC 14496-15 8.3.3.1) を書く。
function hvcC({ sps, vpsNals, spsNals, ppsNals }: HevcConfig): Uint8Array {
  const arrays = [
    { type: nalTypes.vps, nals: vpsNals },
    { type: nalTypes.sps, nals: spsNals },
    { type: nalTypes.pps, nals: ppsNals },
  ];

  return box(
    'hvcC',
    u8(1),
    u8((sps.profileSpace << 6) | (sps.tier << 5) | sps.profileIdc),
    u32(sps.compatibility),
    sps.constraints,
    u8(sps.level),
    // min_spatial_segmentation_idc と parallelismType は、分からない (0) とする。
    u16(0xf000),
    u8(0xfc),
    u8(0xfc | sps.chromaFormat),
    u8(0xf8 | (sps.bitDepthLuma - 8)),
    u8(0xf8 | (sps.bitDepthChroma - 8)),
    // avgFrameRate は、分からない (0) とする。
    u16(0),
    // constantFrameRate は分からない (0)、NAL ユニットの長さは 4 バイト。
    u8((sps.temporalLayers << 3) | (sps.temporalIdNested ? 0x04 : 0) | 0x03),
    u8(arrays.length),
    ...arrays.flatMap(({ type, nals }) => [
      // array_completeness を立て、サンプルの中にパラメーターセットがないことを示す (hvc1)。
      u8(0x80 | type),
      u16(nals.length),
      ...nals.flatMap((nal) => [u16(nal.length), nal]),
    ]),
  );
}

// hevcInitSegment は、HEVC の映像の初期化セグメントを作る。
export function hevcInitSegment(config: HevcConfig, timescale: number): Uint8Array {
  const { sps } = config;
  const color =
    sps.color === null
      ? []
      : [
          box(
            'colr',
            ascii('nclx'),
            u16(sps.color.primaries),
            u16(sps.color.transfer),
            u16(sps.color.matrix),
            u8(sps.color.fullRange ? 0x80 : 0),
          ),
        ];
  const sampleEntry = box(
    'hvc1',
    new Uint8Array(6),
    u16(1),
    new Uint8Array(16),
    u16(sps.width),
    u16(sps.height),
    // 72 dpi。
    u32(0x48_0000),
    u32(0x48_0000),
    new Uint8Array(4),
    u16(1),
    new Uint8Array(32),
    u16(0x18),
    u16(0xffff),
    hvcC(config),
    ...color,
  );

  return initSegment({
    timescale,
    handler: 'vide',
    width: sps.width,
    height: sps.height,
    mediaHeader: fullBox('vmhd', 0, 1, new Uint8Array(8)),
    sampleEntry,
  });
}

// aacInitSegment は、AAC の音声の初期化セグメントを作る。
export function aacInitSegment(config: AacConfig): Uint8Array {
  // AudioSpecificConfig (ISO/IEC 14496-3 1.6.2.1)。
  const specific = u16(
    (config.objectType << 11) | (config.sampleRateIndex << 7) | (config.channels << 3),
  );
  const descriptor = (tag: number, body: readonly number[]) => [tag, body.length, ...body];
  const esds = fullBox(
    'esds',
    0,
    0,
    descriptor(0x03, [
      ...u16(0),
      0,
      ...descriptor(0x04, [
        // MPEG-4 Audio の音声ストリーム。バッファの大きさとビットレートは書かない。
        0x40,
        0x15,
        ...new Uint8Array(11),
        ...descriptor(0x05, specific),
      ]),
      ...descriptor(0x06, [0x02]),
    ]),
  );
  const sampleEntry = box(
    'mp4a',
    new Uint8Array(6),
    u16(1),
    new Uint8Array(8),
    u16(config.channels),
    u16(16),
    new Uint8Array(4),
    u32(config.sampleRate * 0x1_0000),
    esds,
  );

  return initSegment({
    timescale: config.sampleRate,
    handler: 'soun',
    width: 0,
    height: 0,
    mediaHeader: fullBox('smhd', 0, 0, new Uint8Array(4)),
    sampleEntry,
  });
}

// sampleFlags は、サンプルのフラグ。キーフレームは、ほかに依存しない (sample_depends_on = 2)。
// それ以外は、ほかに依存し (1)、シークの起点にできない (sample_is_non_sync_sample)。
const sampleFlags = { keyframe: 0x0200_0000, other: 0x0101_0000 };

// mediaSegment は、メディアセグメント (moof と mdat) を作る。time は、最初のサンプルのデコードの時刻 (timescale の単位)。
export function mediaSegment(
  sequence: number,
  time: number,
  samples: readonly Mp4Sample[],
): Uint8Array {
  // trun のフラグは、data-offset と、サンプルごとの長さ、大きさ、フラグ、映す時刻までの差。
  const trunFlags = 0x000f01;
  const trunSize = 8 + 4 + 4 + 4 + samples.length * 16;
  const tfhd = fullBox('tfhd', 0, 0x02_0000, u32(trackId));
  const tfdt = fullBox('tfdt', 1, 0, u64(time));
  const mfhd = fullBox('mfhd', 0, 0, u32(sequence));
  const moofSize = 8 + mfhd.length + 8 + tfhd.length + tfdt.length + trunSize;
  const entries = new Uint8Array(samples.length * 16);
  const view = new DataView(entries.buffer);
  let dataSize = 0;
  samples.forEach((sample, index) => {
    const at = index * 16;
    view.setUint32(at, sample.duration);
    view.setUint32(at + 4, sample.size);
    view.setUint32(at + 8, sample.keyframe ? sampleFlags.keyframe : sampleFlags.other);
    view.setUint32(at + 12, sample.offset);
    dataSize += sample.size;
  });
  const trun = fullBox('trun', 0, trunFlags, u32(samples.length), u32(moofSize + 8), entries);
  const moof = box('moof', mfhd, box('traf', tfhd, tfdt, trun));
  const out = new Uint8Array(moof.length + 8 + dataSize);
  out.set(moof);
  out.set(u32(8 + dataSize), moof.length);
  out.set(ascii('mdat'), moof.length + 4);
  let offset = moof.length + 8;
  for (const sample of samples) {
    for (const part of sample.data) {
      out.set(part, offset);
      offset += part.length;
    }
  }

  return out;
}

function concat(parts: readonly Uint8Array[]): Uint8Array {
  const out = new Uint8Array(parts.reduce((sum, part) => sum + part.length, 0));
  let offset = 0;
  for (const part of parts) {
    out.set(part, offset);
    offset += part.length;
  }

  return out;
}
