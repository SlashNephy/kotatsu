import { CloseButton, Group, Progress, Stack, Text } from '@mantine/core';
import { notifications, notificationsStore, type NotificationData } from '@mantine/notifications';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';

import { formatBytes, toHalfWidth } from '../futon';
import { progressRatio } from './offline';
import {
  cancelSave,
  isSaving,
  resumeUnfinishedSaves,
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

// SavingProgress は、録画 id を保存している間の進み具合と、保存を中止する × のボタン。
function SavingProgress({ id }: { id: string }) {
  const { t } = useTranslation();
  const state = useOfflineRecordings().states.get(id);
  // 保存を終えてから、結果の通知に差し替わるまでの間は、何も出さない。
  if (state === undefined) {
    return null;
  }
  const ratio = progressRatio(state.received, state.total);

  return (
    <Group gap="xs" wrap="nowrap">
      <Stack gap={4} flex={1} miw={0}>
        <Text size="sm">
          {state.total === null
            ? t('offline.saving', { received: formatBytes(state.received) })
            : t('offline.savingOf', {
                received: formatBytes(state.received),
                total: formatBytes(state.total),
              })}
        </Text>
        <Progress
          value={ratio === null ? 100 : ratio * 100}
          animated={ratio === null}
          aria-label={t('offline.progress')}
        />
        <Text size="xs" c="dimmed">
          {t(state.mode === 'background' ? 'offline.keepGoing' : 'offline.resumeLater')}
        </Text>
      </Stack>
      <CloseButton
        aria-label={t('offline.cancel')}
        title={t('offline.cancel')}
        onClick={() => cancelSave(id)}
      />
    </Group>
  );
}

// notifySaving は、保存を始めた通知を出す。保存している間は、通知だけを閉じられないようにする。
// 通知の × は「閉じる」と「中止」のどちらにも読めるので、中止だけにし、スワイプでも閉じさせない。
export function notifySaving(source: Pick<SaveSource, 'id' | 'name'>) {
  put({
    id: noticeId(source.id),
    title: toHalfWidth(source.name),
    message: <SavingProgress id={source.id} />,
    // 前の失敗の通知が残っていれば差し替えるので、その色も戻す。
    color: undefined,
    autoClose: false,
    allowClose: false,
    role: 'status',
  });
}

// notifySaveResult は、保存の通知を、結果 result の通知に差し替える。中止したときは、通知を消す。
export function notifySaveResult(
  t: TFunction,
  source: Pick<SaveSource, 'id' | 'name'>,
  result: SaveResult,
) {
  const id = noticeId(source.id);
  const title = toHalfWidth(source.name);
  switch (result.kind) {
    case 'running':
      // ほかのタブが保存していて、このタブで進み具合を追っていなければ、出した通知を閉じる。
      if (!isSaving(source.id)) {
        notifications.hide(id);
      }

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
        allowClose: true,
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
              : result.reason === 'interrupted'
                ? 'offline.errorInterrupted'
                : 'offline.errorFailed',
        ),
        color: 'red',
        autoClose: false,
        role: 'alert',
        allowClose: true,
        closeButtonProps: { 'aria-label': t('app.close') },
      });
  }
}

// saveWithNotice は、録画を端末に保存し、進み具合と結果を通知で出す。
export async function saveWithNotice(t: TFunction, source: SaveSource): Promise<void> {
  const saving = saveRecording(source);
  notifySaving(source);
  notifySaveResult(t, source, await saving);
}

// resumeWithNotice は、ページを閉じる前に始めた保存を拾い、進み具合と結果を通知で出す (#2837)。
// 止まったところから続きを保存するもの (ほかのブラウザ) と、ブラウザが受け取っている途中のもの (Background Fetch) がある。
export async function resumeWithNotice(t: TFunction): Promise<void> {
  // 進み具合は、拾って保存し始めたときに出す。ほかのタブが保存し終えるのを待った末に、拾わなかったものは出さない。
  const unfinished = await resumeUnfinishedSaves(notifySaving).catch(() => []);
  await Promise.all(unfinished.map(async (save) => notifySaveResult(t, save, await save.saving)));
}
