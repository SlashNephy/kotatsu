// 静的なデモ (#832) の 4K の映像 (demo/stream-uhd.m2ts) を、kyusu の HLS (設計書 7.3) と同じ形で返すための、プレイリストとセグメント。
// demo/stream-sw.js が使い、src/demo/streamHls.test.ts で確認する。
//
// セグメントは、映像の I フレームから次の I フレームの手前まで。番号は繰り返しをまたいで続け、時刻は demo/stream-loop.js が進める。
// 映像は、I フレームの間隔がどこでも同じになるように作ってある (scripts/build-demo-stream.sh)。
import { clockHz, StreamLooper } from './stream-loop.js';

// liveSegments は、ライブのプレイリストに載せるセグメントの数。kyusu と同じにする。
const liveSegments = 6;

// segmentTicks は、セグメントの長さ (90 kHz の単位)。
function segmentTicks(index) {
  return index.period / index.keys.length;
}

function playlist(index, first, count, tags, tail) {
  const seconds = segmentTicks(index) / clockHz;
  const lines = [
    '#EXTM3U',
    '#EXT-X-VERSION:3',
    `#EXT-X-TARGETDURATION:${Math.ceil(seconds)}`,
    `#EXT-X-MEDIA-SEQUENCE:${first}`,
    ...tags,
    '#EXT-X-INDEPENDENT-SEGMENTS',
  ];
  for (let number = first; number < first + count; number++) {
    lines.push(`#EXTINF:${seconds.toFixed(3)},`, `segment${number}.ts`);
  }

  return `${[...lines, ...tail].join('\n')}\n`;
}

// livePlaylist は、時刻 now (Unix ミリ秒) のライブのプレイリストを返す。
// 番号を時計から決めるので、状態を持たずに、どの画面で開いても同じ所が映る。放送と同じく、今より後のセグメントは載せない。
export function livePlaylist(index, now) {
  const next = Math.floor(((now / 1000) * clockHz) / segmentTicks(index));

  return playlist(index, next - liveSegments, liveSegments, [], []);
}

// recordingPlaylist は、長さ seconds の録画のプレイリストを返す。録画の終わりを越えるセグメントは載せない。
// 1 つ分より短い録画でも、1 つは載せる。
export function recordingPlaylist(index, seconds) {
  // 秒の小数の誤差で 1 つ少なく数えないよう、90 kHz の単位の整数にしてから割る。
  const count = Math.max(1, Math.floor(Math.round(seconds * clockHz) / segmentTicks(index)));

  return playlist(index, 0, count, ['#EXT-X-PLAYLIST-TYPE:VOD'], ['#EXT-X-ENDLIST']);
}

// segment は、number 番目のセグメントの TS を返す。
export function segment(index, number) {
  const { keys, count, period } = index;
  const loop = Math.floor(number / keys.length);
  const at = number % keys.length;
  const key = keys[at];
  // 最後のセグメントは、次の繰り返しの最初の I フレームの手前まで続ける。
  const end = keys[at + 1]?.packet ?? count + keys[0].packet;

  return new StreamLooper(index, { start: loop * period + key.position }).read(end - key.packet);
}
