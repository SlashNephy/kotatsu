import { Button, Group, Text } from '@mantine/core';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

type Props = {
  // shown は、出している件数の文。省けば、ボタンだけを出す。
  shown?: ReactNode;
  // hasMore は、続きがあるか。なければボタンを出さない。
  hasMore: boolean;
  loading?: boolean;
  disabled?: boolean;
  onLoad: () => void;
  // children は、件数とボタンの間に並べるほかの操作。
  children?: ReactNode;
};

// LoadMore は、一覧の下に置く「さらに読み込む」。どの一覧でも、中央に同じ大きさで出す。
export function LoadMore({
  shown,
  hasMore,
  loading = false,
  disabled = false,
  onLoad,
  children,
}: Props) {
  const { t } = useTranslation();
  if (shown === undefined && !hasMore) {
    return null;
  }

  return (
    <Group justify="center" wrap="wrap" gap="sm">
      {shown !== undefined && (
        <Text size="sm" c="dimmed">
          {shown}
        </Text>
      )}
      {children}
      {hasMore && (
        <Button size="xs" variant="default" loading={loading} disabled={disabled} onClick={onLoad}>
          {t('loadMore')}
        </Button>
      )}
    </Group>
  );
}
