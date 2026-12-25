// 1 本のストリームを、参照デコーダと検査するデコーダでデコードして比較する (worker)。
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { join } from 'node:path';
import { parentPort, workerData } from 'node:worker_threads';

import { expectedFrames, splitPictures } from './bitstream.mjs';
import { Difference } from './compare.mjs';
import { copyPlane, frames, openDecoder } from './decoders.mjs';
import { referencePath, work } from './streams.mjs';

const attributes = ['width', 'height', 'interlaced', 'topFieldFirst', 'pts', 'matrixCoefficients'];
const planeNames = ['Y', 'U', 'V'];

const { stream, decoders, build, threads } = workerData;

// 参照デコーダは途中で大きさが変わるストリームを扱えないので、つなぐ前のファイルごとに流す。
const packets = [];
const expected = [];
const parts = stream.files.map((file) => {
  const pictures = splitPictures(readFileSync(file));
  const offset = packets.length;
  packets.push(...pictures.map(({ data }, index) => ({ data, pts: offset + index })));
  const frames = expectedFrames(pictures);
  expected.push(...frames.map((frame) => ({ ...frame, pts: offset + frame.pts })));
  return { file, frames: frames.length };
});

// check は、name のデコーダの出力を、期待する属性と、参照デコーダが directory に書いた画素と比較する。
async function check(name, directory) {
  const decoder = await openDecoder(name, { build, threads });
  const difference = new Difference();
  const wrong = {};
  let count = 0;
  let missing = 0;
  // フレームが欠けても残りを比較できるよう、番号ではなく PTS で照合する。
  const byPts = new Map(expected.map((frame, index) => [frame.pts, index]));
  for (const frame of frames(decoder, packets)) {
    const want = expected[count];
    for (const key of attributes) {
      if (frame[key] !== want?.[key]) {
        wrong[key] = (wrong[key] ?? 0) + 1;
      }
    }
    count++;
    const index = byPts.get(frame.pts);
    const reference = index === undefined ? null : readReference(directory, index);
    const planes = planeNames.map((_, component) => copyPlane(frame, component));
    if (reference === null || planes.some((plane, i) => plane.length !== reference[i].length)) {
      missing++;
      continue;
    }
    planes.forEach((plane, i) => difference.add(plane, reference[i]));
    difference.endFrame();
  }

  return {
    frames: count,
    wrong,
    missing,
    max: difference.max,
    over1: difference.over1 / Math.max(1, difference.samples),
    worstPsnr: difference.worstPsnr,
  };
}

// readReference は、全体で index 番目のフレームの、参照デコーダの画素を読む。出力していなければ null。
function readReference(directory, index) {
  let part = 0;
  while (index >= parts[part].frames) {
    index -= parts[part].frames;
    part++;
  }
  try {
    return planeNames.map((plane) => readFileSync(join(directory, `${part}-${index}.${plane}`)));
  } catch {
    return null;
  }
}

const results = {};
const directory = mkdtempSync(join(work, 'reference-'));
try {
  // -f はフレームのまま書く。-r は倍精度の IDCT を使う。
  for (const [part, { file }] of parts.entries()) {
    execFileSync(referencePath, ['-b', file, '-f', '-r', '-q', '-o0', `${part}-%d`], {
      cwd: directory,
      stdio: 'ignore',
      timeout: 60_000,
    });
  }
  for (const name of decoders) {
    try {
      results[name] = await check(name, directory);
    } catch (error) {
      results[name] = { error: String(error?.message ?? error).slice(0, 200) };
    }
  }
} finally {
  rmSync(directory, { recursive: true, force: true });
}
// 受け取った側は worker を止めるので、片付けてから渡す。
parentPort.postMessage({ expected: expected.length, results });
