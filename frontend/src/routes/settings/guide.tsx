import { Stack } from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { useTranslation } from 'react-i18next';

import { useDocumentTitle, PageBreadcrumbs, PageTitle } from '../../futon';
import { GuideAppearanceSettings } from '../../guide/GuideAppearanceSettings';

export const Route = createFileRoute('/settings/guide')({
  staticData: { narrow: true, settingsNav: true },
  component: GuideSettingsPage,
});

// GuideSettingsPage は、番組表の見た目の設定 (設計書 10.3、#980)。
function GuideSettingsPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('settings.pages.guide.title')]);

  return (
    <Stack gap="md">
      {/* 広い画面では左の設定の一覧で移れるので、パンくずは隠す。 */}
      <PageBreadcrumbs
        hiddenFrom="md"
        items={[
          { label: t('nav.settings'), renderRoot: (props) => <Link {...props} to="/settings" /> },
          { label: t('settings.pages.guide.title') },
        ]}
      />
      <PageTitle>{t('settings.pages.guide.title')}</PageTitle>
      <GuideAppearanceSettings />
    </Stack>
  );
}
