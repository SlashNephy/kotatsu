// 1 本のストリームを、いろいろに壊してデコードする (worker)。
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { parentPort, workerData } from 'node:worker_threads';

import { createRandom, damages } from './damage.mjs';
import { copyPlane, frames, openDecoder, planeSizes } from './decoders.mjs';

const { stream, rounds, seed, build, threads, maxMemoryBytes, maxBytes } = workerData;

// 長いストリームは先頭だけを使う。壊し方の数を増やす方が、不具合を見つけやすいため。
const clean = Buffer.concat(stream.files.map((file) => readFileSync(file))).subarray(0, maxBytes);
const decoder = await openDecoder('builtin', { build, threads });
// single は、複数のスレッドのときに出力を比較する相手。
const single = threads > 1 ? await openDecoder('builtin') : null;

// split は、data を size バイトずつの PES に分ける。
function* split(data, size) {
  for (let at = 0; at < data.length; at += size) {
    yield { data: data.subarray(at, at + size), pts: null };
  }
}

// digest は、decoder でデコードした画素と大きさのハッシュ。
function digest(decoder, data, size) {
  decoder.reset();
  const hash = createHash('sha1');
  let count = 0;
  for (const frame of frames(decoder, split(data, size))) {
    count++;
    hash.update(`${frame.width}x${frame.height} ${frame.interlaced} ${frame.topFieldFirst};`);
    for (const [component, [width, height]] of planeSizes(frame).entries()) {
      const { pointer, stride } = frame.planes[component];
      const end = pointer + (height - 1) * stride + width;
      if (width <= 0 || height <= 0 || pointer <= 0 || stride < width || end > frame.heap.length) {
        throw new Error(`${width}x${height} plane at ${pointer} with stride ${stride} is invalid`);
      }
    }
    for (let component = 0; component < 3; component++) {
      hash.update(copyPlane(frame, component));
    }
  }
  return `${count} frames ${hash.digest('hex')}`;
}

const failures = [];
const expected = digest(single ?? decoder, clean, 1 << 16);
let cases = 0;
outer: for (const [kind, damage] of Object.entries(damages)) {
  for (let round = 0; round < rounds; round++) {
    const caseSeed = seed + round;
    const random = createRandom(caseSeed);
    const data = damage(clean, random);
    const fail = (reason) => failures.push({ stream: stream.name, kind, seed: caseSeed, reason });
    cases++;
    try {
      const whole = digest(decoder, data, Math.max(1, data.length));
      if (single !== null && digest(single, data, Math.max(1, data.length)) !== whole) {
        fail(`the output with ${threads} threads differs from that with one`);
      }
      const size = 1 + Math.floor(random() * 5000);
      if (digest(decoder, data, size) !== whole) {
        fail(`the output depends on the packet size (${size} bytes)`);
      }
      if (digest(decoder, clean, 1 << 16) !== expected) {
        fail('the damage outlives reset');
      }
    } catch (error) {
      // 異常終了した WASM は、もう使えない。
      fail(String(error?.message ?? error));
      break outer;
    }
    if (decoder.memoryBytes() > maxMemoryBytes) {
      fail(`uses ${decoder.memoryBytes() >> 20} MiB of memory`);
      break outer;
    }
  }
}
parentPort.postMessage({ cases, failures, memoryBytes: decoder.memoryBytes() });
