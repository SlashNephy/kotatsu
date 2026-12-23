// 適合性の試験。ISO のストリームと合成のストリームをデコードし、参照デコーダ (倍精度の IDCT) の出力と画素ごとに比較する。
//
// 合格の線は limits.mjs にある。まだ届かないものは、理由と、今より悪くならないための線 (allow) を known.json に書く。
// 書いていないものが落ちたとき、書いた線より悪くなったとき、書いてあるものが通ったときに、失敗にする。
//
// 使い方: node conformance.mjs [--decoder builtin] [--only 名前の一部] [--build 組んだものの出力先 [--threads 4]] [--json]
import { parseArgs } from 'node:util';

import { formatPsnr } from './lib/compare.mjs';
import { runConformance } from './lib/conformance.mjs';
import { decoderNames } from './lib/decoders.mjs';

const { values: options } = parseArgs({
  options: {
    decoder: { type: 'string', multiple: true, default: decoderNames },
    only: { type: 'string' },
    build: { type: 'string' },
    threads: { type: 'string', default: '1' },
    json: { type: 'boolean', default: false },
  },
});
const rows = await runConformance({
  decoders: options.decoder,
  build: options.build,
  threads: Number(options.threads),
  only: options.only,
});

if (options.json) {
  console.log(JSON.stringify(rows));
} else {
  for (const row of rows) {
    const status = row.found.length === 0 ? 'pass' : row.reason === undefined ? 'fail' : 'known';
    const pixels = row.error
      ? ''
      : `max=${row.max} >1=${(row.over1 * 100).toFixed(4)}% worst=${formatPsnr(row.worstPsnr)}dB`;
    const note = [row.found.join(', '), row.surprise && `!! ${row.surprise}`].filter(Boolean);
    console.log(
      `${status.padEnd(5)} ${row.decoder.padEnd(8)} ${row.stream.padEnd(22)} ${pixels.padEnd(36)} ${note.join(' ')}`.trimEnd(),
    );
  }
  for (const name of options.decoder) {
    const own = rows.filter((row) => row.decoder === name);
    const passed = own.filter((row) => row.found.length === 0).length;
    console.log(`${name}: ${passed}/${own.length} passed`);
  }
}
const unexpected = rows.filter((row) => row.surprise !== null).length;
if (unexpected > 0) {
  console.error(`${unexpected} results differ from known.json`);
  process.exitCode = 1;
}
