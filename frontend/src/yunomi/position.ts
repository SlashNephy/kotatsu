// 録画の再生位置の計算。シークは、新しい開始位置で読み直すので、video の時刻だけでは録画の中の位置が分からない。

import { zonedFormat } from '../futon';

// playbackPosition は、録画の始まりからの再生位置 (秒) を返す。
// offset は今の読み込みを始めた位置、base は読み込み直後の video の時刻、current は今の video の時刻。
export function playbackPosition(offset: number, base: number, current: number): number {
  return offset + Math.max(current - base, 0);
}

// maxVideoJump は、変換した映像の時刻が、続く timeupdate の間に進む最も長い秒。これより飛んだら、録画の途切れた区間を越えたとみなす。
// サーバーが再生の時間で途切れた区間を詰めるときの、I フレームの間隔の上限 (5 秒) とそろえる (設計書 7.2)。
const maxVideoJump = 5;

// skipJump は、変換した映像の時刻が、前に見た時刻 last から current へ飛んでいたら、飛んだ分を base に足して返す。
// ブラウザの中で変換するプレイヤーは、途切れた区間の前後で PTS が飛ぶと、video の時刻も飛ばす。
// 再生位置は途切れた区間を含めないので、飛んだ分を位置に数えないようにする。
export function skipJump(base: number, last: number, current: number): number {
  const delta = current - last;

  return Math.abs(delta) > maxVideoJump ? base + delta : base;
}

// advanceTarget は、読み直した配信の最初のフレームが、求めた位置 (offset) より手前のとき、進める先の video の時刻を返す (#1512)。
// 配信は、求めた位置の手前の I フレームから流れ、実際に流し始めた位置 (startedAt、X-Kotatsu-Start) を返す。
// 位置は startedAt + (currentTime − base) なので、base + (offset − startedAt) へ進めれば、求めた位置になる。
// 流し始めた位置が求めた位置より後ろなら (インデックスのないセグメントなど)、進めない。
export function advanceTarget(base: number, startedAt: number, offset: number): number {
  return base + Math.max(offset - startedAt, 0);
}

// isBuffered は、video の時刻 t が、読み込んである範囲 ranges の中かどうかを返す。
export function isBuffered(ranges: TimeRanges, t: number): boolean {
  for (let i = 0; i < ranges.length; i++) {
    if (ranges.start(i) <= t && t < ranges.end(i)) {
      return true;
    }
  }

  return false;
}

// parseStreamStart は、録画の配信が返す、流し始めた位置のヘッダー (X-Kotatsu-Start、秒) を読む。読めなければ null。
export function parseStreamStart(value: string | null): number | null {
  if (value === null || value.trim() === '') {
    return null;
  }
  const seconds = Number(value);

  return Number.isFinite(seconds) && seconds >= 0 ? seconds : null;
}

// formatDuration は、秒を H:MM:SS か M:SS で表す。
export function formatDuration(seconds: number): string {
  const total = Math.max(Math.floor(seconds), 0);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  const pad = (n: number) => String(n).padStart(2, '0');

  return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`;
}

// Gap は、録画の途切れた区間。区間の間は、ファイルに何も書いていない。
// removedSeconds は、配信が、この区間のうち再生の時間から除いた秒数。短い途切れは再生の時間に残るので 0 になる (#3286)。
// なければ (前に保存したオフラインの録画など)、すべて除いたとみなす。
export type Gap = { from: string; to: string; removedSeconds?: number };

// keptMs は、途切れた区間 gap のうち、再生の時間に残っている長さ (ミリ秒) を返す。
function keptMs(gap: Gap): number {
  if (gap.removedSeconds === undefined) {
    return 0;
  }

  return Math.max(Date.parse(gap.to) - Date.parse(gap.from) - gap.removedSeconds * 1000, 0);
}

// broadcastTime は、録画の始まりからの再生位置 (秒) に当たる放送時刻 (Unix ミリ秒) を返す。
// 配信は途切れた区間を再生の時間から除くので、その位置より前に始まった区間の、除いた長さを足す。
// recordedFrom より前の部分 (遅れて録り始めたときの、冒頭の欠け) は、位置の基準の前なので足さない。recordingPosition とそろえる (#1427)。
export function broadcastTime(recordedFrom: string, gaps: readonly Gap[], seconds: number): number {
  const start = Date.parse(recordedFrom);
  let at = start + Math.max(seconds, 0) * 1000;
  const sorted = [...gaps].sort((a, b) => Date.parse(a.from) - Date.parse(b.from));
  for (const gap of sorted) {
    const from = Math.max(Date.parse(gap.from), start) + keptMs(gap);
    if (from > at) {
      break;
    }
    at += Math.max(Date.parse(gap.to) - from, 0);
  }

  return at;
}

// recordingPosition は、放送時刻 at (Unix ミリ秒) に当たる、録画の始まりからの再生位置 (秒) を返す。broadcastTime の逆。
// 配信は途切れた区間を再生の時間から除くので、それより前に終わった区間の、除いた長さを差し引く。
// 区間の中の時刻は、再生の時間に残っている分を過ぎたら、その終わりの位置にする。
// recordedFrom より前の区間 (遅れて録り始めたときの、冒頭の欠け) は、位置の基準の前なので引かない。
export function recordingPosition(recordedFrom: string, gaps: readonly Gap[], at: number): number {
  const start = Date.parse(recordedFrom);
  let missing = 0;
  for (const gap of gaps) {
    const from = Math.max(Date.parse(gap.from), start) + keptMs(gap);
    const to = Date.parse(gap.to);
    if (from < at) {
      missing += Math.max(Math.min(to, at) - from, 0);
    }
  }

  return Math.max((at - start - missing) / 1000, 0);
}

// keepPrunedGaps は、読み直した途切れた区間 latest に、それまでの区間 previous のうち、破棄した範囲にあるものを足して返す (#3448)。
// タイムシフトのバッファを読み直すと、残っている最初のチャンクの始まり playableFrom より前の区間は返らないが、
// 配信は、破棄した後もその区間を再生の時間から除いて数えるためである。
// 残っている範囲の区間は、終わりや除いた長さが後から変わるので、読み直したものを使う。
export function keepPrunedGaps<T extends Gap>(
  previous: readonly T[],
  latest: readonly T[],
  playableFrom: string,
): T[] {
  const from = Date.parse(playableFrom);

  return [...previous.filter((gap) => Date.parse(gap.from) < from), ...latest];
}

const clockFormat = zonedFormat({
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
});

// formatClock は、日時を、タイムゾーン zone (渡さなければ表示のタイムゾーン) の HH:MM:SS で表す。
export function formatClock(ms: number, zone?: string): string {
  return clockFormat.format(ms, zone);
}
