import { Alert, Anchor, Button, Group, Stack, Text } from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { TriangleAlert } from 'lucide-react';
import { Suspense, useDeferredValue, useEffect, useState, useTransition } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import { useDataChanges } from '../changes/DataChanges';
import type { DataChannel } from '../changes/dataChanges';
import {
  ErrorBoundary,
  PageBreadcrumbs,
  PageLoader,
  toHalfWidth,
  useDocumentTitle,
  zonedFormat,
  notifyActionDone,
  PageTitle,
} from '../futon';
import { readableParams } from '../futon/readableId';
import { graphQLErrorDetails } from '../relay/environment';
import { GraphQLRequestError } from '../relay/requestError';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import {
  hasDrafts,
  toChanges,
  withDisabled,
  withoutDrafts,
  withoutPriorities,
  withPreferred,
  type Drafts,
  type Ranked,
} from '../reservations/conflict';
import {
  ConflictEntries,
  ConflictSummary,
  nameOf,
  type ConflictEntry,
} from '../reservations/ConflictEntries';
import type {
  reservationsConflictsReservationIdQuery,
  reservationsConflictsReservationIdQuery$data,
} from './__generated__/reservationsConflictsReservationIdQuery.graphql';
import type { reservationsConflictsReservationIdSaveMutation } from './__generated__/reservationsConflictsReservationIdSaveMutation.graphql';
import type { reservationsConflictsReservationIdDisableMutation } from './__generated__/reservationsConflictsReservationIdDisableMutation.graphql';
import { LoadErrorAlert } from '../relay/LoadErrorAlert';

export const Route = createFileRoute('/reservations_/conflicts/$reservationId')({
  // URL には素の ID を出し、画面には GraphQL の ID を渡す (#1346)。
  params: readableParams('reservationId', 'Reservation'),
  component: ConflictPage,
});

// conflictChannels は、競合の比較に関わるデータの種類。変わったら、今の割り当てと試算を読み直す。
const conflictChannels: readonly DataChannel[] = [
  'RESERVATIONS',
  'ASSIGNMENTS',
  'RESERVATION_CONFLICTS',
];

const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// staleOpacity は、試算や読み直しを待つ間に出したままにする、前の結果の濃さ。
const staleOpacity = 0.6;

// ConflictPage は、競合している予約を並べ、優先する予約を選んだときと予約を無効にしたときの割り当てを、保存する前に試算する画面
// (#2568、設計書 4.5)。
function ConflictPage() {
  const { t } = useTranslation();
  const { reservationId } = Route.useParams();
  useDocumentTitle([t('reservations.conflict.title')]);

  return (
    <Stack gap="sm">
      <PageBreadcrumbs
        items={[
          {
            label: t('nav.reservations'),
            renderRoot: (props) => <Link {...props} to="/reservations" />,
          },
          { label: t('reservations.conflict.title') },
        ]}
      />
      <PageTitle>{t('reservations.conflict.title')}</PageTitle>
      <ConflictLoader key={reservationId} reservationId={reservationId} />
    </Stack>
  );
}

// useConflictState は、比較を読み直しても残す状態を持つ。
// 試算に失敗しても下書きが残り、保存の途中に再試行しても保存が終わるまで変えられないよう、ErrorBoundary の外に置く。
function useConflictState() {
  const [drafts, setDrafts] = useState<Drafts>({});
  const [saving, setSaving] = useState(false);
  // reloading は、保存した後 (一部だけ保存できたときも含む) の割り当てを読み直しているかどうか。
  const [reloading, startReload] = useTransition();
  const [saveCount, setSaveCount] = useState(0);
  // saved は、最後の変更を保存したかどうか。
  const [saved, setSaved] = useState(false);
  // unread は、すべての変更を保存した後の割り当てを、まだ読み込めていないかどうか。
  const [unread, setUnread] = useState(false);
  // dropped は、一群から外れた予約の変更を、保存しないまま外したかどうか。次に変えるか保存するまで示す。
  const [dropped, setDropped] = useState(false);
  // saveError は、保存できなかった変更が残っているかどうか。
  // 変更がなくなったら、次に変えたときにまた出さないよう、示すのをやめる。
  const [saveError, setSaveError] = useState(false);
  if (saveError && !hasDrafts(drafts)) {
    setSaveError(false);
  }

  return {
    drafts,
    setDrafts,
    saving,
    setSaving,
    reloading,
    startReload,
    saveCount,
    setSaveCount,
    saved,
    setSaved,
    unread,
    setUnread,
    dropped,
    setDropped,
    saveError,
    setSaveError,
  };
}

// ConflictLoader は、競合の比較を読み込み、読み込めなければ、何に失敗したかを示す。再試行すると、同じ下書きで試算する。
function ConflictLoader({ reservationId }: { reservationId: string }) {
  const { t } = useTranslation();
  const state = useConflictState();
  const { drafts, unread } = state;
  const failureOf = () => {
    if (hasDrafts(drafts)) {
      return t('reservations.conflict.trialError');
    }

    return unread ? t('reservations.conflict.reloadError') : t('viewer.error');
  };

  return (
    <ErrorBoundary
      fallback={(error, retry) => (
        <LoadErrorAlert
          error={error}
          retry={retry}
          message={failureOf()}
          reason={
            // 変更を重ねていないときの入力の誤りは、URL の予約の ID の誤りである。
            graphQLErrorDetails(error).code === 'BAD_USER_INPUT' && !hasDrafts(drafts)
              ? t('reservations.conflict.notFound')
              : undefined
          }
        />
      )}
    >
      <Suspense fallback={<PageLoader />}>
        <Conflict reservationId={reservationId} state={state} />
      </Suspense>
    </ErrorBoundary>
  );
}

type Data = reservationsConflictsReservationIdQuery$data;
type Comparison = Extract<Data['reservationConflict'], { ok: true }>['value'];
type Entry = NonNullable<Comparison>['entries'][number];

// comparisonOf は、比較の結果を返す。サーバーが比較に失敗したら、エラーを投げる。
// 失敗しても応答の値は null になるので、値だけを見ると、予約が見つからない場合と見分けられない。
function comparisonOf(result: Data['reservationConflict']): Comparison {
  if (result.ok) {
    return result.value;
  }
  const { code } = graphQLErrorDetails({ source: { errors: result.errors } });
  throw new GraphQLRequestError('failed to compare conflicts', 200, code);
}

const spanOf = (start: string, end: string) => ({ start: Date.parse(start), end: Date.parse(end) });

// entryOf は、一群の予約 1 件を、画面の部品に渡す形にする。
function entryOf({ reservation, trial, ...entry }: Entry, preferred: boolean): ConflictEntry {
  return {
    id: reservation.id,
    programId: reservation.program?.id ?? null,
    name: reservation.name,
    service: reservation.service.name,
    channelType: reservation.service.channelType.type,
    broadcast: spanOf(reservation.startAt, reservation.endAt),
    full: spanOf(entry.fullStartAt, entry.fullEndAt),
    trial:
      trial == null
        ? null
        : {
            state: trial.state,
            tuner: trial.tuner ?? null,
            planned: spanOf(trial.plannedStartAt, trial.plannedEndAt),
          },
    recording: entry.recording,
    preferred,
  };
}

function Conflict({
  reservationId,
  state,
}: {
  reservationId: string;
  state: ReturnType<typeof useConflictState>;
}) {
  const {
    drafts,
    setDrafts,
    saving,
    setSaving,
    reloading,
    startReload,
    saveCount,
    setSaveCount,
    saved,
    setSaved,
    unread,
    setUnread,
    dropped,
    setDropped,
    saveError,
    setSaveError,
  } = state;
  const { t } = useTranslation();
  // 下書きを変えたら試算を読み直す。読み直す間は、前の試算を出したままにする。
  const [calculating, startTrial] = useTransition();
  const pending = calculating || reloading;
  const changes = useDataChanges(conflictChannels);
  // ほかの端末で予約が変わったときと、保存した後は、読み直す。読み直す間は、前の結果を出したままにする。
  // 保存の回数は、下書きと同じ transition で変わるので、遅らせない。遅らせると、新しい下書きを前の回数で読む描画が挟まり、
  // 同じ比較を 2 回送ることがある。先の失敗の後に再試行しても、Relay は送信中のもう 1 回の応答を使うので、また失敗する (#3440)。
  const deferredChanges = useDeferredValue(changes);
  const fetchKey = `${deferredChanges}-${saveCount}`;
  const data = useLazyLoadQuery<reservationsConflictsReservationIdQuery>(
    graphql`
      query reservationsConflictsReservationIdQuery(
        $id: ID!
        $changes: [ReservationConflictChange!]!
      ) {
        viewer {
          role
        }
        reservationConflict(reservation: $id, changes: $changes) @catch {
          entries {
            reservation {
              id
              name
              startAt
              endAt
              program {
                id
              }
              service {
                name
                channelType {
                  type
                }
              }
              settings {
                poolId
                fileNameTemplate
                startMarginSeconds
                endMarginSeconds
                priority
                joinSegments
                detectCm
                generateCaptions
                transcodePreset
                transcodeFrameRate
                cmDetector
              }
            }
            priority
            recording
            fullStartAt
            fullEndAt
            trial {
              state
              tuner
              plannedStartAt
              plannedEndAt
            }
          }
          worsened {
            reservation {
              id
              name
              startAt
              service {
                name
              }
            }
            current {
              state
            }
            trial {
              state
            }
          }
          tuners {
            index
            types
            blocks {
              startAt
              endAt
            }
            overtimes {
              reservation {
                id
                name
                service {
                  name
                }
              }
              startAt
              endAt
            }
          }
        }
      }
    `,
    { id: reservationId, changes: toChanges(drafts) },
    // ストアには、保存する前の優先度に重ねた試算や、失敗した試算も残る。いまの結果として出さないよう、サーバーから読む。
    { fetchKey, fetchPolicy: 'network-only' },
  );
  const [commitPriority] = useMutation<reservationsConflictsReservationIdSaveMutation>(graphql`
    mutation reservationsConflictsReservationIdSaveMutation(
      $id: ID!
      $settings: RecordingSettingsOverridesInput!
    ) {
      updateReservation(id: $id, input: { settings: $settings }) {
        id
        settings {
          priority
        }
      }
    }
  `);
  const [commitDisable] = useMutation<reservationsConflictsReservationIdDisableMutation>(graphql`
    mutation reservationsConflictsReservationIdDisableMutation($ids: [ID!]!) {
      setReservationsEnabled(ids: $ids, enabled: false) {
        processed
        skipped
      }
    }
  `);

  const conflict = comparisonOf(data.reservationConflict);
  // unread は、読み直しと同じ transition で true にするので、ここまで描けたら、保存した後の割り当てを読み込めている。
  useEffect(() => {
    if (unread) {
      setUnread(false);
    }
  }, [unread, setUnread]);
  // 一群から外れた予約の変更は、画面に出ず保存もしないので、試算からも外す。
  // 保存の途中は、保存した変更で一群が変わっただけのことがあるので、保存した後の割り当てを読み込むまで待つ。
  const outside =
    conflict == null || saving || reloading
      ? []
      : Object.keys(drafts).filter(
          (id) => !conflict.entries.some((entry) => entry.reservation.id === id),
        );
  const outsideKey = outside.join(' ');
  useEffect(() => {
    if (outsideKey === '') {
      return;
    }
    setDropped(true);
    startTrial(() => setDrafts((prev) => withoutDrafts(prev, outsideKey.split(' '))));
  }, [outsideKey, setDrafts, setDropped]);
  // 開いた予約を無効にして保存すると、割り当ての対象から外れるので、見つからないのではなく、保存したことを示す。
  if (conflict == null && saved) {
    return (
      <Alert color="teal">
        <Group gap="xs">
          <Text size="sm">{t('reservations.conflict.disabledAfterSave')}</Text>
          <Anchor component={Link} to="/reservations" size="sm">
            {t('reservations.conflict.back')}
          </Anchor>
        </Group>
      </Alert>
    );
  }
  if (conflict == null) {
    return <Alert color="amber">{t('reservations.conflict.notFound')}</Alert>;
  }
  const droppedNote = dropped && (
    <Text size="sm" c="red" role="alert">
      {t('reservations.conflict.dropped')}
    </Text>
  );
  if (conflict.entries.length === 0) {
    return (
      <Stack gap="xs">
        <Alert color="teal">
          <Group gap="xs">
            <Text size="sm">{t('reservations.conflict.resolved')}</Text>
            <Anchor component={Link} to="/reservations" size="sm">
              {t('reservations.conflict.back')}
            </Anchor>
          </Group>
        </Alert>
        {droppedNote}
      </Stack>
    );
  }

  const readOnly = data.viewer.role === 'VIEWER';
  const dirty = hasDrafts(drafts);
  // 試算を読み込んでいる間も入力できるので、前の描画の下書きではなく、最新の下書きに重ねる。
  const update = (change: (prev: Drafts) => Drafts) => {
    setSaved(false);
    setDropped(false);
    startTrial(() => setDrafts(change));
  };

  const save = async () => {
    setSaving(true);
    setSaveError(false);
    setDropped(false);
    // prioritized は、優先度を保存できた予約。
    const prioritized: string[] = [];
    try {
      for (const entry of conflict.entries) {
        const draft = drafts[entry.reservation.id];
        if (draft?.priority !== undefined && draft.disabled !== true) {
          // 録画設定の上書きは丸ごと置き換えるので、今の上書きの優先度だけを変えて送る。
          const settings = { ...entry.reservation.settings, priority: draft.priority };
          await new Promise<void>((resolve, reject) => {
            commitPriority({
              variables: { id: entry.reservation.id, settings },
              onCompleted: (_, errors) =>
                errors != null && errors.length > 0
                  ? reject(new Error('update failed'))
                  : resolve(),
              onError: reject,
            });
          });
          prioritized.push(entry.reservation.id);
        }
      }
      // 読み直しで一群から外れた予約の下書きは、画面に出ていないので保存しない。
      const disabling = conflict.entries
        .filter((entry) => drafts[entry.reservation.id]?.disabled === true)
        .map((entry) => entry.reservation.id);
      if (disabling.length > 0) {
        await new Promise<void>((resolve, reject) => {
          commitDisable({
            variables: { ids: disabling },
            onCompleted: (_, errors) =>
              errors != null && errors.length > 0 ? reject(new Error('disable failed')) : resolve(),
            onError: reject,
          });
        });
      }
      setSaved(true);
      notifyActionDone(t('reservations.conflict.saved'));
      startReload(() => {
        setUnread(true);
        setDrafts({});
        setSaveCount((n) => n + 1);
      });
    } catch {
      setSaveError(true);
      // 一部を保存できたら、いまの割り当ても変わるので、保存できた変更を外し、残った変更で試算し直す。
      if (prioritized.length > 0) {
        startReload(() => {
          setDrafts((prev) => withoutPriorities(prev, prioritized));
          setSaveCount((n) => n + 1);
        });
      }
    } finally {
      setSaving(false);
    }
  };

  // 画面の優先度は、下書きを重ねた試算の値なので、保存してある値は下書きから取る。
  const ranked: Ranked[] = conflict.entries.map((entry) => ({
    id: entry.reservation.id,
    saved: drafts[entry.reservation.id]?.saved ?? entry.priority,
    recording: entry.recording,
  }));
  const entries = conflict.entries.map((entry) =>
    entryOf(entry, withPreferred(drafts, ranked, entry.reservation.id) === drafts),
  );
  const tuners = conflict.tuners.map(({ index, types, blocks, overtimes }) => ({
    index,
    types,
    blocks: blocks.map((block) => spanOf(block.startAt, block.endAt)),
    overtimes: overtimes.map(({ reservation, startAt, endAt }) => ({
      id: reservation.id,
      name: reservation.name,
      service: reservation.service.name,
      span: spanOf(startAt, endAt),
    })),
  }));

  return (
    <Stack gap="md">
      <Stack gap="md" style={{ opacity: pending ? staleOpacity : 1 }}>
        <ConflictSummary entries={entries} tuners={tuners} />
        <ConflictEntries
          entries={entries}
          tuners={tuners}
          readOnly={readOnly}
          locked={saving || reloading}
          onPrefer={(id) => update((prev) => withPreferred(prev, ranked, id))}
          onEnabled={(id, enabled) => update((prev) => withDisabled(prev, id, !enabled))}
        />
      </Stack>
      {conflict.worsened.length > 0 && (
        <Alert
          color="red"
          variant="light"
          icon={<TriangleAlert size={16} aria-hidden />}
          title={t('reservations.conflict.worsened')}
          style={{ opacity: pending ? staleOpacity : 1 }}
        >
          <Stack gap={2}>
            {conflict.worsened.map((w) => (
              <Text key={w.reservation.id} size="sm">
                {t('reservations.conflict.worsenedItem', {
                  name: nameOf(t('reservations.untitled'), w.reservation.name),
                  service: toHalfWidth(w.reservation.service.name),
                  date: dateTimeFormat.format(Date.parse(w.reservation.startAt)),
                  from: t(`reservations.state.${w.current.state}`, {
                    defaultValue: w.current.state,
                  }),
                  to: t(`reservations.state.${w.trial?.state ?? w.current.state}`, {
                    defaultValue: w.trial?.state ?? w.current.state,
                  }),
                })}
              </Text>
            ))}
          </Stack>
        </Alert>
      )}
      {readOnly ? (
        <Text size="sm" c="dimmed">
          {t('reservations.conflict.viewerHint')}
        </Text>
      ) : (
        <Stack gap="xs">
          <Group>
            <Button onClick={() => void save()} disabled={!dirty || pending} loading={saving}>
              {t('reservations.conflict.save')}
            </Button>
          </Group>
          {/* ボタンの下に出し、値を変えたときにボタンが動かないようにする。 */}
          {calculating ? (
            <Text size="sm" c="dimmed" role="status">
              {t('reservations.conflict.calculating')}
            </Text>
          ) : (
            dirty && (
              <Text size="sm" c="dimmed">
                {t('reservations.conflict.trialHint')}
              </Text>
            )
          )}
          {saveError && (
            <Text size="sm" c="red" role="alert">
              {t('reservations.conflict.saveError')}
            </Text>
          )}
          {droppedNote}
        </Stack>
      )}
    </Stack>
  );
}
