import { Anchor, Group, Stack } from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { Suspense } from 'react';
import { useTranslation } from 'react-i18next';

import { ErrorBoundary, PageLoader, useDocumentTitle, PageTitle } from '../futon';
import { NotificationList } from '../notifications/NotificationList';
import { LoadErrorAlert } from '../relay/LoadErrorAlert';

export const Route = createFileRoute('/notifications')({
  component: NotificationsPage,
});

// NotificationsPage は、画面内の通知の一覧 (設計書 6.2)。開くと、一覧に出した未読の通知を既読にする (#2566)。
// 一覧に出なかった古い未読の通知は、ボタンでまとめて既読にできる。
function NotificationsPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('notifications.title')]);

  return (
    <Stack gap="sm">
      <Group justify="space-between">
        <PageTitle>{t('notifications.title')}</PageTitle>
        <Anchor component={Link} to="/settings/notifications" size="sm">
          {t('notifications.settings')}
        </Anchor>
      </Group>
      <ErrorBoundary fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}>
        <Suspense fallback={<PageLoader />}>
          <NotificationList first={pageSize} markRestAction pageable />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

// pageSize は、通知のページに出す通知の数。
const pageSize = 100;
