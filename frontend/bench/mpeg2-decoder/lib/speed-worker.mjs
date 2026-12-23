// 1 本のストリームを、比較するデコーダで交互にデコードし、ピクチャごとの時間を計測する (worker)。
import { parentPort, workerData } from 'node:worker_threads';

import { splitPictures } from './bitstream.mjs';
import { openDecoder } from './decoders.mjs';
import { readStream } from './streams.mjs';

const { stream, targets, rounds, limit } = workerData;

const pictures = splitPictures(readStream(stream.file)).slice(0, limit);
const opened = [];
for (const target of targets) {
  opened.push({ ...target, decoder: await openDecoder(target.decoder, target) });
}

// pass は、全部のピクチャをデコードし、ピクチャごとの時間 (ms) を返す。
// ピクチャの終わりは次のピクチャが届くまで分からないので、かかった時間は、1 つ前に渡したピクチャのものになる。
function pass(decoder) {
  decoder.reset();
  const times = new Float64Array(pictures.length);
  let frames = 0;
  const drain = () => {
    while (decoder.next() !== null) {
      frames++;
    }
  };
  for (let index = 0; index < pictures.length; index++) {
    const start = performance.now();
    decoder.push(pictures[index].data, index);
    drain();
    times[Math.max(0, index - 1)] += performance.now() - start;
  }
  const start = performance.now();
  decoder.finish();
  drain();
  times[pictures.length - 1] += performance.now() - start;
  return { times, frames };
}

// V8 が WASM を最適化し終えるまでの回は、数えない。
for (const { decoder } of opened) {
  pass(decoder);
  pass(decoder);
}
// 同じピクチャの時間は、回の中で最も短いものを取る。ほかの処理に割り込まれた分を除くため。
const best = opened.map(() => new Float64Array(pictures.length).fill(Number.POSITIVE_INFINITY));
const frames = [];
for (let round = 0; round < rounds; round++) {
  for (const [index, { decoder }] of opened.entries()) {
    const result = pass(decoder);
    frames[index] = result.frames;
    result.times.forEach((time, i) => {
      best[index][i] = Math.min(best[index][i], time);
    });
  }
}

const mean = (values) => values.reduce((sum, value) => sum + value, 0) / values.length;
parentPort.postMessage(
  opened.map(({ label, threads, decoder }, index) => {
    const times = [...best[index]];
    const ofType = (type) => times.filter((_, i) => pictures[i].info.type === type);
    const total = times.reduce((sum, time) => sum + time, 0);
    return {
      label,
      threads,
      frames: frames[index],
      msPerFrame: total / frames[index],
      // p95 は、フレームのうち遅い方から 5% の境の時間。フィールドで符号化したフレームは 2 つに分かれる。
      p95: times.toSorted((a, b) => a - b)[Math.floor(times.length * 0.95)],
      byType: Object.fromEntries(
        ['I', 'P', 'B']
          .filter((type) => ofType(type).length > 0)
          .map((type) => [type, mean(ofType(type))]),
      ),
      memoryBytes: decoder.memoryBytes(),
    };
  }),
);
