import { Alert, Stack, Table, Text } from '@mantine/core';
import { GitCompare } from 'lucide-react';
import { useEffect, useEffectEvent, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useMutation, useRelayEnvironment } from 'react-relay';
import type { Environment } from 'relay-runtime';

import { zonedFormat, DataTable } from '../futon';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import type { LineupChangesMarkReadMutation } from './__generated__/LineupChangesMarkReadMutation.graphql';
import type { LineupChangesQuery } from './__generated__/LineupChangesQuery.graphql';
import type { LineupBannerQuery } from '../notifications/__generated__/LineupBannerQuery.graphql';
import { dismissLineupAlerts } from '../notifications/lineupAlerts';
import { lineupBannerQuery } from '../notifications/LineupBanner';
import { Section } from './Section';

const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// markAllRead は、まだ読んでいない通知を、mark ですべて既読にする。一覧に並べるのは新しい 10 件までなので、一覧の未読 listed を既読にした後、
// 画面の上のお知らせと同じ query で残りを読み、なくなるまで繰り返す。既読にした通知がまた返ったら、繰り返しても減らないので、そこでやめる。
async function markAllRead(
  environment: Environment,
  listed: readonly string[],
  mark: (ids: string[]) => Promise<void>,
): Promise<void> {
  const marked = new Set<string>();
  let unread = [...listed];
  do {
    if (unread.length > 0) {
      await mark(unread);
    }
    for (const id of unread) {
      marked.add(id);
    }
    const rest = await fetchQuery<LineupBannerQuery>(
      environment,
      lineupBannerQuery,
      {},
      { fetchPolicy: 'network-only' },
    ).toPromise();
    unread = (rest?.notifications.edges ?? [])
      .map(({ node }) => node.id)
      .filter((id) => !marked.has(id));
  } while (unread.length > 0);
}

// useLineupChanges は、チャンネルの変更の通知を、新しい順に 10 件読む。
function useLineupChanges() {
  return useLazyLoadQuery<LineupChangesQuery>(
    graphql`
      query LineupChangesQuery {
        notifications(first: 10, kinds: [LINEUP_CHANGED]) {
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
    `,
    {},
    { fetchPolicy: 'store-and-network' },
  );
}

// FirstLineupChanges は、画面のデータと同時に、通知を読み始める。何も描かず、LineupChanges が同じ読み込みを使って出す。
export function FirstLineupChanges() {
  useLineupChanges();

  return null;
}

// LineupChanges は、衛星の局のラインナップがチューナーサーバーと食い違ったという通知 (チャンネルの変更、#1519) を、新しい順に並べる。
// 開いたら、まだ読んでいない通知を、一覧に並ばない古いものも含めて既読にし、画面の上のお知らせを消す。通知がなければ、何も出さない。
export function LineupChanges() {
  const { t } = useTranslation();
  const data = useLineupChanges();
  const [markRead] = useMutation<LineupChangesMarkReadMutation>(graphql`
    mutation LineupChangesMarkReadMutation($ids: [ID!]!) {
      markNotificationsRead(ids: $ids)
    }
  `);
  const [error, setError] = useState(false);
  // marked は、開いたときの既読の処理を済ませたか。開発中の StrictMode で効果が二度走っても、一度だけ送る。
  const marked = useRef(false);
  const alerts = data.notifications.edges.map(({ node }) => node);
  const unread = alerts.filter((alert) => alert.readAt == null).map((alert) => alert.id);

  const environment = useRelayEnvironment();
  const mark = (ids: string[]) => {
    // 画面の上のお知らせは、既読にし終えるのを待たずに外す。
    dismissLineupAlerts(ids);

    return new Promise<void>((resolve, reject) =>
      markRead({
        variables: { ids },
        // 既読にしたことを手元のデータにも書き、画面の上のお知らせを消す。戻ってきたときに、既読にし直さない。
        updater: (store) => {
          const readAt = new Date().toISOString();
          for (const id of ids) {
            store.get(id)?.setValue(readAt, 'readAt');
          }
        },
        onCompleted: () => resolve(),
        onError: reject,
      }),
    );
  };
  const markUnread = useEffectEvent(() => {
    markAllRead(environment, unread, mark).catch(() => setError(true));
  });
  // 一覧の通知がどれも既読でも、並ばない古い未読が残っていることがあるので、通知があれば確認する。
  const hasAlerts = alerts.length > 0;

  useEffect(() => {
    if (marked.current || !hasAlerts) {
      return;
    }
    marked.current = true;
    markUnread();
  }, [hasAlerts]);

  if (alerts.length === 0) {
    return null;
  }

  return (
    <Section icon={GitCompare} title={t('admin.system.lineup.title')}>
      <Stack gap="xs">
        <Text size="sm" c="dimmed">
          {t('admin.system.lineup.description')}
        </Text>
        {error && (
          <Alert color="red" role="alert">
            {t('notifications.markError')}
          </Alert>
        )}
        <DataTable>
          <Table.Thead>
            <Table.Tr>
              <Table.Th>{t('admin.system.lineup.occurredAt')}</Table.Th>
              <Table.Th>{t('admin.system.lineup.message')}</Table.Th>
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {alerts.map((alert) => (
              <Table.Tr key={alert.id}>
                <Table.Td style={{ whiteSpace: 'nowrap' }}>
                  {dateTimeFormat.format(Date.parse(alert.occurredAt))}
                </Table.Td>
                <Table.Td>{alert.message}</Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </DataTable>
      </Stack>
    </Section>
  );
}
