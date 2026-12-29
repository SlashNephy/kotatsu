import { useTranslation } from 'react-i18next';

import { showNotice } from '../futon';
import { settingsErrorMessage } from './errors';

// saveNoticeId は、設定を保存したことを伝える通知の ID (#1740)。どの設定の画面でも同じ ID を使い、続けて変えたときは
// 新しい通知を積まずに、出ている通知を差し替える。
export const saveNoticeId = 'settings-save';

// notifySaved は、設定を保存したと通知する。
export function notifySaved(message: string) {
  showNotice(saveNoticeId, { message, ok: true });
}

// notifySaveFailed は、設定を保存できなかったと、理由 reason とともに通知する。
export function notifySaveFailed(title: string, reason: string) {
  showNotice(saveNoticeId, { title, message: reason, ok: false });
}

// useSaveNotice は、設定の画面で、保存した通知と、保存できなかった通知を出す関数を返す。
// 通知は、利用者が設定の画面で変えたときにだけ出す。端末の設定のフックや、プレイヤーと共有するフックの中では出さない。
// プレイヤーの画面での変更や、ほかのタブでの変更 (storage イベント) にまで通知しないため。
export function useSaveNotice() {
  const { t } = useTranslation();

  return {
    saved: () => notifySaved(t('settings.autosave.saved')),
    failed: (error: unknown) =>
      notifySaveFailed(t('settings.autosave.failed'), settingsErrorMessage(t, error)),
  };
}
