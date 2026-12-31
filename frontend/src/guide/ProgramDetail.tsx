import {
  Alert,
  Badge,
  Button,
  Drawer,
  Group,
  Menu,
  Modal,
  Stack,
  Text,
  Tooltip,
} from '@mantine/core';
import { Link, useNavigate } from '@tanstack/react-router';
import {
  CalendarCheck,
  CalendarPlus,
  CalendarX2,
  CircleStop,
  ChevronDown,
  Film,
  History,
  ListChecks,
  ListPlus,
  Search,
  Play,
  SlidersHorizontal,
  TriangleAlert,
} from 'lucide-react';
import { Suspense, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';

import { isDramaMatchTarget } from '../drama/DramaEpisode';
import { useDataChanges } from '../changes/DataChanges';
import type { ChangeChannel } from '../changes/dataChanges';
import { conditionsFromProgram } from '../conditions/form';
import { conditionsSearch } from '../conditions/urlSearch';
import { defaultArchiveDays, startSearchState } from '../search/searchParams';
import { ErrorBoundary, LinkifiedText, ProgramTitle, toHalfWidth, SectionTitle } from '../futon';
import { programGenreLabels } from './genreOptions';
import type { ProgramDetailCancelMutation } from './__generated__/ProgramDetailCancelMutation.graphql';
import type {
  ProgramDetailQuery,
  ProgramDetailQuery$data,
} from './__generated__/ProgramDetailQuery.graphql';
import type { ProgramDetailReserveMutation } from './__generated__/ProgramDetailReserveMutation.graphql';
import { ConflictCompareLink } from '../reservations/ConflictCompareLink';
import { AlternativeBroadcasts } from '../reservations/AlternativeBroadcasts';
import { ReservationPeers } from '../reservations/ReservationPeers';
import { StopRecordingDialog } from '../recordings/StopRecordingDialog';
import { ReservationSettingsDialog } from '../reservations/ReservationSettingsDialog';
import { TitleMenu } from './TitleMenu';
import { ServiceLabel } from './ServiceLabel';
import { WorkPanel } from './WorkPanel';
import { WatchReserveButton } from '../watch/WatchReserveButton';
import { useNowAt, zonedFormat } from '../futon';
import { LoadErrorAlert } from '../relay/LoadErrorAlert';

type Props = {
  programId: string | undefined;
  onClose: () => void;
  // dimmed は、開いている間、背景を暗くするかどうか。既定は暗くする。視聴の画面では、映像を見ながら選ぶので暗くしない。
  // 暗くしなくても、外を押せば閉じる。背景と見分けられるよう、境目に線と影を付ける。
  dimmed?: boolean;
};

// ProgramDetail は、番組の詳細を、番組表の横に開く。メンバーと管理者は、ここから予約できる。
export function ProgramDetail({ programId, onClose, dimmed = true }: Props) {
  const { t } = useTranslation();

  return (
    <Drawer
      opened={programId !== undefined}
      onClose={onClose}
      position="right"
      size="md"
      // 暗くしないときも透明な層を残し、外を押したら閉じるようにする。
      {...(dimmed
        ? {}
        : {
            overlayProps: { backgroundOpacity: 0 },
            styles: {
              content: {
                borderInlineStart: '1px solid var(--mantine-color-default-border)',
                // 背景と同じ色なので、左へ広がる影で浮かせる。
                boxShadow: '-12px 0 32px rgb(0 0 0 / 0.18)',
              },
            },
          })}
      title={t('guide.detail.title')}
    >
      {programId !== undefined && (
        <ErrorBoundary
          fallback={(error, retry) => (
            <LoadErrorAlert error={error} retry={retry} message={t('guide.detail.error')} />
          )}
        >
          <Suspense fallback={<Text c="dimmed">{t('viewer.loading')}</Text>}>
            <Detail key={programId} programId={programId} onReserved={onClose} />
          </Suspense>
        </ErrorBoundary>
      )}
    </Drawer>
  );
}

// 検索から過去の番組も開くので、年も出す。
const dateTimeFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
const timeFormat = zonedFormat({
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// onReserved は、録画予約を作れたときに呼ぶ。サイドバーを閉じ、番組表で予約した番組を見せる。
// nowMaxWaitMs は、番組の始まりと終わりのほかに、今の時刻を確認し直す間隔の上限。
const nowMaxWaitMs = 5 * 60_000;
// detailChannels は、番組の詳細に関わるデータの種類。予約の割り当ての状態も出す。
const detailChannels: readonly ChangeChannel[] = ['EPG', 'RESERVATIONS', 'ASSIGNMENTS'];

function Detail({ programId, onReserved }: { programId: string; onReserved: () => void }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  // 番組や予約が、EPG の同期やほかの端末、ルールで変わったら、読み直す (#867)。
  const changes = useDataChanges(detailChannels);
  const data = useLazyLoadQuery<ProgramDetailQuery>(
    graphql`
      query ProgramDetailQuery($id: ID!) {
        viewer {
          role
        }
        # 作品に結びつかなかった番組に「作品を決める」を出すのは、連携を使うときだけにする (#3065)。
        systemSettings {
          dramaLinkingEnabled
        }
        node(id: $id) {
          __typename
          ... on Program {
            id
            name
            ruleKeyword
            workTitle
            description
            startAt
            endAt
            endUndecided
            isFree
            archived
            eventId
            service {
              id
              name
              channelType {
                type
              }
              logoUrl
              # 放送が終わった番組を、タイムシフトのバッファから再生できるか (#1121)。
              timeshiftPrograms {
                eventId
                startAt
              }
            }
            # 放送が終わった番組の録画 (#1121)。
            recordings {
              id
            }
            genres {
              lv1
              lv2
            }
            # TMDB で結びつけた作品とエピソード (#1651、設計書 3.9)。詳細でだけ引く。
            dramaEpisode {
              series {
                tmdbId
                name
                originalName
                url
                watchStatus
              }
              seriesSource
              seasonNumber
              episodeNumber
              episodeName
              url
              watched
            }
            dramaTitleKey
            # しょぼいカレンダーで結びつけたエピソード (設計書 3.8)。詳細でだけ引く。
            animeEpisodes {
              syobocalTid
              syobocalUrl
              countStart
              countEnd
              subtitle
              first
              last
              rerun
              works {
                annictUrl
                anilistUrl
                malUrl
              }
            }
            extended {
              heading
              text
            }
            watchReserved
            reservation {
              id
              enabled
              kind
              assignment {
                state
                plannedStartAt
                plannedEndAt
                ...ReservationPeers_assignment
              }
              rules {
                id
                name
              }
            }
          }
        }
      }
    `,
    { id: programId },
    { fetchKey: changes, fetchPolicy: 'store-and-network' },
  );
  const [commit, inFlight] = useMutation<ProgramDetailReserveMutation>(graphql`
    mutation ProgramDetailReserveMutation($program: ID!) {
      # 番組に結び付けた後に詳細が読む項目を、すべて返す。返さないと、ストアにない項目を読んで落ちる。
      createProgramReservation(input: { program: $program }) {
        id
        enabled
        kind
        assignment {
          state
          plannedStartAt
          plannedEndAt
          ...ReservationPeers_assignment
        }
        rules {
          id
          name
        }
      }
    }
  `);
  const [result, setResult] = useState<'error' | null>(null);
  // cancelling は、録画予約を取り消す確認 (cancel) か、録画中の録画を中止する確認 (stop) を出しているかどうか。
  const [cancelling, setCancelling] = useState<'cancel' | 'stop' | null>(null);
  // editing は、予約の録画の設定を変えるダイアログを出しているかどうか。
  const [editing, setEditing] = useState(false);
  // configuring は、録画の設定をしてから予約するダイアログを出しているかどうか。
  const [configuring, setConfiguring] = useState(false);
  const program = data.node;
  // 開いたまま放送の始まりや終わりを過ぎたら、出す操作を決め直す (#2556)。終わりが未定の番組は、数分ごとに確認し直す。
  const container = useRef<HTMLDivElement | null>(null);
  const now = useNowAt(
    program?.__typename !== 'Program'
      ? []
      : program.endUndecided
        ? [program.startAt]
        : [program.startAt, program.endAt],
    nowMaxWaitMs,
    container,
  );
  if (program?.__typename !== 'Program') {
    return <Alert color="amber">{t('guide.detail.error')}</Alert>;
  }

  const reserve = () => {
    setResult(null);
    commit({
      variables: { program: program.id },
      // 作った予約を番組に結び付け、番組表の枠と、次に開いたときのボタンに、予約済みを出す。
      updater: (store) => {
        const reservation = store.getRootField('createProgramReservation');
        const record = store.get(program.id);
        if (reservation !== null && record !== undefined && record !== null) {
          record.setLinkedRecord(reservation, 'reservation');
        }
      },
      // Relay は、data とともに返ったエラーを、onError ではなく onCompleted に渡す。
      onCompleted: (_response, errors) => {
        if (errors != null && errors.length > 0) {
          setResult('error');

          return;
        }
        onReserved();
      },
      // 予約を作れないロールには、ボタンを出していないので、ここでは理由を出し分けない。
      onError: () => setResult('error'),
    });
  };
  const start = Date.parse(program.startAt);
  const ended = program.archived || (!program.endUndecided && Date.parse(program.endAt) <= now);
  // reserved は、この番組の録画予約が (有効なまま) あるかどうか。
  const reserved = program.reservation?.enabled === true;
  // 放送中なら、その場でライブ視聴を開けるようにする。
  const onAir = !program.archived && !ended && start <= now;
  // recordingNow は、いま録画しているかどうか。競合した予約は録れていないので、予約の取り消しとして扱う。
  const recordingNow = onAir && reserved && program.reservation?.assignment.state !== 'CONFLICT';
  // 視聴予約は、放送が始まる前の番組にだけ付けられる。付けてある番組では、外せるようにボタンを出し続ける。
  const canWatchReserve = !program.archived && (start > now || program.watchReserved);
  // canRecord は、録画予約のボタンを出すかどうか。検索から開いた、放送の終わった番組は予約できない。
  const canRecord = data.viewer.role !== 'VIEWER' && !ended;
  const canCreateRule = data.viewer.role !== 'VIEWER';
  // 放送が終わった番組は、録画か、タイムシフトのバッファから見られる (#1121)。バッファの番組は、mikan が番組の始まりに
  // 気づいた時刻で区切るので、同じイベント ID で、番組の放送時間の中に始まったものを探す。
  const recording = ended ? program.recordings[0] : undefined;
  const timeshift = ended
    ? program.service.timeshiftPrograms.find(
        (candidate) =>
          candidate.eventId === program.eventId &&
          Date.parse(candidate.startAt) >= start - 60_000 &&
          Date.parse(candidate.startAt) < Date.parse(program.endAt),
      )
    : undefined;
  // createRule は、番組名から読んだ作品名とサービスを条件に引き継いで、ルールの作成画面を開く。番組検索の「この条件でルールを作成」と
  // 同じ画面。話数やサブタイトルまで入れると、そのエピソードにしか一致しないため、作品名だけにする (#1240)。
  const createRule = () =>
    void navigate({
      to: '/rules/$ruleId',
      params: { ruleId: 'new' },
      state: {
        ruleConditions: conditionsFromProgram(
          program.name,
          program.service.id,
          program.ruleKeyword,
        ),
      },
    });
  // searchSameName は、番組名を条件に引き継いで、過去の放送も含めて番組を探す (#1121)。
  const searchSameName = () =>
    void navigate({
      to: '/search',
      state: startSearchState(),
      search: {
        conditions: conditionsSearch({
          ...conditionsFromProgram(program.name, program.service.id),
          services: [],
        }),
        archive: defaultArchiveDays,
      },
    });
  const genres = programGenreLabels(t, program.genres);

  return (
    // 時刻が進んで押していたボタンが消えたら、フォーカスをここへ戻す (#2556)。
    <Stack ref={container} tabIndex={-1} style={{ outline: 'none' }}>
      {/* 番組名の下に、サービス、放送時間、ジャンルを 1 行にまとめる (録画の詳細と同じ並び)。 */}
      <Stack gap={4}>
        {/* 作品名でほかのサイトを探すリンクは、番組名の横のメニューにまとめる。 */}
        <Group gap="xs" wrap="nowrap" align="flex-start" justify="space-between">
          <SectionTitle>
            <ProgramTitle name={program.name} />
          </SectionTitle>
          <TitleMenu
            genres={program.genres}
            workTitle={program.workTitle}
            anime={program.animeEpisodes.length > 0}
            service={program.service}
          />
        </Group>
        <Group gap="xs" wrap="wrap">
          <Text size="sm">
            <ServiceLabel name={program.service.name} logoUrl={program.service.logoUrl} />
          </Text>
          <Text size="sm" c="dimmed">
            {t('range', {
              from: dateTimeFormat.format(start),
              to: program.endUndecided
                ? t('guide.detail.endUndecided')
                : timeFormat.format(Date.parse(program.endAt)),
            })}
          </Text>
          {genres.map((genre) => (
            <Badge key={genre} variant="light">
              {genre}
            </Badge>
          ))}
          {!program.isFree && <Badge color="gray">{t('guide.detail.paid')}</Badge>}
        </Group>
      </Stack>
      {/* 操作は 1 行にまとめる。録画予約は、よく使うワンクリックの予約を前に出し、ほかの操作は横の ▾ のメニューに入れる。 */}
      {ended && (
        <Group gap="xs" wrap="nowrap">
          {recording !== undefined && (
            <Button
              variant="light"
              flex={1}
              leftSection={<Film size={16} aria-hidden />}
              renderRoot={(props) => (
                <Link
                  {...props}
                  to="/recordings/$recordingId"
                  params={{ recordingId: recording.id }}
                />
              )}
            >
              {t('guide.detail.openRecording')}
            </Button>
          )}
          <Button
            variant="default"
            flex={1}
            leftSection={<Search size={16} aria-hidden />}
            onClick={searchSameName}
          >
            {t('guide.detail.searchSameName')}
          </Button>
          {timeshift !== undefined && (
            <Button
              variant="light"
              flex={1}
              leftSection={<History size={16} aria-hidden />}
              renderRoot={(props) => (
                <Link
                  {...props}
                  to="/play/timeshift/$serviceId"
                  params={{ serviceId: program.service.id }}
                  search={{ program: timeshift.startAt }}
                />
              )}
            >
              {t('guide.detail.playTimeshift')}
            </Button>
          )}
        </Group>
      )}
      {(onAir || canRecord || canCreateRule || canWatchReserve) && (
        <Group gap="xs" wrap="nowrap">
          {onAir && (
            <Button
              variant="light"
              flex={1}
              leftSection={<Play size={16} aria-hidden />}
              renderRoot={(props) => (
                <Link
                  {...props}
                  to="/play/live/$serviceId"
                  params={{ serviceId: program.service.id }}
                />
              )}
            >
              {t('guide.detail.watch')}
            </Button>
          )}
          {canRecord && (
            <Button.Group flex={1}>
              {reserved && program.reservation != null ? (
                // 録画予約済みのボタンを押すと、録画の設定を開く。取り消しは、間違えて押さないよう、メニューに入れる。
                // ルールで入った予約は「ルール録画予約済み」とし、もとになったルールは ▾ のメニューから開く。
                <Tooltip label={t('reservations.settings.open')}>
                  <Button
                    variant="light"
                    flex={1}
                    onClick={() => setEditing(true)}
                    leftSection={<CalendarCheck size={16} aria-hidden />}
                  >
                    {program.reservation.kind === 'RULE'
                      ? t('guide.detail.reservedByRule')
                      : t('guide.detail.reserved')}
                  </Button>
                </Tooltip>
              ) : (
                <Button
                  flex={1}
                  onClick={reserve}
                  loading={inFlight}
                  leftSection={<CalendarPlus size={16} aria-hidden />}
                >
                  {t('guide.detail.reserve')}
                </Button>
              )}
              <Menu position="bottom-end">
                <Menu.Target>
                  <Button
                    variant={reserved ? 'light' : 'filled'}
                    px="xs"
                    disabled={inFlight}
                    aria-label={t('guide.detail.moreActions')}
                  >
                    <ChevronDown size={16} aria-hidden />
                  </Button>
                </Menu.Target>
                <Menu.Dropdown>
                  {reserved && program.reservation != null ? (
                    // 項目は、もとになったルールを開く、ルールを作る、取り消すの順に並べ、赤い取り消しを最後に置く。
                    <>
                      {program.reservation.kind === 'RULE' && (
                        <SourceRuleItems rules={program.reservation.rules} />
                      )}
                      <Menu.Item
                        leftSection={<ListPlus size={16} aria-hidden />}
                        onClick={createRule}
                      >
                        {t('guide.detail.createRule')}
                      </Menu.Item>
                      <Menu.Divider />
                      <Menu.Item
                        color="red"
                        leftSection={
                          recordingNow ? (
                            <CircleStop size={16} aria-hidden />
                          ) : (
                            <CalendarX2 size={16} aria-hidden />
                          )
                        }
                        onClick={() => setCancelling(recordingNow ? 'stop' : 'cancel')}
                      >
                        {recordingNow
                          ? t('recordings.stop.title')
                          : t('guide.detail.cancelReservation')}
                      </Menu.Item>
                    </>
                  ) : (
                    <>
                      {/* ワンクリックの予約とは別に、録画の設定をしてから予約する (#463)。 */}
                      <Menu.Item
                        leftSection={<SlidersHorizontal size={16} aria-hidden />}
                        onClick={() => setConfiguring(true)}
                      >
                        {t('reservations.settings.openCreate')}
                      </Menu.Item>
                      <Menu.Item
                        leftSection={<ListPlus size={16} aria-hidden />}
                        onClick={createRule}
                      >
                        {t('guide.detail.createRule')}
                      </Menu.Item>
                    </>
                  )}
                </Menu.Dropdown>
              </Menu>
            </Button.Group>
          )}
          {/* 放送の終わった番組は予約できないが、同じ番組名のこれからのエピソードを録るルールは作れる。 */}
          {!canRecord && canCreateRule && (
            <Button
              variant="default"
              flex={1}
              leftSection={<ListPlus size={16} aria-hidden />}
              onClick={createRule}
            >
              {t('guide.detail.createRule')}
            </Button>
          )}
          {/* 視聴予約は、放送が始まる前の番組にだけ付けられる (設計書 4.8)。 */}
          {canWatchReserve && (
            <WatchReserveButton programId={program.id} reserved={program.watchReserved} />
          )}
        </Group>
      )}
      {reserved && program.reservation != null && (
        <ConflictAlert reservation={program.reservation} />
      )}
      {/* 元の予約はチューナーが空けば録れるので残し、代わりに録れる放送を並べる (#3275)。 */}
      {reserved && unrecordable(program.reservation?.assignment.state) && (
        <AlternativeBroadcasts programId={program.id} canEdit={data.viewer.role !== 'VIEWER'} />
      )}
      {configuring && !reserved && (
        <ReservationSettingsDialog
          id={program.id}
          onClose={() => setConfiguring(false)}
          onReserved={onReserved}
        />
      )}
      {editing && program.reservation != null && (
        <ReservationSettingsDialog id={program.reservation.id} onClose={() => setEditing(false)} />
      )}
      {cancelling === 'stop' && program.reservation != null && (
        <StopRecordingDialog
          reservationId={program.reservation.id}
          byRule={program.reservation.kind === 'RULE'}
          name={program.name}
          forget
          onClose={() => setCancelling(null)}
          onStopped={() => setCancelling(null)}
        />
      )}
      {cancelling === 'cancel' && program.reservation != null && (
        <CancelDialog
          reservationId={program.reservation.id}
          byRule={program.reservation.kind === 'RULE'}
          programName={program.name}
          onClose={() => setCancelling(null)}
        />
      )}
      {result === 'error' && (
        <Alert color="red" role="alert">
          {t('guide.detail.reserveError')}
        </Alert>
      )}
      {/* 作品の情報は、操作の後ろにまとめる。作品の情報の量によらず、操作のボタンが同じ位置に来る。 */}
      <WorkPanel
        animeEpisodes={program.animeEpisodes}
        record={{ program: program.id }}
        dramaEpisode={program.dramaEpisode}
        programName={program.name}
        canOverride={data.viewer.role === 'ADMIN'}
        canLink={
          data.viewer.role === 'ADMIN' &&
          data.systemSettings.dramaLinkingEnabled &&
          isDramaMatchTarget(program)
        }
      />
      {program.description !== '' && (
        <Text size="sm">
          <LinkifiedText text={toHalfWidth(program.description)} />
        </Text>
      )}
      {program.extended.map((item, index) => (
        <Stack key={index} gap={2}>
          <Text size="sm" fw={700}>
            {toHalfWidth(item.heading)}
          </Text>
          <Text size="sm" style={{ whiteSpace: 'pre-wrap' }}>
            <LinkifiedText text={toHalfWidth(item.text)} />
          </Text>
        </Stack>
      ))}
    </Stack>
  );
}

type Reservation = NonNullable<
  Extract<ProgramDetailQuery$data['node'], { readonly __typename: 'Program' }>['reservation']
>;

// unrecordable は、割り当ての状態 state の予約が、全体を録れない見込みかどうか。
const unrecordable = (state: string | undefined) => state === 'CONFLICT' || state === 'PARTIAL';

// ConflictAlert は、予約が競合か一部のみになったことと、その相手を、1 つの警告にまとめて出す。
// 競合した予約は録れない見込みであることを、相手がいなくても出す (#2559)。EDCB の予約に押されたときは、相手を出さない (設計書 4.5)。
// 一部のみの予約は、録れない範囲が分かるよう、マージンを削った後の予定時刻を出す (#466)。
function ConflictAlert({ reservation }: { reservation: Reservation }) {
  const { t } = useTranslation();
  const { assignment } = reservation;
  if (!unrecordable(assignment.state)) {
    return null;
  }
  const conflict = assignment.state === 'CONFLICT';

  return (
    <Alert
      color={conflict ? 'red' : 'amber'}
      variant="light"
      icon={<TriangleAlert size={16} aria-hidden />}
    >
      <Stack gap={6} align="flex-start">
        {conflict && <Text size="sm">{t('guide.detail.conflict')}</Text>}
        {!conflict && assignment.plannedStartAt != null && assignment.plannedEndAt != null && (
          <Text size="sm">
            {t('guide.detail.partial', {
              start: timeFormat.format(Date.parse(assignment.plannedStartAt)),
              end: timeFormat.format(Date.parse(assignment.plannedEndAt)),
            })}
          </Text>
        )}
        {/* どの予約を外せば録れるかが分かるよう、チューナーを取り合っている相手を出す (#1502)。 */}
        <ReservationPeers assignment={assignment} c="inherit" />
        {/* 取り合っている予約を並べて比較し、優先度を変えたときの割り当てを試算する画面を開く (#2568)。 */}
        <ConflictCompareLink reservationId={reservation.id} c="inherit" underline="always" />
      </Stack>
    </Alert>
  );
}

// SourceRuleItems は、ルール予約のもとになったルールを、予約のボタンの ▾ のメニューに並べ、ルールの画面へ移れるようにする。
// ルールの数によらず、「関連するルール」の見出しの下にルール名を並べる。複数のルールに一致したときは、録画の設定に使う
// 最も古いルール (先頭) の名前の下に、「このルールが使用されています」と薄く添える。もとのルールを消していれば、何も出さない。
function SourceRuleItems({ rules }: { rules: ReadonlyArray<{ id: string; name: string }> }) {
  const { t } = useTranslation();
  if (rules.length === 0) {
    return null;
  }

  return (
    <>
      <Menu.Label>{t('guide.detail.relatedRules')}</Menu.Label>
      {rules.map((rule, index) => (
        <Menu.Item
          key={rule.id}
          leftSection={<ListChecks size={16} aria-hidden />}
          renderRoot={(props) => (
            <Link {...props} to="/rules/$ruleId" params={{ ruleId: rule.id }} />
          )}
        >
          {rule.name}
          {rules.length > 1 && index === 0 && (
            <Text component="div" size="xs" c="dimmed">
              {t('guide.detail.ruleInUse')}
            </Text>
          )}
        </Menu.Item>
      ))}
      <Menu.Divider />
    </>
  );
}

type CancelProps = {
  reservationId: string;
  // byRule は、ルールで入った予約かどうか。ルール予約は消さずに無効にするので、ルールは残る。
  byRule: boolean;
  programName: string;
  onClose: () => void;
};

// CancelDialog は、録画予約を取り消す前に確認する。番組予約は消し、ルール予約は無効にする (deleteReservation)。
function CancelDialog({ reservationId, byRule, programName, onClose }: CancelProps) {
  const { t } = useTranslation();
  const [error, setError] = useState(false);
  const [commit, inFlight] = useMutation<ProgramDetailCancelMutation>(graphql`
    mutation ProgramDetailCancelMutation($id: ID!) {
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
    <Modal opened onClose={onClose} title={t('guide.detail.cancelReservation')}>
      <Stack>
        <Text size="sm" fw={700}>
          <ProgramTitle name={programName} />
        </Text>
        <Text size="sm" c="dimmed">
          {byRule ? t('guide.detail.cancelRuleDescription') : t('guide.detail.cancelDescription')}
        </Text>
        {error && (
          <Alert color="red" role="alert">
            {t('guide.detail.cancelError')}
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
              // 押し直したときは、前の失敗の通知を消してから取り消す。
              setError(false);
              commit({
                variables: { id: reservationId },
                // 消した番組予約は、番組から外す。ルール予約は、返った予約 (無効) がそのまま番組に残る。
                updater: (store) => {
                  const payload = store.getRootField('deleteReservation');
                  if (payload?.getLinkedRecord('reservation') == null) {
                    store.delete(reservationId);
                  }
                },
                onCompleted: (_response, errors) =>
                  errors != null && errors.length > 0 ? setError(true) : onClose(),
                onError: () => setError(true),
              });
            }}
          >
            {t('guide.detail.cancelConfirm')}
          </Button>
        </Group>
      </Stack>
    </Modal>
  );
}
