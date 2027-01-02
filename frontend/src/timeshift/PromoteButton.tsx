import { Alert, Anchor, Button, Group, Modal, Stack, Text } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { CircleDot } from 'lucide-react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import { ProgramTitle } from '../futon';
import { RecordingStateBadge } from '../recordings/RecordingStateBadge';
import { graphQLErrorDetails } from '../relay/environment';
import type { PromoteButtonMutation } from './__generated__/PromoteButtonMutation.graphql';

// PromoteButton は、番組を録画に昇格するボタン (設計書 5.7)。放送中の番組は番組予約を作り、放送の終わった番組は
// バッファから録画として出力する。どちらも録画や予約が増えるので、押したら確認する。
// 昇格したら、ボタンの代わりに、予約したことか、録画として出力している途中であることを出す。
export function PromoteButton({
  serviceId,
  name,
  startAt,
  onAir,
  promoting,
}: {
  serviceId: string;
  name: string;
  startAt: string;
  onAir: boolean;
  promoting: boolean;
}) {
  const { t } = useTranslation();
  const [commit, inFlight] = useMutation<PromoteButtonMutation>(graphql`
    mutation PromoteButtonMutation($serviceId: ID!, $startAt: Time!) {
      promoteTimeshiftProgram(serviceId: $serviceId, startAt: $startAt) {
        recording {
          id
        }
        reservation {
          id
        }
      }
    }
  `);
  const [result, setResult] = useState<'promoting' | 'reserved' | null>(null);
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState(false);
  if (result === 'reserved') {
    return (
      <Anchor size="sm" renderRoot={(props) => <Link {...props} to="/reservations" />}>
        {t('timeshift.reserved')}
      </Anchor>
    );
  }
  if (promoting || result === 'promoting') {
    // 出力している間、録画は録画中なので、ほかの画面と同じマークで出す。
    return <RecordingStateBadge state="RECORDING" size="sm" />;
  }
  const promote = () => {
    setError(false);
    commit({
      variables: { serviceId, startAt },
      onCompleted: (response, errors) => {
        if (errors != null && errors.length > 0) {
          setError(true);

          return;
        }
        setResult(response.promoteTimeshiftProgram.reservation != null ? 'reserved' : 'promoting');
      },
      // 同じ番組をほかで昇格していれば、出力している途中として出す。
      onError: (cause) =>
        graphQLErrorDetails(cause).code === 'CONFLICT' ? setResult('promoting') : setError(true),
    });
  };

  return (
    <>
      <Button
        size="compact-sm"
        variant="default"
        leftSection={<CircleDot size={12} aria-hidden />}
        onClick={() => {
          setError(false);
          setConfirming(true);
        }}
      >
        {t('timeshift.promote')}
      </Button>
      <Modal
        opened={confirming}
        onClose={() => setConfirming(false)}
        title={t('timeshift.promote')}
      >
        <Stack>
          <Text size="sm" fw={700}>
            {name === '' ? t('timeshift.untitled') : <ProgramTitle name={name} />}
          </Text>
          <Text size="sm" c="dimmed">
            {onAir ? t('timeshift.promoteOnAirDescription') : t('timeshift.promoteDescription')}
          </Text>
          {error && (
            <Alert color="red" role="alert">
              {t('timeshift.promoteError')}
            </Alert>
          )}
          <Group justify="flex-end">
            <Button variant="default" onClick={() => setConfirming(false)}>
              {t('reservations.cancel')}
            </Button>
            <Button loading={inFlight} onClick={promote}>
              {t('timeshift.promote')}
            </Button>
          </Group>
        </Stack>
      </Modal>
    </>
  );
}
