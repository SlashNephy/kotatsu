import { Alert, Button, Group, Text } from '@mantine/core';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';

import { PlayerAlert } from './PlayerControls';
import type { EventRelay, RelayNotice } from './useEventRelay';

// useRelayText は、イベントリレーの追従で出す通知の見出しと、ボタンの文言と操作を返す (#2791)。ボタンがなければ action は null。
function useRelayText(
  relay: EventRelay,
  notice: RelayNotice,
): { title: string; action: { label: string; onClick: () => void } | null } {
  const { t } = useTranslation();
  switch (notice.kind) {
    case 'followed':
      return {
        title: t('live.relay.followed', { from: notice.from.name }),
        action: {
          label: t('live.relay.goBack', { from: notice.from.name }),
          onClick: relay.goBack,
        },
      };
    case 'waiting':
      return {
        title: t('live.relay.waiting', { to: notice.target.service.name }),
        action: {
          label: t('live.relay.switchNow', { to: notice.target.service.name }),
          onClick: relay.switchTo,
        },
      };
    case 'switching':
      return { title: t('live.relay.switching', { to: notice.target.service.name }), action: null };
    case 'unavailable':
      return {
        title: t('live.relay.unavailable', { to: notice.target.service.name }),
        action: {
          label: t('live.relay.switchNow', { to: notice.target.service.name }),
          onClick: relay.switchTo,
        },
      };
  }
}

// EventRelayAlert は、イベントリレーの追従で出す通知を、映像の下に出す (#2791)。
export function EventRelayAlert({ relay, notice }: { relay: EventRelay; notice: RelayNotice }) {
  const { t } = useTranslation();
  const { title, action } = useRelayText(relay, notice);

  return (
    <Alert
      color={notice.kind === 'unavailable' ? 'amber' : 'blue'}
      role="status"
      withCloseButton={notice.kind !== 'switching'}
      closeButtonLabel={t('app.close')}
      onClose={relay.dismiss}
    >
      <Group gap="sm" justify="space-between">
        <Text size="sm">{title}</Text>
        {action !== null && (
          <Button size="compact-sm" variant="light" onClick={action.onClick}>
            {action.label}
          </Button>
        )}
      </Group>
    </Alert>
  );
}

// overlayNoticeMs は、全画面と別のウィンドウで、通知を映像に重ねておく時間。重ねたままにすると、映像を見る邪魔になる (#2672)。
const overlayNoticeMs = 10_000;

// EventRelayOverlay は、全画面と別のウィンドウで、イベントリレーの追従で出す通知を映像に重ねる (#2791)。
// 通知が変わってから overlayNoticeMs だけ重ね、その後は映像の下にだけ出す。
export function EventRelayOverlay({ relay, notice }: { relay: EventRelay; notice: RelayNotice }) {
  const { title, action } = useRelayText(relay, notice);
  // expired は、重ねる時間を過ぎた通知。
  const [expired, setExpired] = useState<RelayNotice | null>(null);
  useEffect(() => {
    const timer = setTimeout(() => setExpired(notice), overlayNoticeMs);

    return () => clearTimeout(timer);
  }, [notice]);
  if (expired === notice) {
    return null;
  }

  return <PlayerAlert title={title} action={action ?? undefined} />;
}
