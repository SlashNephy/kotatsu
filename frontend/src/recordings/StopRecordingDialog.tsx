import { Alert, Button, Group, Modal, Stack, Text } from '@mantine/core';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import { ProgramTitle } from '../futon';
import type { StopRecordingDialogMutation } from './__generated__/StopRecordingDialogMutation.graphql';

type Props = {
  reservationId: string;
  // byRule は、ルールで入った予約かどうか。分からなければ false にする。
  byRule: boolean;
  name: string;
  // forget なら、消えた予約を Relay のストアからも消す。予約を番組に結び付けて出している画面で使う。
  forget?: boolean;
  onClose: () => void;
  // onStopped は、中止したら呼ぶ。kept は、予約を消さずに無効にしたかどうか (ルール予約とリレー予約)。
  onStopped: (kept: boolean) => void;
};

// StopRecordingDialog は、録画中の録画を中止する前に確認する。手動予約は消し、ルール予約は無効にする (deleteReservation) と、
// mikan がその時点で録画を止め、それまでに録れたファイルを残す (設計書 5.5)。
export function StopRecordingDialog({
  reservationId,
  byRule,
  name,
  forget = false,
  onClose,
  onStopped,
}: Props) {
  const { t } = useTranslation();
  const [error, setError] = useState(false);
  const [commit, inFlight] = useMutation<StopRecordingDialogMutation>(graphql`
    mutation StopRecordingDialogMutation($id: ID!) {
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
    <Modal opened onClose={onClose} title={t('recordings.stop.title')}>
      <Stack>
        <Text size="sm" fw={700}>
          {name === '' ? t('reservations.untitled') : <ProgramTitle name={name} />}
        </Text>
        <Text size="sm" c="dimmed">
          {byRule ? t('recordings.stop.ruleDescription') : t('recordings.stop.description')}
        </Text>
        {error && (
          <Alert color="red" role="alert">
            {t('recordings.stop.error')}
          </Alert>
        )}
        <Group justify="flex-end">
          <Button variant="default" onClick={onClose}>
            {t('reservations.cancel')}
          </Button>
          <Button
            color="red"
            loading={inFlight}
            onClick={() => {
              setError(false);
              commit({
                variables: { id: reservationId },
                updater: (store) => {
                  const payload = store.getRootField('deleteReservation');
                  if (forget && payload?.getLinkedRecord('reservation') == null) {
                    store.delete(reservationId);
                  }
                },
                onCompleted: (response, errors) =>
                  errors != null && errors.length > 0
                    ? setError(true)
                    : onStopped(response.deleteReservation.reservation != null),
                onError: () => setError(true),
              });
            }}
          >
            {t('recordings.stop.confirm')}
          </Button>
        </Group>
      </Stack>
    </Modal>
  );
}
