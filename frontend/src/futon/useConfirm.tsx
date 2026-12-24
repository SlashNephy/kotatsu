import { useState, type ReactNode } from 'react';

import { ConfirmModal } from './ConfirmModal';

// Confirmation は、確認する操作 1 つ。
type Confirmation = {
  title: string;
  message: ReactNode;
  confirmLabel: string;
  onConfirm: () => void;
  onCancel?: () => void;
};

// useConfirm は、confirm に渡した操作を、確認のダイアログで確定してから行う。modal は、呼ぶ側の要素の中に置く。
// 先にダイアログを閉じてから行うので、再認証のダイアログが上に重ならない。
export function useConfirm(): { confirm: (confirmation: Confirmation) => void; modal: ReactNode } {
  const [opened, setOpened] = useState(false);
  // 閉じる動きの間も文を残すため、閉じても消さない。
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null);

  return {
    confirm: (next) => {
      setConfirmation(next);
      setOpened(true);
    },
    modal: confirmation !== null && (
      <ConfirmModal
        opened={opened}
        title={confirmation.title}
        message={confirmation.message}
        confirmLabel={confirmation.confirmLabel}
        onConfirm={() => {
          setOpened(false);
          confirmation.onConfirm();
        }}
        onClose={() => {
          setOpened(false);
          confirmation.onCancel?.();
        }}
      />
    ),
  };
}
