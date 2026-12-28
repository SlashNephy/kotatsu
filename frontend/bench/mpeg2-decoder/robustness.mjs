// 壊れた入力の検査。ストリームを種から決まる乱数で壊し、次のことを確認する。
//   - 異常終了せず、止まらずに終わる
//   - 使うメモリが上限に収まる
//   - 同じデータなら、PES の区切り方によらず同じフレームが出る
//   - reset の後は、壊れたデータの影響が残らない
//   - --threads を付けたときは、配信するもの (1 スレッド) と 1 ビットも違わないフレームが出る
//
// 使い方: node robustness.mjs [--rounds 8] [--seed 1] [--only 名前の一部] [--build 組んだものの出力先 [--threads 4]]
import { parseArgs } from 'node:util';

import { runJobs } from './lib/pool.mjs';
import { allStreams } from './lib/streams.mjs';

const maxMemoryBytes = 192 << 20;
const maxBytes = 400_000;

const { values: options } = parseArgs({
  options: {
    rounds: { type: 'string', default: '8' },
    seed: { type: 'string', default: '1' },
    only: { type: 'string', default: '' },
    build: { type: 'string' },
    threads: { type: 'string', default: '1' },
  },
});

const threads = Number(options.threads);
const streams = allStreams().filter(
  (stream) => !stream.mpeg1 && stream.name.includes(options.only),
);
if (streams.length === 0) {
  throw new Error(`no stream matches ${options.only}`);
}
const outcomes = await runJobs(
  new URL('./lib/robustness-worker.mjs', import.meta.url),
  streams.map((stream) => ({
    stream,
    rounds: Number(options.rounds),
    seed: Number(options.seed),
    build: options.build,
    threads,
    maxMemoryBytes,
    maxBytes,
  })),
  { threads, timeoutMs: 100_000 },
);

const failures = outcomes.flatMap(
  (outcome, index) =>
    outcome.failures ?? [
      { stream: streams[index].name, kind: '-', seed: '-', reason: outcome.error },
    ],
);
for (const { stream, kind, seed, reason } of failures) {
  console.log(`fail ${stream} ${kind} seed=${seed}: ${reason}`);
}
const cases = outcomes.reduce((sum, outcome) => sum + (outcome.cases ?? 0), 0);
const memory = Math.max(...outcomes.map((outcome) => outcome.memoryBytes ?? 0));
console.log(
  `${cases} cases, ${failures.length} failures, ${(memory / 2 ** 20).toFixed(0)} MiB at most`,
);
if (failures.length > 0) {
  process.exitCode = 1;
}
