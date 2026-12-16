import { Button, Group, Progress, Stack, Text } from '@mantine/core';
import { notifications, notificationsStore, type NotificationData } from '@mantine/notifications';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';

import { formatBytes, toHalfWidth } from '../futon';
import { progressRatio } from './offline';
import {
  cancelSave,
  saveRecording,
  useOfflineRecordings,
  type SaveResult,
  type SaveSource,
} from './store';

// 端末への保存 (設計書 7.8) の進み具合と結果を、画面の下の通知で出す (#2835)。
// 保存は画面を移っても続くので、保存を始めた画面の中でなく、どの画面でも見える所に出す。

// savedAutoClose は、保存し終えた通知を閉じるまでの時間 (ミリ秒)。失敗の通知は、読めるよう、閉じるまで残す。
const savedAutoClose = 5_000;

// noticeId は、録画 id の保存の通知の ID。録画ごとに 1 つにし、進み具合の通知を結果の通知に差し替える。
const noticeId = (id: string) => `offline-save:${id}`;

// put は、通知を出すか、同じ ID の通知が出ていれば差し替える。
function put(data: NotificationData & { id: string }) {
  const state = notificationsStore.getState();
  if ([...state.notifications, ...state.queue].some((item) => item.id === data.id)) {
    notifications.update(data);
  } else {
    notifications.show(data);
  }
}

// SavingProgress は、録画 id を保存している間の進み具合と中止のボタン。
function SavingProgress({ id }: { id: string }) {
  const { t } = useTranslation();
  const state = useOfflineRecordings().states.get(id);
  // 保存を終えてから、結果の通知に差し替わるまでの間は、何も出さない。
  if (state === undefined) {
    return null;
  }
  const ratio = progressRatio(state.received, state.total);

  return (
    <Stack gap={4}>
      <Group justify="space-between" gap="xs" wrap="nowrap">
        <Text size="sm">
          {state.total === null
            ? t('offline.saving', { received: formatBytes(state.received) })
            : t('offline.savingOf', {
                received: formatBytes(state.received),
                total: formatBytes(state.total),
              })}
        </Text>
        <Button
          size="compact-sm"
          variant="default"
          // 狭い画面でも、文字を欠けさせない。
          style={{ flexShrink: 0 }}
          onClick={() => cancelSave(id)}
        >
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

// notifySaving は、保存を始めた通知を出す。利用者が閉じても保存は続き、進み具合は「端末に保存した録画」の画面で見られる。
export function notifySaving(t: TFunction, source: Pick<SaveSource, 'id' | 'name'>) {
  put({
    id: noticeId(source.id),
    title: toHalfWidth(source.name),
    message: <SavingProgress id={source.id} />,
    // 前の失敗の通知が残っていれば差し替えるので、その色も戻す。
    color: undefined,
    autoClose: false,
    role: 'status',
    closeButtonProps: { 'aria-label': t('app.close') },
  });
}

// notifySaveResult は、保存の通知を、結果 result の通知に差し替える。閉じられていれば出し直す。中止したときは、通知を消す。
export function notifySaveResult(
  t: TFunction,
  source: Pick<SaveSource, 'id' | 'name'>,
  result: SaveResult,
) {
  const id = noticeId(source.id);
  const title = toHalfWidth(source.name);
  switch (result.kind) {
    case 'running':
      return;
    case 'canceled':
      notifications.hide(id);

      return;
    case 'saved':
      put({
        id,
        title,
        message: t('offline.savedSize', { size: formatBytes(result.size) }),
        color: 'teal',
        autoClose: savedAutoClose,
        role: 'status',
        closeButtonProps: { 'aria-label': t('app.close') },
      });

      return;
    case 'error':
      put({
        id,
        title,
        message: t(
          result.reason === 'quota'
            ? 'offline.errorQuota'
            : result.reason === 'busy'
              ? 'offline.errorBusy'
              : 'offline.errorFailed',
        ),
        color: 'red',
        autoClose: false,
        role: 'alert',
        closeButtonProps: { 'aria-label': t('app.close') },
      });
  }
}

// saveWithNotice は、録画を端末に保存し、進み具合と結果を通知で出す。
export async function saveWithNotice(t: TFunction, source: SaveSource): Promise<void> {
  const saving = saveRecording(source);
  notifySaving(t, source);
  notifySaveResult(t, source, await saving);
}
