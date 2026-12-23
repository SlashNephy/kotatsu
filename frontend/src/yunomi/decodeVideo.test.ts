import { readFileSync } from 'node:fs';
import { join } from 'node:path';

import createFFmpegModule from '@kotatsu/ffmpeg-decoder';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { decodeThreads, openBuiltinVideo, openFFmpegVideo, type VideoDecoder } from './decodeVideo';

const root = join(import.meta.dirname, '..', '..');

beforeEach(() => {
  // デコーダは WASM を URL で読むので、配信するファイルをそのまま返す。
  vi.stubGlobal('fetch', (url: string) =>
    Promise.resolve(
      new Response(readFileSync(join(root, 'public', url)), {
        headers: { 'Content-Type': 'application/wasm' },
      }),
    ),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
});

const builtinURLs = {
  single: 'mpeg2-decoder/decoder.wasm',
  threaded: 'mpeg2-decoder/threads/decoder.wasm',
};

const open = {
  builtin: () => openBuiltinVideo(builtinURLs, 1, () => {}),
  ffmpeg: async () =>
    openFFmpegVideo(await createFFmpegModule({ locateFile: () => 'ffmpeg/decoder.wasm' })),
};

// pictures は、合成の映像を、ヘッダーを含めたピクチャごとに分けたもの。放送の PES と同じ単位で渡す。
const pictures = (() => {
  const data = readFileSync(join(root, 'vendor/mpeg2-decoder/testdata/ibbp.m2v'));
  const starts: number[] = [];
  let inPicture = true;
  for (let at = data.indexOf('\0\0\x01'); at >= 0; at = data.indexOf('\0\0\x01', at + 3)) {
    const code = data[at + 3]!;
    if (inPicture && [0x00, 0xb3, 0xb8].includes(code)) {
      starts.push(at);
      inPicture = false;
    }
    inPicture ||= code === 0x00;
  }

  return starts.map((start, i) => new Uint8Array(data.subarray(start, starts[i + 1])));
})();

// play は、ピクチャを順に渡し、出たフレームを返す。PTS には渡した順の番号を付ける。面は WASM のメモリを指すので、輝度をコピーする。
function play(decoder: VideoDecoder) {
  return pictures.flatMap((picture, index) => {
    decoder.push(picture, index);
    const frames = [];
    for (let frame = decoder.next(); frame !== null; frame = decoder.next()) {
      const { heap, planes, ...info } = frame;
      const [{ pointer, stride }] = planes;
      const luma = Array.from({ length: info.height }, (_, y) =>
        heap.slice(pointer + y * stride, pointer + y * stride + info.width),
      );
      frames.push({ info, luma });
    }

    return frames;
  });
}

test('どちらのデコーダでも、同じフレームが同じ順に出る', async () => {
  const builtin = play(await open.builtin());
  const ffmpeg = play(await open.ffmpeg());

  // B フレームがあるので、渡した順とは違う順に出る。
  expect(builtin.length).toBeGreaterThan(10);
  expect(builtin.map((frame) => frame.info.pts)).not.toEqual(
    builtin.map((frame) => frame.info.pts).toSorted((a, b) => a! - b!),
  );
  expect(builtin.map((frame) => frame.info)).toEqual(ffmpeg.map((frame) => frame.info));
  // 逆変換の丸めが違うので、画素は少しだけずれる。
  const worst = Math.max(
    ...builtin.flatMap((frame, i) =>
      frame.luma.map((line, y) =>
        line.reduce((max, value, x) => Math.max(max, Math.abs(value - ffmpeg[i]!.luma[y]![x]!)), 0),
      ),
    ),
  );
  expect(worst).toBeLessThanOrEqual(3);
});

test.each(['builtin', 'ffmpeg'] as const)(
  '%s: B フレームを省け、やり直すと先頭から同じフレームが出る',
  async (name) => {
    const decoder = await open[name]();
    const all = play(decoder).map((frame) => frame.info.pts);

    decoder.reset();
    decoder.setSkipB(true);
    const skipped = play(decoder).map((frame) => frame.info.pts);
    expect(skipped.length).toBeLessThan(all.length);
    expect(skipped).toEqual(all.filter((pts) => skipped.includes(pts)));

    decoder.reset();
    decoder.setSkipB(false);
    expect(play(decoder).map((frame) => frame.info.pts)).toEqual(all);
  },
);

test.each([
  { name: 'メモリを共有できない画面では 1 本', isolated: false, cores: 16, want: 1 },
  { name: '論理コアの半分まで', isolated: true, cores: 4, want: 2 },
  { name: '奇数なら切り捨てる', isolated: true, cores: 7, want: 3 },
  { name: '多くても 4 本', isolated: true, cores: 32, want: 4 },
  { name: '論理コアが 1 つでも 1 本は使う', isolated: true, cores: 1, want: 1 },
])('デコードするスレッドの数: $name', ({ isolated, cores, want }) => {
  expect(decodeThreads(isolated, cores)).toBe(want);
});

describe('複数のスレッドで開く', () => {
  test('手伝う worker を頼み、いなくても 1 スレッド用と同じフレームが出る', async () => {
    const callHelpers = vi.fn();
    const decoder = await openBuiltinVideo(builtinURLs, 4, callHelpers);

    expect(callHelpers).toHaveBeenCalledOnce();
    expect(callHelpers).toHaveBeenCalledWith(expect.objectContaining({ count: 3 }));
    expect(play(decoder)).toEqual(play(await open.builtin()));
  });

  test('開けなければ、手伝う worker を頼まずに、1 スレッド用で開き直す', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
    const callHelpers = vi.fn();
    const urls = { ...builtinURLs, threaded: 'missing.wasm' };
    const decoder = await openBuiltinVideo(urls, 4, callHelpers);

    expect(warn).toHaveBeenCalledOnce();
    expect(callHelpers).not.toHaveBeenCalled();
    expect(play(decoder)).toEqual(play(await open.builtin()));
  });
});
