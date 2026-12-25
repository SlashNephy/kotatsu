import {
  ActionIcon,
  Alert,
  Anchor,
  Badge,
  Button,
  Card,
  Group,
  Menu,
  SimpleGrid,
  Stack,
  Text,
  Title,
} from '@mantine/core';
import { Link } from '@tanstack/react-router';
import {
  CalendarCheck,
  EllipsisVertical,
  ExternalLink,
  ListChecks,
  ListPlus,
  Play,
  Search,
} from 'lucide-react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { graphql, useMutation } from 'react-relay';

import { destinationNames, type AnimeRecordDestinationName } from '../animeRecords/destinations';
import { useDataChanges } from '../changes/DataChanges';
import { useAnimeWishlistImportOnOpen } from './useAnimeWishlistImportOnOpen';
import { EmptyState, ProgramTitle, useNow, zonedFormat } from '../futon';
import { useBroadcastEnd } from './useBroadcastEnd';
import { broadcastDay, dateOf } from '../guide/layout';
import { ServiceLabel } from '../guide/ServiceLabel';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import { RecordAnimeButton } from './RecordAnimeButton';
import classes from './WorkCard.module.css';
import type {
  AnimeLibraryQuery,
  AnimeLibraryQuery$data,
} from './__generated__/AnimeLibraryQuery.graphql';
import type { AnimeLibraryCreateRuleMutation } from './__generated__/AnimeLibraryCreateRuleMutation.graphql';
import type { AnimeLibraryReserveMutation } from './__generated__/AnimeLibraryReserveMutation.graphql';
import { episodeAired, nextBroadcastOf, periodOf, sortWorks, type Period } from './library';
import { matchesFilters, type LibraryFilters } from './status';
import { searchURL, type StreamingService } from './streaming';

const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// maxRecordedEpisodes は、カードに並べる、まだ見ていない録画の数の上限。次に見るエピソードが分かるよう、最も古いエピソードの 1 件だけにし、
// 残りは数だけを示す (#2631)。
const maxRecordedEpisodes = 1;

type Work = AnimeLibraryQuery$data['animeLibrary']['works'][number];
type RecordedEpisode = Work['recordedEpisodes'][number];
type WorkBroadcast = Work['broadcasts'][number];

// periodColors は、放送の時期のバッジの色。「それより後」と「未定」は、バッジを出さない。
const periodColors: Partial<Record<Period, string>> = {
  today: 'red',
  yesterday: 'orange',
  tomorrow: 'blue',
  ended: 'gray',
};

// AnimeLibrary は、ログイン中のユーザーが Annict と AniList で「見たい」「見てる」にした作品を、作品ごとに、次に見るエピソード、次の放送、
// まだ見ていない録画と並べる (視聴管理の画面。設計書 3.8、10.3、#1231)。ルールを作るのと予約は、予約の画面の「見たいリスト」タブと
// 同じ処理を使い、視聴者ロールのユーザーには出さない (設計書 9.7)。
export function AnimeLibrary({
  filters,
  streaming,
}: {
  filters: LibraryFilters;
  streaming: readonly StreamingService[];
}) {
  const { t } = useTranslation();
  // 予約やルール、録画、番組表が変わったときと、見たいリストを取り込み終えたときに、読み直す。
  const changes = useDataChanges(['RESERVATIONS', 'RULES', 'RECORDINGS', 'EPG', 'ANIME_WISHLIST']);
  const [fetchKey, setFetchKey] = useState(0);
  const data = useLazyLoadQuery<AnimeLibraryQuery>(
    graphql`
      query AnimeLibraryQuery {
        viewer {
          role
        }
        animeLibrary {
          enabled
          imports {
            destination
            importedAt
            error
            entryCount
          }
          works {
            id
            tid
            title
            imageUrl
            status
            progress
            episodesCount
            seasonYear
            season
            sources {
              destination
              workId
              status
              url
            }
            nextEpisode {
              number
              numberText
              title
            }
            broadcasts {
              countStart
              countEnd
              rerun
              last
              program {
                id
                name
                startAt
                endAt
                reservation {
                  enabled
                }
                service {
                  name
                  logoUrl
                  channelType {
                    type
                  }
                }
              }
            }
            recentMaxEpisode
            recentBroadcasts {
              startAt
              countEnd
              rerun
              last
            }
            recordedEpisodes {
              countStart
              countEnd
              subtitle
              recordingCount
              watched
              recording {
                id
                thumbnailUrl
              }
              recordings {
                id
                service {
                  name
                  logoUrl
                }
              }
            }
          }
        }
        # ルールを作れる作品 (これから 1 週間に、予約していない放送がある作品) と、予約済みかどうか (#928)。
        animeWishlist {
          works {
            tid
            covered
          }
        }
      }
    `,
    {},
    { fetchKey: `${changes}:${fetchKey}`, fetchPolicy: 'store-and-network' },
  );
  const [createRule, creatingRule] = useMutation<AnimeLibraryCreateRuleMutation>(graphql`
    mutation AnimeLibraryCreateRuleMutation($tid: Int!) {
      createAnimeWishlistRule(tid: $tid) {
        id
        name
      }
    }
  `);
  const [reserve, reserving] = useMutation<AnimeLibraryReserveMutation>(graphql`
    mutation AnimeLibraryReserveMutation($program: ID!) {
      createProgramReservation(input: { program: $program }) {
        id
      }
    }
  `);
  const [failed, setFailed] = useState<'rule' | 'reserve' | null>(null);
  const [created, setCreated] = useState<{ id: string; name: string } | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const now = useNow(60_000);

  const library = data.animeLibrary;
  useBroadcastEnd(
    library.works.flatMap((work) => work.broadcasts.map(({ program }) => program.endAt)),
    () => setFetchKey((value) => value + 1),
  );
  useAnimeWishlistImportOnOpen(library.enabled && library.imports.length > 0);
  const canEdit = data.viewer.role !== 'VIEWER';
  if (!library.enabled) {
    return <EmptyState icon={ListChecks} title={t('anime.disabled')} />;
  }
  if (library.imports.length === 0) {
    return (
      <EmptyState
        icon={ListChecks}
        title={t('anime.notConnected')}
        hint={
          <Anchor component={Link} to="/settings/account" size="sm">
            {t('anime.connect')}
          </Anchor>
        }
      />
    );
  }
  // 「見たいリスト」タブの候補にある作品だけ、ルールを作れる (候補にない作品は、サーバーが拒否する)。
  const candidates = new Map(data.animeWishlist.works.map((work) => [work.tid, work.covered]));
  const works = sortWorks(
    library.works.filter((work) => matchesFilters(work, filters, now)),
    filters.excludeReruns,
  );

  const run = (
    key: string,
    kind: 'rule' | 'reserve',
    start: (done: (ok: boolean) => void) => void,
  ) => {
    setFailed(null);
    setCreated(null);
    setBusy(key);
    start((ok) => {
      setBusy(null);
      if (!ok) {
        setFailed(kind);

        return;
      }
      setFetchKey((value) => value + 1);
    });
  };
  const onCreateRule = (tid: number) =>
    run(`rule:${tid}`, 'rule', (done) =>
      createRule({
        variables: { tid },
        onCompleted: (response, errors) => {
          const ok = errors == null || errors.length === 0;
          if (ok) {
            setCreated(response.createAnimeWishlistRule);
          }
          done(ok);
        },
        onError: () => done(false),
      }),
    );
  const onReserve = (programId: string) =>
    run(programId, 'reserve', (done) =>
      reserve({
        variables: { program: programId },
        onCompleted: (_, errors) => done(errors == null || errors.length === 0),
        onError: () => done(false),
      }),
    );
  const pending = creatingRule || reserving;

  return (
    <Stack gap="sm">
      <Stack gap={0}>
        {library.imports.map((imported) => {
          const name =
            destinationNames[imported.destination.toLowerCase() as AnimeRecordDestinationName];

          return (
            <Text
              key={imported.destination}
              size="xs"
              c={imported.error == null ? 'dimmed' : 'red'}
            >
              {imported.error != null
                ? t('reservations.wishlist.importFailed', {
                    destination: name,
                    reason: imported.error,
                  })
                : imported.importedAt == null
                  ? t('reservations.wishlist.importPending', { destination: name })
                  : t('reservations.wishlist.imported', {
                      destination: name,
                      count: imported.entryCount,
                      date: dateTimeFormat.format(Date.parse(imported.importedAt)),
                    })}
            </Text>
          );
        })}
      </Stack>
      {created !== null && (
        <Alert color="teal" role="status" withCloseButton onClose={() => setCreated(null)}>
          {t('reservations.wishlist.ruleCreated', { name: created.name })}{' '}
          <Anchor
            size="sm"
            renderRoot={(props) => (
              <Link {...props} to="/rules/$ruleId" params={{ ruleId: created.id }} />
            )}
          >
            {t('reservations.wishlist.openRule')}
          </Anchor>
        </Alert>
      )}
      {failed !== null && (
        <Alert color="red" role="alert" withCloseButton onClose={() => setFailed(null)}>
          {t(`reservations.wishlist.error.${failed}`)}
        </Alert>
      )}
      {works.length === 0 ? (
        <EmptyState icon={ListChecks} title={t('anime.empty')} />
      ) : (
        <SimpleGrid
          cols={{ base: 1, sm: 2 }}
          spacing="sm"
          // どのカードも、最も高いカードの高さにそろえる (#2632)。
          style={{ gridAutoRows: '1fr' }}
        >
          {works.map((work) => {
            const tid = work.tid;
            const covered = tid == null ? undefined : candidates.get(tid);

            return (
              <WorkCard
                key={work.id}
                work={work}
                now={now}
                excludeReruns={filters.excludeReruns}
                streaming={streaming}
                canEdit={canEdit}
                pending={pending}
                busy={busy}
                // 候補にない作品 (これから 1 週間に予約していない放送がない作品) は、ルールを作れない。
                ruleTid={canEdit && tid != null && covered === false ? tid : null}
                covered={covered === true}
                onCreateRule={onCreateRule}
                onReserve={onReserve}
              />
            );
          })}
        </SimpleGrid>
      )}
    </Stack>
  );
}

function WorkCard({
  work,
  now,
  excludeReruns,
  streaming,
  canEdit,
  pending,
  busy,
  ruleTid,
  covered,
  onCreateRule,
  onReserve,
}: {
  work: Work;
  now: number;
  excludeReruns: boolean;
  streaming: readonly StreamingService[];
  canEdit: boolean;
  pending: boolean;
  busy: string | null;
  ruleTid: number | null;
  covered: boolean;
  onCreateRule: (tid: number) => void;
  onReserve: (programId: string) => void;
}) {
  const { t } = useTranslation();
  const next = work.nextEpisode;
  // 次の放送は、再放送を除く絞り込みのときは、本放送から選ぶ。
  const broadcast = nextBroadcastOf(work, excludeReruns);
  const period = periodOf(work, now, excludeReruns);
  const periodColor = periodColors[period];
  // 見終えた話数が分かれば、まだ見ていないエピソードの録画から選ぶ。分からなければ、見たかを示さずにすべての録画から選ぶ。
  const recorded = work.recordedEpisodes
    .filter((episode) => episode.watched !== true)
    .toSorted((a, b) => (a.countStart ?? 0) - (b.countStart ?? 0));
  const shown = recorded.slice(0, maxRecordedEpisodes);
  // 次のエピソードの放送がこれから始まるときは、見たことを記録するボタンを出さない (#2630)。
  const nextAired = next?.number != null && episodeAired(work, next.number, now);

  // 作品の画像がなければ (読めなければ)、その作品の最も新しい録画の代表画像を出す (#1235)。
  const thumbnail = work.recordedEpisodes.findLast(
    (episode) => episode.recording.thumbnailUrl != null,
  )?.recording.thumbnailUrl;
  // failed は、読めなかった画像の URL。作品の画像が読めなければ代わりの代表画像を、それも読めなければ画像を出さない (#1433)。
  const [failed, setFailed] = useState<readonly string[]>([]);
  const poster =
    work.imageUrl != null && !failed.includes(work.imageUrl) ? work.imageUrl : undefined;
  const image =
    poster ?? (thumbnail != null && !failed.includes(thumbnail) ? thumbnail : undefined);
  const fail = (url: string) => setFailed((prev) => (prev.includes(url) ? prev : [...prev, url]));

  return (
    <Card
      component="section"
      withBorder
      padding={0}
      aria-label={work.title}
      className={poster != null ? classes.card : undefined}
    >
      {/* 作品の画像がなく、録画の代表画像 (横長) を出すときは、今までどおりカードの上に横長に出す。 */}
      {poster == null && image != null && (
        <img
          src={image}
          alt=""
          loading="lazy"
          style={{ display: 'block', width: '100%', height: 140, objectFit: 'cover' }}
          onError={() => fail(image)}
        />
      )}
      {/* 作品の画像をぼかしてカード全体に敷き、地の色を半透明に重ねる。 */}
      {poster != null && (
        <>
          <img
            className={classes.backdrop}
            src={poster}
            alt=""
            loading="lazy"
            aria-hidden
            onError={() => fail(poster)}
          />
          <div className={classes.veil} />
        </>
      )}
      <Group gap={0} wrap="nowrap" align="stretch" flex={1}>
        {/* 作品の画像はカードの高さいっぱいの左の枠に、枠いっぱいに広げて出す (#2632)。 */}
        {poster != null && (
          <div className={classes.poster}>
            <img
              src={poster}
              alt=""
              loading="lazy"
              // 作品の画像が読めなければ、代わりの代表画像に替える。代表画像も読めなければ、画像を出さない (#1433)。
              onError={() => fail(poster)}
            />
          </div>
        )}
        <Stack gap="xs" flex={1} miw={0} p="sm">
          <Stack gap={4}>
            <Group gap="xs" wrap="nowrap" justify="space-between" align="flex-start">
              {/* タイトルは 2 行までにし、1 行でも 2 行分の高さを取って、カードの高さをそろえる (#2629)。 */}
              <Title order={3} size="h5" lineClamp={2} mih="2lh" style={{ minWidth: 0 }}>
                {work.title}
              </Title>
              <Group gap={4} wrap="nowrap" flex="none">
                {covered && (
                  <Badge
                    size="sm"
                    color="teal"
                    variant="light"
                    tt="none"
                    flex="none"
                    leftSection={<CalendarCheck size={12} aria-hidden />}
                  >
                    {t('reservations.wishlist.covered')}
                  </Badge>
                )}
                {/* 配信で探すのと、Annict と AniList の作品のページは、タイトルの右のメニューにまとめる (#2633)。 */}
                <WorkMenu title={work.title} services={streaming} sources={work.sources} />
              </Group>
            </Group>
            {/* 放送の時期と再放送のバッジは、タイトルを 2 行の枠に収めるため、年と話数の行の先頭に並べる。 */}
            <Group gap={4} wrap="wrap">
              {periodColor !== undefined && (
                <Badge size="sm" color={periodColor} variant="light" tt="none">
                  {t(`anime.period.${period}`)}
                </Badge>
              )}
              {broadcast?.rerun === true && (
                <Badge size="sm" color="gray" variant="light" tt="none">
                  {t('anime.rerun')}
                </Badge>
              )}
              <Text size="xs" c="dimmed">
                {[
                  work.seasonYear != null &&
                    (work.season != null
                      ? t('anime.season', {
                          year: work.seasonYear,
                          season: seasonLabel(t, work.season),
                        })
                      : t('anime.year', { year: work.seasonYear })),
                  // まだ見ていない作品は、見終えた話数の代わりに全話数を出す。
                  work.progress != null && work.progress > 0
                    ? work.episodesCount != null
                      ? t('anime.progressOf', {
                          progress: work.progress,
                          total: work.episodesCount,
                        })
                      : t('anime.progress', { progress: work.progress })
                    : work.episodesCount != null && t('anime.total', { total: work.episodesCount }),
                ]
                  .filter(Boolean)
                  .join(' · ')}
              </Text>
            </Group>
          </Stack>
          <Text size="sm">
            {next == null
              ? t('anime.noNext')
              : t('anime.next', {
                  episode:
                    next.numberText ??
                    (next.number != null ? t('anime.episode', { number: next.number }) : ''),
                  title: next.title != null ? `「${next.title}」` : '',
                })}
          </Text>
          {broadcast == null ? (
            <Text size="xs" c="dimmed">
              {t('anime.noBroadcast')}
            </Text>
          ) : (
            <Broadcast
              broadcast={broadcast}
              now={now}
              canEdit={canEdit}
              pending={pending}
              busy={busy}
              onReserve={onReserve}
            />
          )}
          {work.tid != null && next?.number != null && nextAired && (
            <Group gap="xs">
              {/* 次のエピソードが進んだら、記録を頼んだ表示を消して、次のエピソードのボタンにする。 */}
              <RecordAnimeButton
                key={next.number}
                input={{ tid: work.tid, episode: next.number, title: work.title }}
                label={t('anime.record.next', {
                  episode: t('anime.episode', { number: next.number }),
                })}
              />
            </Group>
          )}
          {recorded.length > 0 && (
            <Stack gap={4}>
              <Text size="xs" c="dimmed">
                {recorded.some((episode) => episode.watched === false)
                  ? t('anime.unwatched')
                  : t('anime.recorded')}
              </Text>
              <Group gap={4}>
                {shown.map((episode) => (
                  <RecordedEpisodeButtons
                    key={`${episode.countStart}-${episode.countEnd}`}
                    episode={episode}
                  />
                ))}
                {recorded.length > shown.length && (
                  <Text size="xs" c="dimmed">
                    {t('anime.moreRecorded', { count: recorded.length - shown.length })}
                  </Text>
                )}
              </Group>
            </Stack>
          )}
          {ruleTid != null && (
            <Group justify="flex-end">
              <Button
                size="xs"
                variant="default"
                leftSection={<ListPlus size={14} aria-hidden />}
                loading={busy === `rule:${ruleTid}`}
                disabled={pending && busy !== `rule:${ruleTid}`}
                onClick={() => onCreateRule(ruleTid)}
              >
                {t('reservations.wishlist.createRule')}
              </Button>
            </Group>
          )}
        </Stack>
      </Group>
    </Card>
  );
}

// BroadcastProgram は、視聴管理の画面に出す放送の番組。アニメとドラマ (#1652) の画面で同じ形を使う。
export type BroadcastProgram = {
  readonly id: string;
  readonly name: string;
  readonly startAt: string;
  readonly reservation: { readonly enabled: boolean } | null | undefined;
  readonly service: {
    readonly name: string;
    readonly logoUrl: string | null | undefined;
    readonly channelType: {
      readonly type: WorkBroadcast['program']['service']['channelType']['type'];
    };
  };
};

// Broadcast は、作品の次の放送を、局、日時、始まるまでの時間、予約の状態と並べる。予約のない放送では、予約できるユーザーに「予約する」を置く。
export function Broadcast({
  broadcast,
  now,
  canEdit,
  pending,
  busy,
  onReserve,
}: {
  broadcast: { readonly program: BroadcastProgram };
  now: number;
  canEdit: boolean;
  pending: boolean;
  busy: string | null;
  onReserve: (programId: string) => void;
}) {
  const { t } = useTranslation();
  const { program } = broadcast;
  const start = Date.parse(program.startAt);
  // 無効にした予約も予約として扱う。「予約する」は、無効にした予約を有効にしないので、出さない。
  const reservation = program.reservation;

  return (
    <Group gap="sm" wrap="nowrap" justify="space-between">
      <Stack gap={0} style={{ minWidth: 0 }}>
        <Text size="sm" truncate>
          <Anchor
            inherit
            renderRoot={(props) => (
              <Link
                {...props}
                to="/guide"
                search={{
                  date: dateOf(broadcastDay(start).from),
                  type: program.service.channelType.type,
                  program: program.id,
                }}
              />
            )}
          >
            <ProgramTitle name={program.name} />
          </Anchor>
        </Text>
        <Group gap="xs">
          <Text size="xs" c="dimmed">
            {dateTimeFormat.format(start)}
          </Text>
          <Text size="xs">
            <ServiceLabel name={program.service.name} logoUrl={program.service.logoUrl} />
          </Text>
          <Text size="xs" c={start <= now ? 'red' : 'dimmed'}>
            {relativeTime(t, start, now)}
          </Text>
          {reservation != null && (
            <Badge
              size="xs"
              color={reservation.enabled ? 'teal' : 'gray'}
              variant="light"
              tt="none"
            >
              {reservation.enabled ? t('anime.reserved') : t('anime.reservationDisabled')}
            </Badge>
          )}
        </Group>
      </Stack>
      {canEdit && reservation == null && (
        <Button
          size="xs"
          variant="default"
          flex="none"
          loading={busy === program.id}
          disabled={pending && busy !== program.id}
          onClick={() => onReserve(program.id)}
        >
          {t('reservations.wishlist.reserve')}
        </Button>
      )}
    </Group>
  );
}

// RecordedEpisodeButtons は、録画のあるエピソードの再生のボタン。2 局以上で録ったエピソードはどの局の録画かを選べるよう、局ごとにボタンを並べる。
function RecordedEpisodeButtons({ episode }: { episode: RecordedEpisode }) {
  const { t } = useTranslation();
  const label =
    episode.countStart === episode.countEnd
      ? t('anime.episode', { number: episode.countStart })
      : t('anime.episodeRange', { from: episode.countStart, to: episode.countEnd });

  if (episode.recordings.length > 1) {
    return episode.recordings.map((recording) => (
      <Button
        key={recording.id}
        size="compact-xs"
        variant={episode.watched === false ? 'light' : 'default'}
        leftSection={<Play size={12} aria-hidden />}
        title={episode.subtitle ?? undefined}
        renderRoot={(props) => (
          <Link
            {...props}
            to="/play/recording/$recordingId"
            params={{ recordingId: recording.id }}
          />
        )}
      >
        {label}
        <Text span inherit ms={6} fw="normal">
          <ServiceLabel
            name={recording.service.name}
            logoUrl={recording.service.logoUrl}
            logoHeight="1.2em"
          />
        </Text>
      </Button>
    ));
  }

  return (
    <Button
      size="compact-xs"
      variant={episode.watched === false ? 'light' : 'default'}
      leftSection={<Play size={12} aria-hidden />}
      title={episode.subtitle ?? undefined}
      renderRoot={(props) => (
        <Link
          {...props}
          to="/play/recording/$recordingId"
          params={{ recordingId: episode.recording.id }}
        />
      )}
    >
      {episode.recordingCount > 1
        ? t('anime.recordingCount', { label, count: episode.recordingCount })
        : label}
    </Button>
  );
}

// seasonLabel は、放送のシーズンの名前を返す。
export function seasonLabel(t: TFunction, season: NonNullable<Work['season']>): string {
  switch (season) {
    case 'WINTER':
      return t('anime.seasons.WINTER');
    case 'SPRING':
      return t('anime.seasons.SPRING');
    case 'SUMMER':
      return t('anime.seasons.SUMMER');
    default:
      return t('anime.seasons.AUTUMN');
  }
}

// relativeTime は、放送が始まるまでの時間を、分、時間、日で返す。放送中なら、放送中と返す。
function relativeTime(t: TFunction, start: number, now: number): string {
  const minutes = Math.ceil((start - now) / 60_000);
  if (minutes <= 0) {
    return t('anime.onAir');
  }
  if (minutes < 60) {
    return t('anime.inMinutes', { count: minutes });
  }
  const hours = Math.floor(minutes / 60);
  if (hours < 24) {
    return t('anime.inHours', { count: hours });
  }

  return t('anime.inDays', { count: Math.floor(hours / 24) });
}

// WorkMenu は、作品のカードのタイトルの右のメニュー (#2633)。配信サービスごとに作品名で探すリンクと、Annict と AniList の
// 作品のページへのリンクを並べる。見てるか見たいかは項目の名前で示す。並べるものがなければ、ボタンを出さない。
function WorkMenu({
  title,
  services,
  sources,
}: {
  title: string;
  services: readonly StreamingService[];
  sources: Work['sources'];
}) {
  const { t } = useTranslation();
  if (services.length === 0 && sources.length === 0) {
    return null;
  }

  return (
    <Menu position="bottom-end" withinPortal>
      <Menu.Target>
        <ActionIcon variant="subtle" color="gray" size="sm" aria-label={t('anime.menu', { title })}>
          <EllipsisVertical size={16} aria-hidden />
        </ActionIcon>
      </Menu.Target>
      <Menu.Dropdown>
        {services.length > 0 && <Menu.Label>{t('anime.streaming.search')}</Menu.Label>}
        {services.map((service) => (
          <Menu.Item
            key={service}
            component="a"
            href={searchURL(service, title)}
            target="_blank"
            rel="noreferrer"
            leftSection={<Search size={14} aria-hidden />}
          >
            {t(`anime.streaming.services.${service}`)}
          </Menu.Item>
        ))}
        {services.length > 0 && sources.length > 0 && <Menu.Divider />}
        {sources.map((source) => (
          <Menu.Item
            key={`${source.destination}:${source.workId}`}
            component="a"
            href={source.url}
            target="_blank"
            rel="noreferrer"
            leftSection={<ExternalLink size={14} aria-hidden />}
          >
            {t('reservations.wishlist.source', {
              destination:
                destinationNames[source.destination.toLowerCase() as AnimeRecordDestinationName],
              status:
                source.status === 'WATCHING'
                  ? t('reservations.wishlist.status.WATCHING')
                  : t('reservations.wishlist.status.WANNA_WATCH'),
            })}
          </Menu.Item>
        ))}
      </Menu.Dropdown>
    </Menu>
  );
}
