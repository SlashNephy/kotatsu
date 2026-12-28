// TS のパケットを落としたストリームをデコードし、落とさないときのフレームとの輝度の PSNR を計測する (worker)。
import { parentPort, workerData } from 'node:worker_threads';

import { expectedFrames, splitPictures } from './bitstream.mjs';
import { Difference } from './compare.mjs';
import { createRandom, dropPackets } from './damage.mjs';
import { copyPlane, frames, openDecoder } from './decoders.mjs';
import { readStream } from './streams.mjs';

const { stream, target, rate, seeds, limit } = workerData;

const pictures = splitPictures(readStream(stream.file)).slice(0, limit);
const order = expectedFrames(pictures).map((frame) => frame.pts);
const decoder = await openDecoder(target.decoder, target);

// shown は、フレームを PTS の順に { pts, luma } で返す。PTS は、ピクチャを渡した順の番号。
function* shown(packets) {
  decoder.reset();
  for (const frame of frames(decoder, packets)) {
    yield { pts: frame.pts, luma: copyPlane(frame, 0) };
  }
}

const clean = new Map();
for (const { pts, luma } of shown(pictures.map(({ data }, pts) => ({ data, pts })))) {
  clean.set(pts, luma);
}

// values は、種ごとに、フレームの順に並べる。比較できないフレームは null にし、デコーダが違っても同じ位置が同じフレームになるようにする。
const values = [];
let missing = 0;
for (const seed of seeds) {
  const random = createRandom(seed);
  // PTS は、PES ヘッダーのある最初のパケットが落ちても残ったものとする。どのフレームが出たかを照合するため。
  const packets = pictures.map(({ data }, pts) => ({ data: dropPackets(data, rate, random), pts }));
  const output = new Map();
  for (const { pts, luma } of shown(packets)) {
    output.set(pts, luma);
  }
  // フレームが出なければ、画面には前のフレームが残る。その絵と比較する。
  let last = null;
  for (const pts of order) {
    const want = clean.get(pts);
    if (want === undefined) {
      values.push(null);
      continue;
    }
    // 壊れたヘッダーで大きさの変わったフレームは、出なかったものとして数える。
    if (output.get(pts)?.length === want.length) {
      last = output.get(pts);
    } else {
      missing++;
    }
    if (last?.length !== want.length) {
      values.push(null);
      continue;
    }
    const difference = new Difference();
    difference.add(last, want);
    values.push(difference.endFrame());
  }
}
parentPort.postMessage({ values, missing });
