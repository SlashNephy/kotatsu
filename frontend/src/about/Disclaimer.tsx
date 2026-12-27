import { List, Stack, Text } from '@mantine/core';
import { Info } from 'lucide-react';
import { CardTitle } from '../futon';
import { useTranslation } from 'react-i18next';

// Disclaimer は、免責事項を出す (#1712)。「このアプリについて」と初回セットアップの画面で、同じ文を出す。
// 文は README の「免責事項」のセクションと同じにする。
export function Disclaimer() {
  const { t } = useTranslation();

  return (
    <Stack gap="xs">
      <CardTitle icon={Info}>{t('disclaimer.title')}</CardTitle>
      <List type="ordered" size="sm" spacing="xs">
        <List.Item>
          <Text size="sm">{t('disclaimer.privateUse')}</Text>
        </List.Item>
        <List.Item>
          <Text size="sm">{t('disclaimer.tuner')}</Text>
        </List.Item>
        <List.Item>
          <Text size="sm">{t('disclaimer.lawful')}</Text>
        </List.Item>
      </List>
    </Stack>
  );
}
