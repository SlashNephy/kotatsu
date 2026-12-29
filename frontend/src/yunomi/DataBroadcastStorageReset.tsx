import { Button, Group, Input, Text } from '@mantine/core';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import { InfoPopover, useConfirm } from '../futon';
import { clearDataBroadcastStorage } from './dataBroadcastStorage';
import { browserStorage } from './volume';

// DataBroadcastStorageReset は、データ放送の文書がこの端末に保存したデータを消すボタン (#502)。郵便番号は残す。
export function DataBroadcastStorageReset() {
  const { t } = useTranslation();
  const { confirm, modal } = useConfirm();
  const [cleared, setCleared] = useState<number | null>(null);

  return (
    <div>
      <Group gap={4} wrap="nowrap">
        {/* 入力欄を持たないので、label 要素にしない。 */}
        <Input.Label labelElement="div">{t('settings.account.dataBroadcastStorage')}</Input.Label>
        <InfoPopover name={t('settings.account.dataBroadcastStorage')}>
          {t('settings.account.dataBroadcastStorageHelp')}
        </InfoPopover>
      </Group>
      {modal}
      <Group gap="sm">
        <Button
          variant="default"
          size="xs"
          onClick={() =>
            confirm({
              title: t('settings.account.dataBroadcastStorageClearTitle'),
              message: t('settings.account.dataBroadcastStorageConfirm'),
              confirmLabel: t('settings.account.delete'),
              onConfirm: () => setCleared(clearDataBroadcastStorage(browserStorage())),
            })
          }
        >
          {t('settings.account.dataBroadcastStorageClear')}
        </Button>
        {cleared !== null && (
          <Text size="sm" c="dimmed" role="status">
            {t('settings.account.dataBroadcastStorageCleared', { count: cleared })}
          </Text>
        )}
      </Group>
    </div>
  );
}
