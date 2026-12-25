import {
  Alert,
  Button,
  Card,
  Code,
  Group,
  Select,
  Stack,
  Table,
  Text,
  TextInput,
} from '@mantine/core';
import { ScrollText } from 'lucide-react';
import { createFileRoute } from '@tanstack/react-router';
import { Fragment, useDeferredValue, useState, type FormEvent } from 'react';
import { useDataChanges } from '../../changes/DataChanges';
import { EmptyState, parseUrlText, useEntryState, DataTable } from '../../futon';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';

import { AdminPage } from '../../admin/AdminPage';
import type {
  AuditEventFilter,
  auditQuery,
  auditQuery$data,
} from './__generated__/auditQuery.graphql';
import { zonedFormat } from '../../futon';

type AuditSearch = {
  // action は、操作の名前の前方一致での絞り込み。actor は、操作したユーザーの ID での絞り込み (#2146)。
  action?: string;
  actor?: string;
};

export const Route = createFileRoute('/admin/audit')({
  staticData: { settingsNav: true },
  validateSearch: (search: Record<string, unknown>): AuditSearch => {
    const action = parseUrlText(search['action'])?.trim();
    const actor = search['actor'];

    return {
      ...(action === undefined ? {} : { action }),
      ...(typeof actor === 'string' && actor !== '' ? { actor } : {}),
    };
  },
  component: AuditPage,
});

const pageSize = 50;

const dateTimeFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
});

// AuditPage は、監査ログを新しい順に見る、管理者向けの画面 (設計書 8.5、10.3)。
function AuditPage() {
  const { t } = useTranslation();

  return (
    <AdminPage title={t('admin.audit.title')}>
      <AuditLog />
    </AdminPage>
  );
}

const query = graphql`
  query auditQuery($first: Int!, $after: String, $filter: AuditEventFilter) {
    auditEvents(first: $first, after: $after, filter: $filter) {
      edges {
        node {
          id
          occurredAt
          actor {
            type
            user {
              username
              displayName
            }
            role
          }
          action
          targetType
          targetId
          summary
          sourceIp
          userAgent
        }
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
    users {
      id
      username
      displayName
    }
  }
`;

type AuditEvent = auditQuery$data['auditEvents']['edges'][number]['node'];

function AuditLog() {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  // filter は、いま一覧に使っている絞り込み。戻ったときや開き直したときに保つよう、URL のクエリから決める。
  // 入力の途中では変えず、絞り込むボタンで、履歴を積まずにクエリを置き換える。
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  // 読み直す間も、いまの一覧を出したままにするよう、一覧には遅らせたクエリを使う。
  const listSearch = useDeferredValue(search);
  const filter: AuditEventFilter = {
    actionPrefix: listSearch.action ?? null,
    actorUserId: listSearch.actor ?? null,
  };
  const filterKey = JSON.stringify(filter);
  const [actionPrefix, setActionPrefix] = useState(search.action ?? '');
  const [actor, setActor] = useState<string | null>(search.actor ?? null);
  // 上のメニューから開き直すなど、入力の外でクエリが変わったら、入力をそれに合わせる。
  const searchKey = JSON.stringify([search.action, search.actor]);
  const [syncedKey, setSyncedKey] = useState(searchKey);
  if (searchKey !== syncedKey) {
    setSyncedKey(searchKey);
    setActionPrefix(search.action ?? '');
    setActor(search.actor ?? null);
  }
  // 監査ログに残る操作があったら、最初のページを読み直す (#869)。
  const adminChanges = useDataChanges(['ADMIN']);
  const data = useLazyLoadQuery<auditQuery>(
    query,
    { first: pageSize, after: null, filter },
    { fetchKey: adminChanges, fetchPolicy: 'store-and-network' },
  );
  // more は、続きの読み込みで足した記録と、その次のカーソル。絞り込みを変えたら破棄する。
  // 記録が増えて最初のページを読み直したときも破棄する。残すと、最初のページからこぼれた記録が、どちらにも出なくなる。
  // ほかの画面から戻ったときも同じ所まで出すよう、履歴の項目に残す (#2146)。
  const [more, setMore] = useEntryState<{
    filter: string;
    changes: number;
    nodes: AuditEvent[];
    next: string | null;
  } | null>('more', null);
  const [loadingMore, setLoadingMore] = useState(false);
  // failedKey は、続きの読み込みに失敗したときの pageKey。絞り込みを変えるか、最初のページを読み直したら、
  // 前の失敗を出し続けないよう破棄する。
  const pageKey = `${filterKey}:${adminChanges}`;
  const [failedKey, setFailedKey] = useState<string | null>(null);
  if (failedKey !== null && failedKey !== pageKey) {
    setFailedKey(null);
  }
  const extra = more?.filter === filterKey && more.changes === adminChanges ? more : null;
  const next = extra !== null ? extra.next : (data.auditEvents.pageInfo.endCursor ?? null);
  const hasMore = extra !== null ? extra.next !== null : data.auditEvents.pageInfo.hasNextPage;
  const events = [...data.auditEvents.edges.map((edge) => edge.node), ...(extra?.nodes ?? [])];
  const [expanded, setExpanded] = useState<string | null>(null);

  const apply = (event: FormEvent) => {
    event.preventDefault();
    const prefix = actionPrefix.trim();
    void navigate({
      replace: true,
      search: {
        ...(prefix === '' ? {} : { action: prefix }),
        ...(actor === null ? {} : { actor }),
      },
    });
  };
  const loadMore = async () => {
    setLoadingMore(true);
    setFailedKey(null);
    try {
      const page = await fetchQuery<auditQuery>(environment, query, {
        first: pageSize,
        after: next,
        filter,
      }).toPromise();
      if (page !== undefined) {
        setMore({
          filter: filterKey,
          changes: adminChanges,
          nodes: [...(extra?.nodes ?? []), ...page.auditEvents.edges.map((edge) => edge.node)],
          next: page.auditEvents.pageInfo.hasNextPage
            ? (page.auditEvents.pageInfo.endCursor ?? null)
            : null,
        });
      }
    } catch {
      setFailedKey(pageKey);
    } finally {
      setLoadingMore(false);
    }
  };

  const actorName = (event: AuditEvent) => {
    if (event.actor.type === 'system') {
      return t('admin.audit.system', { role: event.actor.role ?? '-' });
    }
    if (event.actor.user == null) {
      return t('admin.audit.deletedUser');
    }

    return `${event.actor.user.displayName} (@${event.actor.user.username})`;
  };

  return (
    <Stack gap="md">
      <Card withBorder>
        <form onSubmit={apply}>
          <Group gap="xs" align="flex-end">
            <TextInput
              size="xs"
              label={t('admin.audit.actionPrefix')}
              placeholder={t('admin.audit.actionPrefixPlaceholder')}
              value={actionPrefix}
              onChange={(event) => setActionPrefix(event.currentTarget.value)}
            />
            <Select
              size="xs"
              w={220}
              label={t('admin.audit.actor')}
              placeholder={t('admin.audit.anyActor')}
              clearable
              data={data.users.map((user) => ({
                value: user.id,
                label: `${user.displayName} (@${user.username})`,
              }))}
              value={actor}
              onChange={setActor}
            />
            <Button type="submit" size="compact-sm">
              {t('admin.audit.filter')}
            </Button>
          </Group>
        </form>
      </Card>

      {/* 空のときは、空の表示だけを出す。カードで囲むと、枠が二重になる。 */}
      {events.length === 0 ? (
        <EmptyState
          icon={ScrollText}
          title={t('admin.audit.empty')}
          hint={t('admin.audit.emptyHint')}
        />
      ) : (
        <Card withBorder>
          <Table.ScrollContainer minWidth={720}>
            <DataTable fz="sm" verticalSpacing={4} styles={{ td: { whiteSpace: 'nowrap' } }}>
              <Table.Thead>
                <Table.Tr>
                  <Table.Th>{t('admin.audit.occurredAt')}</Table.Th>
                  <Table.Th>{t('admin.audit.actor')}</Table.Th>
                  <Table.Th>{t('admin.audit.action')}</Table.Th>
                  <Table.Th>{t('admin.audit.target')}</Table.Th>
                  <Table.Th>{t('admin.audit.source')}</Table.Th>
                  <Table.Th />
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {events.map((event) => (
                  <Fragment key={event.id}>
                    <Table.Tr data-audit={event.action}>
                      <Table.Td>{dateTimeFormat.format(Date.parse(event.occurredAt))}</Table.Td>
                      <Table.Td>{actorName(event)}</Table.Td>
                      <Table.Td>
                        <Text size="sm" ff="monospace">
                          {event.action}
                        </Text>
                      </Table.Td>
                      <Table.Td>
                        <Text size="xs" ff="monospace">
                          {event.targetId == null
                            ? event.targetType
                            : `${event.targetType}:${event.targetId}`}
                        </Text>
                      </Table.Td>
                      <Table.Td>{event.sourceIp ?? '-'}</Table.Td>
                      <Table.Td>
                        <Button
                          size="compact-xs"
                          variant="subtle"
                          aria-expanded={expanded === event.id}
                          onClick={() => setExpanded(expanded === event.id ? null : event.id)}
                        >
                          {t('admin.audit.details')}
                        </Button>
                      </Table.Td>
                    </Table.Tr>
                    {expanded === event.id && (
                      <Table.Tr>
                        <Table.Td colSpan={6}>
                          <Stack gap={4}>
                            <Code block>{formatSummary(event.summary)}</Code>
                            {event.userAgent != null && event.userAgent !== '' && (
                              <Text size="xs" c="dimmed">
                                {t('admin.audit.userAgent', { userAgent: event.userAgent })}
                              </Text>
                            )}
                            {event.actor.type !== 'system' &&
                              event.sourceIp == null &&
                              (event.userAgent == null || event.userAgent === '') && (
                                <Text size="xs" c="dimmed">
                                  {t('admin.audit.clientInfoAbsent')}
                                </Text>
                              )}
                          </Stack>
                        </Table.Td>
                      </Table.Tr>
                    )}
                  </Fragment>
                ))}
              </Table.Tbody>
            </DataTable>
          </Table.ScrollContainer>
        </Card>
      )}

      {failedKey === pageKey && (
        <Alert color="red" role="alert">
          {t('admin.audit.moreError')}
        </Alert>
      )}
      {hasMore && (
        <Group>
          <Button size="compact-sm" variant="default" loading={loadingMore} onClick={loadMore}>
            {t('admin.audit.more')}
          </Button>
        </Group>
      )}
    </Stack>
  );
}

// formatSummary は、変更の要約 (JSON の文字列) を、読みやすく字下げする。JSON でなければ、そのまま返す。
function formatSummary(summary: string): string {
  try {
    return JSON.stringify(JSON.parse(summary), null, 2);
  } catch {
    return summary;
  }
}
