// 録画の端末への保存 (#480、設計書 7.8)。保存先は、オリジンのプライベートファイルシステム (OPFS) にする。
// 何 GB にもなる TS を、メモリにバッファせずに、届いた順に書けるからである。CacheStorage は、応答を丸ごと 1 つとして持つので、
// 書いている途中の進み具合を見せにくく、Range で途中から読ませるのも、応答を作り直さないとできない。
//
// 保存した録画は、録画ごとのディレクトリ (offline-recordings/<録画の ID>/) に、次のファイルで置く。
//   - video.m2ts: 録画の TS。配信 (設計書 7.6) が返す 1 本のファイルを、そのまま書く。
//   - jikkyo.json: 実況の過去ログ (設計書 7.4)。取れたときだけ置く。
//   - meta.json: 一覧と再生の画面に出す情報 (OfflineMeta)。ほかを書き終えてから最後に書く。
//   - pending.json: 保存している途中の記録 (#2837)。保存し終えたら消す。保存を取りやめるときも、書いている側に伝えるために消す。
// meta.json のないディレクトリは、保存している途中か、書きかけで止まった保存である。pending.json があって、続きから保存できるか、
// ブラウザが受け取っている途中か、Service Worker が書き始めるのを待っている途中なら残し、ほかは、一覧を読むときに、その録画のロックを
// 取ってから消す。

import { useSyncExternalStore } from 'react';

import { timeZone } from '../futon/timeZone';
import { toHalfWidth } from '../futon/halfWidth';
import { broadcastExtendedFontUrl, broadcastFontUrl } from '../yunomi/broadcastFont';
import type { Gap } from '../yunomi/position';
import { expectedSize, hasRoom, parseMeta, type OfflineMeta } from './offline';
import {
  backgroundFetchId,
  changesChannelName,
  contentRangeTotal,
  discarded,
  expired,
  finishedMeta,
  jikkyoName,
  lockName,
  metaName,
  parsePending,
  pendingName,
  recordingIdOf,
  rootName,
  saveChannelName,
  videoName,
  type Pending,
  type PendingMode,
  type SaveMessage,
} from './pending';

// progressIntervalMs は、保存の進み具合を画面に通知する間隔。届くたびに描き直すと重いので、間引く。
const progressIntervalMs = 250;

// SaveSource は、保存する録画。録画の詳細の画面が、GraphQL で読んだ値を渡す。
export type SaveSource = {
  id: string;
  name: string;
  serviceName: string;
  startAt: string;
  endAt: string;
  recordedFrom: string;
  recordedUntil: string;
  gaps: readonly Gap[];
  streamUrl: string;
  // jikkyoCommentsUrl は、実況の過去ログの URL。実況のチャンネルがなければ null。
  jikkyoCommentsUrl: string | null;
  files: readonly { kind: string; size: number | string }[];
};

// SaveError は、保存できなかった理由。quota は端末の空きが足りない、busy はほかのタブが同じ録画を保存している、
// interrupted は回線が切れたなどで止まったが、書いた分を残したので次に開いたときに続きから保存する (#2837)、failed はそのほか。
export type SaveError = 'quota' | 'busy' | 'interrupted' | 'failed';

// SaveState は、録画ごとの保存の状態。保存し終えたら、一覧 (saved) に移り、ここからは消える。失敗と中止でも消える。
// mode は保存の仕方 (#2837)。background なら、タブを閉じてもブラウザが受け取り続ける。direct なら、タブを閉じると止まり、次に開いたときに
// 続きから保存する。
export type SaveState = {
  kind: 'saving';
  received: number;
  total: number | null;
  mode: PendingMode;
};

// SaveResult は、保存の結果。running は、このタブで既に保存している途中で、新しく始めなかったとき。
export type SaveResult =
  | { kind: 'saved'; size: number }
  | { kind: 'canceled' }
  | { kind: 'error'; reason: SaveError }
  | { kind: 'running' };

type Snapshot = {
  // saved は、保存し終えた録画。読み込む前は null。
  saved: readonly OfflineMeta[] | null;
  states: ReadonlyMap<string, SaveState>;
  // persisted は、保存を永続化できたかどうか (navigator.storage.persist)。分からなければ null。
  persisted: boolean | null;
};

let snapshot: Snapshot = { saved: null, states: new Map(), persisted: null };
const listeners = new Set<() => void>();
// controllers は、このタブで保存している録画の中止に使う AbortController。
const controllers = new Map<string, AbortController>();

function publish(next: Partial<Snapshot>) {
  snapshot = { ...snapshot, ...next };
  for (const listener of listeners) {
    listener();
  }
}

function setState(id: string, state: SaveState | null) {
  const states = new Map(snapshot.states);
  if (state === null) {
    states.delete(id);
  } else {
    states.set(id, state);
  }
  publish({ states });
}

async function rootDirectory(): Promise<FileSystemDirectoryHandle> {
  const root = await navigator.storage.getDirectory();

  return root.getDirectoryHandle(rootName, { create: true });
}

async function readText(directory: FileSystemDirectoryHandle, name: string): Promise<string> {
  const handle = await directory.getFileHandle(name);

  return (await handle.getFile()).text();
}

async function writeText(directory: FileSystemDirectoryHandle, name: string, text: string) {
  const handle = await directory.getFileHandle(name, { create: true });
  const writable = await handle.createWritable();
  await writable.write(text);
  await writable.close();
}

// removeDirectory は、録画のディレクトリを消す。もうなければ何もしない。
async function removeDirectory(root: FileSystemDirectoryHandle, id: string) {
  try {
    await root.removeEntry(id, { recursive: true });
  } catch (error) {
    if (!(error instanceof DOMException && error.name === 'NotFoundError')) {
      throw error;
    }
  }
}

// readMeta は、録画のディレクトリの、保存し終えた情報を読む。保存し終えていないか、壊れていれば null を返す。
async function readMeta(directory: FileSystemDirectoryHandle): Promise<OfflineMeta | null> {
  try {
    return parseMeta(await readText(directory, metaName));
  } catch {
    return null;
  }
}

// readPending は、録画のディレクトリの、保存している途中の記録を読む。なければ null を返す。
async function readPending(directory: FileSystemDirectoryHandle): Promise<Pending | null> {
  try {
    return parsePending(await readText(directory, pendingName));
  } catch {
    return null;
  }
}

// hasVideo は、録画のディレクトリに、映像のファイルがあるかを返す。書いている途中のものも含む。
async function hasVideo(directory: FileSystemDirectoryHandle): Promise<boolean> {
  try {
    await directory.getFileHandle(videoName);

    return true;
  } catch {
    return false;
  }
}

// backgroundFetchOf は、録画 id を保存する Background Fetch の登録を返す。なければ null を返す。Chromium は、受け取り終えると、
// Service Worker が書き始める前に登録を返さなくなるので、null でも、書いている途中か、これから書くことがある (workerOverdue)。
async function backgroundFetchOf(id: string): Promise<BackgroundFetchRegistration | null> {
  const registration = await serviceWorkerRegistration();
  if (registration === null) {
    return null;
  }

  return (await registration.backgroundFetch.get(backgroundFetchId(id))) ?? null;
}

// serviceWorkerRegistration は、Background Fetch を使える Service Worker の登録を返す (#2837)。
// Background Fetch のないブラウザ (Firefox、Safari) と、Service Worker がページを受け持っていないとき (開発用のサーバーなど) は null を返す。
async function serviceWorkerRegistration(): Promise<ServiceWorkerRegistration | null> {
  if (
    typeof navigator === 'undefined' ||
    !('serviceWorker' in navigator) ||
    typeof (globalThis as { BackgroundFetchManager?: unknown }).BackgroundFetchManager ===
      'undefined'
  ) {
    return null;
  }
  // ページを Service Worker が受け持っていなくても (強制的に読み直したときなど)、登録が動いていれば使う。
  const registration = await navigator.serviceWorker.getRegistration();

  return registration !== undefined &&
    registration.active !== null &&
    'backgroundFetch' in registration
    ? registration
    : null;
}

// workerGraceMs は、ブラウザが受け取り終えてから、Service Worker が書き始める (録画のロックを取る) のを待つ時間 (ミリ秒、付録 A)。
// 短いと、受け取り終えた録画を失う。長くても、Service Worker が止まったときに、失敗の通知と片付けが遅れるだけなので、長めにする。
const workerGraceMs = 30_000;

// settledAt は、ブラウザが受け取り終えたことに、このタブが初めて気づいた時刻。受け取り終えた時刻は、どこにも残らないので、
// 気づいた時刻から数える。同じ録画を後で保存し直したときに前の時刻を使わないよう、始めた時刻もキーに入れる。
const settledAt = new Map<string, number>();

// workerOverdue は、ブラウザが受け取り終えた録画 id を、Service Worker が書き始めないまま、workerGraceMs を過ぎたかを返す。
// Service Worker は、録画のロックを持って書き、終わったら pending.json かディレクトリを消す。そのため、登録が消え、ロックが空いていて、
// pending.json が残っているのは、これから書き始めるときか、Service Worker が止まったときだけである。映像を書き始める前に止まったものは、
// すぐには見分けられないので、時間で分ける (書き始めた後のものは classifyLeftover が見分ける)。
// 受け取りを頼む前や受け取っている途中から数えると、受け取り終えたものをすぐに消してしまうので、録画のロックを持っているか、自分が追っている受け取りの登録が消え、ロックが空いていることを確認してから呼ぶ。
// Web Locks のないブラウザでは確認できないので、待たない。
function workerOverdue(id: string, pending: Pending): boolean {
  if (navigator.locks === undefined) {
    return true;
  }
  const key = `${id}:${pending.startedAt}`;
  const since = settledAt.get(key) ?? Date.now();
  settledAt.set(key, since);

  return Date.now() - since >= workerGraceMs;
}

// Receiving は、ブラウザが受け取っている途中の保存。
type Receiving = { kind: 'wait'; pending: Pending; fetch: BackgroundFetchRegistration };

// Leftover は、meta.json のない録画のディレクトリを、どう扱うか。resume は続きから保存し、wait はブラウザが受け取り終えるのを待ち、
// settled は受け取りの登録も映像のファイルもなく (Service Worker が書き始める前か、まだ頼んでいない)、remove は書きかけの残りとして消す。
// settled を消してよいかは、録画のロックを持って workerOverdue で決める。
type Leftover =
  | { kind: 'resume'; pending: Pending }
  | Receiving
  | { kind: 'settled'; pending: Pending }
  | { kind: 'remove' };

// classifyLeftover は、meta.json のない録画 id のディレクトリを、続きから保存するか、待つか、消すかに分ける (#2837)。
// 登録を読めなければ、受け取っている途中のものを受け取り終えたと取り違えないよう、例外を投げる。
// 映像のファイルは、Service Worker が書き始めるときに作り、終わったら途中の記録かディレクトリを消す。途中の記録と両方あれば、
// 書いている途中か、途中で止まっている (ブラウザの終了など)。消す側は録画のロックを持って呼ぶので、書いている途中のものは消さない。
async function classifyLeftover(
  directory: FileSystemDirectoryHandle,
  id: string,
): Promise<Leftover> {
  const pending = await readPending(directory);
  if (pending === null || expired(pending, Date.now())) {
    return { kind: 'remove' };
  }
  if (pending.mode === 'background') {
    const fetch = await backgroundFetchOf(id);
    if (fetch !== null) {
      return { kind: 'wait', pending, fetch };
    }

    return (await hasVideo(directory)) ? { kind: 'remove' } : { kind: 'settled', pending };
  }

  return { kind: 'resume', pending };
}

// removeLeftover は、書きかけで止まった録画 id のディレクトリを消す。一覧を回る間に、ほかのタブかこのタブが
// 保存し始めたり、保存し終えたりしていることがあるので、録画のロックを取り、その中で、保存していないことと、
// meta.json がまだないことを確認してから消す。Web Locks のないブラウザでは、このタブの保存だけを見る。
// 続きから保存できるもの (#2837)、ブラウザが受け取っている途中のもの、Service Worker が書き始めるのを待っているものは消さない。
async function removeLeftover(root: FileSystemDirectoryHandle, id: string) {
  const remove = async () => {
    if (controllers.has(id)) {
      return;
    }
    let directory: FileSystemDirectoryHandle;
    try {
      directory = await root.getDirectoryHandle(id);
    } catch {
      return;
    }
    try {
      if (parseMeta(await readText(directory, metaName)) !== null) {
        return;
      }
    } catch {
      // meta.json がないか読めないので、書きかけの残りかを確認する。
    }
    const leftover = await classifyLeftover(directory, id);
    if (leftover.kind === 'settled' && !workerOverdue(id, leftover.pending)) {
      recheckLeftovers();

      return;
    }
    if (leftover.kind === 'wait' || leftover.kind === 'resume') {
      return;
    }
    // 読む間に、このタブで保存し始めていれば消さない。
    if (controllers.has(id)) {
      return;
    }
    await removeDirectory(root, id);
  };
  if (navigator.locks === undefined) {
    await remove();

    return;
  }
  await navigator.locks.request(lockName(id), { ifAvailable: true }, async (lock) => {
    // ほかのタブが保存している途中なので、消さない。
    if (lock !== null) {
      await remove();
    }
  });
}

// recheck は、書き始めるのを待っている途中の記録を、後で確認し直すタイマー。
let recheck: ReturnType<typeof setTimeout> | null = null;

// recheckLeftovers は、Service Worker が書き始めないまま残った途中の記録を消せるよう、待つ時間が過ぎた後に、一覧を読み直す。
function recheckLeftovers() {
  recheck ??= setTimeout(() => {
    recheck = null;
    void refreshOfflineRecordings().catch(() => {});
  }, workerGraceMs);
}

// refreshOfflineRecordings は、保存した録画の一覧を読み直す。書きかけで止まった保存は、ここで消す。
export async function refreshOfflineRecordings(): Promise<void> {
  const root = await rootDirectory();
  const saved: OfflineMeta[] = [];
  const leftovers: string[] = [];
  for await (const [name, handle] of root.entries()) {
    if (handle.kind !== 'directory') {
      continue;
    }
    let meta: OfflineMeta | null = null;
    try {
      meta = parseMeta(await readText(handle, metaName));
    } catch {
      meta = null;
    }
    if (meta === null) {
      leftovers.push(name);
      continue;
    }
    saved.push(meta);
  }
  // 消せなくても (ほかのタブが開いているなど)、一覧は出す。次に読み直すときに、また消してみる。
  for (const id of leftovers) {
    await removeLeftover(root, id).catch(() => {});
  }
  // 新しく放送したものから並べる。
  saved.sort((a, b) => Date.parse(b.startAt) - Date.parse(a.startAt));
  const persisted = (await navigator.storage.persisted?.()) ?? null;
  publish({ saved, persisted });
}

// UnfinishedSave は、ページを閉じる前に始めて、まだ終わっていない保存 (#2837)。
export type UnfinishedSave = { id: string; name: string; saving: Promise<SaveResult> };

// resumeUnfinishedSaves は、ページを閉じる前に始めた保存を拾う (#2837)。ページが受け取っていた保存 (ほかのブラウザ) は、
// 止まったところから続きを保存し、ブラウザが受け取っている保存 (Background Fetch) は、進み具合を追う。画面は、通知に出す。
// オフラインのときは、続きを読めないので拾わない (呼ぶ側が、オンラインに戻ってから呼び直す)。
// ほかのタブが続きを保存している途中なら、終わるのを待ち、保存し終えていれば何もしない。
// onStart は、保存を拾って進み具合を出し始めるときに呼ぶ。ほかのタブが保存し終えるのを待った末に、拾うものがなければ呼ばない。
export async function resumeUnfinishedSaves(
  onStart: (save: { id: string; name: string }) => void = () => {},
): Promise<UnfinishedSave[]> {
  if (navigator.onLine === false) {
    return [];
  }
  openChanges();
  const root = await rootDirectory();
  const unfinished: UnfinishedSave[] = [];
  for await (const [id, handle] of root.entries()) {
    if (handle.kind !== 'directory' || controllers.has(id)) {
      continue;
    }
    try {
      if (parseMeta(await readText(handle, metaName)) !== null) {
        continue;
      }
    } catch {
      // meta.json がないので、保存の途中かを確認する。
    }
    const leftover = await classifyLeftover(handle, id).catch(() => null);
    // Service Worker が書き始めるのを待っているものは、書き終えたら、一覧の読み直しで出る。
    if (leftover === null || leftover.kind === 'remove' || leftover.kind === 'settled') {
      continue;
    }
    const name = leftover.pending.meta.name;
    let saving: Promise<SaveResult>;
    if (leftover.kind === 'wait') {
      onStart({ id, name });
      saving = trackBackgroundFetch(id, leftover);
    } else {
      saving = resumeDirect(id, () => onStart({ id, name }));
    }
    unfinished.push({ id, name, saving });
  }

  return unfinished;
}

// resumeDirect は、録画 id を、止まったところから続きを保存する。録画のロックが空くまで待つ。ほかのタブが続きを保存している
// 途中か、読み直したページの前のページがロックを放す前でも、重ねて始めないためである。ロックを取れたら、保存の途中の記録を読み直し、
// ほかのタブが保存し終えていたか、消していたか、ブラウザに受け取らせ始めていれば、何もせず running を返す。
async function resumeDirect(id: string, onStart: () => void): Promise<SaveResult> {
  const run = async (): Promise<SaveResult> => {
    if (controllers.has(id)) {
      return { kind: 'running' };
    }
    let pending: Pending | null = null;
    try {
      pending = await readPending(await (await rootDirectory()).getDirectoryHandle(id));
    } catch {
      pending = null;
    }
    if (pending?.mode !== 'direct') {
      return { kind: 'running' };
    }
    const controller = new AbortController();
    controllers.set(id, controller);
    setState(id, { kind: 'saving', received: 0, total: null, mode: 'direct' });
    onStart();

    return writeDirect(sourceOf(id, pending), controller, true);
  };
  const result =
    navigator.locks === undefined ? await run() : await navigator.locks.request(lockName(id), run);
  await refreshOfflineRecordings().catch(() => {});
  announceChange();

  return result;
}

// sourceOf は、保存の途中の記録から、続きを保存する録画を作る。
function sourceOf(id: string, pending: Pending): SaveSource {
  return {
    ...pending.meta,
    id,
    streamUrl: pending.streamUrl,
    jikkyoCommentsUrl: pending.jikkyoCommentsUrl,
    files: pending.files,
  };
}

// totalOf は、保存の途中の記録から、映像の大きさを見積もる。
function totalOf(pending: Pending): number | null {
  const total = pending.total ?? expectedSize(null, pending.files);

  return total > 0 ? total : null;
}

// saveRecording は、録画を端末に保存し、結果を返す。保存している間の進み具合は、useOfflineRecordings で読む。
// Background Fetch の使えるブラウザでは、ブラウザに受け取らせ、タブを閉じても保存を続ける (#2837)。受け取った映像は、
// Service Worker が端末に書く。使えないブラウザでは、このタブが受け取って書き、タブを閉じたら、次に開いたときに続きから保存する。
export async function saveRecording(source: SaveSource): Promise<SaveResult> {
  const id = source.id;
  if (controllers.has(id)) {
    return { kind: 'running' };
  }
  // 保存の仕方を決めるまでの間に、もう一度押されても重ねて始めないよう、先に中止の口を置く。
  const controller = new AbortController();
  controllers.set(id, controller);
  openChanges();
  setState(id, { kind: 'saving', received: 0, total: null, mode: 'direct' });
  const registration = await serviceWorkerRegistration().catch(() => null);
  if (registration !== null) {
    return saveInBackground(source, registration, controller);
  }

  return saveWithLock(id, (signal) => writeDirect(source, signal, false), { controller });
}

// requestPersistence は、ブラウザに消されないよう、保存の永続化を求める。答えは待たない。Firefox は、利用者に尋ね、
// 答えるまで返さないので、待つと保存が始まらない (#2837)。拒否されても保存はできるので、答えは一覧に出すだけにする。
function requestPersistence() {
  void navigator.storage
    .persist?.()
    .then((persisted) => publish({ persisted }))
    .catch(() => {});
}

// isSaving は、このタブが録画 id を保存しているか (進み具合を出しているか) を返す。
export function isSaving(id: string): boolean {
  return controllers.has(id);
}

// removeAllOfflineRecordings は、端末に保存した録画を、保存している途中のものも含めてすべて消す (ログアウトとアカウントの削除)。
// このタブとほかのタブの保存と、ブラウザが受け取っている保存は止める。Service Worker が書いている保存は、取りやめさせる。
export async function removeAllOfflineRecordings(): Promise<void> {
  abortSaves();
  openChanges()?.postMessage(discardedMessage);
  const registration = await serviceWorkerRegistration().catch(() => null);
  if (registration !== null) {
    const ids = await registration.backgroundFetch.getIds().catch(() => []);
    await Promise.allSettled(
      ids
        .filter((id) => recordingIdOf(id) !== null)
        .map(async (id) => (await registration.backgroundFetch.get(id))?.abort()),
    );
  }
  const root = await rootDirectory();
  const names: string[] = [];
  for await (const [name] of root.entries()) {
    names.push(name);
  }
  await Promise.allSettled(names.map((name) => discardSave(root, name, null)));
  await refreshOfflineRecordings().catch(() => {});
  announceChange();
}

// discardWaitMs は、保存を取りやめるときに、書いている側がロックを放すのを待つ時間の上限 (ミリ秒)。Service Worker は、
// 取りやめたことに 0.5 秒ほどで気づいて止まり、ほかのタブの保存も、通知を受け取ってすぐに止まる (removeAllOfflineRecordings)。
// どちらも応答しないときに、ログアウトを止めたままにしないための上限である。
const discardWaitMs = 5_000;

// discardSave は、録画 id の保存 saveId を取りやめ、端末に置いたものを消す。saveId が null なら、どの保存のものも消す。
// undefined は、保存ごとの ID を付けていなかったバージョンが始めた保存。
// 書いている途中のディレクトリは消せないので、先に pending.json を消す。書いている側は、pending.json がなければ、保存し終えたことに
// せずにディレクトリを消す (discarded)。書いている側が先に保存し終えていれば、ロックを取った後にディレクトリごと消す。
async function discardSave(
  root: FileSystemDirectoryHandle,
  id: string,
  saveId: string | undefined | null,
) {
  // targeted は、置いてあるものが、取りやめる保存のものかを返す。待つ間に、ほかのタブが保存し直していることがあるので、消すたびに確認する。
  const targeted = async () => {
    if (saveId === null) {
      return true;
    }
    const directory = await root.getDirectoryHandle(id).catch(() => null);
    if (directory === null) {
      return false;
    }
    // Service Worker は、meta.json を書いてから pending.json を消すので、この順に読めば見落とさない。
    const record = (await readPending(directory))?.meta ?? (await readMeta(directory));

    return record !== null && record.saveId === saveId;
  };
  const remove = async () => {
    if (await targeted()) {
      await removeDirectory(root, id);
    }
  };
  if (!(await targeted())) {
    return;
  }
  await root
    .getDirectoryHandle(id)
    .then((directory) => directory.removeEntry(pendingName))
    .catch(() => {
      // 保存し終えた録画には、pending.json がない。
    });
  if (navigator.locks !== undefined) {
    try {
      await navigator.locks.request(
        lockName(id),
        { signal: AbortSignal.timeout(discardWaitMs) },
        remove,
      );

      return;
    } catch {
      // ロックを取れないときも、消せるなら消す。
    }
  }
  await remove();
}

// saveWithLock は、録画 id のロックを持って write を流す。ほかのタブが同じ録画を保存している間は、重ねて保存しない。
async function saveWithLock(
  id: string,
  write: (controller: AbortController) => Promise<SaveResult>,
  { controller: given }: { controller?: AbortController } = {},
): Promise<SaveResult> {
  // controller を渡されたら、呼ぶ側が既に置いている (saveRecording)。
  if (given === undefined && controllers.has(id)) {
    return { kind: 'running' };
  }
  const controller = given ?? new AbortController();
  controllers.set(id, controller);
  setState(id, { kind: 'saving', received: 0, total: null, mode: 'direct' });
  let result: SaveResult;
  if (navigator.locks === undefined) {
    result = await write(controller);
  } else {
    result = await navigator.locks.request(
      lockName(id),
      { ifAvailable: true },
      async (lock): Promise<SaveResult> => {
        if (lock === null) {
          controllers.delete(id);
          setState(id, null);

          return { kind: 'error', reason: 'busy' };
        }

        return write(controller);
      },
    );
  }
  await refreshOfflineRecordings().catch(() => {});
  announceChange();

  return result;
}

// pendingOf は、録画 source を保存している途中の記録を作る。
function pendingOf(source: SaveSource, mode: PendingMode, total: number | null): Pending {
  return {
    version: 1,
    mode,
    meta: {
      version: 1,
      id: source.id,
      name: source.name,
      serviceName: source.serviceName,
      startAt: source.startAt,
      endAt: source.endAt,
      recordedFrom: source.recordedFrom,
      recordedUntil: source.recordedUntil,
      gaps: [...source.gaps],
      timeZone: timeZone(),
      saveId: crypto.randomUUID(),
    },
    streamUrl: source.streamUrl,
    jikkyoCommentsUrl: source.jikkyoCommentsUrl,
    total,
    files: [...source.files],
    startedAt: new Date().toISOString(),
  };
}

// cacheFonts は、字幕を描くフォントを読む。Service Worker は、読んだフォントをキャッシュに残すので (src/sw.ts)、
// オフラインでも字幕を描ける。JIS X 0213 で足された漢字のファイル (#1520) は、ふだんはその字が出たときに読むが、
// オフラインでは取りに行けないので、両方とも読む。読めなくても、映像の保存は続ける。読む間に中止されたら、待たずに抜ける。
async function cacheFonts(signal: AbortSignal) {
  await Promise.all(
    [broadcastFontUrl, broadcastExtendedFontUrl].map((url) =>
      fetch(url, { signal })
        .then((response) => response.blob())
        .catch(() => {}),
    ),
  );
}

// saveInBackground は、Background Fetch で、ブラウザに録画を受け取らせる (#2837)。受け取り終えたら、Service Worker が端末に書き、
// 結果を通知する。受け取っている間は、ブラウザが受け取ったものと、端末に書いたものの 2 つ分の容量を使うので、2 倍の空きを確認する。
async function saveInBackground(
  source: SaveSource,
  registration: ServiceWorkerRegistration,
  controller: AbortController,
): Promise<SaveResult> {
  const id = source.id;
  controllers.set(id, controller);
  setState(id, { kind: 'saving', received: 0, total: null, mode: 'background' });
  const total = expectedSize(null, source.files);
  const fail = (error: unknown): SaveResult => {
    controllers.delete(id);
    setState(id, null);
    if (controller.signal.aborted) {
      return { kind: 'canceled' };
    }

    return {
      kind: 'error',
      reason:
        error instanceof DOMException && error.name === 'QuotaExceededError' ? 'quota' : 'failed',
    };
  };
  const busy = (): SaveResult => {
    controllers.delete(id);
    setState(id, null);

    return { kind: 'error', reason: 'busy' };
  };
  // 受け取りを頼むまでは、録画のロックを持つ。保存の途中の記録 (pending.json) を書いてから頼むまでの間に、
  // ほかのタブが書きかけの残りとして消したり、同じ録画を重ねて保存したりしないようにする。
  const start = async (): Promise<Receiving | SaveResult> => {
    let root: FileSystemDirectoryHandle | null = null;
    try {
      const recordings = await rootDirectory();
      // ほかのタブが受け取りを始めていれば、重ねて始めず、その進み具合を追う。受け取り終えて、Service Worker が
      // 書き始めるところなら、保存しない。書き終えていれば、それを使う。どれも、ほかのタブが始めた保存を消さないためである。
      const saved = await openOfflineRecording(id);
      if (saved !== null) {
        controllers.delete(id);
        setState(id, null);

        return { kind: 'saved', size: saved.meta.size };
      }
      const previous = await recordings.getDirectoryHandle(id).catch(() => null);
      const leftover = previous === null ? null : await classifyLeftover(previous, id);
      if (leftover?.kind === 'wait') {
        return leftover;
      }
      if (leftover?.kind === 'settled' && !workerOverdue(id, leftover.pending)) {
        return busy();
      }
      if (!hasRoom(await navigator.storage.estimate(), total * 2)) {
        throw new DOMException('not enough storage', 'QuotaExceededError');
      }
      requestPersistence();
      // 途中の記録を書いてから受け取りを頼むまでの間にタブを閉じると、その記録は、Service Worker が書き始めるのを待っているものと
      // 見分けられず、しばらく保存し直せない。時間のかかるフォントは、途中の記録を書く前に読む。
      await cacheFonts(controller.signal);
      controller.signal.throwIfAborted();
      root = recordings;
      await removeDirectory(root, id);
      const directory = await root.getDirectoryHandle(id, { create: true });
      const pending = pendingOf(source, 'background', null);
      pending.streamUrl += `#${pending.meta.saveId}`;
      await writeText(directory, pendingName, JSON.stringify(pending));
      // 途中の記録のない受け取りが残っていると、同じ ID では頼めない。受け取り終えても書けないので、止める。
      await (await backgroundFetchOf(id))?.abort();
      const requests = [
        pending.streamUrl,
        ...(source.jikkyoCommentsUrl === null ? [] : [source.jikkyoCommentsUrl]),
      ].map((url) => new Request(url, { credentials: 'same-origin', cache: 'no-store' }));
      // 大きさは渡さない (0 は分からないことを表す)。渡した大きさを超えると、ブラウザが受け取りを止めるが、
      // 実況の過去ログの大きさは前もって分からないからである。
      const fetched = await registration.backgroundFetch.fetch(backgroundFetchId(id), requests, {
        title: toHalfWidth(source.name),
        icons: [
          {
            src: `${import.meta.env.BASE_URL}icons/icon-192.png`,
            sizes: '192x192',
            type: 'image/png',
          },
        ],
        downloadTotal: 0,
      });
      // 頼んでいる間に中止されたら、受け取りを止め、書きかけのディレクトリを消す。
      if (controller.signal.aborted) {
        await fetched.abort().catch(() => false);
        throw new DOMException('aborted', 'AbortError');
      }

      return { kind: 'wait', pending, fetch: fetched };
    } catch (error) {
      if (root !== null) {
        await removeDirectory(root, id).catch(() => {});
      }

      return fail(error);
    }
  };
  const started =
    navigator.locks === undefined
      ? await start()
      : await navigator.locks.request(lockName(id), { ifAvailable: true }, (lock) =>
          lock === null ? busy() : start(),
        );
  if (started.kind !== 'wait') {
    if (started.kind === 'saved') {
      await refreshOfflineRecordings().catch(() => {});
    }

    return started;
  }

  return trackBackgroundFetch(id, started, controller);
}

// workerWriting は、Service Worker が録画 id を書いているか (録画のロックを誰かが持っているか) を返す。
// Web Locks のないブラウザでは分からないので、書いていないとみなす。
async function workerWriting(id: string): Promise<boolean> {
  if (navigator.locks === undefined) {
    return false;
  }
  const { held } = await navigator.locks.query();

  return held?.some((lock) => lock.name === lockName(id)) ?? false;
}

// fallbackPollMs は、ブラウザが受け取り終えた後、Service Worker からの通知を受け取れなかったときに、書き終えたかを確認する間隔 (ミリ秒)。
const fallbackPollMs = 2_000;

// trackBackgroundFetch は、ブラウザが録画 id を受け取る進み具合を追い、Service Worker が書き終えたか失敗したと通知したら、結果を返す。
// 通知を受け取れなかったときに備え、受け取り終えた後は、録画のロックが空いたか (Service Worker が書いていないか) を確認し、
// meta.json の有無で結果を決める。どちらもなく pending.json が残っていれば、書き始めるのを待つ (workerOverdue)。
// 同じ録画を保存し直していることがあるので、追っている保存 (saveId) のものだけを見て、それだけを消す。
function trackBackgroundFetch(
  id: string,
  { pending, fetch: fetched }: Receiving,
  controller = new AbortController(),
): Promise<SaveResult> {
  const { saveId } = pending.meta;
  const total = totalOf(pending);
  controllers.set(id, controller);
  setState(id, { kind: 'saving', received: fetched.downloaded, total, mode: 'background' });

  return new Promise<SaveResult>((resolve) => {
    let reported = 0;
    let poll: ReturnType<typeof setInterval> | null = null;
    const channel = new BroadcastChannel(saveChannelName);
    let finished = false;
    const finish = (result: SaveResult) => {
      if (finished) {
        return;
      }
      finished = true;
      channel.close();
      fetched.removeEventListener('progress', onProgress);
      if (poll !== null) {
        clearInterval(poll);
      }
      controllers.delete(id);
      setState(id, null);
      announceChange();
      void refreshOfflineRecordings().catch(() => {});
      resolve(result);
    };
    const discard = async () => {
      await rootDirectory()
        .then((root) => discardSave(root, id, saveId))
        .catch(() => {});
      finish({ kind: 'canceled' });
    };
    const onAbort = async () => {
      // 受け取っている途中なら、Service Worker が消して通知する。受け取り終えていれば、止められないので、保存を取りやめる。
      if (!(await fetched.abort().catch(() => false))) {
        await discard();
      }
    };
    const check = async () => {
      const receiving = (await backgroundFetchOf(id).catch(() => fetched)) !== null;
      // ロックは、meta.json より先に確認する。後に確認すると、その間に書き終えたものを失敗と取り違える。
      const writing = await workerWriting(id);
      // pending.json も、meta.json より先に読む。Service Worker は、meta.json を書いてから pending.json を消すので、
      // pending.json がなくなった後に meta.json を読めば、書き終えたものを見落とさない。
      const current = await rootDirectory()
        .then((root) => root.getDirectoryHandle(id))
        .then(readPending)
        .catch(() => null);
      const replaced = current !== null && current.meta.saveId !== saveId;
      // ほかのタブが保存し直していれば、受け取っているのも書いているのも、新しい保存なので、待たない。
      if ((receiving || writing) && !replaced) {
        return;
      }
      const saved = await openOfflineRecording(id).catch(() => null);
      if (saved === null && current !== null && !replaced && !workerOverdue(id, current)) {
        return;
      }
      if (controller.signal.aborted) {
        await discard();

        return;
      }
      finish(
        saved !== null
          ? { kind: 'saved', size: saved.meta.size }
          : { kind: 'error', reason: 'failed' },
      );
    };
    const onProgress = () => {
      if (fetched.result !== '' && poll === null) {
        poll = setInterval(() => void check(), fallbackPollMs);
      }
      const now = Date.now();
      if (now - reported >= progressIntervalMs) {
        reported = now;
        setState(id, { kind: 'saving', received: fetched.downloaded, total, mode: 'background' });
      }
    };
    fetched.addEventListener('progress', onProgress);
    onProgress();
    channel.onmessage = (event: MessageEvent<SaveMessage>) => {
      if (event.data.id !== id) {
        return;
      }
      // 中止した後に保存し終えたものは、これから消すので、保存できたことにしない。
      if (controller.signal.aborted && event.data.kind !== 'canceled') {
        return;
      }
      switch (event.data.kind) {
        case 'saved':
          finish({ kind: 'saved', size: event.data.size });

          return;
        case 'canceled':
          finish({ kind: 'canceled' });

          return;
        default:
          finish({ kind: 'error', reason: 'failed' });
      }
    };
    // 追い始めるまでの間に中止されていれば、abort イベントはもう届かないので、ここで止める。
    if (controller.signal.aborted) {
      void onAbort();
    } else {
      controller.signal.addEventListener('abort', () => void onAbort(), { once: true });
    }
  });
}

// flushBytes は、続きから保存できるよう、書いた分を端末に残す間隔 (バイト、付録 A)。createWritable は、閉じるまで書いた分を
// 元のファイルに反映しないので、この大きさごとに閉じて開き直す。
const flushBytes = 64 * 1024 * 1024;

// writeDirect は、このタブで録画を受け取って書く。保存し終えるか、止めるか、失敗するまで待ち、結果を返す。
// resume なら、前に書いたところから続きを読む (#2837)。続きは Range で読み、録画の長さが変わっていたら (録画ファイルを
// つなぎ直したなど)、最初から読み直す。回線が切れて失敗したときは、書いた分と保存の途中の記録を残し、次に開いたときに続きから保存する。
// サーバーの録画が消えていれば、続きは読めないので、残さずに消す。
async function writeDirect(
  source: SaveSource,
  controller: AbortController,
  resume: boolean,
): Promise<SaveResult> {
  let root: FileSystemDirectoryHandle | null = null;
  // keep は、失敗したときに、書いた分と保存の途中の記録を残すか。続きから保存するときは、オフラインに戻ったなどで読めなくても、
  // 前に書いた分を残す。
  let keep = resume;
  try {
    root = await rootDirectory();
    if (!resume) {
      // 始めるまでの間に、ほかのタブが保存し終えていれば、それを使う。
      const saved = await openOfflineRecording(source.id);
      if (saved !== null) {
        controllers.delete(source.id);
        setState(source.id, null);

        return { kind: 'saved', size: saved.meta.size };
      }
      // 前に保存したものが途中で残っていれば、消してから書き直す。
      await removeDirectory(root, source.id);
    }
    const directory = await root.getDirectoryHandle(source.id, { create: true });
    const previous = resume ? await readPending(directory) : null;
    const video = await directory.getFileHandle(videoName, { create: true });
    let offset = previous === null ? 0 : (await video.getFile()).size;
    // 映像を書き終えてから (実況の過去ログやフォントを読む間に) 止まったものは、映像を読み直さない。
    const complete = previous !== null && previous.total !== null && offset === previous.total;
    // written は、前に書いた映像の大きさ。
    const written = offset;
    let received = offset;
    if (!complete) {
      // 録画を終えた録画は、引き継ぎで重なった区間を切り詰めた 1 本のファイルとして返る (設計書 7.6)。
      // ブラウザの HTTP のキャッシュにも残すと、端末の容量を二重に使うので、キャッシュさせない。
      const request = (from: number) =>
        fetch(source.streamUrl, {
          cache: 'no-store',
          credentials: 'same-origin',
          signal: controller.signal,
          ...(from > 0 ? { headers: { Range: `bytes=${from}-` } } : {}),
        });
      let response = await request(offset);
      if (
        offset > 0 &&
        (response.status === 200 ||
          response.status === 416 ||
          (response.status === 206 &&
            (previous?.total === null ||
              contentRangeTotal(response.headers.get('Content-Range')) !== previous?.total)))
      ) {
        // 続きを読めないか、録画が変わったので、最初から読み直す。ほかのエラー (サーバーの再起動など) では、書いた分を残し、
        // 後で続きを読む。
        await response.body?.cancel();
        offset = 0;
        response = await request(0);
      }
      if (response.status === 404) {
        // サーバーの録画を消したので、後で開いても続きは読めない。書いた分も消す。
        keep = false;
      }
      if (!response.ok || response.body === null) {
        throw new Error(`unexpected status ${response.status}`);
      }
      const length =
        offset > 0
          ? contentRangeTotal(response.headers.get('Content-Range'))
          : Number(response.headers.get('Content-Length') ?? Number.NaN);
      const full = Number.isFinite(length) && (length ?? 0) > 0 ? length : null;
      const total = full ?? expectedSize(null, source.files);
      // 書き始める前に、端末の空きを確認し、ブラウザに消されないよう、保存の永続化を求める。
      // 永続化を拒否されても保存はできるので、拒否されたことは一覧に出すだけにする。
      // 最初から読み直すときは、前に書いた映像を消すので、その分も空きに数える。
      if (!hasRoom(await navigator.storage.estimate(), total - written)) {
        await response.body.cancel();
        throw new DOMException('not enough storage', 'QuotaExceededError');
      }
      requestPersistence();
      if (offset === 0) {
        // 前に書いた映像を消してから、途中の記録に新しい長さを書く。残したままタブを閉じると、次に開いたときに、
        // 長さが合うので、前の映像の後に新しい録画の続きを足してしまう。
        await (await video.createWritable()).close();
      }
      await writeText(
        directory,
        pendingName,
        // 途中の記録は、続きを受け取り始めるたびに書き直し、放っておいたとみなすまでの時間を数え直す。
        JSON.stringify(pendingOf(source, 'direct', full)),
      );
      setState(source.id, { kind: 'saving', received: offset, total, mode: 'direct' });

      let reported = 0;
      // 最初から読み直すときは、offset を 0 に戻している。
      received = offset;
      let writable = await video.createWritable({ keepExistingData: offset > 0 });
      await writable.seek(offset);
      let unflushed = 0;
      const reader = response.body.getReader();
      try {
        for (;;) {
          const { done, value } = await reader.read();
          if (done) {
            break;
          }
          await writable.write(value);
          received += value.byteLength;
          unflushed += value.byteLength;
          if (unflushed >= flushBytes) {
            // 書いた分を端末に残す。ここで止まっても、次に開いたときに続きから保存できる。
            await writable.close();
            writable = await video.createWritable({ keepExistingData: true });
            await writable.seek(received);
            unflushed = 0;
          }
          const now = Date.now();
          if (now - reported >= progressIntervalMs) {
            reported = now;
            setState(source.id, { kind: 'saving', received, total, mode: 'direct' });
          }
        }
        await writable.close();
      } catch (error) {
        // ほかのタブがすべて消していれば、続きから保存する途中の記録がないので、中止したものとして消す。
        if (await discarded(directory)) {
          controller.abort();
        }
        // 回線が切れたなど、止めたのでなければ、書いた分を残して続きから保存できるようにする。
        if (!controller.signal.aborted) {
          await writable.close().catch(() => {});
          keep = true;
        } else {
          await writable.abort().catch(() => {});
        }
        // 書けずに抜けたとき (端末の空きが尽きたなど) も、配信を読み続けないよう止める。
        await reader.cancel().catch(() => {});
        throw error;
      }
    }

    // 実況の過去ログは、取れなくても映像は見られるので、保存は続ける。
    let jikkyo = false;
    if (source.jikkyoCommentsUrl !== null) {
      try {
        const comments = await fetch(source.jikkyoCommentsUrl, {
          credentials: 'same-origin',
          signal: controller.signal,
        });
        if (comments.ok) {
          await writeText(directory, jikkyoName, await comments.text());
          jikkyo = true;
        }
      } catch (error) {
        if (controller.signal.aborted) {
          throw error;
        }
      }
    }
    // 保存し終えたと通知してすぐにタブを閉じても残るよう、読み終えるまで待つ。
    await cacheFonts(controller.signal);
    // フォントの読み込みは失敗しても続けるので、中止されたかをここで確認し、中止されていたら meta.json を書かずに消す。
    controller.signal.throwIfAborted();

    // ほかのタブがすべて消したとき (ログアウトなど) は、途中の記録がなくなっているので、中止したものとして消す。
    const pending = await readPending(directory);
    if (pending === null) {
      controller.abort();
      throw controller.signal.reason;
    }
    await writeText(
      directory,
      metaName,
      JSON.stringify(finishedMeta(pending, received, jikkyo, new Date())),
    );
    await directory.removeEntry(pendingName).catch((error: unknown) => {
      // meta.json を書く間に、ほかのタブがすべて消した。
      if (error instanceof DOMException && error.name === 'NotFoundError') {
        controller.abort();
      }
    });
    // meta.json を書く間に中止されたときも、中止を優先して消す。
    controller.signal.throwIfAborted();
    controllers.delete(source.id);
    setState(source.id, null);

    return { kind: 'saved', size: received };
  } catch (error) {
    controllers.delete(source.id);
    const quota = error instanceof DOMException && error.name === 'QuotaExceededError';
    // 書きかけのファイルは、続きから保存できるもののほかは、残しても再生できないので消す。止めたときと、
    // 端末の空きが足りないときも消す。
    if (root !== null && (!keep || quota || controller.signal.aborted)) {
      await removeDirectory(root, source.id).catch(() => {});
    }
    setState(source.id, null);
    if (controller.signal.aborted) {
      return { kind: 'canceled' };
    }

    return { kind: 'error', reason: quota ? 'quota' : keep ? 'interrupted' : 'failed' };
  }
}

// cancelSave は、保存を止める。書きかけのファイルは消す。ブラウザが受け取っている保存は、受け取りを止め、Service Worker が消す。
// Service Worker が書いている保存は、取りやめさせてから消す。
export function cancelSave(id: string): void {
  controllers.get(id)?.abort();
}

// removeOfflineRecording は、端末に保存した録画を消す。サーバーの録画は消さない。
// 一覧が古く、ほかのタブが同じ録画を保存し直している途中なら、消さずに一覧を読み直す。
export async function removeOfflineRecording(id: string): Promise<void> {
  const root = await rootDirectory();
  const remove = async () => {
    const meta = await root
      .getDirectoryHandle(id)
      .then(readMeta)
      .catch(() => null);
    if (meta !== null) {
      await removeDirectory(root, id);
    }
  };
  if (navigator.locks === undefined) {
    await remove();
  } else {
    await navigator.locks.request(lockName(id), { ifAvailable: true }, (lock) =>
      lock === null ? undefined : remove(),
    );
  }
  await refreshOfflineRecordings();
  announceChange();
}

// OfflineFiles は、保存した録画を再生するためのファイル。
export type OfflineFiles = { meta: OfflineMeta; video: File; jikkyo: File | null };

// openOfflineRecording は、保存した録画のファイルを開く。保存していなければ null を返す。
// OPFS の File は、内容をメモリに読まずに、ディスクから読む。
export async function openOfflineRecording(id: string): Promise<OfflineFiles | null> {
  const root = await rootDirectory();
  let directory: FileSystemDirectoryHandle;
  try {
    directory = await root.getDirectoryHandle(id);
  } catch {
    return null;
  }
  try {
    const meta = parseMeta(await readText(directory, metaName));
    if (meta === null) {
      return null;
    }
    const video = await (await directory.getFileHandle(videoName)).getFile();
    let jikkyo: File | null = null;
    if (meta.jikkyo) {
      jikkyo = await (await directory.getFileHandle(jikkyoName)).getFile();
    }

    return { meta, video, jikkyo };
  } catch {
    return null;
  }
}

// changes は、保存した録画が変わったことを、同じオリジンのほかのタブに通知する BroadcastChannel。初めて読まれたときか、
// 保存し始めたときに作る。
let changes: BroadcastChannel | null = null;

// discardedMessage は、すべて消すので、保存している途中のものも止めるよう、ほかのタブに通知するメッセージ。
const discardedMessage = 'discarded';

// openChanges は、changes を作って返す。ほかのタブで保存したり消したりしたら、一覧を読み直す。すべて消したら、このタブの保存も止める。
function openChanges(): BroadcastChannel | null {
  if (changes === null && typeof BroadcastChannel !== 'undefined') {
    changes = new BroadcastChannel(changesChannelName);
    changes.onmessage = (event: MessageEvent<unknown>) => {
      if (event.data === discardedMessage) {
        abortSaves();
      }
      void refreshOfflineRecordings().catch(() => {});
    };
  }

  return changes;
}

// abortSaves は、このタブの保存をすべて止める。
function abortSaves() {
  for (const controller of controllers.values()) {
    controller.abort();
  }
}

// announceChange は、保存した録画が変わったことを、ほかのタブに通知する。
function announceChange() {
  changes?.postMessage('changed');
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  // 初めて読まれたときに、一覧を読み込み、ほかのタブで保存したり消したりしたら読み直す。
  if (snapshot.saved === null && listeners.size === 1) {
    void refreshOfflineRecordings().catch(() => publish({ saved: [] }));
    openChanges();
  }

  return () => listeners.delete(listener);
}

// savedOfflineRecordings は、今わかっている保存した録画を返す。refreshOfflineRecordings の後に読むと、最新になる。
export function savedOfflineRecordings(): readonly OfflineMeta[] {
  return snapshot.saved ?? [];
}

// OfflineCounts は、端末に置いた録画の件数。saved は保存し終えたもの、saving は保存している途中のもの。
export type OfflineCounts = { saved: number; saving: number };

// countOfflineRecordings は、端末に置いた録画を、一覧を読み直してから数える。saving には、このタブが保存しているもののほかに、
// ほかのタブとブラウザ (Background Fetch) が保存しているものと、止まったが続きから保存できるもの (#2837) も入れる。
// 一覧を読み直すと書きかけの残りは消えるので、その後に meta.json のないディレクトリがあれば、保存している途中とみなす。
export async function countOfflineRecordings(): Promise<OfflineCounts> {
  // このタブが保存し始めたばかりのものは、まだディレクトリがない。
  const saving = new Set(controllers.keys());
  try {
    await refreshOfflineRecordings();
    for await (const [name, handle] of (await rootDirectory()).entries()) {
      if (handle.kind === 'directory') {
        saving.add(name);
      }
    }
  } catch {
    // 端末の保存先を読めなければ、保存した録画はない。
  }
  const saved = savedOfflineRecordings();
  for (const { id } of saved) {
    saving.delete(id);
  }

  return { saved: saved.length, saving: saving.size };
}

// useOfflineRecordings は、保存した録画の一覧と、保存している録画の進み具合を返す。
// 画面を移っても保存は続くので、状態はモジュールに持つ。タブを閉じると、このタブが受け取っている保存は止まり、次に開いたときに
// 続きから保存する。ブラウザが受け取っている保存 (Background Fetch) は、タブを閉じても続く (#2837)。
export function useOfflineRecordings(): Snapshot {
  return useSyncExternalStore(subscribe, () => snapshot);
}
