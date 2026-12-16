import { Alert, Button, Group, Progress, Stack, Text } from '@mantine/core';
import { useTranslation } from 'react-i18next';

import { formatBytes } from '../futon';
import { detectCapabilities } from '../yunomi/capabilities';
import { offlineSupport, progressRatio } from './offline';
import {
  cancelSave,
  dismissSaveError,
  removeOfflineRecording,
  saveRecording,
  useOfflineRecordings,
  type SaveSource,
} from './store';

type Props = {
  source: SaveSource;
  // videoFormat は、放送の映像の種類。BS4K と 8K は、ブラウザの中で変換できないので保存させない。
  videoFormat: string;
};

// useSaveOffline は、「オフライン保存」をメニューの項目などから始められるよう、保存できるかと、保存を始める関数を返す。
// source が null の録画 (録画中など) と、保存しても見られない端末と録画では、保存できないとする。
export function useSaveOffline(source: SaveSource | null, videoFormat: string) {
  const support = offlineSupport(globalThis, detectCapabilities().convert, videoFormat);
  const { saved, states } = useOfflineRecordings();
  const state = source === null ? undefined : states.get(source.id);
  const stored = source === null ? undefined : saved?.find((meta) => meta.id === source.id);

  return {
    // supported は、この端末とこの録画で、オフライン保存を扱えるかどうか。
    supported: source !== null && support === 'supported',
    // stored は、この録画をこの端末に保存し終えたかどうか。
    stored: stored !== undefined,
    // storedSize は、この端末に保存した録画の大きさ (バイト)。保存していなければ null。
    storedSize: stored?.size ?? null,
    // disabled は、保存した録画の一覧を読み込む前と、保存している間。
    disabled: saved === null || state?.kind === 'saving',
    save: () => {
      if (source !== null) {
        void saveRecording(source);
      }
    },
    remove: () => {
      if (source !== null) {
        void removeOfflineRecording(source.id);
      }
    },
  };
}

// SaveOfflineStatus は、「オフライン保存」をしている間の進み具合と中止、失敗の通知を出す。
// 保存を始める操作は出さない。保存しても見られない端末と録画では、何も出さない。
export function SaveOfflineStatus({ source, videoFormat }: Props) {
  const support = offlineSupport(globalThis, detectCapabilities().convert, videoFormat);
  if (support !== 'supported') {
    return null;
  }

  return (
    <>
      <SaveOfflineProgress source={source} />
      <SaveOfflineError source={source} />
    </>
  );
}

// SaveOfflineProgress は、保存している間の進み具合と中止のボタンを出す。保存していなければ何も出さない。
export function SaveOfflineProgress({ source }: { source: SaveSource }) {
  const { t } = useTranslation();
  const { states } = useOfflineRecordings();
  const state = states.get(source.id);
  if (state?.kind !== 'saving') {
    return null;
  }
  const ratio = progressRatio(state.received, state.total);

  return (
    <Stack gap={4}>
      <Group justify="space-between" gap="xs" wrap="nowrap">
        <Text size="sm" role="status">
          {state.total === null
            ? t('offline.saving', { received: formatBytes(state.received) })
            : t('offline.savingOf', {
                received: formatBytes(state.received),
                total: formatBytes(state.total),
              })}
        </Text>
        <Button size="compact-sm" variant="default" onClick={() => cancelSave(source.id)}>
          {t('offline.cancel')}
        </Button>
      </Group>
      <Progress
        value={ratio === null ? 100 : ratio * 100}
        animated={ratio === null}
        aria-label={t('offline.progress')}
      />
      <Text size="xs" c="dimmed">
        {t('offline.keepOpen')}
      </Text>
    </Stack>
  );
}

// SaveOfflineError は、保存できなかった理由を出す。失敗していなければ何も出さない。
export function SaveOfflineError({ source }: { source: SaveSource }) {
  const { t } = useTranslation();
  const { saved, states } = useOfflineRecordings();
  const state = states.get(source.id);
  const stored = saved?.some((meta) => meta.id === source.id) === true;
  // 保存し終えた録画の再生と削除は、保存を始める操作と同じ所 (ボタンの並びやメニュー) に出すので、ここには何も出さない。
  if (stored || state?.kind !== 'error') {
    return null;
  }

  return (
    <Alert
      color="red"
      role="alert"
      withCloseButton
      onClose={() => dismissSaveError(source.id)}
      closeButtonLabel={t('offline.dismiss')}
    >
      {t(
        state.reason === 'quota'
          ? 'offline.errorQuota'
          : state.reason === 'busy'
            ? 'offline.errorBusy'
            : 'offline.errorFailed',
      )}
    </Alert>
  );
}
