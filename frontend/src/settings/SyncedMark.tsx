import { Tooltip } from '@mantine/core';
import { RefreshCw } from 'lucide-react';
import { useTranslation } from 'react-i18next';

// SyncedMark は、端末をまたいで同じ値になる設定 (端末間で同期する設定と、アカウントに保存する設定) に付けるアイコン (#2571)。
// この端末だけの設定と同じ画面に並ぶ設定にだけ付ける。画面ごとアカウントの設定 (通知、アカウントなど) には付けない。
export function SyncedMark() {
  const { t } = useTranslation();
  const label = t('settings.synced');

  return (
    <Tooltip label={label} withArrow>
      <RefreshCw
        role="img"
        aria-label={label}
        size={14}
        style={{ color: 'var(--mantine-color-dimmed)', flexShrink: 0 }}
      />
    </Tooltip>
  );
}
