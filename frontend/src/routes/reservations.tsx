import {
  ActionIcon,
  Alert,
  Badge,
  Box,
  Button,
  Checkbox,
  CloseButton,
  Group,
  Menu,
  Modal,
  Stack,
  Tabs,
  Text,
  Tooltip,
} from '@mantine/core';
import {
  CalendarCheck,
  CalendarX,
  CirclePause,
  CirclePlay,
  CircleStop,
  Clock,
  EllipsisVertical,
  ListChecks,
  PencilLine,
  Plus,
  SlidersHorizontal,
  Trash2,
  TriangleAlert,
  type LucideIcon,
  Video,
  Bell,
  CopyX,
  Star,
  Users,
} from 'lucide-react';
import { createFileRoute, Link } from '@tanstack/react-router';
import { startTransition, Suspense, useDeferredValue, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useMutation, useRelayEnvironment } from 'react-relay';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import { LoadErrorAlert } from '../relay/LoadErrorAlert';

import { useDataChanges } from '../changes/DataChanges';
import type { DataChannel } from '../changes/dataChanges';
import {
  EmptyState,
  ErrorBoundary,
  PageLoader,
  ProgramTitle,
  toHalfWidth,
  useDocumentTitle,
  useEntryState,
  LoadMore,
  PageTitle,
} from '../futon';
import { broadcastDay, dateOf } from '../guide/layout';
import { RecordingStateBadge } from '../recordings/RecordingStateBadge';
import { StopRecordingDialog } from '../recordings/StopRecordingDialog';
import { groupByDay, needsAttention } from '../reservations/timeline';
import type { reservationsDeleteManyMutation } from './__generated__/reservationsDeleteManyMutation.graphql';
import type { reservationsDeleteMutation } from './__generated__/reservationsDeleteMutation.graphql';
import type { reservationsEnableMutation } from './__generated__/reservationsEnableMutation.graphql';
import type { reservationsSetManyEnabledMutation } from './__generated__/reservationsSetManyEnabledMutation.graphql';
import type {
  ReservationKind,
  reservationsQuery,
  reservationsQuery$data,
} from './__generated__/reservationsQuery.graphql';
import { ReservationSettingsDialog } from '../reservations/ReservationSettingsDialog';
import { ServiceLabel } from '../guide/ServiceLabel';
import { WatchReservationList } from '../watch/WatchReservationList';
import { SkippedDuplicateList } from '../reservations/SkippedDuplicateList';
import { AnimeFollowingWatchingList } from '../reservations/AnimeFollowingWatchingList';
import { AnimeWishlistList } from '../reservations/AnimeWishlistList';
import type { reservationsWishlistTabQuery } from './__generated__/reservationsWishlistTabQuery.graphql';
import { TimeReservationDialog } from '../reservations/TimeReservationDialog';
import classes from './reservations.module.css';
import { ConflictCompareLink } from '../reservations/ConflictCompareLink';
import { ReservationPeers } from '../reservations/ReservationPeers';
import { useNowAt, zonedFormat } from '../futon';

// query は、時間帯に重なる予約を取る。続きは、同じ時間帯と状態で、カーソルから読む。
const query = graphql`
  query reservationsQuery(
    $from: Time!
    $to: Time!
    $states: [AssignmentState!]
    $kinds: [ReservationKind!]
    $rule: ID
    $ruleId: ID!
    $withRule: Boolean!
    $first: Int!
    $after: String
  ) {
    viewer {
      role
    }
    # 絞り込んでいるルールの名前を出す。
    ruleFilter: node(id: $ruleId) @include(if: $withRule) {
      __typename
      ... on Rule {
        name
      }
    }
    reservations(
      from: $from
      to: $to
      states: $states
      kinds: $kinds
      rule: $rule
      first: $first
      after: $after
    ) {
      edges {
        node {
          id
          kind
          name
          startAt
          endAt
          enabled
          disabledReason
          disabledService {
            name
          }
          service {
            name
            logoUrl
            channelType {
              type
            }
          }
          assignment {
            state
            tuner
            plannedStartAt
            plannedEndAt
            ...ReservationPeers_assignment
          }
        }
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
`;

type ReservationsSearch = {
  // watch は、録画予約の代わりに、視聴予約の一覧を出すかどうか (設計書 4.8)。
  watch?: boolean;
  // skipped は、録画予約の代わりに、重複の回避で予約しなかった番組の一覧を出すかどうか (設計書 4.4、#469)。
  skipped?: boolean;
  // wishlist は、録画予約の代わりに、見たいリストの作品の放送の候補を出すかどうか (設計書 3.8、#928)。
  wishlist?: boolean;
  // following は、録画予約の代わりに、フォロー中の人が見ている作品の放送の候補を出すかどうか (設計書 3.8、#1968)。
  following?: boolean;
  // time は、録画予約のうち、時刻予約だけを、期間を区切らずに出すかどうか (#2558)。
  time?: boolean;
  // problems は、録画が欠ける見込みの予約だけを出すかどうか。
  problems?: boolean;
  // rule は、このルールに一致した予約だけを出すときの、ルールの ID (#468)。
  rule?: string;
};

export const Route = createFileRoute('/reservations')({
  validateSearch: (search: Record<string, unknown>): ReservationsSearch => ({
    ...(search['watch'] === true ? { watch: true } : {}),
    ...(search['skipped'] === true ? { skipped: true } : {}),
    ...(search['wishlist'] === true ? { wishlist: true } : {}),
    ...(search['following'] === true ? { following: true } : {}),
    ...(search['time'] === true ? { time: true } : {}),
    ...(search['problems'] === true ? { problems: true } : {}),
    ...(typeof search['rule'] === 'string' && search['rule'] !== ''
      ? { rule: search['rule'] }
      : {}),
  }),
  component: ReservationsPage,
});

const hour = 3_600_000;
// rangeDays は、一覧に出す、いまからの日数。
const rangeDays = 8;
// timeRangeYears は、時刻予約のタブで、期間を区切らずに出すための、いまからの年数 (#2558)。
// 録画の一覧は 8 日間に限るので、その先に作った時刻予約はこのタブで確認する。
const timeRangeYears = 10;
// pageSize は、1 回に取る件数。一度に並べすぎないよう、続きは「さらに読み込む」で足す。
const pageSize = 25;
// nowMaxWaitMs は、予約の始まりと終わりのほかに、今の時刻を確認し直す間隔の上限。
const nowMaxWaitMs = 5 * 60_000;

// reservationChannels は、予約の一覧に関わるデータの種類。変わったら、一覧を読み直す。
const reservationChannels: readonly DataChannel[] = [
  'RESERVATIONS',
  'ASSIGNMENTS',
  'RESERVATION_CONFLICTS',
];

const dayFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
});
// rangeFormat は、一覧が出す期間の端の日時。
const rangeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
const timeFormat = zonedFormat({
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// kinds は、予約の種類ごとの、行の先頭のアイコンと名前。ルール予約とそれ以外の予約を見分けられるようにする。
// ルール予約は、ルールの画面と同じアイコンにする。
const kinds: Record<
  string,
  {
    icon: LucideIcon;
    key: 'reservations.kind.PROGRAM' | 'reservations.kind.TIME' | 'reservations.kind.RULE';
  }
> = {
  PROGRAM: { icon: CalendarCheck, key: 'reservations.kind.PROGRAM' },
  TIME: { icon: Clock, key: 'reservations.kind.TIME' },
  RULE: { icon: ListChecks, key: 'reservations.kind.RULE' },
};

type Reservation = reservationsQuery$data['reservations']['edges'][number]['node'];
// Listed は、一覧に並べる予約と、数にした始まりと終わりの時刻。描くたびに作り直しても行を描き直さないよう、
// 時刻を足した新しいオブジェクトではなく、読み込んだままの予約を持つ。
type Listed = { reservation: Reservation; startMs: number; endMs: number };

// ReservationsPage は、終わっていない予約の一覧 (設計書 10.3)。放送中の予約を先頭に、続けて日ごとに並べる。
// 終わった予約は出さない。録画の結果は、録画の画面で見る。
function ReservationsPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('reservations.title')]);
  // 画面を開いた時刻から数える。放送中の予約も、終わる前なので時間帯に重なって入る。
  // 読み込みの間に子は描き直されて state を失うので、時間帯は、待たない親で決める。
  // ほかの画面から戻ったときは、読み込んだ続きと同じ時間帯で出すよう、履歴の項目に残した時間帯を使う (#2146)。
  const [range] = useEntryState('range', () => {
    const now = Date.now();

    return {
      now,
      from: new Date(now).toISOString(),
      to: new Date(now + rangeDays * 24 * hour).toISOString(),
    };
  });

  // 時刻予約のタブは、期間を区切らずに、これからの時刻予約をすべて出す (#2558)。
  const [timeRange] = useEntryState('timeRange', () => {
    const now = Date.now();

    return {
      now,
      from: new Date(now).toISOString(),
      to: new Date(now + timeRangeYears * 366 * 24 * hour).toISOString(),
    };
  });

  const { watch, skipped, wishlist, following, time } = Route.useSearch();
  const tab =
    watch === true
      ? 'watch'
      : time === true
        ? 'time'
        : skipped === true
          ? 'skipped'
          : wishlist === true
            ? 'wishlist'
            : following === true
              ? 'following'
              : 'recording';
  const navigate = Route.useNavigate();

  return (
    <Stack gap="sm">
      <PageTitle>{t('reservations.title')}</PageTitle>
      {/* 録画予約は家族で共有し、視聴予約はユーザーごとのものなので、タブで分ける (設計書 4.8)。 */}
      <Tabs
        value={tab}
        onChange={(value) =>
          void navigate({
            search:
              value === 'watch'
                ? { watch: true }
                : value === 'time'
                  ? { time: true }
                  : value === 'skipped'
                    ? { skipped: true }
                    : value === 'wishlist'
                      ? { wishlist: true }
                      : value === 'following'
                        ? { following: true }
                        : {},
          })
        }
      >
        <Tabs.List>
          <Tabs.Tab value="recording" leftSection={<Video size={16} aria-hidden />}>
            {t('reservations.tab')}
          </Tabs.Tab>
          <Tabs.Tab value="time" leftSection={<Clock size={16} aria-hidden />}>
            {t('reservations.timeTab')}
          </Tabs.Tab>
          <Tabs.Tab value="watch" leftSection={<Bell size={16} aria-hidden />}>
            {t('watch.tab')}
          </Tabs.Tab>
          <Tabs.Tab value="skipped" leftSection={<CopyX size={16} aria-hidden />}>
            {t('reservations.skipped.tab')}
          </Tabs.Tab>
          {/* 見たいリストのタブは、管理者がアニメの結びつきを有効にしているときだけ出す (設計書 3.8)。 */}
          <ErrorBoundary fallback={() => null}>
            <Suspense fallback={null}>
              <WishlistTab />
            </Suspense>
          </ErrorBoundary>
        </Tabs.List>
      </Tabs>
      <ErrorBoundary
        // タブを切り替えたら、前のタブの失敗を解除し、選んだタブの一覧を読む (#2555)。
        resetKey={tab}
        fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}
      >
        <Suspense fallback={<PageLoader />}>
          {tab === 'watch' ? (
            <WatchReservationList />
          ) : tab === 'time' ? (
            // タブを切り替えたら、読んだ続きと選んだ予約を引き継がないよう、作り直す (#2558)。
            <Reservations key="time" range={timeRange} kinds={['TIME']} />
          ) : tab === 'skipped' ? (
            <SkippedDuplicateList />
          ) : tab === 'wishlist' ? (
            <AnimeWishlistList />
          ) : tab === 'following' ? (
            <AnimeFollowingWatchingList />
          ) : (
            <Reservations key="recording" range={range} />
          )}
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

// WishlistTab は、見たいリストの作品の放送の候補のタブ (#928) と、フォロー中の人が見ている作品のタブ (#1968)。
// 管理者がアニメの結びつきを無効にしていれば出さない。
function WishlistTab() {
  const { t } = useTranslation();
  const data = useLazyLoadQuery<reservationsWishlistTabQuery>(
    graphql`
      query reservationsWishlistTabQuery {
        animeRecordSettings {
          enabled
        }
      }
    `,
    {},
    { fetchPolicy: 'store-or-network' },
  );
  if (!data.animeRecordSettings.enabled) {
    return null;
  }

  return (
    <>
      <Tabs.Tab value="wishlist" leftSection={<Star size={16} aria-hidden />}>
        {t('reservations.wishlist.tab')}
      </Tabs.Tab>
      {/* フォロー中の人が見ている作品も、見たいリストと一緒に取り込むので、同じときだけ出す (#1968)。 */}
      <Tabs.Tab value="following" leftSection={<Users size={16} aria-hidden />}>
        {t('reservations.following.tab')}
      </Tabs.Tab>
    </>
  );
}

// Reservations は、録画予約の一覧。kinds を渡すと、その種類の予約だけを出す (時刻予約のタブ。#2558)。
function Reservations({
  range,
  kinds,
}: {
  range: { now: number; from: string; to: string };
  kinds?: readonly ReservationKind[];
}) {
  const { t } = useTranslation();
  const navigate = Route.useNavigate();
  const search = Route.useSearch();
  // 絞り込みを変えて読み直す間も、画面全体を読み込み中にせず、前の絞り込みの一覧を出したままにする。
  // 一覧と続きの読み込みは、読み終えた絞り込み (problems と rule) に合わせる。
  const problems = useDeferredValue(search.problems ?? false);
  const rule = useDeferredValue(search.rule);
  const filtering = problems !== (search.problems ?? false) || rule !== search.rule;
  // removed は、この画面で消した予約。一覧を再取得せずに反映し、読み込んだ続きを破棄しない。
  const [removed, setRemoved] = useState<ReadonlySet<string>>(new Set());
  const variables = {
    from: range.from,
    to: range.to,
    states: problems ? (['PARTIAL', 'CONFLICT'] as const) : null,
    kinds: kinds ?? null,
    rule: rule ?? null,
    ruleId: rule ?? '',
    withRule: rule !== undefined,
  };
  // changes は、予約、割り当て、競合が、ほかの端末や neko で変わるたびに変わる (#503)。変わったら読み直す。
  const changes = useDataChanges(reservationChannels);
  // filterKey は、絞り込みの組。変わったら、読み込んだ続きを破棄する。データが変わったときも、続きは古くなるので破棄する。
  // 時間帯と予約の種類も含め、タブをまたいで続きを使わないようにする (#2558)。
  const filterKey = `${range.from}:${range.to}:${kinds?.join(',') ?? ''}:${problems}:${rule ?? ''}:${changes}`;
  // fetchKey を変えると、読み直す。時刻予約を作った後に、一覧に足すのに使う。読み直す間も一覧を出したままにするため、transition の中で変える。
  const [fetchKey, setFetchKey] = useState(0);
  // creatingTime は、時刻予約を作るダイアログを出しているかどうか。
  const [creatingTime, setCreatingTime] = useState(false);
  const data = useLazyLoadQuery<reservationsQuery>(
    query,
    { ...variables, first: pageSize, after: null },
    { fetchKey: `${fetchKey}:${changes}`, fetchPolicy: 'store-and-network' },
  );
  const environment = useRelayEnvironment();
  // more は、続きの読み込みで足した予約と、その次のカーソル。絞り込みを変えたら破棄する。
  // ほかの画面から戻ったときも同じ所まで出すよう、履歴の項目に残す (#2146)。
  const [more, setMore] = useEntryState<{
    key: string;
    nodes: Reservation[];
    next: string | null;
  } | null>('more', null);
  const [loadingMore, setLoadingMore] = useState(false);
  // failedKey は、続きの読み込みに失敗したときの filterKey。絞り込みを変えたら、前の失敗を出し続けないよう破棄する。
  const [failedKey, setFailedKey] = useState<string | null>(null);
  if (failedKey !== null && failedKey !== filterKey) {
    setFailedKey(null);
  }
  // reloads は、一覧を読み直した回数。続きを読み込む間に読み直したら、読み込んだ続きを破棄する。
  const reloads = useRef(0);
  // reload は、一覧を読み直す。時刻予約を作ったり時刻を変えたりすると、並びと割り当てが変わる。
  // 読み込んだ続きは、読み直しで並びが変わるので破棄する。続きの読み込みの失敗も消す。
  const reload = () => {
    reloads.current++;
    setMore(null);
    setFailedKey(null);
    startTransition(() => setFetchKey((key) => key + 1));
  };
  const extra = more?.key === filterKey ? more : null;
  // setEnabled は、この画面で有効かどうかを切り替えた予約を、一覧に反映する。最初のページの予約は、切り替えの応答で
  // Relay のストアが変わるので、そのまま出る。続きで読んだ予約は、ストアから読まないので、ここで書き換える。
  // 読み直した値より古い値を上から重ねないよう、別に保持しておかない (#1425)。
  const setEnabled = (id: string, enabled: boolean) =>
    setMore((current) =>
      current === null
        ? current
        : {
            ...current,
            nodes: current.nodes.map((node) => (node.id === id ? { ...node, enabled } : node)),
          },
    );
  const next = extra !== null ? extra.next : (data.reservations.pageInfo.endCursor ?? null);
  const hasMore = extra !== null ? extra.next !== null : data.reservations.pageInfo.hasNextPage;
  const loadMore = async () => {
    const reloaded = reloads.current;
    setLoadingMore(true);
    setFailedKey(null);
    // try の中に条件式や finally を書くと、React Compiler がこのコンポーネントの最適化を諦め、予約を選ぶたびにすべての行を描き直す。
    let page: reservationsQuery$data | undefined;
    try {
      page = await fetchQuery<reservationsQuery>(environment, query, {
        ...variables,
        first: pageSize,
        after: next,
      }).toPromise();
    } catch {
      if (reloaded === reloads.current) {
        setFailedKey(filterKey);
      }
    }
    setLoadingMore(false);
    if (page === undefined || reloaded !== reloads.current) {
      return;
    }
    const { edges, pageInfo } = page.reservations;
    // 読み込む間に切り替えた有効と無効を戻さないよう、押したときの続きではなく、今の続きに足す。
    // 読み込む間に続きを破棄していたら、間の予約が抜けるので足さない。
    setMore((current) => {
      const shown = current?.key === filterKey ? current : null;
      if (shown?.next !== extra?.next) {
        return current;
      }

      return {
        key: filterKey,
        nodes: [...(shown?.nodes ?? []), ...edges.map((edge) => edge.node)],
        next: pageInfo.hasNextPage ? (pageInfo.endCursor ?? null) : null,
      };
    });
  };
  const [deleting, setDeleting] = useState<Reservation | null>(null);
  // dialog は、行のメニューから開いたダイアログと、その予約。読み直しで行が外れたり、放送が始まって別の見出しの下へ移ったりしても、
  // 入力を失わないよう、行ではなくここで持つ。
  const [dialog, setDialog] = useState<{ kind: RowDialog; reservation: Reservation } | null>(null);
  const openDialog = (kind: RowDialog, reservation: Reservation) =>
    setDialog({ kind, reservation });
  const canEdit = data.viewer.role !== 'VIEWER';
  // selecting は、まとめて操作する予約を選んでいるかどうか。selected は、選んだ予約の ID (#471)。
  const [selecting, setSelecting] = useState(false);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const loaded: Listed[] = [
    ...data.reservations.edges.map((edge) => edge.node),
    ...(extra?.nodes ?? []),
  ]
    .filter((reservation) => !removed.has(reservation.id))
    .map((reservation) => ({
      reservation,
      startMs: Date.parse(reservation.startAt),
      endMs: Date.parse(reservation.endAt),
    }));
  // 問い合わせる時間帯は開いた時刻で決めたまま、放送中や録画中は、予約の始まりと終わりの時刻に今の時刻で決め直す (#2556)。
  const list = useRef<HTMLDivElement | null>(null);
  const now = useNowAt(
    loaded.flatMap(({ reservation }) => [reservation.startAt, reservation.endAt]),
    nowMaxWaitMs,
    list,
  );
  // 開いたまま終わりを過ぎた予約は終わっていない予約の一覧なので出さず、件数やまとめての操作にも含めない (#2556)。
  const reservations = loaded.filter(({ endMs }) => endMs > now);
  // isRecording は、予約がいま録画中かどうか。録画中の予約は録画を止めないよう選べない (#471)。
  // 選んだ後に録画が始まった予約も、まとめての操作の対象から外す (#2556)。
  const isRecording = ({ reservation, startMs }: Listed) =>
    startMs <= now && reservation.enabled && reservation.assignment.state !== 'CONFLICT';
  // targets は、まとめて操作する予約の ID。選んだ予約のうち、いま一覧に出しているものだけにする。
  // 選んだ後に絞り込みを変えたり、行を個別に消したりしても、見えていない予約を操作しないためである。
  const targets = reservations
    .filter((item) => selected.has(item.reservation.id) && !isRecording(item))
    .map(({ reservation }) => reservation.id);
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const [bulkResult, setBulkResult] = useState<{
    action: 'enabled' | 'disabled' | 'deleted';
    processed: number;
    skipped: number;
  } | null>(null);
  const [bulkError, setBulkError] = useState(false);
  const [setManyEnabled, settingMany] = useMutation<reservationsSetManyEnabledMutation>(graphql`
    mutation reservationsSetManyEnabledMutation($ids: [ID!]!, $enabled: Boolean!) {
      setReservationsEnabled(ids: $ids, enabled: $enabled) {
        processed
        skipped
      }
    }
  `);
  const [deleteMany, deletingMany] = useMutation<reservationsDeleteManyMutation>(graphql`
    mutation reservationsDeleteManyMutation($ids: [ID!]!) {
      deleteReservations(ids: $ids) {
        processed
        skipped
      }
    }
  `);
  const toggleSelected = (id: string) =>
    setSelected((current) => {
      const next = new Set(current);
      if (!next.delete(id)) {
        next.add(id);
      }

      return next;
    });
  // finishBulk は、まとめて行った操作を終える。ルール予約は消さずに無効にし、録画中の予約は飛ばすので、一覧は読み直す。
  const finishBulk = (
    action: 'enabled' | 'disabled' | 'deleted',
    result: { processed: number; skipped: number },
  ) => {
    setBulkResult({ action, ...result });
    setSelecting(false);
    setSelected(new Set());
    setConfirmingDelete(false);
    reload();
  };
  // startBulk は、まとめての操作を送る前に、前の操作の結果を消す。残すと、次の操作の結果と並び、どちらの結果か見分けられない。
  const startBulk = () => {
    setBulkError(false);
    setBulkResult(null);
  };
  const bulkFailed = () => {
    setConfirmingDelete(false);
    setBulkError(true);
  };
  const setEnabledMany = (enabled: boolean) => {
    startBulk();
    setManyEnabled({
      variables: { ids: targets, enabled },
      onCompleted: (response, errors) =>
        errors != null && errors.length > 0
          ? bulkFailed()
          : finishBulk(enabled ? 'enabled' : 'disabled', response.setReservationsEnabled),
      onError: bulkFailed,
    });
  };
  const removeMany = () => {
    startBulk();
    deleteMany({
      variables: { ids: targets },
      onCompleted: (response, errors) =>
        errors != null && errors.length > 0
          ? bulkFailed()
          : finishBulk('deleted', response.deleteReservations),
      onError: bulkFailed,
    });
  };
  // 放送中の予約は、日付の見出しの前にまとめる。始まった日が前の日でも、いま録っていると分かるようにする。
  const onAir = reservations.filter(({ startMs }) => startMs <= now);
  const groups = groupByDay(reservations.filter(({ startMs }) => startMs > now));
  const attention = reservations.filter(({ reservation }) =>
    needsAttention(reservation.assignment.state, reservation.enabled),
  ).length;
  const row = (item: Listed) => (
    <ReservationRow
      key={item.reservation.id}
      {...item}
      onAir={item.startMs <= now}
      canEdit={canEdit}
      selecting={selecting}
      checked={selected.has(item.reservation.id) && !isRecording(item)}
      onChanged={setEnabled}
      onOpen={openDialog}
      onDelete={setDeleting}
      onToggle={toggleSelected}
    />
  );

  return (
    // 時刻が進んで押していた操作が消えたら、フォーカスをここへ戻す (#2556)。
    <Stack ref={list} tabIndex={-1} style={{ outline: 'none' }}>
      <Group justify="space-between" wrap="wrap">
        {/* 欠ける見込みの予約があることと、それだけに絞ることを、1 つのボタンで示す。件数は、絞っていない間だけ添える。 */}
        <Button
          size="xs"
          variant={search.problems === true ? 'light' : 'default'}
          aria-pressed={search.problems === true}
          leftSection={
            <TriangleAlert
              size={14}
              aria-hidden
              color={attention > 0 ? 'var(--mantine-color-amber-text)' : undefined}
            />
          }
          rightSection={
            !problems &&
            attention > 0 && (
              <Badge
                size="sm"
                color="amber"
                variant="light"
                aria-label={t('reservations.attention', { count: attention })}
              >
                {attention}
              </Badge>
            )
          }
          onClick={() =>
            void navigate({
              search: (prev) => ({
                ...prev,
                problems: prev.problems === true ? undefined : true,
              }),
            })
          }
        >
          {t('reservations.filter.problems')}
        </Button>
        {rule !== undefined && (
          // Pill の消すボタンは、キーボードと読み上げから隠れるので、CloseButton を添える。
          <Badge
            size="lg"
            variant="light"
            color="gray"
            tt="none"
            rightSection={
              <CloseButton
                size="xs"
                aria-label={t('reservations.filter.clearRule')}
                onClick={() => void navigate({ search: (prev) => ({ ...prev, rule: undefined }) })}
              />
            }
          >
            {t('reservations.filter.rule', {
              name:
                data.ruleFilter?.__typename === 'Rule'
                  ? data.ruleFilter.name
                  : t('reservations.filter.unknownRule'),
            })}
          </Badge>
        )}
        {canEdit && (
          <Group gap="xs">
            {reservations.length > 0 && (
              <Button
                size="xs"
                variant={selecting ? 'light' : 'default'}
                leftSection={<ListChecks size={14} aria-hidden />}
                onClick={() => {
                  setSelecting(!selecting);
                  setSelected(new Set());
                }}
              >
                {t(selecting ? 'reservations.selectDone' : 'reservations.select')}
              </Button>
            )}
            <Button
              size="xs"
              variant="default"
              leftSection={<Plus size={14} aria-hidden />}
              onClick={() => setCreatingTime(true)}
            >
              {t('reservations.time.open')}
            </Button>
          </Group>
        )}
      </Group>
      {selecting && (
        <Group gap="xs">
          <Button
            size="xs"
            variant="default"
            disabled={targets.length === 0}
            loading={settingMany}
            onClick={() => setEnabledMany(true)}
          >
            {t('reservations.enableSelected', { count: targets.length })}
          </Button>
          <Button
            size="xs"
            variant="default"
            disabled={targets.length === 0}
            loading={settingMany}
            onClick={() => setEnabledMany(false)}
          >
            {t('reservations.disableSelected', { count: targets.length })}
          </Button>
          <Button
            size="xs"
            color="red"
            variant="light"
            leftSection={<Trash2 size={14} aria-hidden />}
            disabled={targets.length === 0}
            onClick={() => setConfirmingDelete(true)}
          >
            {t('reservations.deleteSelected', { count: targets.length })}
          </Button>
        </Group>
      )}
      {bulkResult !== null && (
        <Alert color="teal" role="status" withCloseButton onClose={() => setBulkResult(null)}>
          {t(`reservations.bulk.${bulkResult.action}`, { count: bulkResult.processed })}
          {bulkResult.skipped > 0 && t('reservations.bulk.skipped', { count: bulkResult.skipped })}
        </Alert>
      )}
      {bulkError && (
        <Alert color="red" role="alert">
          {t('reservations.toggleError')}
        </Alert>
      )}
      <Modal
        opened={confirmingDelete}
        onClose={() => setConfirmingDelete(false)}
        title={t('reservations.deleteSelectedTitle')}
      >
        <Stack>
          <Text size="sm">
            {t('reservations.deleteSelectedConfirm', { count: targets.length })}
          </Text>
          <Group justify="flex-end">
            <Button variant="default" onClick={() => setConfirmingDelete(false)}>
              {t('reservations.settings.cancel')}
            </Button>
            <Button
              color="red"
              loading={deletingMany}
              disabled={targets.length === 0}
              onClick={removeMany}
            >
              {t('reservations.delete')}
            </Button>
          </Group>
        </Stack>
      </Modal>
      {creatingTime && (
        <TimeReservationDialog
          onClose={() => setCreatingTime(false)}
          onSaved={() => {
            setCreatingTime(false);
            reload();
          }}
        />
      )}
      {/* 問い合わせる期間を示し、空のときの文が期間の外の予約まで含めて無いと読めないようにする (#2558)。 */}
      {/* 時刻予約のタブは期間を区切らないので、出さない。 */}
      {kinds === undefined && (
        <Text size="sm" c="dimmed">
          {t('reservations.range', {
            from: rangeFormat.format(Date.parse(range.from)),
            to: rangeFormat.format(Date.parse(range.to)),
          })}
        </Text>
      )}
      {reservations.length === 0 && problems && (
        <EmptyState icon={CalendarX} title={t('reservations.noProblems')} noHint="no-action" />
      )}
      {reservations.length === 0 && !problems && (
        <EmptyState
          icon={CalendarX}
          title={t(kinds === undefined ? 'reservations.empty' : 'reservations.timeEmpty')}
          // 視聴者ロールのユーザーは予約を作れないので、作成を勧めない (#2546)。時刻予約は、ないことだけを伝える (#2980)。
          {...(kinds !== undefined && !canEdit
            ? { noHint: 'no-action' }
            : {
                hint: t(
                  kinds !== undefined
                    ? 'reservations.timeEmptyHint'
                    : canEdit
                      ? 'reservations.emptyHint'
                      : 'reservations.emptyHintViewer',
                ),
              })}
        />
      )}
      {reservations.length > 0 && (
        // 行をまたいでカラムを揃えるため、見出しも行も 1 つのグリッドに並べる。
        <Box className={classes.list} aria-busy={filtering} data-stale={filtering || undefined}>
          {onAir.length > 0 && (
            <>
              <Text fw={700} className={classes.heading}>
                {t('reservations.onAir')}
              </Text>
              {onAir.map(row)}
            </>
          )}
          {groups.map((group) => (
            <Box key={group.from} className={classes.group}>
              <Text fw={700} className={classes.heading}>
                {dayFormat.format(group.from)}
              </Text>
              {group.items.map(row)}
            </Box>
          ))}
        </Box>
      )}
      {failedKey === filterKey && (
        <Alert color="red" role="alert">
          {t('reservations.moreError')}
        </Alert>
      )}
      <LoadMore hasMore={hasMore} loading={loadingMore} onLoad={() => void loadMore()} />
      {dialog?.kind === 'settings' && (
        <ReservationSettingsDialog id={dialog.reservation.id} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === 'time' && (
        <TimeReservationDialog
          reservation={dialog.reservation}
          onClose={() => setDialog(null)}
          onSaved={() => {
            setDialog(null);
            reload();
          }}
        />
      )}
      {dialog?.kind === 'stop' && (
        <StopRecordingDialog
          reservationId={dialog.reservation.id}
          byRule={dialog.reservation.kind === 'RULE'}
          name={dialog.reservation.name}
          onClose={() => setDialog(null)}
          onStopped={(kept) => {
            setDialog(null);
            if (kept) {
              setEnabled(dialog.reservation.id, false);
            } else {
              setRemoved((current) => new Set(current).add(dialog.reservation.id));
            }
          }}
        />
      )}
      {deleting !== null && (
        <DeleteDialog
          reservation={deleting}
          onClose={() => setDeleting(null)}
          onDeleted={(kept) => {
            if (kept) {
              reload();
            } else {
              setRemoved((current) => new Set(current).add(deleting.id));
            }
            setDeleting(null);
          }}
        />
      )}
    </Stack>
  );
}

// RowDialog は、行のメニューから開くダイアログ。録画の設定、時刻予約の時刻と名前の変更、録画の中止の確認。
type RowDialog = 'settings' | 'time' | 'stop';

// RowProps の関数は、行ごとに作ると、1 件選ぶたびにすべての行を描き直すので、予約か予約の ID を渡して呼ぶ、共通のものにする。
type RowProps = Listed & {
  onAir: boolean;
  canEdit: boolean;
  // selecting は、まとめて操作する予約を選んでいるかどうか。checked は、この行を選んだかどうか (#471)。
  selecting: boolean;
  checked: boolean;
  onChanged: (id: string, enabled: boolean) => void;
  onOpen: (dialog: RowDialog, reservation: Reservation) => void;
  onDelete: (reservation: Reservation) => void;
  onToggle: (id: string) => void;
};

// plannedRange は、一部のみ録画する予約の、マージンを削った後に録画する予定の時刻を返す (#466)。
// 録れない範囲が分かるよう、一部のみの有効な予約でだけ返す。
function plannedRange(reservation: Reservation): { start: number; end: number } | null {
  const { state, plannedStartAt, plannedEndAt } = reservation.assignment;
  if (
    state !== 'PARTIAL' ||
    !reservation.enabled ||
    plannedStartAt == null ||
    plannedEndAt == null
  ) {
    return null;
  }

  return { start: Date.parse(plannedStartAt), end: Date.parse(plannedEndAt) };
}

// ReservationRow は、予約の 1 行。番組名を押すと、番組表でその番組の詳細を開く。
// 状態は、目を留めたいもの (録画中、競合、一部のみ、無効) だけをバッジで出す。録画できる見込みは当たり前なので出さない。
function ReservationRow({
  reservation,
  startMs,
  endMs,
  onAir,
  canEdit,
  selecting,
  checked,
  onChanged,
  onOpen,
  onDelete,
  onToggle,
}: RowProps) {
  const { t } = useTranslation();
  const [commit, inFlight] = useMutation<reservationsEnableMutation>(graphql`
    mutation reservationsEnableMutation($id: ID!, $enabled: Boolean!) {
      updateReservation(id: $id, input: { enabled: $enabled }) {
        id
        enabled
      }
    }
  `);
  const [toggleError, setToggleError] = useState(false);
  const state = reservation.assignment.state;
  const attention = needsAttention(state, reservation.enabled);
  const planned = plannedRange(reservation);
  const recording = onAir && reservation.enabled && state !== 'CONFLICT';
  const kind = kinds[reservation.kind] ?? kinds['PROGRAM']!;
  const KindIcon = kind.icon;
  const toggle = () => {
    const enabled = !reservation.enabled;
    setToggleError(false);
    commit({
      variables: { id: reservation.id, enabled },
      onCompleted: (_response, errors) =>
        errors != null && errors.length > 0
          ? setToggleError(true)
          : onChanged(reservation.id, enabled),
      onError: () => setToggleError(true),
    });
  };

  // summary は、行のうち、種類のマークと操作のメニューのほかの部分。
  const summary = (
    <>
      <Box className={classes.time}>
        <Text size="sm" c="dimmed">
          {t('range', {
            from: timeFormat.format(startMs),
            to: timeFormat.format(endMs),
          })}
        </Text>
        {planned !== null && (
          <Text size="xs" c="amber">
            {t('reservations.planned', {
              start: timeFormat.format(planned.start),
              end: timeFormat.format(planned.end),
            })}
          </Text>
        )}
      </Box>
      <Text size="sm" truncate className={classes.title}>
        {reservation.name === '' ? (
          t('reservations.untitled')
        ) : (
          <ProgramTitle name={reservation.name} />
        )}
      </Text>
      {/* バッジのない行でも、サービスを同じカラムに置くよう、空の枠を残す。 */}
      <Group gap={4} wrap="nowrap" className={classes.badges}>
        {recording && <RecordingStateBadge state="RECORDING" size="xs" />}
        {!reservation.enabled ? (
          <Badge size="xs" color="gray">
            {t('reservations.disabled')}
          </Badge>
        ) : (
          attention && (
            // 行では短く出し、詳しい状態は、ホバーで見せる。
            <Badge
              size="xs"
              color="amber"
              variant="light"
              title={t(
                state === 'CONFLICT' ? 'reservations.state.CONFLICT' : 'reservations.state.PARTIAL',
              )}
            >
              {t(
                state === 'CONFLICT' ? 'reservations.badge.CONFLICT' : 'reservations.badge.PARTIAL',
              )}
            </Badge>
          )
        )}
      </Group>
      <Text
        size="xs"
        c="dimmed"
        truncate
        maw="14em"
        title={toHalfWidth(reservation.service.name)}
        className={classes.service}
      >
        <ServiceLabel
          name={reservation.service.name}
          logoUrl={reservation.service.logoUrl}
          logoOnlyNarrow
        />
      </Text>
    </>
  );

  return (
    <Box
      className={classes.row}
      data-state={state}
      data-attention={attention || undefined}
      data-disabled={!reservation.enabled || undefined}
    >
      {/* 選んでいる間は、行を押すと番組表を開く代わりに、予約を選ぶ。録画中の予約は、録画を止めないよう選べない (#471)。 */}
      {selecting ? (
        <Tooltip label={t('reservations.selectRecording')} disabled={!recording}>
          <label className={classes.main} data-disabled={recording || undefined}>
            <Box className={classes.kind}>
              <Checkbox
                aria-label={reservation.name === '' ? t('reservations.untitled') : reservation.name}
                checked={checked}
                disabled={recording}
                onChange={() => onToggle(reservation.id)}
              />
            </Box>
            {summary}
          </label>
        </Tooltip>
      ) : (
        <Link
          className={classes.main}
          to="/guide"
          search={{
            date: dateOf(broadcastDay(startMs).from),
            type: reservation.service.channelType.type,
            reservation: reservation.id,
          }}
        >
          <Box className={classes.kind} title={t(kind.key)}>
            <KindIcon size={16} role="img" aria-label={t(kind.key)} />
          </Box>
          {summary}
        </Link>
      )}
      <Box className={classes.actions}>
        {canEdit && (
          <Menu position="bottom-end" withinPortal>
            <Menu.Target>
              <ActionIcon
                variant="subtle"
                color="gray"
                aria-label={t('reservations.actions')}
                loading={inFlight}
              >
                <EllipsisVertical size={16} aria-hidden />
              </ActionIcon>
            </Menu.Target>
            <Menu.Dropdown>
              <Menu.Item
                leftSection={<SlidersHorizontal size={14} aria-hidden />}
                onClick={() => onOpen('settings', reservation)}
              >
                {t('reservations.settings.open')}
              </Menu.Item>
              {/* 番組予約とルール予約の時刻と名前は、EPG に従うので変えられない。 */}
              {reservation.kind === 'TIME' && (
                <Menu.Item
                  leftSection={<PencilLine size={14} aria-hidden />}
                  onClick={() => onOpen('time', reservation)}
                >
                  {t('reservations.time.edit')}
                </Menu.Item>
              )}
              {/* 録画中の予約は、無効にするか消すと録画が止まるので、「録画を中止」にまとめて、確認してから止める。 */}
              {recording && (
                <Menu.Item
                  color="red"
                  leftSection={<CircleStop size={14} aria-hidden />}
                  onClick={() => onOpen('stop', reservation)}
                >
                  {t('recordings.stop.title')}
                </Menu.Item>
              )}
              {!recording && (
                <Menu.Item
                  leftSection={
                    reservation.enabled ? (
                      <CirclePause size={14} aria-hidden />
                    ) : (
                      <CirclePlay size={14} aria-hidden />
                    )
                  }
                  onClick={toggle}
                >
                  {t(reservation.enabled ? 'reservations.disable' : 'reservations.enable')}
                </Menu.Item>
              )}
              {/* ルール予約は、消しても次の照合でまた作られるので、消さずに無効にする (設計書 4.3)。 */}
              {!recording && reservation.kind !== 'RULE' && (
                <Menu.Item
                  color="red"
                  leftSection={<Trash2 size={14} aria-hidden />}
                  onClick={() => onDelete(reservation)}
                >
                  {t('reservations.delete')}
                </Menu.Item>
              )}
            </Menu.Dropdown>
          </Menu>
        )}
      </Box>
      {/* 競合か一部のみの予約は、チューナーを取り合っている相手を、番組名の下に並べる (#1502)。 */}
      {reservation.enabled && attention && (
        <ReservationPeers assignment={reservation.assignment} className={classes.peers} />
      )}
      {/* 取り合っている予約を並べて比較し、優先度を変えたときの割り当てを試算する画面を開く (#2568)。 */}
      {reservation.enabled && attention && (
        <ConflictCompareLink
          reservationId={reservation.id}
          className={`${classes.peers} ${classes.compare}`}
        />
      )}
      {/* 録り始めに同じエピソードを録画済みと分かって、Kotatsu が無効にした予約は、理由を番組名の下に出す (#1500)。 */}
      {!reservation.enabled && reservation.disabledReason === 'RECORDED_EPISODE' && (
        <Text size="xs" c="dimmed" className={classes.reason}>
          {reservation.disabledService == null
            ? t('reservations.disabledReason.recordedEpisode')
            : t('reservations.disabledReason.recordedEpisodeOn', {
                service: toHalfWidth(reservation.disabledService.name),
              })}
        </Text>
      )}
      {toggleError && (
        <Text size="xs" c="red" role="alert" className={classes.error}>
          {t('reservations.toggleError')}
        </Text>
      )}
    </Box>
  );
}

type DeleteProps = {
  reservation: Reservation;
  onClose: () => void;
  // onDeleted の kept は、ルールに一致する予約などで、消さずに無効にしたかどうか。
  onDeleted: (kept: boolean) => void;
};

// DeleteDialog は、番組予約や時刻予約を消す前に確認する。ルール予約は、行のスイッチで無効にする。
function DeleteDialog({ reservation, onClose, onDeleted }: DeleteProps) {
  const { t } = useTranslation();
  const [error, setError] = useState(false);
  const [commit, inFlight] = useMutation<reservationsDeleteMutation>(graphql`
    mutation reservationsDeleteMutation($id: ID!) {
      deleteReservation(id: $id) {
        id
        reservation {
          id
          kind
          enabled
        }
      }
    }
  `);
  return (
    <Modal opened onClose={onClose} title={t('reservations.deleteTitle')}>
      <Stack>
        <Text size="sm">
          {reservation.name === '' ? (
            t('reservations.untitled')
          ) : (
            <ProgramTitle name={reservation.name} />
          )}
        </Text>
        <Text size="sm" c="dimmed">
          {t('reservations.deleteDescription')}
        </Text>
        {error && (
          <Alert color="red" role="alert">
            {t('reservations.deleteError')}
          </Alert>
        )}
        <Group justify="flex-end">
          <Button variant="default" onClick={onClose}>
            {t('reservations.cancel')}
          </Button>
          <Button
            color="red"
            loading={inFlight}
            onClick={() =>
              commit({
                variables: { id: reservation.id },
                onCompleted: (response, errors) =>
                  errors != null && errors.length > 0
                    ? setError(true)
                    : onDeleted(response.deleteReservation.reservation != null),
                onError: () => setError(true),
              })
            }
          >
            {t('reservations.delete')}
          </Button>
        </Group>
      </Stack>
    </Modal>
  );
}
