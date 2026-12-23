// ブラウザの中でデコードする経路 (設計書 7.2) の、映像のデコーダ。利用者が選んだもの (videoDecoder.ts) を、worker が同じ形で扱えるようにする。
import initBuiltin, { Mpeg2Decoder } from '@kotatsu/mpeg2-decoder';
import initThreaded, { Mpeg2Decoder as ThreadedMpeg2Decoder } from '@kotatsu/mpeg2-decoder/threads';
import type { DecoderModule as FFmpegModule } from '@kotatsu/ffmpeg-decoder';

import type { DecodeHelp } from './decodeHelpers';
import type { PlanePointer } from './pictureRenderer';
import type { VideoDecoderName } from './videoDecoder';

// DecodedVideo は、デコードしたフレーム。面は WASM のメモリを指すので、次に VideoDecoder を呼ぶまで使える。
export type DecodedVideo = {
  width: number;
  height: number;
  interlaced: boolean;
  topFieldFirst: boolean;
  // pts は、フレームの PTS。PES に付いていなければ null。
  pts: number | null;
  // sampleAspectRatio は、画素の幅を高さで割ったもの。分からなければ 1。
  sampleAspectRatio: number;
  // matrixCoefficients は、ITU-T H.262 Table 6-9 の値。指定がなければ 2。
  matrixCoefficients: number;
  heap: Uint8Array;
  // planes は、heap の中の Y、U、V の面。
  planes: readonly [PlanePointer, PlanePointer, PlanePointer];
};

export type VideoDecoder = {
  // name は、開いたデコーダ。
  readonly name: VideoDecoderName;
  // push は、PES を 1 つ渡す。渡したら、next が null を返すまで呼ぶ。
  push(data: Uint8Array, pts: number | null): void;
  // next は、次に映すフレームを、表示の順に 1 つ返す。次の PES が要るなら null。
  next(): DecodedVideo | null;
  // setSkipB は、B フレームのデコードを省くかを切り替える (間に合わないとき)。
  setSkipB(on: boolean): void;
  // reset は、途中のデータと参照するフレームを破棄する。選局したときと、飛んだときに呼ぶ。
  reset(): void;
};

// maxDecodeThreads は、独自実装のデコーダに使うスレッドの数の上限 (設計書 付録 A)。
const maxDecodeThreads = 4;

// decodeThreads は、独自実装のデコーダに使うスレッドの数を決める。スレッドの間でメモリを共有できるのは crossOriginIsolated の画面だけなので、
// ほかの画面では 1 本にする。映像の描画や音の処理が遅れないよう、CPU の論理コアの半分までにする。
export function decodeThreads(isolated: boolean, cores: number): number {
  return isolated ? Math.min(maxDecodeThreads, Math.max(1, Math.floor(cores / 2))) : 1;
}

// BuiltinURLs は、独自実装のデコーダの WASM の URL。threaded は、複数のスレッドでデコードするもの。
export type BuiltinURLs = { single: string; threaded: string };

// openBuiltinVideo は、Kotatsu で保守するデコーダ (vendor/mpeg2-decoder) を、threads 本のスレッドで開く。
// 1 本より多ければ、残りの分の手伝う worker を callHelpers で頼む。
// 共有メモリを確保できないなど、複数のスレッドで開けなければ、1 本で開き直す。
export async function openBuiltinVideo(
  urls: BuiltinURLs,
  threads: number,
  callHelpers: (help: DecodeHelp) => void,
): Promise<VideoDecoder> {
  if (threads > 1) {
    try {
      return await openThreadedVideo(urls.threaded, threads, callHelpers);
    } catch (error) {
      console.warn('decoding with threads is unavailable; using a single thread', error);
    }
  }
  const { memory } = await initBuiltin({ module_or_path: urls.single });

  return builtinVideo(new Mpeg2Decoder(), memory);
}

// openThreadedVideo は、複数のスレッドでデコードするデコーダを開き、手伝う worker を頼む。
// デコーダは、手伝う worker がいなければ自分だけでデコードするので、用意ができるのを待たずに使い始める。
async function openThreadedVideo(
  wasmUrl: string,
  threads: number,
  callHelpers: (help: DecodeHelp) => void,
): Promise<VideoDecoder> {
  const module = await WebAssembly.compileStreaming(fetch(wasmUrl));
  const { memory } = await initThreaded({ module_or_path: module });
  const decoder = new ThreadedMpeg2Decoder();
  callHelpers({ count: threads - 1, module, memory });

  return builtinVideo(decoder, memory);
}

// builtinVideo は、独自実装のデコーダを VideoDecoder の形にする。
function builtinVideo(
  decoder: Mpeg2Decoder | ThreadedMpeg2Decoder,
  memory: WebAssembly.Memory,
): VideoDecoder {
  const plane = (component: number): PlanePointer => ({
    pointer: decoder.planePointer(component),
    stride: decoder.planeStride(component),
  });

  return {
    name: 'builtin',
    push: (data, pts) => decoder.push(data, pts),
    next: () =>
      decoder.next()
        ? {
            width: decoder.width,
            height: decoder.height,
            interlaced: decoder.interlaced,
            topFieldFirst: decoder.topFieldFirst,
            pts: decoder.pts ?? null,
            sampleAspectRatio: decoder.sampleAspectRatio,
            matrixCoefficients: decoder.matrixCoefficients,
            // メモリが広がると buffer が替わるので、フレームごとに memory から引く。
            heap: new Uint8Array(memory.buffer),
            planes: [plane(0), plane(1), plane(2)],
          }
        : null,
    setSkipB: (on) => decoder.setSkipB(on),
    reset: () => decoder.reset(),
  };
}

// AVFrame の flags (libavutil/frame.h)。
const frameFlagInterlaced = 1 << 3;
const frameFlagTopFieldFirst = 1 << 4;

// openFFmpegVideo は、FFmpeg の mpeg2video を開く。module は、音声のデコーダと同じ WASM のモジュール。
export function openFFmpegVideo(module: FFmpegModule): VideoDecoder {
  const decoder = module._dec_open(0);
  if (decoder === 0) {
    throw new Error('failed to open the video decoder');
  }
  // flag は、dec_parse が「切り出せたか」を書く 4 バイト。
  const flag = module._buf_alloc(4);
  // input は、WASM へデータを渡す領域。
  let input = { pointer: 0, size: 0 };
  // rest は、input のうち、まだ parser に渡していない範囲。
  let rest: { offset: number; end: number; pts: number } | null = null;

  const plane = (index: number): PlanePointer => ({
    pointer: module._frame_data(decoder, index),
    stride: module._frame_linesize(decoder, index),
  });
  const receive = (): DecodedVideo | null => {
    if (module._dec_receive(decoder) !== 0) {
      return null;
    }
    const flags = module._frame_flags(decoder);
    const sarNum = module._frame_sar_num(decoder);
    const sarDen = module._frame_sar_den(decoder);

    return {
      width: module._frame_width(decoder),
      height: module._frame_height(decoder),
      interlaced: (flags & frameFlagInterlaced) !== 0,
      topFieldFirst: (flags & frameFlagTopFieldFirst) !== 0,
      pts: module._frame_has_pts(decoder) !== 0 ? module._frame_pts(decoder) : null,
      sampleAspectRatio: sarNum > 0 && sarDen > 0 ? sarNum / sarDen : 1,
      // AVColorSpace の値は、matrix_coefficients と同じ。
      matrixCoefficients: module._frame_colorspace(decoder),
      heap: module.HEAPU8,
      planes: [plane(0), plane(1), plane(2)],
    };
  };

  return {
    name: 'ffmpeg',
    push: (data, pts) => {
      if (input.size < data.length) {
        if (input.pointer !== 0) {
          module._buf_free(input.pointer);
        }
        const size = Math.max(data.length, input.size * 2, 1 << 16);
        input = { pointer: module._buf_alloc(size), size };
      }
      module.HEAPU8.set(data, input.pointer);
      // 長さ 0 のデータを渡すと、parser は終わりとみなすので渡さない。
      rest = data.length === 0 ? null : { offset: 0, end: data.length, pts: pts ?? Number.NaN };
    },
    next: () => {
      for (;;) {
        const frame = receive();
        if (frame !== null || rest === null) {
          return frame;
        }
        const { offset, end, pts } = rest;
        const used = module._dec_parse(decoder, input.pointer + offset, end - offset, pts, flag);
        // PTS は、PES の先頭から始まるフレームのもの。2 回目からは渡さない。
        rest =
          used < 0 || offset + used >= end ? null : { offset: offset + used, end, pts: Number.NaN };
        if (used >= 0 && module.HEAP32[flag >> 2] !== 0) {
          module._dec_send_parsed(decoder);
        }
      }
    },
    setSkipB: (on) => module._dec_skip_b(decoder, on ? 1 : 0),
    reset: () => {
      rest = null;
      module._dec_flush(decoder);
    },
  };
}
