import { Alert, Group, Stack, Text } from '@mantine/core';
import { useDeferredValue, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import { useDataChanges } from '../changes/DataChanges';
import type { ChangeChannel } from '../changes/dataChanges';
import { DateText, ErrorBoundary, ProgramTitle, zonedFormat } from '../futon';
import { ServiceLabel } from '../guide/ServiceLabel';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import type { AlternativeBroadcastsQuery } from './__generated__/AlternativeBroadcastsQuery.graphql';
import type { AlternativeBroadcastsReserveMutation } from './__generated__/AlternativeBroadcastsReserveMutation.graphql';
import { nameOf } from './ConflictEntries';
import { ReserveButton, ReservedBadge } from './ReserveButton';

const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

const alternativeChannels: readonly ChangeChannel[] = ['EPG', 'RESERVATIONS', 'ASSIGNMENTS'];

type Props = {
  // programId は、録れない予約の番組。
  programId: string;
  canEdit: boolean;
};

// AlternativeBroadcasts は、録れない予約の番組と同じエピソードの、これから始まる別の放送を並べ、予約できるようにする (#3275、設計書 4.4)。
// 別の放送がなければ何も出さない。読み込みに失敗しても、元の予約の情報は見られるよう、ここだけを出さない。
export function AlternativeBroadcasts(props: Props) {
  return (
    <ErrorBoundary fallback={() => null}>
      <Alternatives {...props} />
    </ErrorBoundary>
  );
}

function Alternatives({ programId, canEdit }: Props) {
  const { t } = useTranslation();
  // 予約するか番組表が変わったら読み直す。読み直す間は、前の一覧を出したままにする。
  const changes = useDeferredValue(useDataChanges(alternativeChannels));
  const { alternativeBroadcasts } = useLazyLoadQuery<AlternativeBroadcastsQuery>(
    graphql`
      query AlternativeBroadcastsQuery($program: ID!) {
        alternativeBroadcasts(program: $program) {
          program {
            id
            name
            startAt
            service {
              name
              logoUrl
            }
            reservation {
              id
              enabled
            }
          }
          forecast {
            state
            worsened {
              id
              name
            }
          }
        }
      }
    `,
    { program: programId },
    { fetchKey: changes, fetchPolicy: 'store-and-network' },
  );
  const [commit, reserving] = useMutation<AlternativeBroadcastsReserveMutation>(graphql`
    mutation AlternativeBroadcastsReserveMutation($program: ID!) {
      createProgramReservation(input: { program: $program }) {
        id
        enabled
      }
    }
  `);
  const [busy, setBusy] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);
  if (alternativeBroadcasts.length === 0) {
    return null;
  }

  const reserve = (program: string) => {
    setFailed(false);
    setBusy(program);
    commit({
      variables: { program },
      // 作った予約を番組に結び付け、読み直す前から予約済みを出す。
      updater: (store) => {
        const reservation = store.getRootField('createProgramReservation');
        if (reservation != null) {
          store.get(program)?.setLinkedRecord(reservation, 'reservation');
        }
      },
      onCompleted: (_, errors) => setFailed(errors != null && errors.length > 0),
      onError: () => setFailed(true),
    });
  };

  return (
    <Stack gap="xs" component="section" aria-label={t('reservations.alternatives.title')}>
      <Text size="sm" fw={700}>
        {t('reservations.alternatives.title')}
      </Text>
      {alternativeBroadcasts.map(({ program, forecast }) => (
        <Group key={program.id} gap="sm" wrap="nowrap" justify="space-between">
          <Stack gap={0} style={{ minWidth: 0 }}>
            <Text size="sm" truncate>
              <ProgramTitle name={program.name} />
            </Text>
            <Group gap="xs" wrap="nowrap">
              <DateText>{dateTimeFormat.format(Date.parse(program.startAt))}</DateText>
              <Text size="xs" c="dimmed" truncate>
                <ServiceLabel name={program.service.name} logoUrl={program.service.logoUrl} />
              </Text>
            </Group>
            {/* 録れる見込みなら何も添えない。 */}
            {forecast != null && forecast.state !== 'OK' && (
              <Text size="xs" c="red">
                {t(`reservations.state.${forecast.state}`, { defaultValue: forecast.state })}
              </Text>
            )}
            {forecast != null && forecast.worsened.length > 0 && (
              <Text size="xs" c="red">
                {t('reservations.alternatives.worsened', {
                  names: forecast.worsened
                    .map(({ name }) =>
                      t('reservations.alternatives.name', {
                        name: nameOf(t('reservations.untitled'), name),
                      }),
                    )
                    .join(''),
                })}
              </Text>
            )}
          </Stack>
          {program.reservation?.enabled === true ? (
            <ReservedBadge />
          ) : (
            canEdit && (
              <ReserveButton
                name={program.name}
                loading={reserving && busy === program.id}
                disabled={reserving && busy !== program.id}
                onClick={() => reserve(program.id)}
              />
            )
          )}
        </Group>
      ))}
      {failed && (
        <Alert color="red" role="alert" withCloseButton onClose={() => setFailed(false)}>
          {t('recordings.nextEpisodes.reserveError')}
        </Alert>
      )}
    </Stack>
  );
}
