import { Alert, Anchor } from '@mantine/core';
import { Link, useRouterState } from '@tanstack/react-router';
import { Suspense, useEffect, useState, useSyncExternalStore } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';

import { ErrorBoundary } from '../futon';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import { browserStorage } from '../yunomi/volume';
import { useUnreadNotificationCount } from '../changes/DataChanges';
import type { LineupBannerQuery } from './__generated__/LineupBannerQuery.graphql';
import type { LineupBannerViewerQuery } from './__generated__/LineupBannerViewerQuery.graphql';
import {
  isLineupAlertDismissed,
  lineupDismissalsVersion,
  loadRememberedLineupAlert,
  recentLineupAlerts,
  rememberLineupAlert,
  subscribeLineupDismissals,
} from './lineupAlerts';

// systemPath は、チャンネルの変更を確認するシステムの状態の画面。開くと、お知らせを既読にする。
const systemPath = '/admin/system';

// LineupBanner は、衛星の局のラインナップがチューナーサーバーと食い違ったこと (チャンネルの変更、#1519) を、画面の上の 1 行で通知する。
// 通知は管理者にだけ届くので、管理者のときだけ読む。システムの状態の画面を開くまで、出しておく長さの間だけ出す。
export function LineupBanner() {
  const pathname = useRouterState({ select: (state) => state.location.pathname });
  // 自分のロールは、アプリの根元で読んだものを使い、問い合わせない。
  const { viewer } = useLazyLoadQuery<LineupBannerViewerQuery>(
    graphql`
      query LineupBannerViewerQuery {
        viewer {
          role
        }
      }
    `,
    {},
    { fetchPolicy: 'store-or-network' },
  );
  const admin = viewer.role === 'ADMIN';
  useEffect(() => {
    // 管理者でなくなったら、端末に保存したお知らせを消す。
    if (!admin) {
      rememberLineupAlert(browserStorage(), null);
    }
  }, [admin]);
  if (!admin || pathname === systemPath) {
    // システムの状態の画面には、同じ通知を出し、開いたら既読にする。
    return null;
  }

  // 読めなくても、本文は出す。画面を移ったら、読み直す。
  return (
    <ErrorBoundary resetKey={pathname} fallback={() => null}>
      <Suspense fallback={<RememberedLineupAlert />}>
        <LineupBannerContent />
      </Suspense>
    </ErrorBoundary>
  );
}

// RememberedLineupAlert は、サーバーの応答を待つ間、前に開いたときに出していたお知らせを出す。
export function RememberedLineupAlert() {
  const pathname = useRouterState({ select: (state) => state.location.pathname });
  const [alert] = useState(() => loadRememberedLineupAlert(browserStorage(), Date.now()));
  const login = pathname === '/login';
  useEffect(() => {
    // セッションが切れてログインし直すときは、次にログインする人が管理者とは限らないので、消しておく。
    if (login) {
      rememberLineupAlert(browserStorage(), null);
    }
  }, [login]);

  return alert === null || login || pathname === systemPath ? null : (
    <LineupAlertBar message={alert.message} />
  );
}

function LineupAlertBar({ message }: { message: string }) {
  const { t } = useTranslation();

  return (
    <Alert color="amber" mb="sm" role="status">
      {message}{' '}
      <Anchor component={Link} to={systemPath} size="sm">
        {t('notifications.lineup.open')}
      </Anchor>
    </Alert>
  );
}

// lineupBannerQuery は、お知らせに出す、まだ読んでいない通知を、新しい順に読む。システムの状態の画面が、残りを既読にするのにも使う。
export const lineupBannerQuery = graphql`
  query LineupBannerQuery {
    notifications(first: 5, unreadOnly: true, kinds: [LINEUP_CHANGED]) {
      edges {
        node {
          id
          message
          occurredAt
          readAt
        }
      }
    }
  }
`;

function LineupBannerContent() {
  // 未読の通知の数が変わったら (通知が届いたか、既読にしたら)、読み直す。画面を移るだけでは読み直さない。
  const unread = useUnreadNotificationCount();
  const data = useLazyLoadQuery<LineupBannerQuery>(
    lineupBannerQuery,
    {},
    { fetchKey: unread ?? -1, fetchPolicy: 'store-and-network' },
  );
  const [now] = useState(Date.now);
  // システムの状態の画面で既読にしたものは、読み直す前でも出さない。
  useSyncExternalStore(subscribeLineupDismissals, lineupDismissalsVersion);
  const [latest] = recentLineupAlerts(
    data.notifications.edges
      .map(({ node }) => node)
      .filter((node) => node.readAt == null && !isLineupAlertDismissed(node.id)),
    now,
  );
  useEffect(() => {
    rememberLineupAlert(browserStorage(), latest ?? null);
  }, [latest]);

  return latest === undefined ? null : <LineupAlertBar message={latest.message} />;
}
