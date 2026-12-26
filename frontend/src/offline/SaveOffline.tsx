import { useTranslation } from 'react-i18next';

import { detectCapabilities } from '../yunomi/capabilities';
import { offlineSupport } from './offline';
import { saveWithNotice } from './saveNotice';
import { useConfirmRemove } from './useConfirmRemove';
import { removeOfflineRecording, useOfflineRecordings, type SaveSource } from './store';

// useSaveOffline は、「オフライン保存」をメニューの項目などから始められるよう、保存できるかと、保存を始める関数を返す。
// 進み具合と結果は、画面の下の通知で出す (saveNotice.tsx)。
// source が null の録画 (録画中など) と、保存しても見られない端末と録画では、保存できないとする。
export function useSaveOffline(source: SaveSource | null, videoFormat: string) {
  const { t } = useTranslation();
  const support = offlineSupport(globalThis, detectCapabilities().convert, videoFormat);
  const { saved, states } = useOfflineRecordings();
  const { confirmRemove, modal: removeModal } = useConfirmRemove();
  const state = source === null ? undefined : states.get(source.id);
  const stored = source === null ? undefined : saved?.find((meta) => meta.id === source.id);

  return {
    // supported は、この端末とこの録画で、オフライン保存を扱えるかどうか。
    supported: source !== null && support === 'supported',
    // stored は、この録画をこの端末に保存し終えたかどうか。
    stored: stored !== undefined,
    // storedSize は、この端末に保存した録画の大きさ (バイト)。保存していなければ null。
    storedSize: stored?.size ?? null,
    // disabled は、保存した録画の一覧を読み込む前と、保存している間。
    disabled: saved === null || state !== undefined,
    save: () => {
      if (source !== null) {
        void saveWithNotice(t, source);
      }
    },
    // remove は、確認してから、この端末に保存した録画を消す。確認のダイアログ removeModal は、呼ぶ側が画面に置く。
    remove: () => {
      if (source !== null) {
        confirmRemove(() => void removeOfflineRecording(source.id));
      }
    },
    removeModal,
  };
}
