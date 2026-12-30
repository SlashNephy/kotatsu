import type { Environment } from 'relay-runtime';

// 同じブラウザのタブは、Cookie のセッションを共有する。ほかのタブでログアウトして別のユーザーでログインすると、開いたままのタブの操作は
// 新しいユーザーとして実行されるので、前のユーザーの画面を残さないよう、読み直す (設計書 9.5、#3326)。

// channelName は、このタブのユーザーを、ほかのタブに伝える BroadcastChannel の名前。
const channelName = 'kotatsu-viewer';

type Message =
  // signed-in は、送ったタブが、このユーザーで開いたこと。ログインの後は必ずページを読み直すので、どの方法でログインしても送られる。
  | { type: 'signed-in'; viewerId: string }
  // signed-out は、送ったタブでログアウトしたこと。
  | { type: 'signed-out' };

// openedViewers は、Relay の環境ごとの、最初に読めた自分のユーザー。環境はページを読み直すまで変わらない。
// Relay のストアの自分のユーザーは、読み直すと新しいユーザーに替わるので、比較には使えない。
const openedViewers = new WeakMap<Environment, string>();

// reloading は、ユーザーが替わったので、このタブを読み直しているかどうか。
let reloading = false;

// 読み直すときは、保存していない入力の確認を出さず (beforeunload)、前のユーザーの再生位置と視聴の記録も送らない (pagehide)。
// 送ると、新しいユーザーの記録になるため。ほかの処理より先に登録し、読み直すときだけ、後の処理に渡さない。
for (const type of ['beforeunload', 'pagehide']) {
  window.addEventListener(
    type,
    (event) => {
      if (reloading) {
        event.stopImmediatePropagation();
      }
    },
    { capture: true },
  );
}

function reload(): void {
  if (reloading) {
    return;
  }
  reloading = true;
  window.location.reload();
}

// channel は、ほかのタブとのやり取りに使う。自分が送ったものは届かないよう、送るのにも受け取るのにも同じものを使う。
let channel: BroadcastChannel | null = null;

function post(message: Message): void {
  if (typeof BroadcastChannel === 'undefined') {
    return;
  }
  if (channel !== null) {
    channel.postMessage(message);

    return;
  }
  // ログインしていない画面など、受け取っていないタブからは、送るときだけ開く。
  const sender = new BroadcastChannel(channelName);
  sender.postMessage(message);
  sender.close();
}

// noticeViewer は、サーバーから読んだ自分のユーザーの ID を渡す。開いたときと違えば、このタブを読み直す。
// 最初に読んだときは、開いたときのユーザーとして保存し、ほかのタブにも伝える。
export function noticeViewer(environment: Environment, viewerId: string): void {
  const opened = openedViewers.get(environment);
  if (opened === undefined) {
    openedViewers.set(environment, viewerId);
    post({ type: 'signed-in', viewerId });
  } else if (opened !== viewerId) {
    reload();
  }
}

// noticeSignedOut は、このタブでログアウトしたことを、ほかのタブに伝える。
export function noticeSignedOut(): void {
  post({ type: 'signed-out' });
}

// watchOtherTabs は、ほかのタブでのログインとログアウトを受け取り、開いたときのユーザーでなくなったら、このタブを読み直す。
// 受け取るのをやめる関数を返す。
export function watchOtherTabs(environment: Environment): () => void {
  if (typeof BroadcastChannel === 'undefined') {
    return () => {};
  }
  const receiver = new BroadcastChannel(channelName);
  channel = receiver;
  receiver.addEventListener('message', (event: MessageEvent<Message>) => {
    const opened = openedViewers.get(environment);
    if (opened === undefined) {
      return;
    }
    if (event.data.type === 'signed-out' || event.data.viewerId !== opened) {
      reload();
    }
  });

  return () => {
    receiver.close();
    if (channel === receiver) {
      channel = null;
    }
  };
}
