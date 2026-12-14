import { Stack, Title } from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { useTranslation } from 'react-i18next';

import { useDocumentTitle, PageBreadcrumbs } from '../../futon';
import { AppIconSettings } from '../../settings/AppIconSettings';

export const Route = createFileRoute('/settings/icon')({
  staticData: { narrow: true, settingsNav: true },
  component: IconSettingsPage,
});

// IconSettingsPage は、ブラウザのタブとヘッダーに出すアイコンの設定 (設計書 10.3、#1665)。
function IconSettingsPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('settings.pages.icon.title')]);

  return (
    <Stack gap="md">
      {/* 広い画面では左の設定の一覧で移れるので、パンくずは隠す。 */}
      <PageBreadcrumbs
        hiddenFrom="md"
        items={[
          { label: t('nav.settings'), renderRoot: (props) => <Link {...props} to="/settings" /> },
          { label: t('settings.pages.icon.title') },
        ]}
      />
      <Title order={2}>{t('settings.pages.icon.title')}</Title>
      <AppIconSettings />
    </Stack>
  );
}
