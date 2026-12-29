import { Alert, Anchor, Button, Card, Group, Stack, Text, VisuallyHidden } from '@mantine/core';
import { BellOff } from 'lucide-react';
import { useNavigate } from '@tanstack/react-router';
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, readInlineData, useMutation, useRelayEnvironment } from 'react-relay';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';

import { useUnreadNotificationCount } from '../changes/DataChanges';
import { EmptyState, ProgramTitle, splitProgramMarks, zonedFormat, LoadMore } from '../futon';
import rowLink from '../futon/rowLink.module.css';
import { notificationPath } from './link';
import { splitMessage } from './message';
import type { NotificationListMoreQuery } from './__generated__/NotificationListMoreQuery.graphql';
import type { NotificationListQuery } from './__generated__/NotificationListQuery.graphql';
import type {
  NotificationListRow$data,
  NotificationListRow$key,
} from './__generated__/NotificationListRow.graphql';
import type { NotificationListMarkAllMutation } from './__generated__/NotificationListMarkAllMutation.graphql';
import type { NotificationListMarkReadMutation } from './__generated__/NotificationListMarkReadMutation.graphql';

const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

type Props = {
  // first は、新しいものから出す通知の数。
  first: number;
  // onNavigate は、通知が示す画面へ移るときに呼ぶ。ポップオーバーを閉じるのに使う。
  onNavigate?: () => void;
  // markRestAction は、一覧に出なかった未読の通知が残っていたら、まとめて既読にするボタンを出すかどうか (#2566)。
  // 通知のページで出す。ページより古い未読の通知は、一覧からは既読にできないからである。
  markRestAction?: boolean;
  // pageable は、「さらに読み込む」で first 件より古い通知を読めるようにするかどうか (#2544)。通知のページで使う。
  pageable?: boolean;
};

// rowFragment は、一覧の 1 件に出す通知の項目。先頭のページと続きのページで同じ項目を読む。
const rowFragment = graphql`
  fragment NotificationListRow on Notification @inline {
    id
    kind
    occurredAt
    message
    payload
    url
    externalUrl
    readAt
  }
`;

type Row = NotificationListRow$data;

// moreQuery は、続きのページ (#2544)。
const moreQuery = graphql`
  query NotificationListMoreQuery($first: Int!, $after: String!) {
    notifications(first: $first, after: $after) {
      edges {
        node {
          ...NotificationListRow
        }
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
`;

// Older は、読んだ続き。続きを読み始めたときの先頭のページの通知も持つ。
// 新しい通知が届いて先頭のページが読み直されても、先頭から外れた通知が抜けないようにするためである。
type Older = {
  rows: Row[];
  endCursor: string | null;
};

// asRead は、rows のうち未読の通知を、今既読にしたものとして返す。
function asRead(rows: Row[]): Row[] {
  const now = new Date().toISOString();

  return rows.map((row) => (row.readAt == null ? { ...row, readAt: now } : row));
}

// NotificationList は、通知の一覧 (設計書 6.2)。通知のページと、ヘッダーのベルのポップオーバー (#1086) で使う。
// 1 件ずつ既読にする手間を省くため、読み込んだら、一覧に出した未読の通知を既読にする (#2566)。
// 開いたときに未読だった通知は、既読にした後に一覧を読み直しても、開いている間は新着として示す。
export function NotificationList({
  first,
  onNavigate,
  markRestAction = false,
  pageable = false,
}: Props) {
  const { t } = useTranslation();
  // 未読の数が変わったら、一覧を読み直す (#867)。開いている間に届いた通知を出し、既読にした結果も反映する。
  const unreadChanges = useUnreadChanges();
  // markedCount は、開いたときの既読の処理を終えた回数。購読が最初の未読の数を送る前に既読にし終えると、
  // 未読の数の変化に気づけないので、終えたときにも読み直す。
  const [markedCount, setMarkedCount] = useState(0);
  const fetchKey = unreadChanges + markedCount;
  const data = useLazyLoadQuery<NotificationListQuery>(
    graphql`
      query NotificationListQuery($first: Int!) {
        unreadNotificationCount
        notifications(first: $first) {
          edges {
            node {
              ...NotificationListRow
            }
          }
          pageInfo {
            hasNextPage
            endCursor
          }
        }
      }
    `,
    { first },
    // 開くたびに既読にするので、前に開いたときの一覧を使い回さず、再取得してから出す。
    // 開いた後に読み直すときは、読み直す間も一覧を出したままにする。
    { fetchKey, fetchPolicy: fetchKey === 0 ? 'network-only' : 'store-and-network' },
  );
  const [markRead] = useMutation<NotificationListMarkReadMutation>(graphql`
    mutation NotificationListMarkReadMutation($ids: [ID!]!) {
      markNotificationsRead(ids: $ids)
    }
  `);
  const [markAll, markingAll] = useMutation<NotificationListMarkAllMutation>(graphql`
    mutation NotificationListMarkAllMutation {
      markAllNotificationsRead
    }
  `);
  const [error, setError] = useState(false);
  const environment = useRelayEnvironment();
  const firstRows = data.notifications.edges.map(({ node }) =>
    readInlineData<NotificationListRow$key>(rowFragment, node),
  );
  // older は、読んだ続き (#2544)。先頭のページの後ろに、先頭のページにない通知を並べる。
  const [older, setOlder] = useState<Older | null>(null);
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [olderError, setOlderError] = useState(false);
  // markedAll は、すべて既読にした回数。続きを読み込む間に既読にしたかを見分ける。
  const markedAll = useRef(0);
  const firstIds = new Set(firstRows.map((row) => row.id));
  const rows =
    older === null
      ? firstRows
      : [...firstRows, ...older.rows.filter((row) => !firstIds.has(row.id))];
  const nextCursor =
    older === null
      ? data.notifications.pageInfo.hasNextPage
        ? (data.notifications.pageInfo.endCursor ?? null)
        : null
      : older.endCursor;
  // loadOlder は、続きのページを読む。失敗したら、同じボタンで同じカーソルから読み直せる。
  const loadOlder = async () => {
    if (nextCursor === null) {
      return;
    }
    const marks = markedAll.current;
    setLoadingOlder(true);
    setOlderError(false);
    try {
      const page = await fetchQuery<NotificationListMoreQuery>(
        environment,
        moreQuery,
        { first, after: nextCursor },
        { fetchPolicy: 'network-only' },
      ).toPromise();
      if (page === undefined) {
        throw new Error('no data');
      }
      const next = page.notifications.edges.map(({ node }) =>
        readInlineData<NotificationListRow$key>(rowFragment, node),
      );
      const merged = [...(older?.rows ?? firstRows), ...next];
      setOlder({
        // 読み込む間にすべて既読にしたら、押したときの続きも、届いたページも、既読として出す。
        rows: marks === markedAll.current ? merged : asRead(merged),
        endCursor: page.notifications.pageInfo.hasNextPage
          ? (page.notifications.pageInfo.endCursor ?? null)
          : null,
      });
    } catch {
      setOlderError(true);
    } finally {
      setLoadingOlder(false);
    }
  };
  // marked は、開いたときの既読の処理を済ませたか。開発中の StrictMode で効果が二度走っても、一度だけ送る。
  const marked = useRef(false);
  // newIds は、開いたときに未読だった通知。既読にすると、変更の通知で一覧が読み直され、readAt が埋まるので、最初の分を保持しておく。
  const [newIds] = useState(
    () => new Set(firstRows.filter((row) => row.readAt == null).map((row) => row.id)),
  );

  // 既読にするのは、開いたときの 1 回だけにする。開いている間に届いた通知は、次に開くまで未読のまま残す。
  // 既読にするのは、一覧に出した未読の通知だけにする (#2566)。一覧に出なかった通知は、未読のまま残し、後から探せるようにする。
  useEffect(() => {
    if (marked.current) {
      return;
    }
    marked.current = true;
    if (newIds.size > 0) {
      markRead({
        variables: { ids: [...newIds] },
        onCompleted: () => setMarkedCount((n) => n + 1),
        onError: () => setError(true),
      });
    }
  }, [markRead, newIds]);

  // rest は、先頭のページより古い未読の通知の数。既読にした後に読み直すまでは、先頭のページの未読も数に入るので除く。
  // 続きに出した未読の通知は、開いたときに既読にしないので、まとめて既読にできるよう数に入れる (#2544)。
  const firstUnread = firstRows.filter((row) => row.readAt == null).length;
  const rest = Math.max(data.unreadNotificationCount - firstUnread, 0);

  return (
    <Stack gap="xs">
      {error && (
        <Alert color="red" role="alert">
          {t('notifications.markError')}
        </Alert>
      )}
      {markRestAction && rest > 0 && (
        <Group justify="space-between" wrap="nowrap">
          <Text size="sm" c="dimmed">
            {older === null
              ? t('notifications.restUnread', { count: rest })
              : t('notifications.olderUnread', { count: rest, first })}
          </Text>
          <Button
            size="xs"
            variant="default"
            loading={markingAll}
            onClick={() => {
              setError(false);
              markAll({
                variables: {},
                onCompleted: () => {
                  // 続きに出した通知は読み直さないので、既読にしたことを手元で反映する。
                  markedAll.current++;
                  setOlder((prev) => (prev === null ? null : { ...prev, rows: asRead(prev.rows) }));
                  setMarkedCount((n) => n + 1);
                },
                onError: () => setError(true),
              });
            }}
          >
            {t('notifications.markRest')}
          </Button>
        </Group>
      )}
      {rows.length === 0 ? (
        <EmptyState
          icon={BellOff}
          title={t('notifications.empty')}
          hint={t('notifications.emptyHint')}
        />
      ) : (
        rows.map((node) => {
          // 開いている間に届いた通知は、まだ未読なので、新着として示す。
          const isNew = newIds.has(node.id) || node.readAt == null;

          const path = notificationPath(node.url);
          const externalUrl = externalPage(node.externalUrl);
          const message = (
            <>
              {isNew && <VisuallyHidden>{t('notifications.new')}</VisuallyHidden>}
              <NotificationMessage message={node.message} payload={node.payload} />
            </>
          );

          return (
            <Card key={node.id} withBorder padding="xs" data-new={isNew} className={rowLink.row}>
              <Group gap="xs" wrap="nowrap" align="flex-start">
                <Text
                  size="xs"
                  c={isNew ? 'mikan' : 'dimmed'}
                  aria-hidden
                  style={{ flexShrink: 0 }}
                >
                  {isNew ? '●' : '○'}
                </Text>
                <Stack gap={2}>
                  {/* 行のどこを押しても、通知が示す画面を開く。画面がなければ外部のページを開き、どちらもなければ押せない。 */}
                  <Text size="sm" fw={isNew ? 700 : undefined}>
                    {path !== null ? (
                      <NotificationLink path={path} onNavigate={onNavigate}>
                        {message}
                      </NotificationLink>
                    ) : externalUrl !== null ? (
                      <a
                        href={externalUrl}
                        target="_blank"
                        rel="noopener noreferrer"
                        className={rowLink.link}
                      >
                        {message}
                      </a>
                    ) : (
                      message
                    )}
                  </Text>
                  <Group gap="xs">
                    <Text size="xs" c="dimmed">
                      {dateTimeFormat.format(Date.parse(node.occurredAt))}
                    </Text>
                    {path !== null && externalUrl !== null && (
                      <Anchor
                        href={externalUrl}
                        size="xs"
                        target="_blank"
                        rel="noopener noreferrer"
                        className={rowLink.control}
                      >
                        {t('notifications.openExternal')}
                      </Anchor>
                    )}
                  </Group>
                </Stack>
              </Group>
            </Card>
          );
        })
      )}
      {pageable && nextCursor !== null && (
        // 続きがあるときだけ、出している件数と「さらに読み込む」を出す (#2544)。
        <Stack gap="xs">
          <LoadMore
            shown={t('notifications.shownMore', { count: rows.length })}
            hasMore
            loading={loadingOlder}
            onLoad={() => void loadOlder()}
          />
          {olderError && (
            <Alert color="red" role="alert">
              {t('notifications.moreError')}
            </Alert>
          )}
        </Stack>
      )}
    </Stack>
  );
}

// NotificationLink は、通知が示す画面 (視聴予約の通知では、そのサービスのライブ視聴) へのリンク。押せる範囲は行全体に広げる。
function NotificationLink({
  path,
  onNavigate,
  children,
}: {
  path: string;
  onNavigate: (() => void) | undefined;
  children: ReactNode;
}) {
  const navigate = useNavigate();

  return (
    <a
      href={path}
      className={rowLink.link}
      onClick={(event) => {
        // 修飾キーを押したときや中クリックは、ブラウザに任せて新しいタブなどで開かせる。
        if (
          event.button !== 0 ||
          event.metaKey ||
          event.ctrlKey ||
          event.shiftKey ||
          event.altKey
        ) {
          return;
        }
        event.preventDefault();
        onNavigate?.();
        void navigate({ href: path });
      }}
    >
      {children}
    </a>
  );
}

// externalPage は、通知が示す外部のページ (記録した Annict や AniList のページ、#927) の URL を返す。https でなければ null を返す。
function externalPage(url: string | null | undefined): string | null {
  return url?.startsWith('https://') === true ? url : null;
}

// NotificationMessage は、通知の文。番組名は、ほかの画面と同じく、囲み文字をマークにして描く。
function NotificationMessage({ message, payload }: { message: string; payload: string }) {
  const { before, name, after } = splitMessage(message, payload);
  // マークの後ろに文が続く (「」の録画が…」など) ときは、詰まって見えないよう、マークの左と同じだけ空ける。
  const spaced = name !== undefined && after !== '' && splitProgramMarks(name).marks.length > 0;

  return (
    <>
      {before}
      {name !== undefined && <ProgramTitle name={name} />}
      {spaced && <span style={{ display: 'inline-block', width: 4 }} />}
      {after}
    </>
  );
}

// useUnreadChanges は、画面を開いてから未読の通知の数が変わった回数を返す。分からない間 (切れている間) は数えない。
function useUnreadChanges(): number {
  const unread = useUnreadNotificationCount();
  const [state, setState] = useState({ last: unread, changes: 0 });
  if (unread !== null && unread !== state.last) {
    setState({ last: unread, changes: state.last === null ? state.changes : state.changes + 1 });
  }

  return state.changes;
}
