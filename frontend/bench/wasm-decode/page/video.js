// 映像のデコーダを、組み方によらず同じ形で扱う (measureDecode)。
// push に PES を 1 つ渡してから、next が null を返すまで呼ぶと、デコードしたフレームが表示の順に出る。
// フレームの heap は WASM のメモリで、planes は、その中の Y、U、V の位置と 1 行のバイト数。次に next を呼ぶまで使える。

// AV_FRAME_FLAG_INTERLACED
const FRAME_FLAG_INTERLACED = 8;

// openProductVideo は、製品の MPEG-2 のデコーダ (vendor/mpeg2-decoder) を開く。
export const openProductVideo = async () => {
  const { default: init, Mpeg2Decoder } = await import('./wasm/product/video.js');
  const { memory } = await init({ module_or_path: './wasm/product/video.wasm' });
  const decoder = new Mpeg2Decoder();

  return {
    push: (data, pts) => decoder.push(data, pts < 0 ? undefined : pts),
    finish: () => decoder.finish(),
    next: () =>
      decoder.next()
        ? {
            width: decoder.width,
            height: decoder.height,
            interlaced: decoder.interlaced,
            heap: new Uint8Array(memory.buffer),
            planes: [0, 1, 2].map((i) => ({
              pointer: decoder.planePointer(i),
              stride: decoder.planeStride(i),
            })),
          }
        : null,
  };
};

// openFFmpegVideo は、FFmpeg (製品のものか、build.sh で組んだもの) の mpeg2video を開く。M は、その WASM のモジュール。
export const openFFmpegVideo = (M) => {
  const dec = M._dec_open(0);
  const outp = M._malloc(4);
  let cap = 1 << 20;
  let inp = M._malloc(cap);
  // rest は、まだ parser に渡していないデータの範囲と PTS。
  let rest = null;
  let draining = false;
  const receive = () =>
    M._dec_receive(dec) === 0
      ? {
          width: M._frame_width(dec),
          height: M._frame_height(dec),
          interlaced: (M._frame_flags(dec) & FRAME_FLAG_INTERLACED) !== 0,
          heap: M.HEAPU8,
          planes: [0, 1, 2].map((i) => ({
            pointer: M._frame_data(dec, i),
            stride: M._frame_linesize(dec, i),
          })),
        }
      : null;

  return {
    push: (data, pts) => {
      if (data.length > cap) {
        M._free(inp);
        cap = data.length * 2;
        inp = M._malloc(cap);
      }
      M.HEAPU8.set(data, inp);
      rest = { offset: 0, size: data.length, pts };
    },
    // parser に残った最後のフレームと、並べ替えで残ったフレームを出す。
    finish: () => {
      rest = { offset: 0, size: 0, pts: -1 };
      draining = true;
    },
    next: () => {
      for (;;) {
        const frame = receive();
        if (frame) return frame;
        if (!rest) {
          if (!draining) return null;
          draining = false;
          M._dec_send(dec, 0, 0, -1);
          continue;
        }
        const { offset, size, pts } = rest;
        const used = M._dec_parse(
          dec,
          size === 0 ? 0 : inp + offset,
          size - offset,
          offset === 0 ? pts : -1,
          outp,
        );
        rest = offset + used < size ? { offset: offset + used, size, pts } : null;
        if (M.HEAP32[outp >> 2]) M._dec_send_parsed(dec);
      }
    },
  };
};
