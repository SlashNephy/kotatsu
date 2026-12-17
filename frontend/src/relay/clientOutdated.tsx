import { Button, Stack, Text } from '@mantine/core';
import { notifications } from '@mantine/notifications';
import { useTranslation } from 'react-i18next';

import i18n from '../i18n';

// noticeId は、画面の再読み込みを促す通知の ID。続けて失敗しても、通知を 1 つにする。
const noticeId = 'client-outdated';

// remindAfterMs は、利用者が通知を閉じてから、次の失敗でまた通知を出すまでの時間。
// 再生位置の保存のように、数秒おきに送る操作が失敗し続けても、閉じた直後にまた出さないようにする。
const remindAfterMs = 10 * 60_000;

let closedAt: number | undefined;

// resetClientOutdated は、通知を閉じた日時を忘れる。テストの間で状態を残さないために使う。
export function resetClientOutdated(): void {
  closedAt = undefined;
}

function ReloadMessage() {
  const { t } = useTranslation();

  return (
    <Stack gap="xs" align="flex-start">
      <Text size="sm">{t('clientOutdated.message')}</Text>
      <Button size="xs" onClick={() => window.location.reload()}>
        {t('clientOutdated.reload')}
      </Button>
    </Stack>
  );
}

// notifyClientOutdated は、画面のバージョンが古く、サーバーが操作を受け付けないので、再読み込みするよう通知する (#2864)。
// 入力の途中の内容や、再生中の映像を失わないよう、自動では再読み込みしない。
export function notifyClientOutdated(): void {
  if (closedAt !== undefined && Date.now() - closedAt < remindAfterMs) {
    return;
  }
  notifications.show({
    id: noticeId,
    title: i18n.t('clientOutdated.title'),
    message: <ReloadMessage />,
    color: 'amber',
    autoClose: false,
    role: 'alert',
    closeButtonProps: { 'aria-label': i18n.t('app.close') },
    onClose: () => {
      closedAt = Date.now();
    },
  });
}
