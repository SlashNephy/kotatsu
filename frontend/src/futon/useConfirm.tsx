import { useCallback, useRef, useState, type ReactNode } from 'react';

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
// dismiss は、確認している値が古くなったときなどに、答えを待たずにダイアログを閉じる。onConfirm も onCancel も呼ばない。
export function useConfirm(): {
  confirm: (confirmation: Confirmation) => void;
  dismiss: () => void;
  modal: ReactNode;
} {
  const [opened, setOpened] = useState(false);
  // 閉じる動きの間も文を残すため、閉じても消さない。
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null);

  // settled は、開いている確認にもう答えたかどうか。閉じる動きの間はボタンが残るので、続けて押されても 1 回だけ行う。
  const settled = useRef(false);
  const settle = (action: (() => void) | undefined) => {
    if (settled.current) {
      return;
    }
    settled.current = true;
    setOpened(false);
    action?.();
  };

  const dismiss = useCallback(() => {
    settled.current = true;
    setOpened(false);
  }, []);

  return {
    dismiss,
    confirm: (next) => {
      settled.current = false;
      setConfirmation(next);
      setOpened(true);
    },
    modal: confirmation !== null && (
      <ConfirmModal
        opened={opened}
        title={confirmation.title}
        message={confirmation.message}
        confirmLabel={confirmation.confirmLabel}
        onConfirm={() => settle(confirmation.onConfirm)}
        onClose={() => settle(confirmation.onCancel)}
      />
    ),
  };
}
