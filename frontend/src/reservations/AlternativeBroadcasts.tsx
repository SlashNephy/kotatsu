import { Alert, Box, Group, Stack, Text } from '@mantine/core';
import { Suspense, useDeferredValue, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useFragment, useMutation } from 'react-relay';

import { useDataChanges } from '../changes/DataChanges';
import type { ChangeChannel } from '../changes/dataChanges';
import { DateText, ErrorBoundary, ProgramTitle, zonedFormat } from '../futon';
import { ServiceLabel } from '../guide/ServiceLabel';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import type { AlternativeBroadcasts_broadcasts$key } from './__generated__/AlternativeBroadcasts_broadcasts.graphql';
import type { AlternativeBroadcastsQuery } from './__generated__/AlternativeBroadcastsQuery.graphql';
import type { AlternativeBroadcastsRecordingQuery } from './__generated__/AlternativeBroadcastsRecordingQuery.graphql';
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

// AlternativeBroadcasts は、録れない予約の番組と同じエピソードの、これから始まる別の放送を並べ、予約できるようにする (#3275、設計書 4.4)。
// 別の放送がなければ何も出さない。読み込む間も、読み込みに失敗しても、元の予約の情報は見られるよう、ここだけを出さない。
// 読み込みを外側で待つと、開いている番組の詳細が消え、競合の比較では試算の完了が遅れる。
export function AlternativeBroadcasts(props: {
  // programId は、録れない予約の番組。
  programId: string;
  canEdit: boolean;
}) {
  return (
    <ErrorBoundary fallback={() => null}>
      <Suspense fallback={null}>
        <ProgramAlternatives {...props} />
      </Suspense>
    </ErrorBoundary>
  );
}

// RerecordableBroadcasts は、失敗したか欠けた録画を録り直せる放送を、録画の詳細に並べる (#3275、設計書 4.4)。
// 放送がないとき、読み込む間、読み込みに失敗したときは、AlternativeBroadcasts と同じく何も出さない。
export function RerecordableBroadcasts(props: { recordingId: string; canEdit: boolean }) {
  return (
    <ErrorBoundary fallback={() => null}>
      <Suspense fallback={null}>
        <RecordingAlternatives {...props} />
      </Suspense>
    </ErrorBoundary>
  );
}

function ProgramAlternatives({ programId, canEdit }: { programId: string; canEdit: boolean }) {
  const { t } = useTranslation();
  // 予約するか番組表が変わったら読み直す。読み直す間は、前の一覧を出したままにする。
  const changes = useDeferredValue(useDataChanges(alternativeChannels));
  const { alternativeBroadcasts } = useLazyLoadQuery<AlternativeBroadcastsQuery>(
    graphql`
      query AlternativeBroadcastsQuery($program: ID!) {
        alternativeBroadcasts(program: $program) {
          ...AlternativeBroadcasts_broadcasts
        }
      }
    `,
    { program: programId },
    { fetchKey: changes, fetchPolicy: 'store-and-network' },
  );

  return (
    <BroadcastList
      title={t('reservations.alternatives.title')}
      broadcasts={alternativeBroadcasts}
      canEdit={canEdit}
    />
  );
}

function RecordingAlternatives({
  recordingId,
  canEdit,
}: {
  recordingId: string;
  canEdit: boolean;
}) {
  const { t } = useTranslation();
  const changes = useDeferredValue(useDataChanges(alternativeChannels));
  const { node } = useLazyLoadQuery<AlternativeBroadcastsRecordingQuery>(
    graphql`
      query AlternativeBroadcastsRecordingQuery($recording: ID!) {
        node(id: $recording) {
          ... on Recording {
            alternativeBroadcasts {
              ...AlternativeBroadcasts_broadcasts
            }
          }
        }
      }
    `,
    { recording: recordingId },
    { fetchKey: changes, fetchPolicy: 'store-and-network' },
  );
  const broadcasts = node?.alternativeBroadcasts ?? [];
  if (broadcasts.length === 0) {
    return null;
  }

  return (
    <Box mt="xs">
      <BroadcastList
        title={t('recordings.rerecordable')}
        broadcasts={broadcasts}
        canEdit={canEdit}
      />
    </Box>
  );
}

// BroadcastList は、別の放送の一覧。見出し title を付け、放送ごとに、録れる見込みと予約のボタンを出す。
function BroadcastList({
  title,
  broadcasts,
  canEdit,
}: {
  title: string;
  broadcasts: AlternativeBroadcasts_broadcasts$key;
  canEdit: boolean;
}) {
  const { t } = useTranslation();
  const alternativeBroadcasts = useFragment(
    graphql`
      fragment AlternativeBroadcasts_broadcasts on AlternativeBroadcast @relay(plural: true) {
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
    `,
    broadcasts,
  );
  const [commit, reserving] = useMutation<AlternativeBroadcastsReserveMutation>(graphql`
    mutation AlternativeBroadcastsReserveMutation($program: ID!) {
      # 番組に結び付けた後に、同じ番組の詳細が読む項目を、すべて返す。返さないと、ストアにない項目を読んで落ちる。
      createProgramReservation(input: { program: $program }) {
        id
        enabled
        kind
        assignment {
          state
          plannedStartAt
          plannedEndAt
          ...ReservationPeers_assignment
        }
        rules {
          id
          name
        }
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
    <Stack gap="xs" component="section" aria-label={title}>
      <Text size="sm" fw={700}>
        {title}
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
                    .join(t('reservations.peerSeparator')),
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
