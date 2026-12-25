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
import { TriangleAlert } from 'lucide-react';
import {
  Suspense,
  useDeferredValue,
  useEffect,
  useState,
  useTransition,
  type Dispatch,
  type SetStateAction,
} from 'react';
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
} from '../futon';
import { readableParams } from '../futon/readableId';
import { broadcastDay, dateOf } from '../guide/layout';
import { graphQLErrorDetails } from '../relay/environment';
import { LoadErrorAlert } from '../relay/LoadErrorAlert';
import { GraphQLRequestError } from '../relay/requestError';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import {
  hasDrafts,
  severity,
  toChanges,
  withDisabled,
  withPriority,
  withoutPriorities,
  type Drafts,
} from '../reservations/conflict';
import { ConflictTimeline, type TimelineEntry } from '../reservations/ConflictTimeline';
import type {
  reservationsConflictsReservationIdQuery,
  reservationsConflictsReservationIdQuery$data,
} from './__generated__/reservationsConflictsReservationIdQuery.graphql';
import type { reservationsConflictsReservationIdSaveMutation } from './__generated__/reservationsConflictsReservationIdSaveMutation.graphql';
import type { reservationsConflictsReservationIdDisableMutation } from './__generated__/reservationsConflictsReservationIdDisableMutation.graphql';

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

// staleOpacity は、読み直している間に出したままにする、前の結果の濃さ。
const staleOpacity = 0.6;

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
      <ConflictLoader key={reservationId} reservationId={reservationId} />
    </Stack>
  );
}

// ConflictLoader は、競合の比較を読み込み、読み込めなければ、何に失敗したかを示す。
// 下書きは、試算に失敗しても残るよう、ErrorBoundary の外に置く。再試行すると、同じ下書きで試算する。
function ConflictLoader({ reservationId }: { reservationId: string }) {
  const { t } = useTranslation();
  const [drafts, setDrafts] = useState<Drafts>({});
  const [saved, setSaved] = useState(false);
  // unread は、すべての変更を保存した後の割り当てを、まだ読み込めていないかどうか。
  const [unread, setUnread] = useState(false);
  // saveError は、保存できなかった変更が残っているかどうか。読み込みに失敗して再試行した後も示すよう、ErrorBoundary の外に置く。
  // 変更がなくなったら、次に変えたときにまた出さないよう、示すのをやめる。
  const [saveError, setSaveError] = useState(false);
  if (saveError && !hasDrafts(drafts)) {
    setSaveError(false);
  }
  const failureOf = () => {
    if (hasDrafts(drafts)) {
      return t('reservations.conflict.trialError');
    }

    return unread ? t('reservations.conflict.reloadError') : undefined;
  };

  return (
    <ErrorBoundary
      fallback={(error, retry) =>
        // 変更を重ねていないときの入力の誤りは、URL の予約の ID の誤りである。
        graphQLErrorDetails(error).code === 'BAD_USER_INPUT' && !hasDrafts(drafts) ? (
          <Alert color="amber">{t('reservations.conflict.notFound')}</Alert>
        ) : (
          <LoadErrorAlert error={error} retry={retry} message={failureOf()} />
        )
      }
    >
      <Suspense fallback={<PageLoader />}>
        <Conflict
          reservationId={reservationId}
          drafts={drafts}
          setDrafts={setDrafts}
          saved={saved}
          setSaved={setSaved}
          unread={unread}
          setUnread={setUnread}
          saveError={saveError}
          setSaveError={setSaveError}
        />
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

function Conflict({
  reservationId,
  drafts,
  setDrafts,
  saved,
  setSaved,
  unread,
  setUnread,
  saveError,
  setSaveError,
}: {
  reservationId: string;
  drafts: Drafts;
  setDrafts: Dispatch<SetStateAction<Drafts>>;
  // saved は、最後の変更を保存したかどうか。
  saved: boolean;
  setSaved: (saved: boolean) => void;
  unread: boolean;
  setUnread: (unread: boolean) => void;
  saveError: boolean;
  setSaveError: (saveError: boolean) => void;
}) {
  const { t } = useTranslation();
  // 入力には下書きをすぐ出し、試算の読み直しだけを遅らせる。入力まで遅らせると、続けて変えたときに、前の値から変えることになる。
  // trialDrafts は、いま画面に出している試算の下書き。drafts と違う間は、前の試算を出したままにする。
  const trialDrafts = useDeferredValue(drafts);
  // reloading は、保存した後 (一部だけ保存できたときも含む) の割り当てを読み直しているかどうか。
  const [reloading, startReload] = useTransition();
  const calculating = trialDrafts !== drafts;
  const pending = calculating || reloading;
  const [saving, setSaving] = useState(false);
  const changes = useDataChanges(conflictChannels);
  const [saveCount, setSaveCount] = useState(0);
  // ほかの端末で予約が変わったときと、保存した後は、読み直す。読み直す間は、前の結果を出したままにする。
  const fetchKey = useDeferredValue(`${changes}-${saveCount}`);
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
    { id: reservationId, changes: toChanges(trialDrafts) },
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
  const dirty = hasDrafts(drafts);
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
  // 試算を読み込んでいる間も入力できるので、前の描画の下書きではなく、最新の下書きに重ねる。
  const update = (change: (prev: Drafts) => Drafts) => {
    setSaved(false);
    setDrafts(change);
  };
  // inputOf は、入力に出す優先度と、録画するかどうかを返す。試算の結果 entry の優先度は、試算の下書きを重ねた値なので、
  // 下書きがなければ、保存してある優先度に戻して出す。
  const inputOf = (entry: Entry) => {
    const id = entry.reservation.id;
    const original = trialDrafts[id]?.saved ?? entry.priority;
    // 録画が始まった予約は、無効にしても試算から外れない。
    const enabled = entry.recording || drafts[id]?.disabled !== true;

    return {
      original,
      enabled,
      priority: (enabled ? drafts[id]?.priority : undefined) ?? original,
    };
  };

  const save = async () => {
    setSaving(true);
    setSaveError(false);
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
      startReload(() => {
        setUnread(true);
        setDrafts({});
        setSaveCount((n) => n + 1);
      });
    } catch {
      setSaveError(true);
      // 一部を保存できたら、いまの割り当ても変わるので、保存できた変更を外し、残った変更で試算し直す。
      // 読み直しが届くまでは外す前の下書きを出したままにするので、保存する前の優先度は出ない。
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
          hasDrafts(trialDrafts) &&
          (shown.state !== entry.current.state || shown.tuner !== entry.current.tuner),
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
        style={{ opacity: pending ? staleOpacity : 1 }}
      />
      {/* 狭い画面ではテーブルがはみ出して優先度と状態が隠れるので、予約ごとのカードにする。 */}
      <Table.ScrollContainer minWidth={720} visibleFrom="sm">
        <Table striped verticalSpacing="xs">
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
                input={inputOf(entry)}
                stale={pending}
                readOnly={readOnly || saving || reloading}
                onPriority={(priority) =>
                  update((prev) =>
                    withPriority(prev, entry.reservation.id, priority, inputOf(entry).original),
                  )
                }
                onEnabled={(enabled) =>
                  update((prev) => withDisabled(prev, entry.reservation.id, !enabled))
                }
              />
            ))}
          </Table.Tbody>
        </Table>
      </Table.ScrollContainer>
      <Stack gap="xs" hiddenFrom="sm">
        {conflict.entries.map((entry) => (
          <EntryRow
            layout="card"
            tunerNumbers={tunerNumbers}
            key={entry.reservation.id}
            entry={entry}
            input={inputOf(entry)}
            stale={pending}
            readOnly={readOnly || saving || reloading}
            onPriority={(priority) =>
              update((prev) =>
                withPriority(prev, entry.reservation.id, priority, inputOf(entry).original),
              )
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
            <Button onClick={() => void save()} disabled={!dirty || pending} loading={saving}>
              {t('reservations.conflict.save')}
            </Button>
            <Button
              variant="default"
              onClick={() => update(() => ({}))}
              disabled={!dirty || saving || reloading}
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
// input は、入力に出す優先度と、録画するかどうか。stale なら、試算の結果 (録画する予定と状態) は、いまの入力のものではない。
function EntryRow({
  layout,
  tunerNumbers,
  entry,
  input,
  stale,
  readOnly,
  onPriority,
  onEnabled,
}: {
  layout: 'row' | 'card';
  tunerNumbers: ReadonlyMap<number, number>;
  entry: Entry;
  input: { priority: number; enabled: boolean };
  stale: boolean;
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
        {nameOf(t('reservations.untitled'), reservation.name)}
      </Anchor>
      <Text size="xs" c="dimmed">
        {toHalfWidth(reservation.service.name)}・
        {t(`reservations.kind.${reservation.kind}`, { defaultValue: reservation.kind })}
      </Text>
    </Stack>
  );
  const broadcast = (
    <Text size="sm">
      {dateTimeFormat.format(start)}〜{timeFormat.format(Date.parse(reservation.endAt))}
    </Text>
  );
  const planned = (
    <Text size="sm" style={{ opacity: stale ? staleOpacity : 1 }}>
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
      value={input.priority}
      disabled={readOnly || !input.enabled}
      onChange={(value) => {
        if (typeof value === 'number') {
          onPriority(value);
        }
      }}
    />
  );
  const state = (
    <Group gap={4} wrap="nowrap" style={{ opacity: stale ? staleOpacity : 1 }}>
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
      checked={input.enabled}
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
