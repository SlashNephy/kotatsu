// 端末への保存 (設計書 7.8) の、保存している途中の記録 (pending.json) と、ページと Service Worker の両方が使う名前 (#2837)。
// Service Worker も読み込むので、DOM と React に依らない。
//
// 保存している間は、録画ごとのディレクトリに pending.json を置く。ページを閉じても、次に開いたとき (ほかのブラウザ) か、
// Service Worker が受け取り終えたとき (Background Fetch の使えるブラウザ) に、続きを書けるようにするためである。
// 書き終えたら、meta.json を書いてから pending.json を消す。meta.json があれば、保存し終えている。
// 書いている途中に pending.json がなくなったら、保存を取りやめたとみなし、書いている側がディレクトリを消す (discarded)。

import type { OfflineMeta } from './offline';

// rootName は、保存した録画を置く、オリジンのプライベートファイルシステム (OPFS) のディレクトリの名前。
export const rootName = 'offline-recordings';
export const videoName = 'video.m2ts';
export const jikkyoName = 'jikkyo.json';
export const metaName = 'meta.json';
export const pendingName = 'pending.json';

// backgroundFetchPrefix は、Background Fetch の登録の ID の先頭。後ろに録画の ID を付ける。
const backgroundFetchPrefix = 'kotatsu-offline:';

// backgroundFetchId は、録画 id を保存する Background Fetch の登録の ID を返す。同じ録画を重ねて保存しないよう、録画ごとに 1 つにする。
export function backgroundFetchId(id: string): string {
  return `${backgroundFetchPrefix}${id}`;
}

// recordingIdOf は、Background Fetch の登録の ID から、録画の ID を返す。保存の登録でなければ null を返す。
export function recordingIdOf(registrationId: string): string | null {
  return registrationId.startsWith(backgroundFetchPrefix)
    ? registrationId.slice(backgroundFetchPrefix.length)
    : null;
}

// lockName は、録画を保存している間と、書きかけの残りを消す間に持つ Web Lock の名前。ほかのタブが保存している途中のものと、
// Service Worker が書いている途中のものを、消さないようにする。
export const lockName = (id: string) => `kotatsu-offline-recording:${id}`;

// changesChannelName は、保存した録画が変わったことを、同じオリジンのほかのタブに通知する BroadcastChannel の名前。
export const changesChannelName = 'kotatsu-offline-recordings';

// saveChannelName は、Service Worker が、保存し終えたか失敗したかをページに通知する BroadcastChannel の名前。
export const saveChannelName = 'kotatsu-offline-saves';

// SaveMessage は、Service Worker がページに送る、保存の結果。
export type SaveMessage =
  | { kind: 'saved'; id: string; size: number }
  | { kind: 'failed'; id: string }
  | { kind: 'canceled'; id: string };

// PendingMode は、保存の仕方。background は Background Fetch でブラウザに受け取らせ、direct はページが受け取って書く。
export type PendingMode = 'background' | 'direct';

// Pending は、保存している途中の記録。
export type Pending = {
  version: 1;
  mode: PendingMode;
  // meta は、保存し終えたときに書く情報のうち、保存し始めたときに決まるもの。
  meta: Omit<OfflineMeta, 'size' | 'jikkyo' | 'savedAt'>;
  // streamUrl は、映像の配信の URL。ブラウザに受け取らせるときは、フラグメントに meta の saveId を付け、同じ URL で頼む。
  // Service Worker は、受け取ったものの URL が同じかを確認し、前の保存の受け取りと見分ける。登録の ID に付けると、更新した後も有効な
  // 前のバージョンの Service Worker が、録画の ID を読めない。フラグメントは、サーバーには送られない。
  streamUrl: string;
  jikkyoCommentsUrl: string | null;
  // total は、配信が返した映像の全体の長さ (Content-Length)。続きから読むときに、録画が変わっていないかの確認に使う。
  // 分からなければ null。
  total: number | null;
  // files は、映像の大きさを見積もるのに使う、録画ファイルの大きさ。
  files: { kind: string; size: number | string }[];
  // startedAt は、受け取り始めた時刻。続きから保存するときは、続きを受け取り始めた時刻に書き直す (expired が使う)。
  startedAt: string;
};

// pendingMaxAge は、続きから保存しないまま放っておいた、保存の途中のものを消すまでの時間 (付録 A)。
export const pendingMaxAge = 7 * 24 * 3_600_000;

// parsePending は、保存している途中の記録を読む。壊れているか、形の違うものなら null を返す。
export function parsePending(text: string): Pending | null {
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return null;
  }
  if (typeof value !== 'object' || value === null) {
    return null;
  }
  const pending = value as Record<string, unknown>;
  if (
    pending.version !== 1 ||
    (pending.mode !== 'background' && pending.mode !== 'direct') ||
    typeof pending.meta !== 'object' ||
    pending.meta === null ||
    typeof pending.streamUrl !== 'string' ||
    (pending.jikkyoCommentsUrl !== null && typeof pending.jikkyoCommentsUrl !== 'string') ||
    (pending.total !== null && typeof pending.total !== 'number') ||
    !Array.isArray(pending.files) ||
    typeof pending.startedAt !== 'string'
  ) {
    return null;
  }

  return pending as Pending;
}

// discarded は、録画のディレクトリから途中の記録が消えたか (ほかのタブやページが、保存を取りやめたか) を返す。
// 書いている途中の映像のファイルとそのディレクトリは、ほかから消せないので、書いていない pending.json を消して伝える。
export async function discarded(directory: FileSystemDirectoryHandle): Promise<boolean> {
  try {
    await directory.getFileHandle(pendingName);

    return false;
  } catch (error) {
    return error instanceof DOMException && error.name === 'NotFoundError';
  }
}

// expired は、保存の途中の記録 pending が、今 now から見て放っておかれすぎたかを返す。最後に受け取り始めた時刻から数えるので、
// 何日かに分けて続きから保存しているものは、最初に始めてから pendingMaxAge を過ぎても消さない。
export function expired(pending: Pending, now: number): boolean {
  return now - Date.parse(pending.startedAt) > pendingMaxAge;
}

// finishedMeta は、保存し終えたときに書く情報を返す。
export function finishedMeta(
  pending: Pending,
  size: number,
  jikkyo: boolean,
  now: Date,
): OfflineMeta {
  return { ...pending.meta, size, jikkyo, savedAt: now.toISOString() };
}

// contentRangeTotal は、Content-Range (bytes 100-199/1000) の全体の長さを返す。読めなければ null を返す。
export function contentRangeTotal(value: string | null): number | null {
  const total = /^bytes \d+-\d+\/(\d+)$/.exec(value?.trim() ?? '')?.[1];

  return total === undefined ? null : Number(total);
}
