// 適合性の試験の実行と判定。
import { readFileSync } from 'node:fs';
import { join, resolve } from 'node:path';

import { maxDifference, minPsnr } from '../limits.mjs';
import { formatPsnr } from './compare.mjs';
import { runJobs } from './pool.mjs';
import { allStreams } from './streams.mjs';

const known = JSON.parse(
  readFileSync(join(resolve(import.meta.dirname, '..'), 'known.json'), 'utf8'),
);

// knownFailure は、known.json にある、name のデコーダが stream で合格しない理由と、そのとき許す線。
const knownFailure = (name, stream) =>
  known[name]?.find((entry) => entry.streams.includes(stream.name));

// problems は、limits の線に届かない理由を返す。空なら合格。
function problems(result, expected, limits) {
  if (result.error) {
    return [result.error];
  }
  const found = [];
  if (limits.frames !== undefined) {
    // フレームが欠けると属性もずれるので、数だけを見る。
    if (result.frames !== limits.frames) {
      found.push(`${result.frames} frames, not ${limits.frames}`);
    }
    if (result.missing > 0) {
      found.push(`${result.missing} frames not comparable`);
    }
  } else {
    if (result.frames !== expected) {
      found.push(`${result.frames}/${expected} frames`);
    }
    const wrong = Object.entries(result.wrong).map(([key, count]) => `${key}×${count}`);
    if (wrong.length > 0) {
      found.push(`wrong ${wrong.join(' ')}`);
    }
    if (result.missing > 0) {
      found.push(`${result.missing} frames not comparable`);
    }
  }
  if (result.max > limits.maxDifference) {
    found.push(`max difference ${result.max}`);
  }
  if (result.worstPsnr < limits.minPsnr) {
    found.push(`${formatPsnr(result.worstPsnr)} dB`);
  }
  return found;
}

// runConformance は、ストリームとデコーダの組み合わせごとの結果を返す。
//   found     合格の線に届かない理由。空なら合格
//   surprise  known.json と食い違うところ。なければ null
export async function runConformance({ decoders, build, only = '' }) {
  const streams = allStreams().filter((stream) => stream.name.includes(only));
  if (streams.length === 0) {
    throw new Error(`no stream matches ${only}`);
  }
  const outcomes = await runJobs(
    new URL('./conformance-worker.mjs', import.meta.url),
    streams.map((stream) => ({ stream, decoders, build })),
  );

  return streams.flatMap((stream, index) =>
    decoders.map((decoder) => {
      const { expected, results, error } = outcomes[index];
      const result = results?.[decoder] ?? { error: error ?? 'no result' };
      const found = problems(result, expected, { maxDifference, minPsnr });
      const failure = knownFailure(decoder, stream);
      // 比較の相手 (FFmpeg) は、known.json になければ合否を問わない。
      let surprise = null;
      if (known[decoder] !== undefined) {
        if (found.length === 0 && failure !== undefined) {
          surprise = 'passes now; remove it from known.json';
        } else if (found.length > 0 && failure === undefined) {
          surprise = 'new failure';
        } else if (failure !== undefined) {
          const worse = problems(result, expected, failure.allow);
          surprise = worse.length > 0 ? `worse than known.json: ${worse.join(', ')}` : null;
        }
      }
      return {
        stream: stream.name,
        mpeg1: stream.mpeg1 === true,
        decoder,
        found,
        surprise,
        reason: failure?.reason,
        ...result,
      };
    }),
  );
}
