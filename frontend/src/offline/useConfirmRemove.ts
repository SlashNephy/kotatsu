import { useTranslation } from 'react-i18next';

import { useConfirm } from '../futon';

// useConfirmRemove は、端末に保存した録画を、確認してから消す。modal は、呼ぶ側の要素の中に置く。
export function useConfirmRemove() {
  const { t } = useTranslation();
  const { confirm, modal } = useConfirm();

  return {
    confirmRemove: (onConfirm: () => void) =>
      confirm({
        title: t('offline.remove'),
        message: t('offline.removeConfirm'),
        confirmLabel: t('offline.removeAction'),
        onConfirm,
      }),
    modal,
  };
}
