// Background Fetch で受け取った録画を、端末 (OPFS) に書く (#2837、設計書 7.8)。Service Worker (src/sw.ts) が、受け取り終えたときと、
// 受け取りに失敗したときに呼ぶ。実況の過去ログを受け取れなかったときも、ブラウザは受け取り全体を失敗とするので、映像を受け取れていれば、
// 映像だけを保存する。

import {
  discarded,
  finishedMeta,
  jikkyoName,
  metaName,
  parsePending,
  pendingName,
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
// 映像を書けなければ、ディレクトリを消し、失敗を返す。書いている途中で保存を取りやめたら (discarded)、ディレクトリを消し、中止を返す。
// base は、保存の途中の記録の URL を解決する基準 (Service Worker の場所)。
export async function finishBackgroundSave(
  root: FileSystemDirectoryHandle,
  id: string,
  records: readonly FetchedRecord[],
  base: string,
  now: Date,
): Promise<SaveMessage> {
  // writing は、途中の記録を読めて、書き始めたディレクトリ。
  let writing: FileSystemDirectoryHandle | null = null;
  try {
    const directory = await root.getDirectoryHandle(id);
    const pending = parsePending(
      await (await (await directory.getFileHandle(pendingName)).getFile()).text(),
    );
    writing = directory;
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
    const canceled = writing !== null && (await discarded(writing));
    await dropBackgroundSave(root, id);

    return { kind: canceled ? 'canceled' : 'failed', id };
  }
}

// dropBackgroundSave は、録画 id のディレクトリを消す。なければ何もしない。
export async function dropBackgroundSave(root: FileSystemDirectoryHandle, id: string) {
  await root.removeEntry(id, { recursive: true }).catch(() => {});
}
