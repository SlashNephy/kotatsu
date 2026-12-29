import { Alert, Anchor, Badge, Box, Group, SimpleGrid, Stack, Text } from '@mantine/core';
import { CalendarClock, Clapperboard, History, Tv } from 'lucide-react';
import { Link } from '@tanstack/react-router';
import { startTransition, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';

import { useDataChanges } from '../changes/DataChanges';
import type { ChangeChannel } from '../changes/dataChanges';
import { RecordingCard } from '../recordings/RecordingCard';
import { ContinueWatchingCard } from './ContinueWatchingCard';
import { ContinueWatchingLibraryCard } from './ContinueWatchingLibraryCard';
import { NextEpisodesPanel } from './NextEpisodesPanel';
import type { DashboardQuery } from './__generated__/DashboardQuery.graphql';
import classes from './Dashboard.module.css';
import { broadcastDay, dateOf } from '../guide/layout';
import { nextWakeAt, ProgramTitle, toHalfWidth, useWakeAt, CardTitle, EmptyState } from '../futon';
import { NowPlayingGrid } from '../guide/NowPlayingGrid';
import { NowPlayingTabs } from '../guide/NowPlayingTabs';
import { ServiceLabel } from '../guide/ServiceLabel';
import { ConflictCompareLink } from '../reservations/ConflictCompareLink';
import { nowPlayingTabs, useNowPlayingTabs } from '../guide/useNowPlayingTabs';
import { zonedFormat } from '../futon';

const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// maxUpcoming は、ホームに出すこれからの予約の数。
// 予約は時間帯に重なるものが返り、録画中の予約も含むので、除いても足りるよう多めに取る。
const maxUpcoming = 5;
const upcomingFetch = 20;

// recentRecordings は、ホームのために読む最近の録画の数。並べるカラムの数によって、出す数を CSS で絞る (recentGrid)。
const recentRecordings = 8;

// maxContinueWatching は、ホームのために読む続きから見るの数。最近の録画と同じく、出す数を CSS で絞る (continueWatchingGrid)。
const maxContinueWatching = 6;

export type DashboardRange = { now: number; nowEnd: string; from: string; to: string };

// homeChannels は、ホームに関わるデータの種類。変わったら、読み直す (#866)。
const homeChannels: readonly ChangeChannel[] = [
  'EPG',
  'RESERVATIONS',
  'ASSIGNMENTS',
  'RESERVATION_CONFLICTS',
  'TUNERS',
  'RECORDINGS',
];

// maxWaitMs は、時刻で読み直すまでに待つ最大の時間。放送中の番組がないサービスで、番組が始まるのに気づくのに使う。
const maxWaitMs = 10 * 60_000;

// Dashboard は、ホームの内容。縮退と予約の競合の警告、これからの予約、続きから見る、続きの放送、最近の録画、
// 放送中の番組を出す (設計書 10.3)。
// range は、待たない親で決めた時刻。待つ間に決め直すと、読み込みが終わらなくなる。
// onExpire は、放送中の番組が終わったり、予約が始まったりして、range を決め直す時刻になったら呼ぶ。
export function Dashboard({ range, onExpire }: { range: DashboardRange; onExpire: () => void }) {
  const { t } = useTranslation();
  // 予約やチューナーの状態などが、ほかの端末や neko で変わったら読み直す (#866)。
  const changes = useDataChanges(homeChannels);
  // removals は、続きから見るから外した回数。外したら、上限より後ろの分を補うよう読み直す。
  const [removals, setRemovals] = useState(0);
  const onRemoved = () => startTransition(() => setRemovals((count) => count + 1));
  const data = useLazyLoadQuery<DashboardQuery>(
    graphql`
      query DashboardQuery(
        $from: Time!
        $nowEnd: Time!
        $to: Time!
        $recordings: Int!
        $continueWatching: Int!
        $upcoming: Int!
      ) {
        tunerServerHealth {
          degraded
          degradedSince
          clockSkewed
          clockSkewMs
          broadcastClockSkewed
          broadcastClockSkewMs
        }
        channelTypes {
          type
          displayName
        }
        pinnedServices {
          id
        }
        guide(from: $from, to: $nowEnd) {
          service {
            id
            name
            logoUrl
            channelType {
              type
            }
            jikkyo {
              id
              force
            }
          }
          programs {
            name
            startAt
            endAt
            endUndecided
            sharedFrom {
              id
            }
          }
        }
        viewer {
          role
        }
        # ログイン中のユーザーが見たシリーズの続きの放送 (設計書 4.4、#1564)。
        nextEpisodes {
          watched {
            id
          }
          program {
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
        # 録画とライブラリのファイル (#2297) を、最後に見た新しい順に混ぜて返す。
        continueWatching(first: $continueWatching) {
          __typename
          ... on Recording {
            id
            name
            startAt
            endAt
            state
            drops
            errors
            scrambled
            recordedFrom
            recordedUntil
            gaps {
              from
              to
            }
            watchPositionMs
            watched
            thumbnailUrl
            previewUrl
            watchFrame {
              url
              x
              y
              width
              height
              sheetWidth
              sheetHeight
            }
            service {
              name
              logoUrl
            }
          }
          ... on ContinueWatchingLibraryFile {
            id
            fileId
            library
            path
            name
            # 録画と型 (null になるか) が違うフィールドは、同じ名前で並べられないので、別の名前で受け取る。
            positionMs: watchPositionMs
            durationMs
            imageUrl: thumbnailUrl
          }
        }
        recordings(first: $recordings) {
          edges {
            node {
              id
              name
              startAt
              endAt
              state
              drops
              errors
              scrambled
              recordedFrom
              recordedUntil
              gaps {
                from
                to
              }
              watchPositionMs
              watched
              thumbnailUrl
              previewUrl
              watchFrame {
                url
                x
                y
                width
                height
                sheetWidth
                sheetHeight
              }
              service {
                name
                logoUrl
              }
            }
          }
        }
        upcoming: reservations(from: $from, to: $to, enabled: true, first: $upcoming) {
          edges {
            node {
              id
              name
              startAt
              endAt
              service {
                name
                logoUrl
                channelType {
                  type
                }
              }
              assignment {
                state
              }
            }
          }
        }
        troubles: reservations(
          from: $from
          to: $to
          states: [CONFLICT, PARTIAL]
          enabled: true
          first: 100
        ) {
          edges {
            node {
              id
            }
          }
          pageInfo {
            hasNextPage
          }
        }
      }
    `,
    {
      from: range.from,
      nowEnd: range.nowEnd,
      to: range.to,
      recordings: recentRecordings,
      continueWatching: maxContinueWatching,
      upcoming: upcomingFetch,
    },
    { fetchKey: `${changes}:${removals}`, fetchPolicy: 'store-and-network' },
  );
  // これからの予約は、まだ始まっていないものだけにする。始まった予約は、録画中として最近の録画に出る。
  const upcoming = data.upcoming.edges
    .filter(({ node }) => Date.parse(node.startAt) > range.now)
    .slice(0, maxUpcoming);
  // pinned は、ピン留めしたサービスの ID を、ピン留めした順に並べたもの (#485)。
  const pinned = data.pinnedServices.map((service) => service.id);
  const tabs = useNowPlayingTabs(
    nowPlayingTabs(data.channelTypes, data.guide, pinned, {
      pinned: t('pin.tab'),
      force: t('live.forceTab'),
    }),
  );
  // 放送中の番組が終わる時刻か、これからの予約が始まる時刻のうち、最も早いものに読み直す。
  useWakeAt(
    nextWakeAt(
      [
        ...data.guide.flatMap((row) => row.programs.map((program) => program.endAt)),
        ...upcoming.map(({ node }) => node.startAt),
      ],
      range.now,
      maxWaitMs,
    ),
    onExpire,
  );
  // 100 件を超えたら、「100 件以上」と示す。
  const troubles = data.troubles.edges.length;
  const moreTroubles = data.troubles.pageInfo.hasNextPage;

  return (
    <Stack gap="xl">
      {data.tunerServerHealth.degraded && (
        <Alert color="amber" role="alert" title={t('home.degraded.title')}>
          {data.tunerServerHealth.degradedSince == null
            ? t('home.degraded.body')
            : t('home.degraded.since', {
                time: dateTimeFormat.format(Date.parse(data.tunerServerHealth.degradedSince)),
              })}
        </Alert>
      )}
      {/* チューナーサーバーの時計がずれていると、録画の開始と終了がずれる (#505)。縮退中は、時計のずれより縮退を通知する。 */}
      {!data.tunerServerHealth.degraded &&
        data.tunerServerHealth.clockSkewed &&
        data.tunerServerHealth.clockSkewMs != null && (
          <Alert color="amber" role="alert" title={t('home.clockSkew.title')}>
            {t(
              data.tunerServerHealth.clockSkewMs > 0
                ? 'home.clockSkew.ahead'
                : 'home.clockSkew.behind',
              { seconds: Math.round(Math.abs(data.tunerServerHealth.clockSkewMs) / 1000) },
            )}
          </Alert>
        )}
      {/* チューナーサーバーと Kotatsu の時計が同じ向きにずれると、Date ヘッダーとの比較では気付けないので、放送の時刻 (TOT) とも比較する (#1309)。 */}
      {!data.tunerServerHealth.degraded &&
        !data.tunerServerHealth.clockSkewed &&
        data.tunerServerHealth.broadcastClockSkewed &&
        data.tunerServerHealth.broadcastClockSkewMs != null && (
          <Alert color="amber" role="alert" title={t('home.broadcastClockSkew.title')}>
            {t(
              data.tunerServerHealth.broadcastClockSkewMs > 0
                ? 'home.broadcastClockSkew.ahead'
                : 'home.broadcastClockSkew.behind',
              { seconds: Math.round(Math.abs(data.tunerServerHealth.broadcastClockSkewMs) / 1000) },
            )}
          </Alert>
        )}
      {troubles > 0 && (
        <Alert color="amber" role="alert" title={t('home.conflicts.title')}>
          <Group gap="xs">
            <Text size="sm">
              {t(moreTroubles ? 'home.conflicts.bodyMore' : 'home.conflicts.body', {
                count: troubles,
              })}
            </Text>
            <Anchor component={Link} to="/reservations" size="sm">
              {t('home.conflicts.link')}
            </Anchor>
            {/* 最初の予約から、取り合っている予約を並べて比較する画面を開く (#2568)。 */}
            {data.troubles.edges[0] != null && (
              <ConflictCompareLink reservationId={data.troubles.edges[0].node.id} size="sm" />
            )}
          </Group>
        </Alert>
      )}

      <Stack gap="xs">
        <Group justify="space-between">
          <CardTitle icon={CalendarClock}>{t('home.upcoming')}</CardTitle>
          <Anchor component={Link} to="/reservations" size="sm">
            {t('home.allReservations')}
          </Anchor>
        </Group>
        {upcoming.length === 0 ? (
          <EmptyState
            icon={CalendarClock}
            title={t('home.noReservations')}
            hint={t('home.noReservationsHint')}
          />
        ) : (
          <Box className={classes.upcomingList}>
            {upcoming.map(({ node }) => (
              // 押すと、番組表のその日・その種別を開き、この予約の番組の詳細を開く。
              <Box
                key={node.id}
                className={classes.upcomingRow}
                renderRoot={(props) => (
                  <Link
                    {...props}
                    to="/guide"
                    search={{
                      date: dateOf(broadcastDay(Date.parse(node.startAt)).from),
                      type: node.service.channelType.type,
                      reservation: node.id,
                    }}
                  />
                )}
              >
                <Text size="sm" c="dimmed">
                  {dateTimeFormat.format(Date.parse(node.startAt))}
                </Text>
                <Text size="sm" truncate>
                  <ProgramTitle name={node.name} />
                </Text>
                {/* バッジがない行でも、サービスを右端のカラムに置くよう、空の枠を残す。 */}
                <span>
                  {(node.assignment.state === 'CONFLICT' ||
                    node.assignment.state === 'PARTIAL') && (
                    <Badge size="xs" color="amber" variant="light">
                      {t(
                        node.assignment.state === 'CONFLICT'
                          ? 'reservations.state.CONFLICT'
                          : 'reservations.state.PARTIAL',
                      )}
                    </Badge>
                  )}
                </span>
                {/* サービスのカラムは、長い名前でも番組名を潰さないよう、幅に上限を付けて省く。全部の名前は、ホバーで見せる。 */}
                <Text
                  size="xs"
                  c="dimmed"
                  truncate
                  maw="14em"
                  title={toHalfWidth(node.service.name)}
                >
                  <ServiceLabel
                    name={node.service.name}
                    logoUrl={node.service.logoUrl}
                    logoOnlyNarrow
                  />
                </Text>
              </Box>
            ))}
          </Box>
        )}
      </Stack>

      {/* 途中まで見た録画かライブラリのファイルがあるときだけ、最近の録画の前に出す。 */}
      {data.continueWatching.length > 0 && (
        <Stack gap="xs">
          <CardTitle icon={History}>{t('home.continueWatching')}</CardTitle>
          <SimpleGrid
            cols={{ base: 2, sm: 3, md: 4 }}
            spacing="xs"
            className={classes.continueWatchingGrid}
          >
            {data.continueWatching.map((item) =>
              item.__typename === 'Recording' ? (
                <ContinueWatchingCard
                  key={item.id}
                  recording={item}
                  first={maxContinueWatching}
                  onRemoved={onRemoved}
                />
              ) : item.__typename === 'ContinueWatchingLibraryFile' ? (
                <ContinueWatchingLibraryCard
                  key={item.id}
                  file={item}
                  first={maxContinueWatching}
                  onRemoved={onRemoved}
                />
              ) : null,
            )}
          </SimpleGrid>
        </Stack>
      )}

      {/* 見たシリーズの続きの放送があるときだけ出す (#1564)。 */}
      <NextEpisodesPanel suggestions={data.nextEpisodes} canEdit={data.viewer.role !== 'VIEWER'} />

      <Stack gap="xs">
        <Group justify="space-between">
          <CardTitle icon={Clapperboard}>{t('home.recentRecordings')}</CardTitle>
          <Anchor component={Link} to="/recordings" size="sm">
            {t('home.allRecordings')}
          </Anchor>
        </Group>
        {data.recordings.edges.length === 0 ? (
          <EmptyState
            icon={Clapperboard}
            title={t('home.noRecordings')}
            hint={t('home.noRecordingsHint')}
          />
        ) : (
          <SimpleGrid cols={{ base: 2, sm: 3, md: 4 }} spacing="xs" className={classes.recentGrid}>
            {data.recordings.edges.map(({ node }) => (
              <RecordingCard key={node.id} recording={node} />
            ))}
          </SimpleGrid>
        )}
      </Stack>

      <Stack gap="xs">
        <div className={classes.nowPlayingHeader}>
          <CardTitle icon={Tv} className={classes.title}>
            {t('home.nowPlaying')}
          </CardTitle>
          <NowPlayingTabs state={tabs} className={classes.types} />
          <Anchor component={Link} to="/guide" size="sm" className={classes.link}>
            {t('home.openGuide')}
          </Anchor>
        </div>
        {tabs.rows.length === 0 ? (
          <EmptyState
            icon={Tv}
            title={t('home.nothingPlaying')}
            hint={t('home.nothingPlayingHint')}
          />
        ) : (
          <NowPlayingGrid rows={tabs.rows} pinned={pinned} />
        )}
      </Stack>
    </Stack>
  );
}
