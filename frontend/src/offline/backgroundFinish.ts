// Background Fetch で受け取った録画を、端末 (OPFS) に書く (#2837、設計書 7.8)。Service Worker (src/sw.ts) が、受け取り終えたときと、
// 受け取りに失敗したときに呼ぶ。実況の過去ログを受け取れなかったときも、ブラウザは受け取り全体を失敗とするので、映像を受け取れていれば、
// 映像だけを保存する。

import {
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

// finishBackgroundSave は、録画 id のディレクトリに、受け取った映像と実況の過去ログを書き、保存し終えた情報 (meta.json) を書く。
// 映像を書けなければ、ディレクトリを消し、失敗を返す。base は、保存の途中の記録の URL を解決する基準 (Service Worker の場所)。
export async function finishBackgroundSave(
  root: FileSystemDirectoryHandle,
  id: string,
  records: readonly FetchedRecord[],
  base: string,
  now: Date,
): Promise<SaveMessage> {
  try {
    const directory = await root.getDirectoryHandle(id);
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
    await video.body.pipeTo(await file.createWritable());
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
    const meta = await directory.getFileHandle(metaName, { create: true });
    const writable = await meta.createWritable();
    await writable.write(JSON.stringify(finishedMeta(pending, size, jikkyo, now)));
    await writable.close();
    await directory.removeEntry(pendingName);

    return { kind: 'saved', id, size };
  } catch {
    await dropBackgroundSave(root, id);

    return { kind: 'failed', id };
  }
}

// dropBackgroundSave は、録画 id のディレクトリを消す。なければ何もしない。
export async function dropBackgroundSave(root: FileSystemDirectoryHandle, id: string) {
  await root.removeEntry(id, { recursive: true }).catch(() => {});
}
