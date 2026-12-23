// 配信する WASM のデコーダを、Node.js で同じ形に扱う。検査とベンチマークは、この形だけに頼る。デコーダを作り直しても、そのまま使えるようにするため。
//
// 形は、画面が使うもの (src/yunomi/decodeVideo.ts の VideoDecoder) に、終わりまで出す finish を足したもの。
//   push(data, pts)  PES を 1 つ渡す。渡したら、next が null を返すまで呼ぶ
//   next()           次に映すフレーム。面は WASM のメモリを指すので、次に呼ぶまで使える
//   finish()         ストリームの終わり。残ったフレームが next で出る
//   reset()、setSkipB(on)
//   memoryBytes()    WASM のメモリの大きさ
//
// WASM は worker (スレッド) ごとに 1 つだけ開く。wasm-bindgen のグルーが、モジュールに 1 つのインスタンスしか持たないため。
import { once } from 'node:events';
import { readFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import { Worker } from 'node:worker_threads';

const frontend = resolve(import.meta.dirname, '..', '..', '..');

const paths = {
  builtin: {
    glue: join(frontend, 'vendor', 'mpeg2-decoder', 'dist', 'decoder.js'),
    wasm: join(frontend, 'public', 'mpeg2-decoder', 'decoder.wasm'),
  },
  // threaded は、builtin を複数のスレッドで動かすときに使う。
  threaded: {
    glue: join(frontend, 'vendor', 'mpeg2-decoder', 'dist', 'threads', 'decoder.js'),
    wasm: join(frontend, 'public', 'mpeg2-decoder', 'threads', 'decoder.wasm'),
  },
  ffmpeg: {
    glue: join(frontend, 'vendor', 'ffmpeg', 'decoder', 'dist', 'decoder.js'),
    wasm: join(frontend, 'public', 'ffmpeg', 'decoder.wasm'),
  },
};

export const decoderNames = ['builtin', 'ffmpeg'];

// buildPaths は、scripts/build-mpeg2-decoder.sh に出力先を渡して組んだもの。
const buildPaths = (directory) => ({
  glue: join(resolve(directory), 'decoder.js'),
  wasm: join(resolve(directory), 'decoder.wasm'),
});

// builtinPaths は、独自実装のデコーダのファイル。build がなければ配信するもの。
const builtinPaths = ({ build, threads = 1 }) =>
  build === undefined ? (threads > 1 ? paths.threaded : paths.builtin) : buildPaths(build);

// wasmPath は、デコーダの WASM のファイル。options は openDecoder と同じ。
export const wasmPath = (name, options = {}) =>
  (name === 'builtin' ? builtinPaths(options) : paths[name]).wasm;

// startHelpers は、デコードを手伝うスレッドを count 本立て、手伝える状態になるまで待つ。
async function startHelpers(count, workerData) {
  const workers = Array.from({ length: count }, () => {
    const worker = new Worker(new URL('./helper-worker.mjs', import.meta.url), { workerData });
    // 手伝うスレッドは終わらないので、残っていてもプロセスを終えられるようにする。
    worker.unref();
    return worker;
  });
  await Promise.all(workers.map((worker) => once(worker, 'message')));
}

async function openBuiltin({ build, threads = 1 }) {
  const { glue, wasm } = builtinPaths({ build, threads });
  const url = pathToFileURL(glue).href;
  const { default: init, Mpeg2Decoder } = await import(url);
  const module = new WebAssembly.Module(readFileSync(wasm));
  const { memory } = await init({ module_or_path: module });
  const decoder = new Mpeg2Decoder();
  if (threads > 1) {
    if (!(memory.buffer instanceof SharedArrayBuffer)) {
      throw new Error(`${wasm} is not built with --threads`);
    }
    await startHelpers(threads - 1, { glue: url, module, memory });
  }
  const plane = (component) => ({
    pointer: decoder.planePointer(component),
    stride: decoder.planeStride(component),
  });

  return {
    push: (data, pts) => decoder.push(data, pts ?? undefined),
    next: () =>
      decoder.next()
        ? {
            width: decoder.width,
            height: decoder.height,
            interlaced: decoder.interlaced,
            topFieldFirst: decoder.topFieldFirst,
            pts: decoder.pts ?? null,
            matrixCoefficients: decoder.matrixCoefficients,
            heap: new Uint8Array(memory.buffer),
            planes: [plane(0), plane(1), plane(2)],
          }
        : null,
    finish: () => decoder.finish(),
    reset: () => decoder.reset(),
    setSkipB: (on) => decoder.setSkipB(on),
    memoryBytes: () => memory.buffer.byteLength,
  };
}

// AVFrame の flags (libavutil/frame.h)。
const frameFlagInterlaced = 1 << 3;
const frameFlagTopFieldFirst = 1 << 4;

async function openFFmpeg() {
  const { default: createModule } = await import(pathToFileURL(paths.ffmpeg.glue).href);
  // グルーはブラウザ向けで、WASM を fetch で読むので、ファイルから読んだものを渡す。
  const module = await createModule({
    instantiateWasm: (imports, receive) => {
      const compiled = new WebAssembly.Module(readFileSync(paths.ffmpeg.wasm));
      receive(new WebAssembly.Instance(compiled, imports));
      return {};
    },
  });
  const decoder = module._dec_open(0);
  if (decoder === 0) {
    throw new Error('failed to open the FFmpeg decoder');
  }
  // flag は、dec_parse が「切り出せたか」を書く 4 バイト。
  const flag = module._buf_alloc(4);
  let input = { pointer: module._buf_alloc(1 << 16), size: 1 << 16 };
  // rest は、input のうち、まだ parser に渡していない範囲。
  let rest = null;
  let draining = false;
  const plane = (index) => ({
    pointer: module._frame_data(decoder, index),
    stride: module._frame_linesize(decoder, index),
  });
  const receive = () => {
    if (module._dec_receive(decoder) !== 0) {
      return null;
    }
    const flags = module._frame_flags(decoder);
    return {
      width: module._frame_width(decoder),
      height: module._frame_height(decoder),
      interlaced: (flags & frameFlagInterlaced) !== 0,
      topFieldFirst: (flags & frameFlagTopFieldFirst) !== 0,
      pts: module._frame_has_pts(decoder) !== 0 ? module._frame_pts(decoder) : null,
      matrixCoefficients: module._frame_colorspace(decoder),
      heap: module.HEAPU8,
      planes: [plane(0), plane(1), plane(2)],
    };
  };

  return {
    push: (data, pts) => {
      if (input.size < data.length) {
        module._buf_free(input.pointer);
        const size = Math.max(data.length, input.size * 2);
        input = { pointer: module._buf_alloc(size), size };
      }
      module.HEAPU8.set(data, input.pointer);
      rest = data.length === 0 ? null : { offset: 0, end: data.length, pts: pts ?? Number.NaN };
    },
    next: () => {
      for (;;) {
        const frame = receive();
        if (frame !== null) {
          return frame;
        }
        if (rest === null) {
          if (!draining) {
            return null;
          }
          // parser に残ったピクチャを送った後に、並べ替えで残ったフレームを出させる。
          draining = false;
          module._dec_send(decoder, 0, 0, Number.NaN);
          continue;
        }
        const { offset, end, pts } = rest;
        const used = module._dec_parse(decoder, input.pointer + offset, end - offset, pts, flag);
        rest =
          used < 0 || offset + used >= end ? null : { offset: offset + used, end, pts: Number.NaN };
        if (used >= 0 && module.HEAP32[flag >> 2] !== 0) {
          module._dec_send_parsed(decoder);
        }
      }
    },
    finish: () => {
      // 長さ 0 のデータを渡すと、parser は最後のピクチャを出す。
      rest = { offset: 0, end: 0, pts: Number.NaN };
      draining = true;
    },
    reset: () => {
      rest = null;
      draining = false;
      module._dec_flush(decoder);
    },
    setSkipB: (on) => module._dec_skip_b(decoder, on ? 1 : 0),
    memoryBytes: () => module.HEAPU8.byteLength,
  };
}

// openDecoder は、name のデコーダを開く。builtin には、次のものを渡せる。
//   build    組んだものの出力先。配信するものの代わりに使う
//   threads  デコードするスレッドの数。build と一緒に 2 以上を渡すには、--threads を付けて組んだものが要る
export const openDecoder = (name, options = {}) => {
  switch (name) {
    case 'builtin':
      return openBuiltin(options);
    case 'ffmpeg':
      return openFFmpeg();
    default:
      throw new Error(`unknown decoder: ${name} (expected ${decoderNames.join(' or ')})`);
  }
};

// frames は、packets ({ data, pts }) を順に渡し、出たフレームを 1 つずつ返す。
export function* frames(decoder, packets) {
  for (const { data, pts } of packets) {
    decoder.push(data, pts);
    for (let frame = decoder.next(); frame !== null; frame = decoder.next()) {
      yield frame;
    }
  }
  decoder.finish();
  for (let frame = decoder.next(); frame !== null; frame = decoder.next()) {
    yield frame;
  }
}

// planeSizes は、フレームの 3 つの面の幅と高さ (4:2:0)。
export const planeSizes = ({ width, height }) => [
  [width, height],
  [(width + 1) >> 1, (height + 1) >> 1],
  [(width + 1) >> 1, (height + 1) >> 1],
];

// copyPlane は、フレームの面を、行の間の隙間を詰めて複製する。
export function copyPlane(frame, component) {
  const [width, height] = planeSizes(frame)[component];
  const { pointer, stride } = frame.planes[component];
  const out = new Uint8Array(width * height);
  for (let y = 0; y < height; y++) {
    const at = pointer + y * stride;
    out.set(frame.heap.subarray(at, at + width), y * width);
  }
  return out;
}
