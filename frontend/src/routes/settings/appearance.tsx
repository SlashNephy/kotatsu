import { Stack } from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { useTranslation } from 'react-i18next';

import { useDocumentTitle, PageBreadcrumbs, PageTitle } from '../../futon';
import { SeasonalEffectsSettings } from '../../seasons/SeasonalEffectsSettings';
import { AppIconSettings } from '../../settings/AppIconSettings';

export const Route = createFileRoute('/settings/appearance')({
  staticData: { narrow: true, settingsNav: true },
  component: AppearanceSettingsPage,
});

// AppearanceSettingsPage は、外観の設定。ヘッダーに出すアイコン (設計書 10.3、#1665) と、季節の飾りを選ぶ。
function AppearanceSettingsPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('settings.pages.appearance.title')]);

  return (
    <Stack gap="md">
      {/* 広い画面では左の設定の一覧で移れるので、パンくずは隠す。 */}
      <PageBreadcrumbs
        hiddenFrom="md"
        items={[
          { label: t('nav.settings'), renderRoot: (props) => <Link {...props} to="/settings" /> },
          { label: t('settings.pages.appearance.title') },
        ]}
      />
      <PageTitle>{t('settings.pages.appearance.title')}</PageTitle>
      <AppIconSettings />
      <SeasonalEffectsSettings />
    </Stack>
  );
}
