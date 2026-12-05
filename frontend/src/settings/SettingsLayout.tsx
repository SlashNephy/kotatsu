import { NavLink, Stack, Text } from '@mantine/core';
import { Link, useRouterState } from '@tanstack/react-router';
import { Suspense, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';

import { ErrorBoundary } from '../futon';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import type { SettingsLayoutViewerQuery } from './__generated__/SettingsLayoutViewerQuery.graphql';
import classes from './SettingsLayout.module.css';
import { useAdminLinkGroups, useSettingsLinks, type SettingsLink } from './settingsLinks';

// SettingsLayout は、設定の各画面の枠 (設計書 10.3)。広い画面では左に設定の一覧を出す。
// narrow は、入力欄とスイッチが並ぶ画面で、右の幅を狭くする。
export function SettingsLayout({ narrow, children }: { narrow: boolean; children: ReactNode }) {
  const { t } = useTranslation();
  return (
    <div className={classes.layout}>
      <nav className={classes.nav} aria-label={t('settings.title')}>
        <SettingsNav />
      </nav>
      <div className={classes.pane} data-narrow={narrow || undefined}>
        {children}
      </div>
    </div>
  );
}

function SettingsNav() {
  const links = useSettingsLinks();
  return (
    <Stack gap={0}>
      <NavLinks links={links} />
      {/* 管理者かどうかを確認できなければ、管理者向けのリンクは出さない。画面を使えるかは、サーバーが確認する。 */}
      <ErrorBoundary fallback={() => null}>
        <Suspense fallback={null}>
          <AdminNavLinks />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

function AdminNavLinks() {
  const { t } = useTranslation();
  const groups = useAdminLinkGroups();
  const data = useLazyLoadQuery<SettingsLayoutViewerQuery>(
    graphql`
      query SettingsLayoutViewerQuery {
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
      <Text size="sm" fw={700} mt="lg" mb={4} px="sm">
        {t('settings.adminSection')}
      </Text>
      {groups.map((group) => (
        <div key={group.title}>
          <Text size="xs" fw={700} c="dimmed" mt="sm" mb={4} px="sm">
            {group.title}
          </Text>
          <NavLinks links={group.links} />
        </div>
      ))}
    </>
  );
}

function NavLinks({ links }: { links: SettingsLink[] }) {
  const pathname = useRouterState({ select: (state) => state.location.pathname });
  return links.map((link) => (
    <NavLink
      key={link.to}
      label={link.title}
      leftSection={<link.icon size={18} aria-hidden />}
      active={pathname === link.to || pathname.startsWith(`${link.to}/`)}
      renderRoot={(props) => <Link {...props} to={link.to} />}
    />
  ));
}
