import { Alert, Anchor, Button, Group, Stack, Text, Title } from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { TriangleAlert } from 'lucide-react';
import { Suspense, useState, useTransition } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation, useRelayEnvironment } from 'react-relay';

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
} from '../futon';
import { readableParams } from '../futon/readableId';
import { graphQLErrorDetails } from '../relay/environment';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import {
  toChanges,
  withDisabled,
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
      <Title order={2}>{t('reservations.conflict.title')}</Title>
      <ErrorBoundary
        resetKey={reservationId}
        fallback={(error, retry) => (
          <LoadErrorAlert
            error={error}
            retry={retry}
            reason={
              graphQLErrorDetails(error).code === 'BAD_USER_INPUT'
                ? t('reservations.conflict.notFound')
                : undefined
            }
          />
        )}
      >
        <Suspense fallback={<PageLoader />}>
          <Conflict key={reservationId} reservationId={reservationId} />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

type Data = reservationsConflictsReservationIdQuery$data;
type Entry = NonNullable<Data['reservationConflict']>['entries'][number];

const spanOf = (start: string, end: string) => ({ start: Date.parse(start), end: Date.parse(end) });

// entryOf は、一群の予約 1 件を、画面の部品に渡す形にする。
function entryOf({ reservation, trial, ...entry }: Entry, preferred: boolean): ConflictEntry {
  return {
    id: reservation.id,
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

function Conflict({ reservationId }: { reservationId: string }) {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  const [drafts, setDrafts] = useState<Drafts>({});
  // 下書きを変えたら試算を読み直す。読み直す間は、前の試算を出したままにする。
  const [calculating, startTrial] = useTransition();
  // reloading は、保存した後の割り当てを読み直しているかどうか。
  const [reloading, startReload] = useTransition();
  const pending = calculating || reloading;
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState(false);
  const [saved, setSaved] = useState(false);
  const changes = useDataChanges(conflictChannels);
  const [saveCount, setSaveCount] = useState(0);
  const data = useLazyLoadQuery<reservationsConflictsReservationIdQuery>(
    graphql`
      query reservationsConflictsReservationIdQuery(
        $id: ID!
        $changes: [ReservationConflictChange!]!
      ) {
        viewer {
          role
        }
        reservationConflict(reservation: $id, changes: $changes) {
          entries {
            reservation {
              id
              name
              startAt
              endAt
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
          }
        }
      }
    `,
    { id: reservationId, changes: toChanges(drafts) },
    // ほかの端末で予約が変わったときと、保存した後は、読み直す。
    { fetchKey: `${changes}-${saveCount}`, fetchPolicy: 'store-and-network' },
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

  const conflict = data.reservationConflict;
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
  if (conflict.entries.length === 0) {
    return (
      <Alert color="teal">
        <Group gap="xs">
          <Text size="sm">{t('reservations.conflict.resolved')}</Text>
          <Anchor component={Link} to="/reservations" size="sm">
            {t('reservations.conflict.back')}
          </Anchor>
        </Group>
      </Alert>
    );
  }

  const readOnly = data.viewer.role === 'VIEWER';
  const dirty = Object.keys(drafts).length > 0;
  // 試算を読み込んでいる間も入力できるので、前の描画の下書きではなく、最新の下書きに重ねる。
  const update = (change: (prev: Drafts) => Drafts) => {
    setSaved(false);
    startTrial(() => setDrafts(change));
  };

  const save = async () => {
    setSaving(true);
    setSaveError(false);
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
      // 下書きのない割り当ては、保存する前に読んだものが残っている。保存した後の結果として出さないよう、無効にして読み直しを待たせる。
      environment.commitUpdate((store) => {
        store
          .getRoot()
          .getLinkedRecord('reservationConflict', { reservation: reservationId, changes: [] })
          ?.invalidateRecord();
      });
      setSaved(true);
      notifyActionDone(t('reservations.conflict.saved'));
      startReload(() => {
        setDrafts({});
        setSaveCount((n) => n + 1);
      });
    } catch {
      setSaveError(true);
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
  const tuners = conflict.tuners.map(({ index, types, blocks }) => ({
    index,
    types,
    blocks: blocks.map((block) => spanOf(block.startAt, block.endAt)),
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
        </Stack>
      )}
    </Stack>
  );
}
