import { Anchor, type AnchorProps } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { useTranslation } from 'react-i18next';

// ConflictCompareLink は、競合か一部のみの予約から、チューナーを取り合っている予約を並べて比較する画面へのリンク (#2568、設計書 4.5)。
export function ConflictCompareLink({
  reservationId,
  ...props
}: { reservationId: string } & AnchorProps) {
  const { t } = useTranslation();

  return (
    <Anchor
      size="xs"
      {...props}
      renderRoot={(linkProps) => (
        <Link
          {...linkProps}
          to="/reservations/conflicts/$reservationId"
          params={{ reservationId }}
        />
      )}
    >
      {t('reservations.conflict.open')}
    </Anchor>
  );
}
