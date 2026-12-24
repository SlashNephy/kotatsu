import {
  Alert,
  Anchor,
  Badge,
  Button,
  Group,
  NumberInput,
  Paper,
  Stack,
  Switch,
  Table,
  Text,
  Title,
} from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { TriangleAlert, Save, Undo2 } from 'lucide-react';
import { Suspense, useState, useTransition } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import { useDataChanges } from '../changes/DataChanges';
import type { DataChannel } from '../changes/dataChanges';
import {
  ErrorBoundary,
  PageBreadcrumbs,
  PageLoader,
  splitProgramMarks,
  toHalfWidth,
  useDocumentTitle,
  zonedFormat,
  DataTable,
  ProgramTitle,
} from '../futon';
import { readableParams } from '../futon/readableId';
import { broadcastDay, dateOf } from '../guide/layout';
import { graphQLErrorDetails } from '../relay/environment';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import {
  severity,
  toChanges,
  withDisabled,
  withPriority,
  type Drafts,
} from '../reservations/conflict';
import { ConflictTimeline, type TimelineEntry } from '../reservations/ConflictTimeline';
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
const timeFormat = zonedFormat({ hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });

// minPriority と maxPriority は、予約の優先度の範囲 (設計書 4.7)。
const minPriority = -10;
const maxPriority = 10;

// ConflictPage は、競合している予約を並べて比較し、優先度を変えたときと予約を無効にしたときの割り当てを、保存する前に試算する画面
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

function Conflict({ reservationId }: { reservationId: string }) {
  const { t } = useTranslation();
  const [drafts, setDrafts] = useState<Drafts>({});
  // 下書きを変えたら試算を読み直す。読み直す間は、前の試算を出したままにする。
  const [pending, startTransition] = useTransition();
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
              kind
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
            enabled
            recording
            fullStartAt
            fullEndAt
            current {
              state
              tuner
              plannedStartAt
              plannedEndAt
            }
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
          <Text size="sm">
            {saved
              ? t('reservations.conflict.resolvedAfterSave')
              : t('reservations.conflict.resolved')}
          </Text>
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
    startTransition(() => setDrafts(change));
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
      setSaved(true);
      startTransition(() => {
        setDrafts({});
        setSaveCount((n) => n + 1);
      });
    } catch {
      setSaveError(true);
    } finally {
      setSaving(false);
    }
  };

  // 画面に出すチューナーの番号は、並べた順に 1 から振る。割り当ての番号は負の値にもなるからである。
  const tunerNumbers = new Map(conflict.tuners.map((tuner, i) => [tuner.index, i + 1]));
  const timeline: TimelineEntry[] = conflict.entries
    .filter((entry) => entry.trial != null)
    .map((entry) => {
      const shown = entry.trial ?? entry.current;

      return {
        id: entry.reservation.id,
        label: nameOf(t('reservations.untitled'), entry.reservation.name),
        full: { start: Date.parse(entry.fullStartAt), end: Date.parse(entry.fullEndAt) },
        planned: { start: Date.parse(shown.plannedStartAt), end: Date.parse(shown.plannedEndAt) },
        tuner: shown.tuner ?? null,
        state: shown.state,
        changed:
          dirty && (shown.state !== entry.current.state || shown.tuner !== entry.current.tuner),
      };
    });

  return (
    <Stack gap="md">
      <Text size="sm" c="dimmed">
        {t('reservations.conflict.description')}
      </Text>
      <ConflictTimeline
        visibleFrom="sm"
        entries={timeline}
        tuners={conflict.tuners.map((tuner, i) => ({
          index: tuner.index,
          number: i + 1,
          types: tuner.types,
          blocks: tuner.blocks.map((b) => ({
            start: Date.parse(b.startAt),
            end: Date.parse(b.endAt),
          })),
        }))}
        style={{ opacity: pending ? 0.6 : 1 }}
      />
      {/* 狭い画面ではテーブルがはみ出して優先度と状態が隠れるので、予約ごとのカードにする。 */}
      <Table.ScrollContainer minWidth={720} visibleFrom="sm">
        <DataTable style={{ opacity: pending ? 0.6 : 1 }}>
          <Table.Thead>
            <Table.Tr>
              <Table.Th>{t('reservations.conflict.column.program')}</Table.Th>
              <Table.Th>{t('reservations.conflict.column.broadcast')}</Table.Th>
              <Table.Th>{t('reservations.conflict.column.planned')}</Table.Th>
              <Table.Th>{t('reservations.conflict.column.priority')}</Table.Th>
              <Table.Th>{t('reservations.conflict.column.state')}</Table.Th>
              <Table.Th>{t('reservations.conflict.column.record')}</Table.Th>
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {conflict.entries.map((entry) => (
              <EntryRow
                layout="row"
                tunerNumbers={tunerNumbers}
                key={entry.reservation.id}
                entry={entry}
                readOnly={readOnly || saving}
                onPriority={(priority) =>
                  update((prev) =>
                    withPriority(prev, entry.reservation.id, priority, entry.priority),
                  )
                }
                onEnabled={(enabled) =>
                  update((prev) => withDisabled(prev, entry.reservation.id, !enabled))
                }
              />
            ))}
          </Table.Tbody>
        </DataTable>
      </Table.ScrollContainer>
      <Stack gap="xs" hiddenFrom="sm" style={{ opacity: pending ? 0.6 : 1 }}>
        {conflict.entries.map((entry) => (
          <EntryRow
            layout="card"
            tunerNumbers={tunerNumbers}
            key={entry.reservation.id}
            entry={entry}
            readOnly={readOnly || saving}
            onPriority={(priority) =>
              update((prev) => withPriority(prev, entry.reservation.id, priority, entry.priority))
            }
            onEnabled={(enabled) =>
              update((prev) => withDisabled(prev, entry.reservation.id, !enabled))
            }
          />
        ))}
      </Stack>
      {conflict.worsened.length > 0 && (
        <Alert
          color="red"
          variant="light"
          icon={<TriangleAlert size={16} aria-hidden />}
          title={t('reservations.conflict.worsened')}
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
          {dirty && (
            <Text size="sm" c="dimmed">
              {t('reservations.conflict.trialHint')}
            </Text>
          )}
          {saved && !dirty && (
            <Text size="sm" c="teal" role="status">
              {t('reservations.conflict.saved')}
            </Text>
          )}
          {saveError && (
            <Text size="sm" c="red" role="alert">
              {t('reservations.conflict.saveError')}
            </Text>
          )}
          <Group gap="xs">
            <Button
              leftSection={<Save size={16} aria-hidden />}
              onClick={() => void save()}
              disabled={!dirty || pending}
              loading={saving}
            >
              {t('reservations.conflict.save')}
            </Button>
            <Button
              variant="default"
              leftSection={<Undo2 size={16} aria-hidden />}
              onClick={() => update(() => ({}))}
              disabled={!dirty || saving}
            >
              {t('reservations.conflict.discard')}
            </Button>
          </Group>
        </Stack>
      )}
    </Stack>
  );
}

// EntryRow は、一群の予約 1 件。広い画面ではテーブルの行に、狭い画面ではカードにする。
function EntryRow({
  layout,
  tunerNumbers,
  entry,
  readOnly,
  onPriority,
  onEnabled,
}: {
  layout: 'row' | 'card';
  tunerNumbers: ReadonlyMap<number, number>;
  entry: Entry;
  readOnly: boolean;
  onPriority: (priority: number) => void;
  onEnabled: (enabled: boolean) => void;
}) {
  const { t } = useTranslation();
  const { reservation, current, trial } = entry;
  const start = Date.parse(reservation.startAt);
  const shown = trial ?? current;
  const changed = trial == null || trial.state !== current.state;

  const program = (
    <Stack gap={0}>
      <Anchor
        size="sm"
        renderRoot={(props) => (
          <Link
            {...props}
            to="/guide"
            search={{
              date: dateOf(broadcastDay(start).from),
              type: reservation.service.channelType.type,
              reservation: reservation.id,
            }}
          />
        )}
      >
        {reservation.name === '' ? (
          t('reservations.untitled')
        ) : (
          <ProgramTitle name={reservation.name} />
        )}
      </Anchor>
      <Text size="xs" c="dimmed">
        {toHalfWidth(reservation.service.name)}・
        {t(`reservations.kind.${reservation.kind}`, { defaultValue: reservation.kind })}
      </Text>
    </Stack>
  );
  const broadcast = (
    <Text size="sm">
      {t('range', {
        from: dateTimeFormat.format(start),
        to: timeFormat.format(Date.parse(reservation.endAt)),
      })}
    </Text>
  );
  const planned = (
    <Text size="sm">
      {trial == null || trial.tuner == null
        ? '—'
        : t('reservations.conflict.plannedOn', {
            start: timeFormat.format(Date.parse(trial.plannedStartAt)),
            end: timeFormat.format(Date.parse(trial.plannedEndAt)),
            tuner: tunerNumbers.get(trial.tuner) ?? '?',
          })}
    </Text>
  );
  const priority = (
    <NumberInput
      aria-label={t('reservations.conflict.column.priority')}
      size="xs"
      w={88}
      min={minPriority}
      max={maxPriority}
      step={1}
      allowDecimal={false}
      clampBehavior="strict"
      value={entry.priority}
      disabled={readOnly || !entry.enabled}
      onChange={(value) => {
        if (typeof value === 'number') {
          onPriority(value);
        }
      }}
    />
  );
  const state = (
    <Group gap={4} wrap="nowrap">
      {changed && trial != null && (
        <>
          <StateBadge state={current.state} faded />
          <Text size="xs" c="dimmed" aria-hidden>
            →
          </Text>
        </>
      )}
      {trial == null ? (
        <Badge color="gray" variant="light">
          {t('reservations.disabled')}
        </Badge>
      ) : (
        <StateBadge state={shown.state} />
      )}
    </Group>
  );
  const record = (
    <Switch
      size="sm"
      aria-label={t('reservations.conflict.column.record')}
      checked={entry.enabled}
      disabled={readOnly || entry.recording}
      title={entry.recording ? t('reservations.conflict.recording') : undefined}
      onChange={(event) => onEnabled(event.currentTarget.checked)}
    />
  );

  if (layout === 'card') {
    return (
      <Paper withBorder p="xs" radius="sm">
        <Stack gap={6}>
          {program}
          {broadcast}
          {planned}
          <Group justify="space-between" wrap="nowrap">
            {state}
            <Group gap="xs" wrap="nowrap">
              {priority}
              {record}
            </Group>
          </Group>
        </Stack>
      </Paper>
    );
  }

  return (
    <Table.Tr>
      <Table.Td>{program}</Table.Td>
      <Table.Td>{broadcast}</Table.Td>
      <Table.Td>{planned}</Table.Td>
      <Table.Td>{priority}</Table.Td>
      <Table.Td>{state}</Table.Td>
      <Table.Td>{record}</Table.Td>
    </Table.Tr>
  );
}

function StateBadge({ state, faded = false }: { state: string; faded?: boolean }) {
  const { t } = useTranslation();
  const color = severity(state) === 2 ? 'red' : severity(state) === 1 ? 'amber' : 'teal';

  return (
    <Badge color={color} variant={faded ? 'outline' : 'light'} style={{ opacity: faded ? 0.7 : 1 }}>
      {t(`reservations.conflict.state.${state}`, { defaultValue: state })}
    </Badge>
  );
}

// nameOf は、一覧と同じく、番組名を半角にそろえ、囲み文字を外す。名前がなければ untitled を返す。
function nameOf(untitled: string, name: string): string {
  return name === '' ? untitled : toHalfWidth(splitProgramMarks(name).name);
}
