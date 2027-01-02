import { AspectRatio, Badge, Button, Group, Text } from '@mantine/core';
import { Link, useNavigate } from '@tanstack/react-router';
import { Eye, Play } from 'lucide-react';
import { type ReactNode, useEffect, useEffectEvent, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';

import { ProgramTitle, zonedFormat } from '../futon';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import { ReserveButton, ReservedBadge } from '../reservations/ReserveButton';
import { autoPlayNextSeconds, useAutoPlayNext } from '../yunomi/autoPlayNext';
import { controlsAttribute } from '../yunomi/useControlsVisibility';
import { useWatchMini } from '../yunomi/WatchHost';
import type { NextRecordedEpisodeQuery } from './__generated__/NextRecordedEpisodeQuery.graphql';
import { useListState } from './listSearch';
import { NextEpisodesFailure, useReserveNextEpisode } from './NextEpisodes';
import classes from './NextRecordedEpisode.module.css';
import { RecordingThumbnail } from './RecordingThumbnail';

const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// NextRecordedEpisode は、録画 recordingId を見終えたときに映像に重ねる、次のエピソードの案内 (設計書 4.4、#3273)。
// 録ってある録画があれば、その再生へ移る操作を出す。なければ、続きの放送を予約する操作を出す。どちらもなければ、何も出さない。
// onMove は、録画 nextId の再生へ移る直前に呼ぶ。
export function NextRecordedEpisode({
  recordingId,
  onMove,
}: {
  recordingId: string;
  onMove?: (nextId: string) => void;
}) {
  const { t } = useTranslation();
  const listState = useListState();
  const navigate = useNavigate();
  const [autoPlayNext] = useAutoPlayNext();
  // 小さなプレイヤーの間に移ると、見ているほかの画面から引き戻すので、自動では移らない。
  const mini = useWatchMini();
  const reservation = useReserveNextEpisode();
  const [dismissed, setDismissed] = useState(false);
  // 見ている間に録り終えた録画も出すよう、見終えたときにサーバーから読む。
  const data = useLazyLoadQuery<NextRecordedEpisodeQuery>(
    graphql`
      query NextRecordedEpisodeQuery($id: ID!) {
        node(id: $id) {
          __typename
          ... on Recording {
            nextRecordedEpisode {
              id
              name
              startAt
              thumbnailUrl
              watched
              service {
                name
              }
            }
            nextEpisodes {
              id
              name
              startAt
              ruleKeyword
              service {
                id
                name
                logoUrl
              }
            }
          }
        }
        viewer {
          role
        }
      }
    `,
    { id: recordingId },
    { fetchPolicy: 'network-only' },
  );
  const recording = data.node?.__typename === 'Recording' ? data.node : null;
  if (recording === null || dismissed) {
    return null;
  }

  const dismiss = (
    <Button size="sm" variant="subtle" color="gray.0" onClick={() => setDismissed(true)}>
      {t('app.close')}
    </Button>
  );
  const next = recording.nextRecordedEpisode;
  if (next != null) {
    return (
      <Panel
        title={t('player.nextEpisode.title')}
        episode={next}
        thumbnail={<RecordingThumbnail url={next.thumbnailUrl} />}
        badge={
          next.watched && (
            <Badge
              size="sm"
              color="dark"
              tt="none"
              flex="none"
              leftSection={<Eye size={12} aria-hidden />}
            >
              {t('recordings.watched')}
            </Badge>
          )
        }
      >
        <Button
          size="sm"
          leftSection={<Play size={16} aria-hidden />}
          renderRoot={(props) => (
            <Link
              {...props}
              to="/play/recording/$recordingId"
              params={{ recordingId: next.id }}
              // 移った先の「戻る」でも、同じ絞り込みの一覧に戻す (#2146)。
              state={listState}
              onClick={(event) => {
                // 新しいタブやウィンドウで開いたときは、このタブは移らない。
                if (!event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey) {
                  onMove?.(next.id);
                }
              }}
            />
          )}
        >
          {t('player.nextEpisode.play')}
        </Button>
        {dismiss}
        {autoPlayNext && !mini && (
          <Countdown
            onEnd={() => {
              onMove?.(next.id);
              void navigate({
                to: '/play/recording/$recordingId',
                params: { recordingId: next.id },
                state: listState,
              });
            }}
          />
        )}
      </Panel>
    );
  }

  // 視聴者ロールのユーザーは予約できないので、続きの放送を出さない (設計書 9.7)。
  // 予約した放送は、読み直すとサーバーが続きの放送から外すので、予約した放送を優先する。
  const [reserved] = reservation.reserved;
  const upcoming =
    reserved ?? (data.viewer.role === 'VIEWER' ? undefined : recording.nextEpisodes[0]);
  if (upcoming === undefined) {
    return null;
  }

  return (
    <Panel
      title={t('recordings.nextEpisodes.title')}
      episode={upcoming}
      notice={<NextEpisodesFailure reservation={reservation} />}
    >
      {reserved !== undefined ? (
        <ReservedBadge />
      ) : (
        <ReserveButton
          name={upcoming.name}
          loading={reservation.busy !== null}
          disabled={false}
          onClick={() => reservation.reserve(upcoming)}
        />
      )}
      {dismiss}
    </Panel>
  );
}

// Countdown は、次のエピソードへ自動で移るまでの残りの秒数。残りがなくなったら、1 回だけ onEnd を呼ぶ。
function Countdown({ onEnd }: { onEnd: () => void }) {
  const { t } = useTranslation();
  const [remaining, setRemaining] = useState(autoPlayNextSeconds);
  const end = useEffectEvent(onEnd);
  useEffect(() => {
    // 隠れたタブではタイマーが間引かれるので、回数ではなく時刻で数える。
    const deadline = Date.now() + autoPlayNextSeconds * 1000;
    const timer = setInterval(() => {
      const left = Math.ceil((deadline - Date.now()) / 1000);
      setRemaining(Math.max(left, 0));
      if (left <= 0) {
        clearInterval(timer);
        end();
      }
    }, 250);

    return () => clearInterval(timer);
  }, []);

  return (
    <Text size="sm" className={classes.countdown}>
      {t('player.nextEpisode.countdown', { seconds: remaining })}
    </Text>
  );
}

// Panel は、映像を暗くして、その中央に、エピソード episode と操作 (children) を出す。
function Panel({
  title,
  episode,
  thumbnail,
  badge,
  notice,
  children,
}: {
  title: string;
  episode: { name: string; startAt: string; service: { name: string } };
  thumbnail?: ReactNode;
  badge?: ReactNode;
  // notice は、操作の下に出すメッセージ。
  notice?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className={classes.root} aria-label={title}>
      {/* 案内の中を押しても、映像のクリック (再生と一時停止) にしない。 */}
      <div className={classes.panel} {...{ [controlsAttribute]: '' }}>
        {thumbnail !== undefined && (
          <AspectRatio ratio={16 / 9} className={classes.thumbnail}>
            {thumbnail}
          </AspectRatio>
        )}
        <div className={classes.body}>
          <Group gap="xs">
            <Text size="sm">{title}</Text>
            {badge}
          </Group>
          <Text fw={700} lineClamp={2} className={classes.name}>
            <ProgramTitle name={episode.name} />
          </Text>
          <Text size="sm" truncate className={classes.time}>
            {dateTimeFormat.format(Date.parse(episode.startAt))}・{episode.service.name}
          </Text>
          <Group gap="xs" className={classes.actions}>
            {children}
          </Group>
          {notice}
        </div>
      </div>
    </section>
  );
}
