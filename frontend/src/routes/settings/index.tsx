import { Card, Group, Stack, Text, ThemeIcon, Title } from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { Suspense } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';

import { ErrorBoundary, useDocumentTitle } from '../../futon';
import {
  useAdminLinkGroups,
  useSettingsLinks,
  type SettingsLink,
} from '../../settings/settingsLinks';
import type { settingsViewerQuery } from './__generated__/settingsViewerQuery.graphql';

export const Route = createFileRoute('/settings/')({
  staticData: { narrow: true },
  component: SettingsPage,
});

// SettingsPage は、設定のメニュー (設計書 10.3)。管理者には、管理者向けの画面へのリンクも出す。
function SettingsPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('settings.title')]);
  const links = useSettingsLinks();

  // 各画面の左に出す設定の一覧は、この画面には出さない。メニューは中央に置く (__root.module.css)。
  return (
    <Stack gap="sm">
      <Title order={2}>{t('settings.title')}</Title>
      <Links links={links} />
      {/* 管理者かどうかを確認できなければ、管理者向けのリンクは出さない。画面を使えるかは、サーバーが確認する。 */}
      <ErrorBoundary fallback={() => null}>
        <Suspense fallback={null}>
          <AdminLinks />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

function AdminLinks() {
  const { t } = useTranslation();
  const groups = useAdminLinkGroups();
  const data = useLazyLoadQuery<settingsViewerQuery>(
    graphql`
      query settingsViewerQuery {
        viewer {
          role
        }
      }
    `,
    {},
  );
  if (data.viewer.role !== 'ADMIN') {
    return null;
  }

  return (
    <>
      <Title order={3} size="h5" mt="sm">
        {t('settings.adminSection')}
      </Title>
      {groups.map((group) => (
        <Stack key={group.title} gap="sm">
          <Title order={4} size="h6" c="dimmed" mt="xs">
            {group.title}
          </Title>
          <Links links={group.links} />
        </Stack>
      ))}
    </>
  );
}

function Links({ links }: { links: SettingsLink[] }) {
  return links.map((link) => (
    <Card
      key={link.to}
      withBorder
      padding="sm"
      renderRoot={(props) => <Link {...props} to={link.to} />}
    >
      <Group gap="sm" wrap="nowrap" align="flex-start">
        <ThemeIcon variant="light" size="lg" radius="md" aria-hidden>
          <link.icon size={20} />
        </ThemeIcon>
        <div>
          <Text fw={600}>{link.title}</Text>
          <Text size="sm" c="dimmed">
            {link.body}
          </Text>
        </div>
      </Group>
    </Card>
  ));
}
