// 検査に使うストリームの一覧。ISO のもの (streams.json) と、リポジトリに置いた合成のもの (vendor/mpeg2-decoder/testdata)。
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join, resolve } from 'node:path';

import { demux } from '../../wasm-decode/page/ts.js';

const bench = resolve(import.meta.dirname, '..');
const testdata = resolve(bench, '..', '..', 'vendor', 'mpeg2-decoder', 'testdata');

export const work = join(bench, '.work');
export const manifest = JSON.parse(readFileSync(join(bench, 'streams.json'), 'utf8'));
// referencePath は、ISO の参照デコーダの実行ファイル。
export const referencePath = join(work, 'mpeg2decode.bin');
export const streamPath = (stream) => join(work, 'streams', `${stream.name}.m2v`);

export const localStreams = readdirSync(testdata)
  .filter((file) => file.endsWith('.m2v'))
  .toSorted()
  .map((file) => ({ name: file.slice(0, -'.m2v'.length), file: join(testdata, file) }));

// mediaStreams は、make-media.sh で作った 1080i のストリーム。作っていなければ空。
export const mediaStreams = () => {
  const media = join(work, 'media');
  return ['terrestrial', 'satellite']
    .map((name) => ({ name, file: join(media, `${name}.m2v`) }))
    .filter(({ file }) => existsSync(file));
};

// joinedStreams は、つないで 1 本にするストリーム。番組の境目では、sequence_end_code が無いまま、大きさや走査が変わる。
const joinedStreams = [
  { name: 'resize', parts: ['hd1080i', 'altscan', 'hd1080i'] },
  { name: 'rejoin', parts: ['ibbp', 'ibbp'] },
].map(({ name, parts }) => ({
  name,
  files: parts.map((part) => join(testdata, `${part}.m2v`)),
}));

// allStreams は、検査するストリームを { name, files, mpeg1 } で返す。files は、つないで 1 本にするファイル。
// ISO のものを取得していなければ止める。
export function allStreams() {
  const missing = manifest.streams.filter((stream) => !existsSync(streamPath(stream)));
  if (missing.length > 0 || !existsSync(referencePath)) {
    throw new Error('conformance streams are missing; run `mise run //frontend:mpeg2-bench:fetch`');
  }
  return [
    ...localStreams,
    ...mediaStreams(),
    ...manifest.streams.map((stream) => ({ ...stream, file: streamPath(stream) })),
  ]
    .map(({ file, ...stream }) => ({ ...stream, files: [file] }))
    .concat(joinedStreams);
}

// readStream は、映像のストリームを読む。拡張子が .ts か .m2ts なら、MPEG-2 TS から映像を取り出す。
// 放送を途中から録ったものは、最初のシーケンスヘッダーより前をデコードできないので使わない。
export function readStream(file) {
  const data = readFileSync(file);
  if (!/\.(m2)?ts$/i.test(file)) {
    return data;
  }
  const video = Buffer.concat(demux(data).video.map((packet) => packet.data));
  const start = video.indexOf(Buffer.from([0, 0, 1, 0xb3]));
  if (start < 0) {
    throw new Error(`${file} has no MPEG-2 sequence header`);
  }
  return video.subarray(start);
}
