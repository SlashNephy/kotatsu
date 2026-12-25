/// <reference lib="webworker" />
import { cleanupOutdatedCaches, matchPrecache, precacheAndRoute } from 'workbox-precaching';
import { NavigationRoute, registerRoute } from 'workbox-routing';

import { dropBackgroundSave, finishBackgroundSave } from './offline/backgroundFinish';
import {
  changesChannelName,
  lockName,
  recordingIdOf,
  rootName,
  saveChannelName,
  type SaveMessage,
} from './offline/pending';
import { CacheFirst, NetworkOnly } from 'workbox-strategies';

import { notificationPath } from './notifications/link';
import { openNotificationTarget } from './notifications/openTarget';

declare const self: ServiceWorkerGlobalScope;

// Service Worker は、アプリの外枠 (HTML、JS、CSS、アイコン、ブラウザの中で変換する経路とデコードする経路の WebAssembly) を
// キャッシュする (設計書 10.1)。
// 番組データと映像はキャッシュしない。API は Service Worker を通さずに、そのままサーバーに届く。
// 端末に保存した録画 (#480) は、画面が OPFS に書いて読む。Background Fetch で受け取ったものだけは、Service Worker が書く (#2837、下)。

// 画面の移動は、まずサーバーに取りに行く。index.html には、リクエストごとの CSP の nonce が入るからである。
// オフラインのときだけ、プリキャッシュした外枠を返す。
// Workbox は先に登録したルートを使うので、/ と /index.html をプリキャッシュから返さないよう、
// プリキャッシュのルートより先に登録する。
const appShell = 'index.html';
registerRoute(
  new NavigationRoute(
    async (options) => {
      try {
        return await new NetworkOnly().handle(options);
      } catch (error) {
        const cached = await matchPrecache(appShell);
        if (cached === undefined) {
          throw error;
        }

        return cached;
      }
    },
    // /internal の下 (OIDC と視聴記録のサービスから戻るリダイレクトなど) と /api の下 (署名付き URL のダウンロードなど) は、
    // 画面ではないので返さない (#1605)。
    { denylist: [/^\/internal\//, /^\/api\//] },
  ),
);

// 字幕を描くフォントは、基本の字 (1.6 MB ほど) と、JIS X 0213 で足された漢字 (1 MB ほど) の 2 つのファイルに分けてある (#1520)。
// 大きいのでプリキャッシュせず、一度読んだら残す。端末に保存した録画 (#480) をオフラインで再生するときも、字幕を描けるようにするためである。
// ファイル名はバージョンごとに変わるので、それぞれ最後に読んだ 1 つだけを残す。片方を読んだときに、もう片方は消さない。
const broadcastFontCache = 'kotatsu-broadcast-font';
const broadcastFontPattern = /\/assets\/rounded-mplus-1m-wadalab-mix-(base|jisx0213)-[^/]*\.woff2$/;
registerRoute(
  ({ url }) => url.origin === self.location.origin && broadcastFontPattern.test(url.pathname),
  new CacheFirst({
    cacheName: broadcastFontCache,
    // 字幕を描く FontFace は Origin を付けて読み、端末に保存するときの fetch は付けずに読む。応答に Vary: Origin があると
    // (開発用のサーバーや、前に置いたプロキシ)、Origin の違いで当たらず、オフラインでは字幕をほかのフォントで描いてしまう (#2958)。
    // フォントは Origin によって変わらないので、Vary を見ずに照らす。
    matchOptions: { ignoreVary: true },
    plugins: [
      {
        cacheDidUpdate: async ({ cacheName, request }) => {
          const kind = broadcastFontPattern.exec(new URL(request.url).pathname)?.[1];
          const cache = await caches.open(cacheName);
          for (const key of await cache.keys()) {
            // 分ける前の 1 つの TTF も、同じキャッシュに残っていれば消す。
            const keyKind = broadcastFontPattern.exec(new URL(key.url).pathname)?.[1];
            if (key.url !== request.url && (keyKind === kind || keyKind === undefined)) {
              await cache.delete(key);
            }
          }
        },
      },
    ],
  }),
);

// プリキャッシュの一覧は、vite-plugin-pwa が self.__WB_MANIFEST に注入する。
// 新しいバージョンの Service Worker は、開いているタブがすべて閉じてから有効になる。
// それまでは、開いているタブが読み込む古いバージョンのファイルを、古いキャッシュから返し続ける。
precacheAndRoute(self.__WB_MANIFEST);
cleanupOutdatedCaches();

// Web Push の通知を出す (設計書 6.2)。本文は、tenban が組み立てて送る (webpush.Payload)。
// url は、通知を押したときに開く画面のパス (視聴予約の通知では、そのサービスのライブ視聴)。
type PushPayload = { title: string; body: string; eventId: string; kind: string; url?: string };

self.addEventListener('push', (event) => {
  const payload = parsePush(event.data);
  if (payload === null) {
    return;
  }
  // 同じ出来事の通知は、届き直しても 1 つにまとめる。
  event.waitUntil(
    self.registration.showNotification(payload.title, {
      body: payload.body,
      tag: payload.eventId,
      icon: '/icons/icon-192.png',
      // Android のステータスバーに出す 1 色のアイコン (#2061)。指定しないと、ブラウザーのアイコンか白い四角になる。
      badge: '/icons/badge-96.png',
      data: { kind: payload.kind, url: notificationPath(payload.url) },
    }),
  );
});

// 通知を押したら、開いているタブがあればそこで、なければ新しいタブで、通知が示す画面を開く。
// 示す画面がなければ、通知の一覧を開く。
self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const data = event.notification.data as { url?: unknown } | null;
  const target =
    notificationPath(typeof data?.url === 'string' ? data.url : null) ?? '/notifications';
  event.waitUntil(openNotificationTarget(self.clients, target));
});

// parsePush は、Web Push の本文を読む。壊れた本文なら null を返す。
function parsePush(data: PushMessageData | null): PushPayload | null {
  try {
    const payload: unknown = data?.json();
    if (
      typeof payload !== 'object' ||
      payload === null ||
      typeof (payload as PushPayload).title !== 'string'
    ) {
      return null;
    }

    return payload as PushPayload;
  } catch {
    return null;
  }
}

// 端末への保存 (#2837、設計書 7.8)。ブラウザが録画を受け取り終えたら、端末 (OPFS) に書き、保存し終えたことをページに通知する。
// タブを閉じていても、Service Worker が書く。受け取ったものは、書き終えたらブラウザが消す。実況の過去ログを受け取れずに失敗したときも、
// 映像を受け取れていれば保存するので、失敗したときも書いてみる。
self.addEventListener('backgroundfetchsuccess', (event) => {
  const id = recordingIdOf(event.registration.id);
  if (id !== null) {
    event.waitUntil(finishBackground(event, id));
  }
});
self.addEventListener('backgroundfetchfail', (event) => {
  const id = recordingIdOf(event.registration.id);
  if (id !== null) {
    event.waitUntil(finishBackground(event, id));
  }
});

// 中止したら、書きかけのディレクトリを消す。
self.addEventListener('backgroundfetchabort', (event) => {
  const id = recordingIdOf(event.registration.id);
  if (id !== null) {
    event.waitUntil(
      withRecordingLock(id, async (root) => {
        await dropBackgroundSave(root, id);
        postSaveMessage({ kind: 'canceled', id });
      }),
    );
  }
});

// ブラウザが出す進み具合を押したら、保存した録画の一覧を開く。
self.addEventListener('backgroundfetchclick', (event) => {
  if (recordingIdOf(event.registration.id) !== null) {
    event.waitUntil(self.clients.openWindow(new URL('offline', self.registration.scope).href));
  }
});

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

// withRecordingLock は、録画 id のロックを持って write を流す。書いている間に、ページが書きかけの残りとして消さないようにする。
async function withRecordingLock(
  id: string,
  write: (root: FileSystemDirectoryHandle) => Promise<void>,
) {
  await navigator.locks.request(lockName(id), async () => {
    const root = await navigator.storage.getDirectory();
    await write(await root.getDirectoryHandle(rootName, { create: true }));
  });
}

async function finishBackground(event: BackgroundFetchUpdateUIEvent, id: string) {
  await withRecordingLock(id, async (root) => {
    const records = (await event.registration.matchAll()).map((record) => ({
      url: record.request.url,
      response: record.responseReady,
    }));
    const message = await finishBackgroundSave(root, id, records, self.location.href, new Date());
    postSaveMessage(message);
    if (message.kind === 'saved' && event.type === 'backgroundfetchsuccess') {
      await event.updateUI().catch(() => {});
    }
  });
}
