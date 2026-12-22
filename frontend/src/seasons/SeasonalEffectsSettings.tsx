import { Card, Stack, Switch, Title } from '@mantine/core';
import { useTranslation } from 'react-i18next';

import { useDeviceSave } from '../settings/useAutoSave';
import { useSeasonalEffects } from './seasonalEffects';

// SeasonalEffectsSettings は、季節に合わせた画面の飾りを出すかどうかの設定。この端末だけに保存する。
export function SeasonalEffectsSettings() {
  const { t } = useTranslation();
  const [enabled, setEnabled] = useSeasonalEffects();
  const deviceSave = useDeviceSave();

  return (
    <Card withBorder>
      <Stack gap="sm">
        <Title order={3} size="h5">
          {t('settings.seasonalEffects.title')}
        </Title>
        <Switch
          checked={enabled}
          onChange={(event) => deviceSave(setEnabled)(event.currentTarget.checked)}
          label={t('settings.seasonalEffects.label')}
          description={t('settings.seasonalEffects.help')}
        />
      </Stack>
    </Card>
  );
}
