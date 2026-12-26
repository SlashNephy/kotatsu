import { Badge, Button } from '@mantine/core';
import { CalendarCheck, CalendarPlus } from 'lucide-react';
import { useTranslation } from 'react-i18next';

type ReserveButtonProps = {
  // name は、予約する番組の名前。読み上げで、どの番組の予約か分かるようにする。
  name: string;
  loading: boolean;
  disabled: boolean;
  onClick: () => void;
};

// ReserveButton は、一覧の行に置く、番組を録画予約するボタン。どの一覧でも同じ見た目にする。
export function ReserveButton({ name, loading, disabled, onClick }: ReserveButtonProps) {
  const { t } = useTranslation();

  return (
    <Button
      size="xs"
      variant="light"
      flex="none"
      leftSection={<CalendarPlus size={14} aria-hidden />}
      loading={loading}
      disabled={disabled}
      aria-label={t('reservations.reserveProgram', { name })}
      onClick={onClick}
    >
      {t('reservations.reserve')}
    </Button>
  );
}

// ReservedBadge は、録画予約のある番組と作品に付けるマーク。
export function ReservedBadge({ size = 'sm' }: { size?: 'xs' | 'sm' }) {
  const { t } = useTranslation();

  return (
    <Badge
      size={size}
      color="teal"
      variant="light"
      tt="none"
      flex="none"
      leftSection={<CalendarCheck size={size === 'xs' ? 10 : 12} aria-hidden />}
    >
      {t('reservations.reserved')}
    </Badge>
  );
}
