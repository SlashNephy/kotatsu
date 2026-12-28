// デコーダの速さ、精度、パケットが欠けたときの画質、大きさを、FFmpeg の WASM と並べて 1 度に計測し、目標 (limits.mjs) と比較する。
// 速さと精度を一緒に出すのは、精度を落として速くしたものが良く見えないようにするため。
//
// 使い方: node bench.mjs [--build 組んだものの出力先 [--threaded 組んだものの出力先]] [--file 録画.ts] [--rounds 5] [--json]
//   --build     scripts/build-mpeg2-decoder.sh に出力先を渡して組んだものも、並べて計測する
//   --threaded  scripts/build-mpeg2-decoder.sh に --threads と出力先を渡して組んだものも、4 スレッドで計測する。1 スレッドとの比を出すので、--build と一緒に渡す
//   --file      合成の映像の代わりに、手元の映像 (.ts、.m2v) を計測する。何度でも渡せる。適合性の試験は省く
import { existsSync, readFileSync } from 'node:fs';
import { availableParallelism, cpus } from 'node:os';
import { basename } from 'node:path';
import { parseArgs } from 'node:util';
import { brotliCompressSync } from 'node:zlib';

import { formatPsnr } from './lib/compare.mjs';
import { runConformance } from './lib/conformance.mjs';
import { wasmPath } from './lib/decoders.mjs';
import { runJobs } from './lib/pool.mjs';
import { mediaStreams } from './lib/streams.mjs';
import { goals } from './limits.mjs';

const { values: options } = parseArgs({
  options: {
    build: { type: 'string' },
    threaded: { type: 'string' },
    file: { type: 'string', multiple: true, default: [] },
    rounds: { type: 'string', default: '5' },
    json: { type: 'boolean', default: false },
  },
});
const seeds = (count) => Array.from({ length: count }, (_, index) => index + 1);
// 割合が低いと欠けるパケットが少なく、ぶれるので、多くの種で計測する。
const losses = [
  { rate: 0.0001, seeds: seeds(24) },
  { rate: 0.001, seeds: seeds(12) },
];
// 長い録画でも 1 分ほどで終わるよう、先頭のピクチャだけを使う。
const speedPictures = 300;
const lossPictures = 150;

if (options.threaded !== undefined && options.build === undefined) {
  throw new Error('--threaded needs --build');
}

const targets = [
  { label: 'builtin', decoder: 'builtin', threads: 1 },
  { label: 'builtin', decoder: 'builtin', threads: 4 },
  { label: 'ffmpeg', decoder: 'ffmpeg', threads: 1 },
];
// 目標は、作り直すデコーダのもの。組んだものがあればそれを、なければ配信するものを見る。
const subject = options.build === undefined ? 'builtin' : 'build';
if (options.build !== undefined) {
  targets.push({ label: subject, decoder: 'builtin', build: options.build, threads: 1 });
}
if (options.threaded !== undefined) {
  targets.push({ label: subject, decoder: 'builtin', build: options.threaded, threads: 4 });
}
for (const file of options.file) {
  if (!existsSync(file)) {
    throw new Error(`${file} does not exist`);
  }
}
const streams =
  options.file.length > 0
    ? options.file.map((file) => ({ name: basename(file), file }))
    : mediaStreams();
if (streams.length === 0) {
  throw new Error('media is missing; run `mise run //frontend:mpeg2-bench:media`');
}

// ok は、worker の失敗を例外にする。
const ok = (result) => {
  if (result.error) {
    throw new Error(result.error);
  }
  return result;
};
// damagedDifference は、どちらかのデコーダで壊れたフレームだけで求めた、PSNR の差の平均。
// 壊れなかったフレームを入れると、差が薄まる。それぞれが壊したフレームだけで平均すると、完全に直したフレームが平均から抜けて、良くしたのに値が下がる。
function damagedDifference(values, reference) {
  const differences = values.flatMap((value, index) => {
    const other = reference[index];
    return value === null || other === null || (value >= 99 && other >= 99) ? [] : [value - other];
  });
  return differences.length === 0
    ? 0
    : differences.reduce((sum, value) => sum + value, 0) / differences.length;
}
const quantile = (values, q) =>
  values.toSorted((a, b) => a - b)[Math.min(values.length - 1, Math.floor(values.length * q))];

// 速さは、ほかの worker と CPU を取り合わないよう、1 本ずつ計測する。
const speed = [];
for (const stream of streams) {
  const [result] = await runJobs(
    new URL('./lib/speed-worker.mjs', import.meta.url),
    [{ stream, targets, rounds: Number(options.rounds), limit: speedPictures }],
    { concurrency: 1 },
  );
  speed.push(...ok(result).map((row) => ({ stream: stream.name, ...row })));
}

// スレッドの数で出力は変わらない (robustness.mjs で確認する) ので、画質は 1 スレッドのものだけを計測する。
const singles = targets.filter((target) => target.threads === 1);
const lossJobs = streams.flatMap((stream) =>
  losses.flatMap(({ rate, seeds }) =>
    singles.map((target) => ({ stream, target, rate, seeds, limit: lossPictures })),
  ),
);
// 1 本で数百 MB を使うので、並べる数を絞る。
const lossResults = await runJobs(new URL('./lib/loss-worker.mjs', import.meta.url), lossJobs, {
  concurrency: Math.max(1, Math.min(6, availableParallelism() >> 1)),
});
// lossValues は、index 番目の仕事の、フレームごとの PSNR。壊れなかったフレームは 100 dB とする。
const lossValues = (index) =>
  ok(lossResults[index]).values.map((value) => (value === null ? null : Math.min(value, 100)));
const loss = lossResults.map((result, index) => {
  const { missing } = ok(result);
  const { stream, target, rate } = lossJobs[index];
  const values = lossValues(index);
  const finite = values.filter((value) => value !== null);
  const reference = lossValues(
    lossJobs.findIndex(
      (job) => job.stream === stream && job.rate === rate && job.target.label === 'ffmpeg',
    ),
  );
  return {
    stream: stream.name,
    label: target.label,
    rate,
    median: quantile(finite, 0.5),
    mean: finite.reduce((sum, value) => sum + value, 0) / finite.length,
    p5: quantile(finite, 0.05),
    againstFfmpeg: damagedDifference(values, reference),
    missing,
  };
});

// 適合性は、配信するものと、組んだものを分けて流す (known.json は、配信するものの話なので、ここでは合格の数だけを見る)。
const conformance = [];
if (options.file.length === 0) {
  // 配信する 2 つのデコーダは、まとめて流す方が早い。
  const shipped = await runConformance({ decoders: ['builtin', 'ffmpeg'] });
  for (const { label, decoder, build, threads } of targets) {
    const rows =
      build === undefined && threads === 1
        ? shipped.filter((row) => row.decoder === decoder)
        : await runConformance({ decoders: [decoder], build, threads });
    const mpeg2 = rows.filter((row) => !row.mpeg1);
    conformance.push({
      label,
      threads,
      passed: mpeg2.filter((row) => row.found.length === 0).length,
      total: mpeg2.length,
      maxDifference: Math.max(...mpeg2.map((row) => row.max ?? Number.POSITIVE_INFINITY)),
      worstPsnr: Math.min(...mpeg2.map((row) => row.worstPsnr ?? 0)),
      mpeg1Passed: rows.filter((row) => row.mpeg1 && row.found.length === 0).length,
      mpeg1Total: rows.length - mpeg2.length,
    });
  }
}

const size = targets.map(({ label, decoder, build, threads }) => {
  const wasm = readFileSync(wasmPath(decoder, { build, threads }));
  return { label, threads, bytes: wasm.length, brotli: brotliCompressSync(wasm).length };
});

for (const row of speed) {
  const ffmpeg = speed.find((other) => other.stream === row.stream && other.label === 'ffmpeg');
  row.relative = ffmpeg.msPerFrame / row.msPerFrame;
}

if (options.json) {
  console.log(JSON.stringify({ speed, loss, conformance, size }));
} else {
  print();
}

function table(header, rows) {
  console.log(`| ${header.join(' | ')} |`);
  console.log(`| ${header.map(() => '---').join(' | ')} |`);
  for (const row of rows) {
    console.log(`| ${row.join(' | ')} |`);
  }
  console.log();
}

function print() {
  console.log(`Node.js ${process.version}, ${cpus()[0]?.model ?? 'unknown CPU'}\n`);
  table(
    ['stream', 'decoder', 'threads', 'ms/frame', 'p95', 'I', 'P', 'B', 'vs ffmpeg', 'memory'],
    speed.map((row) => [
      row.stream,
      row.label,
      row.threads,
      row.msPerFrame.toFixed(2),
      row.p95.toFixed(2),
      ...['I', 'P', 'B'].map((type) => row.byType[type]?.toFixed(2) ?? '-'),
      `${row.relative.toFixed(2)}x`,
      `${(row.memoryBytes / 2 ** 20).toFixed(0)} MiB`,
    ]),
  );
  table(
    [
      'stream',
      'lost packets',
      'decoder',
      'median',
      'mean',
      'worst 5%',
      'damaged vs ffmpeg',
      'missing frames',
    ],
    loss.map((row) => [
      row.stream,
      `${row.rate * 100}%`,
      row.label,
      ...[row.median, row.mean, row.p5, row.againstFfmpeg].map((value) => `${value.toFixed(1)} dB`),
      row.missing,
    ]),
  );
  if (conformance.length > 0) {
    table(
      ['decoder', 'threads', 'MPEG-2', 'max difference', 'worst frame', 'MPEG-1'],
      conformance.map((row) => [
        row.label,
        row.threads,
        `${row.passed}/${row.total}`,
        row.maxDifference,
        `${formatPsnr(row.worstPsnr)} dB`,
        `${row.mpeg1Passed}/${row.mpeg1Total}`,
      ]),
    );
  }
  table(
    ['decoder', 'threads', 'wasm', 'brotli'],
    size.map((row) => [
      row.label,
      row.threads,
      ...[row.bytes, row.brotli].map((n) => `${(n / 1024).toFixed(0)} KiB`),
    ]),
  );
  table(
    ['goal', 'now', ''],
    goals
      .map((goal) => ({ goal, now: goal.measure({ speed, loss, conformance, size }, subject) }))
      .map(({ goal, now }) =>
        now === null
          ? [goal.name, '-', 'not measured']
          : [goal.name, goal.format(now), goal.reached(now) ? 'ok' : 'not yet'],
      ),
  );
}
