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
  } catch (error) {
    // 書き始める前に取りやめていれば、ディレクトリごとなくなっている。
    const canceled =
      directory === null
        ? error instanceof DOMException && error.name === 'NotFoundError'
        : await discarded(directory);
    await dropBackgroundSave(root, id);

    return { kind: canceled ? 'canceled' : 'failed', id };
  }
}

// finished は、録画 id を保存し終えているか (meta.json があり、pending.json がないか) を返す。
async function finished(root: FileSystemDirectoryHandle, id: string): Promise<boolean> {
  try {
    const directory = await root.getDirectoryHandle(id);
    await directory.getFileHandle(metaName);

    return await discarded(directory);
  } catch {
    return false;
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
// 遅れて届いたときに、同じ録画のディレクトリが、もう後の保存のものになっていれば、何もせず、通知もせずに null を返す。
export async function settleBackgroundFetch(
  event: Pick<BackgroundFetchEvent, 'type' | 'registration'>,
  registrations: BackgroundFetchManager,
  base: string,
): Promise<SaveMessage | null> {
  const id = recordingIdOf(event.registration.id);
  if (id === null) {
    return null;
  }

  return navigator.locks.request(lockName(id), async (): Promise<SaveMessage | null> => {
    // 終わった受け取りの登録は、イベントが届く前に消えている。残っているのは、保存し直した受け取りの登録である。
    // ページは、受け取りを頼み終えるまでロックを持つので、ロックを取ってから確認すれば見落とさない。
    if ((await registrations.get(event.registration.id)) !== undefined) {
      return null;
    }
    const root = await (
      await navigator.storage.getDirectory()
    ).getDirectoryHandle(rootName, { create: true });
    if (await finished(root, id)) {
      return null;
    }
    let message: SaveMessage;
    if (event.type === 'backgroundfetchabort') {
      await dropBackgroundSave(root, id);
      message = { kind: 'canceled', id };
    } else {
      const records = (await event.registration.matchAll()).map((record) => ({
        url: record.request.url,
        response: record.responseReady,
      }));
      message = await finishBackgroundSave(root, id, records, base, new Date());
    }
    postSaveMessage(message);

    return message;
  });
}
