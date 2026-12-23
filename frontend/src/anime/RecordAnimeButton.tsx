import { Button, Stack, Text } from '@mantine/core';
import { notifications } from '@mantine/notifications';
import { Check } from 'lucide-react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import { destinationNames, type AnimeRecordDestinationName } from '../animeRecords/destinations';
import { graphQLErrorDetails } from '../relay/environment';
import type {
  RecordAnimeButtonMutation,
  RecordAnimeButtonMutation$data,
  RecordAnimeEpisodesInput,
} from './__generated__/RecordAnimeButtonMutation.graphql';

type Failure = 'already' | 'notConnected' | 'unavailable' | 'failed';

type Destinations = RecordAnimeButtonMutation$data['recordAnimeEpisodesNow']['destinations'];

// RecordAnimeButton は、見たアニメを、連携した Annict と AniList に手で記録するボタン (設計書 3.8、#1232)。
// 押したらその場で記録先へ送り、記録先ごとの結果を出す (#2920)。その場で送れなかったエピソードは、後で送り直して結果を通知する。視聴者ロールのユーザーも使える。
export function RecordAnimeButton({
  input,
  label,
}: {
  input: RecordAnimeEpisodesInput;
  label: string;
}) {
  const { t } = useTranslation();
  const [record, recording] = useMutation<RecordAnimeButtonMutation>(graphql`
    mutation RecordAnimeButtonMutation($input: RecordAnimeEpisodesInput!) {
      recordAnimeEpisodesNow(input: $input) {
        destinations {
          destination
          recorded
          failed
          queued
          reason
        }
      }
    }
  `);
  const [destinations, setDestinations] = useState<Destinations | null>(null);
  const [failure, setFailure] = useState<Failure | null>(null);
  const onFailed = (error: unknown) => {
    const { code } = graphQLErrorDetails(error);
    setFailure(
      code === 'CONFLICT'
        ? 'already'
        : code === 'NOT_FOUND'
          ? 'notConnected'
          : code === 'FORBIDDEN'
            ? 'unavailable'
            : 'failed',
    );
  };
  const onClick = () => {
    // 前の結果は、記録し直した結果で置き換える。失敗したときに、前の結果と並べて出さない。
    setFailure(null);
    setDestinations(null);
    record({
      variables: { input },
      onCompleted: (response, errors) => {
        if (errors != null && errors.length > 0) {
          onFailed({ source: { errors } });

          return;
        }
        const result = response.recordAnimeEpisodesNow.destinations;
        setDestinations(result);
        // 記録したエピソードが進むと、視聴管理のカードは次のエピソードのボタンに作り直すので、結果を画面の通知にも出す。
        notifications.show({
          message: (
            <Stack gap={0}>
              {result.map((d) => (
                <DestinationResult key={d.destination} destination={d} />
              ))}
            </Stack>
          ),
          color: result.some((d) => d.failed > 0)
            ? 'red'
            : result.some((d) => d.queued > 0)
              ? 'gray'
              : 'teal',
          role: result.some((d) => d.failed > 0) ? 'alert' : 'status',
        });
      },
      onError: onFailed,
    });
  };

  // 記録できなかったエピソードがあれば、もう一度押して記録し直せるよう、ボタンを残す。
  const retryable = destinations === null || destinations.some((d) => d.failed > 0);

  return (
    <>
      {retryable && (
        <Button size="compact-xs" variant="default" loading={recording} onClick={onClick}>
          {label}
        </Button>
      )}
      {destinations !== null && (
        <Stack gap={0} role="status">
          {destinations.map((d) => (
            <DestinationResult key={d.destination} destination={d} />
          ))}
        </Stack>
      )}
      {failure !== null && (
        <Text size="xs" c={failure === 'already' ? 'dimmed' : 'red'} role="alert">
          {t(`anime.record.${failure}`)}
        </Text>
      )}
    </>
  );
}

// DestinationResult は、1 つの記録先の結果を出す。記録できなかったエピソードがあればその理由を、送り直すエピソードがあればそのことを、それ以外は記録したことを出す。
function DestinationResult({ destination }: { destination: Destinations[number] }) {
  const { t } = useTranslation();
  const name =
    destinationNames[destination.destination as AnimeRecordDestinationName] ??
    destination.destination;
  if (destination.failed > 0) {
    return (
      <Text size="xs" c="red">
        {t('anime.record.rejected', { destination: name, reason: destination.reason ?? '' })}
      </Text>
    );
  }
  if (destination.queued > 0) {
    return (
      <Text size="xs" c="dimmed">
        {t('anime.record.queued', { destination: name })}
      </Text>
    );
  }

  return (
    <Text size="xs" c="teal">
      <Check size={12} aria-hidden /> {t('anime.record.recorded', { destination: name })}
    </Text>
  );
}
