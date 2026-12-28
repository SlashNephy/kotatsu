import { Card, Group, Radio, SimpleGrid, Stack, Text, VisuallyHidden } from '@mantine/core';
import { Cat } from 'lucide-react';
import { CardTitle } from '../futon';
import { useTranslation } from 'react-i18next';

import { appIconIds, appIconUrl, useAppIcon, type AppIconId } from './appIcon';
import { SyncedMark } from './SyncedMark';
import { useDeviceSave } from './useAutoSave';

// AppIconSettings は、ヘッダーのロゴに出すアイコンを選ぶ設定 (#1665)。端末をまたいで同期する (#1862)。
// 選んだらすぐ、ヘッダーのロゴを替える。タブの favicon とインストールしたアイコンは変えない。
export function AppIconSettings() {
  const { t } = useTranslation();
  const [current, setCurrent] = useAppIcon();
  // 選んだら、ほかの設定と同じ通知で伝える (#1740)。
  const deviceSave = useDeviceSave();

  return (
    <Card withBorder>
      <Stack gap="sm">
        <Group gap={6}>
          <CardTitle icon={Cat}>{t('settings.appIcon.title')}</CardTitle>
          {/* 選んだロゴは端末をまたいで同期する (#1862)。この端末だけの季節の飾りと同じ画面に並ぶので、同期のアイコンを付ける (#2571)。 */}
          <SyncedMark />
        </Group>
        <Text size="sm" c="dimmed">
          {t('settings.appIcon.help')}
        </Text>
        <Radio.Group
          value={current}
          onChange={(value) => deviceSave(setCurrent)(value as AppIconId)}
          // 選択肢のまとまりの名前は見出しと同じなので、読み上げにだけ渡す。
          // ラベルは inline-block のままだと、見えなくても 1 行分の高さを取るので、block にする。
          label={<VisuallyHidden>{t('settings.appIcon.title')}</VisuallyHidden>}
          labelProps={{ style: { display: 'block' } }}
        >
          <SimpleGrid cols={{ base: 1, xs: 2, md: 3 }} spacing="xs" verticalSpacing="xs">
            {appIconIds.map((id) => {
              return (
                <Radio.Card key={id} value={id} radius="md" p="sm">
                  <Group gap="sm" wrap="nowrap">
                    <Radio.Indicator />
                    {/* 絵は見本なので、読み上げない。名前は下の文で読む。 */}
                    <img src={appIconUrl(id)} alt="" width={48} height={48} />
                    <Text size="sm">{t(`settings.appIcon.choices.${id}`)}</Text>
                  </Group>
                </Radio.Card>
              );
            })}
          </SimpleGrid>
        </Radio.Group>
        <Text size="xs" c="dimmed">
          {t('settings.appIcon.installedNote')}
        </Text>
      </Stack>
    </Card>
  );
}
