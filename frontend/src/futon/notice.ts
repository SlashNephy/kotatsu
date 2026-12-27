import { notifications, notificationsStore, type NotificationData } from '@mantine/notifications';
import type { ReactNode } from 'react';

// doneAutoClose は、済んだことを伝える通知を閉じるまでの時間 (ミリ秒)。失敗の通知は、読めるよう、閉じるまで残す。
const doneAutoClose = 3_000;

// linkAutoClose は、リンクを添えた通知を閉じるまでの時間 (ミリ秒)。押す間があるよう、長く残す。
const linkAutoClose = 10_000;

// sequence は、差し替えるたびに、閉じるまでの時間を 1 ミリ秒ずらすための数。Mantine の通知は、内容を差し替えても
// 閉じるまでの時間を数え直さず、時間の値が変わったときだけ数え直すので、ずらして、差し替えた時から数え直させる。
let sequence = 0;

// showNotice は、ID が id の通知を画面の下に出すか、出ている通知を差し替える。
// Mantine の notifications.show は、同じ ID の通知が出ていると何もしないので、出ていれば update で差し替える。
export function showNotice(
  id: string,
  notice: { title?: string; message: ReactNode; ok: boolean; hasLink?: boolean },
) {
  sequence += 1;
  const data: NotificationData = {
    id,
    title: notice.title,
    message: notice.message,
    color: notice.ok ? 'teal' : 'red',
    autoClose: notice.ok
      ? (notice.hasLink === true ? linkAutoClose : doneAutoClose) + (sequence % 2)
      : false,
    // 済んだことの通知は読み上げを割り込ませず、失敗はすぐ読み上げる。
    role: notice.ok ? 'status' : 'alert',
  };
  const state = notificationsStore.getState();
  if ([...state.notifications, ...state.queue].some((item) => item.id === id)) {
    notifications.update(data);
  } else {
    notifications.show(data);
  }
}

// actionNoticeId は、一覧やカードの 1 件に対する操作の結果の通知の ID。続けて操作したときは、出ている通知を差し替える。
const actionNoticeId = 'action';

// notifyActionDone は、操作を終えたと通知する。一覧の上に出すと、下の内容が動き、押した所からも離れるためである。
export function notifyActionDone(message: ReactNode, { hasLink }: { hasLink?: boolean } = {}) {
  showNotice(actionNoticeId, { message, ok: true, hasLink });
}

// notifyActionFailed は、操作できなかったと、理由 message を通知する。
export function notifyActionFailed(message: ReactNode) {
  showNotice(actionNoticeId, { message, ok: false });
}

// clearActionNotice は、前の操作の結果の通知を閉じる。操作をやり直すときに呼ぶ。
export function clearActionNotice() {
  notifications.hide(actionNoticeId);
}
