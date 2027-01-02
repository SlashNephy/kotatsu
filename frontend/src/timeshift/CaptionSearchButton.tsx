import { Button } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { Captions } from 'lucide-react';
import { useTranslation } from 'react-i18next';

// CaptionSearchButton は、タイムシフトの字幕検索の画面 (#3277) を開くボタン。service を渡すと、そのサービスに絞って開く。
export function CaptionSearchButton({ service }: { service?: string }) {
  const { t } = useTranslation();

  return (
    <Button
      variant="default"
      size="xs"
      leftSection={<Captions size={14} aria-hidden />}
      renderRoot={(props) => (
        <Link {...props} to="/timeshift" search={service === undefined ? {} : { service }} />
      )}
    >
      {t('timeshift.searchOpen')}
    </Button>
  );
}
