import { Alert, Button, Group, Stack, Text, TextInput } from '@mantine/core';
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import { useDataChanges } from '../changes/DataChanges';
import { zonedFormat } from '../futon';
import { useTimeZoneLabel } from '../futon/timeZone';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import { fromInputValue, toInputValue, validateRange } from '../reservations/timeReservation';
import type { TunerServerDowntimesAddMutation } from './__generated__/TunerServerDowntimesAddMutation.graphql';
import type { TunerServerDowntimesQuery } from './__generated__/TunerServerDowntimesQuery.graphql';
import type { TunerServerDowntimesRemoveMutation } from './__generated__/TunerServerDowntimesRemoveMutation.graphql';

const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

const formatTime = (time: string) => dateTimeFormat.format(Date.parse(time));

const minuteMs = 60_000;
const hourMs = 60 * minuteMs;

// TunerServerDowntimes は、チューナーサーバーを止める予定を登録し、消す欄 (設計書 3.7、#3333)。この間は、接続できなくなっても通知しない。
export function TunerServerDowntimes() {
  const { t } = useTranslation();
  const [version, setVersion] = useState(0);
  // ほかの管理者が変えたら、読み直す (#869)。
  const adminChanges = useDataChanges(['ADMIN']);
  const data = useLazyLoadQuery<TunerServerDowntimesQuery>(
    graphql`
      query TunerServerDowntimesQuery {
        tunerServerDowntimes {
          id
          startAt
          endAt
        }
      }
    `,
    {},
    { fetchKey: `${version}:${adminChanges}`, fetchPolicy: 'store-and-network' },
  );
  const [remove, removing] = useMutation<TunerServerDowntimesRemoveMutation>(graphql`
    mutation TunerServerDowntimesRemoveMutation($id: ID!) {
      removeTunerServerDowntime(id: $id)
    }
  `);
  const [removeFailed, setRemoveFailed] = useState(false);
  const refresh = () => setVersion((current) => current + 1);

  return (
    <Stack gap="xs">
      <Text size="sm" c="dimmed">
        {t('admin.system.downtimes.description')}
      </Text>
      {data.tunerServerDowntimes.map((downtime) => (
        <Group key={downtime.id} gap="xs">
          <Text size="sm">
            {t('admin.system.downtimes.span', {
              start: formatTime(downtime.startAt),
              end: formatTime(downtime.endAt),
            })}
          </Text>
          <Button
            size="compact-sm"
            variant="default"
            disabled={removing}
            aria-label={t('admin.system.downtimes.removeLabel', {
              start: formatTime(downtime.startAt),
              end: formatTime(downtime.endAt),
            })}
            onClick={() => {
              setRemoveFailed(false);
              remove({
                variables: { id: downtime.id },
                onCompleted: (_response, errors) => {
                  setRemoveFailed(errors != null && errors.length > 0);
                  refresh();
                },
                onError: () => setRemoveFailed(true),
              });
            }}
          >
            {t('admin.system.downtimes.remove')}
          </Button>
        </Group>
      ))}
      {removeFailed && (
        <Alert color="red" role="alert">
          {t('admin.system.downtimes.removeError')}
        </Alert>
      )}
      <DowntimeForm onAdded={refresh} />
    </Stack>
  );
}

const rangeErrorKeys = {
  order: 'admin.system.downtimes.error.order',
  tooLong: 'admin.system.downtimes.error.tooLong',
  past: 'admin.system.downtimes.error.past',
} as const;

// DowntimeForm は、止める予定を登録する欄。初めの値は、今から 1 時間。
function DowntimeForm({ onAdded }: { onAdded: () => void }) {
  const { t } = useTranslation();
  const zoneLabel = useTimeZoneLabel();
  const [add, adding] = useMutation<TunerServerDowntimesAddMutation>(graphql`
    mutation TunerServerDowntimesAddMutation($startAt: Time!, $endAt: Time!) {
      addTunerServerDowntime(startAt: $startAt, endAt: $endAt) {
        id
      }
    }
  `);
  const [initialStart] = useState(() => Math.floor(Date.now() / minuteMs) * minuteMs);
  const [start, setStart] = useState(() => toInputValue(initialStart));
  const [end, setEnd] = useState(() => toInputValue(initialStart + hourMs));
  const [past, setPast] = useState(false);
  const [failed, setFailed] = useState(false);
  const startMs = fromInputValue(start);
  const endMs = fromInputValue(end);
  // 止める予定の長さの上限は、時刻予約と同じ 24 時間。
  const rangeError = validateRange(startMs, endMs) ?? (past ? 'past' : null);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (rangeError !== null || startMs === null || endMs === null) {
      return;
    }
    if (endMs <= Date.now()) {
      setPast(true);

      return;
    }
    setFailed(false);
    add({
      variables: {
        startAt: new Date(startMs).toISOString(),
        endAt: new Date(endMs).toISOString(),
      },
      // Relay は、data とともに返ったエラーを、onError ではなく onCompleted に渡す。
      onCompleted: (_response, errors) =>
        errors != null && errors.length > 0 ? setFailed(true) : onAdded(),
      onError: () => setFailed(true),
    });
  };

  return (
    <form onSubmit={submit}>
      <Stack gap="xs">
        <Group gap="xs" align="flex-start">
          <TextInput
            size="xs"
            type="datetime-local"
            label={t('admin.system.downtimes.startAt')}
            value={start}
            onChange={(event) => setStart(event.currentTarget.value)}
            required
            withAsterisk={false}
          />
          <TextInput
            size="xs"
            type="datetime-local"
            label={t('admin.system.downtimes.endAt')}
            value={end}
            onChange={(event) => {
              setEnd(event.currentTarget.value);
              setPast(false);
            }}
            error={
              rangeError !== null && rangeError !== 'missing'
                ? t(rangeErrorKeys[rangeError])
                : undefined
            }
            required
            withAsterisk={false}
          />
        </Group>
        <Text size="xs" c="dimmed">
          {t('admin.system.downtimes.zone', { zone: zoneLabel })}
        </Text>
        {failed && (
          <Alert color="red" role="alert">
            {t('admin.system.downtimes.addError')}
          </Alert>
        )}
        <Group>
          <Button type="submit" size="xs" loading={adding} disabled={rangeError !== null}>
            {t('admin.system.downtimes.add')}
          </Button>
        </Group>
      </Stack>
    </form>
  );
}
