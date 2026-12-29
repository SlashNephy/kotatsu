import { Button, Group, Modal, Stack, Text } from '@mantine/core';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

type Props = {
  opened: boolean;
  // title は、行う操作の名前。
  title: string;
  // message は、行うと何が起きるか。
  message: ReactNode;
  // confirmLabel は、行うボタンの名前。「はい」ではなく、操作の名前にする。
  confirmLabel: string;
  loading?: boolean;
  disabled?: boolean;
  onConfirm: () => void;
  onClose: () => void;
  // children は、説明とボタンの間に置く入力欄など。
  children?: ReactNode;
};

// ConfirmModal は、消す、取り消す、解除する操作の前に出す、確認のダイアログ。
export function ConfirmModal({
  opened,
  title,
  message,
  confirmLabel,
  loading = false,
  disabled = false,
  onConfirm,
  onClose,
  children,
}: Props) {
  const { t } = useTranslation();

  return (
    <Modal opened={opened} onClose={onClose} title={title}>
      <Stack>
        <Text size="sm" style={{ overflowWrap: 'anywhere' }}>
          {message}
        </Text>
        {children}
        <Group justify="flex-end">
          {/* 初めのフォーカスは、行うほうではなく、やめるほうに置く。 */}
          <Button variant="default" data-autofocus onClick={onClose}>
            {t('app.cancel')}
          </Button>
          <Button color="red" loading={loading} disabled={disabled} onClick={onConfirm}>
            {confirmLabel}
          </Button>
        </Group>
      </Stack>
    </Modal>
  );
}
