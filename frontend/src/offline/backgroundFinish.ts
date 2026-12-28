// Background Fetch で受け取った録画を、端末 (OPFS) に書く (#2837、設計書 7.8)。Service Worker (src/sw.ts) が、受け取り終えたときと、
// 受け取りに失敗したときに呼ぶ。実況の過去ログを受け取れなかったときも、ブラウザは受け取り全体を失敗とするので、映像を受け取れていれば、
// 映像だけを保存する。

import {
  changesChannelName,
  discarded,
  finishedMeta,
  jikkyoName,
  lockName,
  metaName,
  parsePending,
  pendingName,
  recordingIdOf,
  rootName,
  saveChannelName,
  type SaveMessage,
  videoName,
} from './pending';

// FetchedRecord は、ブラウザが受け取ったものの 1 つ。url は、要求した URL を、Service Worker の場所から解決したもの。
export type FetchedRecord = { url: string; response: Promise<Response> };

// discardPollMs は、映像を書いている間に、保存を取りやめたかを確認する間隔 (ミリ秒)。
const discardPollMs = 500;

// writeVideo は、映像を最後まで書く。途中で保存を取りやめたら、書くのを止めて例外を投げる。
async function writeVideo(
  directory: FileSystemDirectoryHandle,
  body: ReadableStream<Uint8Array>,
  file: FileSystemFileHandle,
) {
  const controller = new AbortController();
  const watch = setInterval(() => {
    void discarded(directory).then((gone) => {
      if (gone) {
        controller.abort();
      }
    });
  }, discardPollMs);
  try {
    await body.pipeTo(await file.createWritable(), { signal: controller.signal });
  } finally {
    clearInterval(watch);
  }
}

// finishBackgroundSave は、録画 id のディレクトリに、受け取った映像と実況の過去ログを書き、保存し終えた情報 (meta.json) を書く。
// 映像を書けなければ、ディレクトリを消し、失敗を返す。保存を取りやめていたら (discarded)、ディレクトリを消し、中止を返す。
// base は、保存の途中の記録の URL を解決する基準 (Service Worker の場所)。
export async function finishBackgroundSave(
  root: FileSystemDirectoryHandle,
  id: string,
  records: readonly FetchedRecord[],
  base: string,
  now: Date,
): Promise<SaveMessage> {
  let directory: FileSystemDirectoryHandle | null = null;
  try {
    directory = await root.getDirectoryHandle(id);
    const pending = parsePending(
      await (await (await directory.getFileHandle(pendingName)).getFile()).text(),
    );
    if (pending === null) {
      throw new Error('the pending save is broken');
    }
    const find = (url: string | null) => {
      if (url === null) {
        return undefined;
      }
      const resolved = new URL(url, base).href;

      return records.find((record) => record.url === resolved)?.response;
    };
    const video = await find(pending.streamUrl);
    if (video === undefined || !video.ok || video.body === null) {
      throw new Error('the recording could not be fetched');
    }
    const file = await directory.getFileHandle(videoName, { create: true });
    await writeVideo(directory, video.body, file);
    const size = (await file.getFile()).size;
    // 実況の過去ログは、取れなくても映像は見られるので、書けなくても保存は続ける。
    let jikkyo = false;
    const comments = await find(pending.jikkyoCommentsUrl)?.catch(() => undefined);
    if (comments?.ok === true) {
      try {
        const handle = await directory.getFileHandle(jikkyoName, { create: true });
        const writable = await handle.createWritable();
        await writable.write(await comments.text());
        await writable.close();
        jikkyo = true;
      } catch {
        await directory.removeEntry(jikkyoName).catch(() => {});
      }
    }
    if (await discarded(directory)) {
      throw new Error('the save was discarded');
    }
    const meta = await directory.getFileHandle(metaName, { create: true });
    const writable = await meta.createWritable();
    await writable.write(JSON.stringify(finishedMeta(pending, size, jikkyo, now)));
    await writable.close();
    // meta.json を書く間に取りやめていれば、ここで pending.json がなくて例外になり、書いたものを消す。
    await directory.removeEntry(pendingName);

    return { kind: 'saved', id, size };
  } catch {
    const canceled = directory !== null && (await discarded(directory));
    await dropBackgroundSave(root, id);

    return { kind: canceled ? 'canceled' : 'failed', id };
  }
}

// dropBackgroundSave は、録画 id のディレクトリを消す。なければ何もしない。
async function dropBackgroundSave(root: FileSystemDirectoryHandle, id: string) {
  await root.removeEntry(id, { recursive: true }).catch(() => {});
}

// postSaveMessage は、保存の結果を、開いているページに通知する。
// 保存した録画の一覧が変わったことも、保存を追っていないタブに通知し、一覧を読み直させる。
function postSaveMessage(message: SaveMessage) {
  const channel = new BroadcastChannel(saveChannelName);
  channel.postMessage(message);
  channel.close();
  const changes = new BroadcastChannel(changesChannelName);
  changes.postMessage('changed');
  changes.close();
}

// settleBackgroundFetch は、ブラウザが受け取りを終えたか、失敗したか、中止した (event) ときに、端末に書くか消し、結果をページに通知する。
// 書いている間に、ページが書きかけの残りとして消さないよう、録画のロックを持つ。保存の受け取りでなければ null を返す。
// 途中の記録が、受け取ったものと違う保存のものなら、同じ録画を保存し直した後に遅れて届いたので、何もせずに null を返す。
export async function settleBackgroundFetch(
  event: Pick<BackgroundFetchEvent, 'type' | 'registration'>,
  base: string,
): Promise<SaveMessage | null> {
  const id = recordingIdOf(event.registration.id);
  if (id === null) {
    return null;
  }

  return navigator.locks.request(lockName(id), async (): Promise<SaveMessage | null> => {
    const root = await (
      await navigator.storage.getDirectory()
    ).getDirectoryHandle(rootName, { create: true });
    const records = await event.registration.matchAll();
    const pending = await root
      .getDirectoryHandle(id)
      .then((directory) => directory.getFileHandle(pendingName))
      .then((handle) => handle.getFile())
      .then((file) => file.text())
      .then(parsePending)
      .catch(() => null);
    let message: SaveMessage = { kind: 'canceled', id };
    // 途中の記録がなければ、書き始める前に取りやめている。
    if (pending !== null) {
      const streamUrl = new URL(pending.streamUrl, base).href;
      if (!records.some(({ request }) => request.url === streamUrl)) {
        return null;
      }
      if (event.type === 'backgroundfetchabort') {
        await dropBackgroundSave(root, id);
      } else {
        const fetched = records.map((record) => ({
          url: record.request.url,
          response: record.responseReady,
        }));
        message = await finishBackgroundSave(root, id, fetched, base, new Date());
      }
    }
    postSaveMessage(message);

    return message;
  });
}
