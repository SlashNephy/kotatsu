// ISO が公開している、MPEG-2 の適合性の試験のストリームと参照デコーダ (ISO/IEC 13818-4) を取得し、参照デコーダをビルドする。
// 再配布の条件がはっきりしないので、リポジトリには置かず、SHA-256 で固定して .work/ に取得する。取得済みのものは取得し直さない。
//
// 使い方: node fetch.mjs (tar と、C コンパイラの cc が要る)
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { gunzipSync } from 'node:zlib';

import { manifest, referencePath, streamPath, work } from './lib/streams.mjs';

const concurrency = 6;
const attempts = 3;

async function download({ path, sha256 }) {
  for (let attempt = 1; ; attempt++) {
    try {
      const response = await fetch(manifest.base + path, { signal: AbortSignal.timeout(60_000) });
      if (!response.ok) {
        throw new Error(`HTTP ${response.status}`);
      }
      const data = Buffer.from(await response.arrayBuffer());
      const actual = createHash('sha256').update(data).digest('hex');
      if (actual !== sha256) {
        throw new Error(`SHA-256 is ${actual}, expected ${sha256}`);
      }
      return data;
    } catch (error) {
      if (attempt === attempts) {
        throw new Error(`failed to fetch ${path}`, { cause: error });
      }
    }
  }
}

// write は、途中で止まっても壊れたファイルが残らないように書く。
function write(path, data) {
  writeFileSync(`${path}.tmp`, data);
  renameSync(`${path}.tmp`, path);
}

async function fetchStreams() {
  mkdirSync(join(work, 'streams'), { recursive: true });
  const queue = manifest.streams.filter((stream) => !existsSync(streamPath(stream)));
  await Promise.all(
    Array.from({ length: concurrency }, async () => {
      for (let stream = queue.shift(); stream; stream = queue.shift()) {
        write(streamPath(stream), gunzipSync(await download(stream)));
      }
    }),
  );
}

async function buildReference() {
  if (existsSync(referencePath)) {
    return;
  }
  const archive = await download(manifest.reference);
  const source = join(work, 'mpeg2decode');
  rmSync(source, { recursive: true, force: true });
  mkdirSync(source, { recursive: true });
  execFileSync('tar', ['xz', '--no-same-owner', '-C', source], { input: archive });
  // 1996 年の C (K&R) なので、今のコンパイラの既定では通らない。X11 で表示する部分は組み込まない。
  const flags = '-std=gnu89 -w -O2 -fcommon -fwrapv -fno-strict-aliasing';
  execFileSync(
    'make',
    ['-s', `CC=cc ${flags}`, 'USE_DISP=', 'LIBS=', 'INCLUDEDIR=', 'LIBRARYDIR=', 'mpeg2decode'],
    { cwd: source, stdio: 'inherit' },
  );
  renameSync(join(source, 'mpeg2decode'), referencePath);
}

await fetchStreams();
await buildReference();
const total = manifest.streams.reduce(
  (sum, stream) => sum + readFileSync(streamPath(stream)).length,
  0,
);
console.log(`${manifest.streams.length} streams (${(total / 1e6).toFixed(1)} MB) in ${work}`);
