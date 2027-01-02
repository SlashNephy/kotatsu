import {
  ActionIcon,
  Alert,
  Anchor,
  Badge,
  Button,
  Card,
  Code,
  Grid,
  Group,
  Menu,
  Modal,
  Stack,
  Switch,
  TagsInput,
  Text,
  useMatches,
} from '@mantine/core';
import {
  Captions,
  Check,
  ChevronDown,
  CircleStop,
  Download,
  EllipsisVertical,
  ExternalLink,
  EyeOff,
  FileDown,
  Files,
  Gauge,
  HardDriveDownload,
  Lock,
  LockOpen,
  Play,
  RefreshCw,
  ScanSearch,
  Scissors,
  ScissorsLineDashed,
  Tag,
  Trash2,
  type LucideIcon,
  X,
} from 'lucide-react';
import { distinctVideoLabels } from '../../recordings/videoFormat';
import { distinctTunerNames } from '../../recordings/tuners';
import {
  CmDetectionStatus,
  cmDetectionActive,
  useCmDetectionPoll,
} from '../../recordings/CmDetection';
import {
  AutoCaptionsStatus,
  autoCaptionsActive,
  CaptionModelsLink,
} from '../../recordings/AutoCaptions';
import { createFileRoute, Link, useLocation, useNavigate, useRouter } from '@tanstack/react-router';
import { useListState } from '../../recordings/listSearch';
import { Suspense, useState, type ComponentProps, type MouseEvent, type ReactNode } from 'react';
import type { TFunction } from 'i18next';
import { Trans, useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';

import {
  ErrorBoundary,
  formatBytes,
  LinkifiedText,
  PageLoader,
  ProgramTitle,
  toHalfWidth,
  useDocumentTitle,
  useNow,
  PageBreadcrumbs,
  MoreMenu,
  clearActionNotice,
  notifyActionFailed,
  PageTitle,
} from '../../futon';
import { RecordingPreviewThumbnail } from '../../recordings/RecordingPreviewThumbnail';
import { useSetWatched } from '../../recordings/WatchedToggle';
import { recordedRatio, watchProgress } from '../../recordings/watchProgress';
import { StreamQualityButton } from '../../recordings/StreamQualityButton';
import { StreamStructureButton } from '../../recordings/StreamStructureButton';
import { recordingPosition } from '../../yunomi/position';
import { formatBitrate } from '../../yunomi/streamMeter';
import { graphQLErrorDetails } from '../../relay/environment';
import type { RecordingIdDeleteMutation } from './__generated__/RecordingIdDeleteMutation.graphql';
import type { RecordingIdDetectCmMutation } from './__generated__/RecordingIdDetectCmMutation.graphql';
import type { RecordingIdGenerateCaptionsMutation } from './__generated__/RecordingIdGenerateCaptionsMutation.graphql';
import type { RecordingIdProtectMutation } from './__generated__/RecordingIdProtectMutation.graphql';
import type { RecordingIdQuery } from './__generated__/RecordingIdQuery.graphql';
import type { RecordingIdReanalyzeMutation } from './__generated__/RecordingIdReanalyzeMutation.graphql';
import type { RecordingIdRegenerateMutation } from './__generated__/RecordingIdRegenerateMutation.graphql';
import type { RecordingIdTagsMutation } from './__generated__/RecordingIdTagsMutation.graphql';
import { ExternalStreamURLResult, useExternalStreamURL } from '../../streams/ExternalStreamURL';
import { TitleMenu } from '../../guide/TitleMenu';
import { WorkPanel } from '../../guide/WorkPanel';
import { programGenreLabels } from '../../guide/genreOptions';
import { ServiceLabel } from '../../guide/ServiceLabel';
import { zonedFormat } from '../../futon';
import { useDataChanges } from '../../changes/DataChanges';
import type { ChangeChannel } from '../../changes/dataChanges';
import { failureKey } from '../../recordings/failureReason';
import { useSaveOffline } from '../../offline/SaveOffline';
import { useOfflineRecordings, type SaveSource } from '../../offline/store';
import { readableParams } from '../../futon/readableId';
import { NextEpisodes } from '../../recordings/NextEpisodes';
import { RerecordableBroadcasts } from '../../reservations/AlternativeBroadcasts';
import { StopRecordingDialog } from '../../recordings/StopRecordingDialog';
import classes from './$recordingId.module.css';
import { LoadErrorAlert } from '../../relay/LoadErrorAlert';

export const Route = createFileRoute('/recordings/$recordingId')({
  // URL には素の ID を出し、画面には GraphQL の ID を渡す (#1346)。
  params: readableParams('recordingId', 'Recording'),
  component: RecordingPage,
});

// FailedAt は、できなかった操作の理由を出すカード。
type FailedAt = 'quality' | 'cm' | 'captions' | 'tags' | 'protect';

// RecordingNotFoundError は、URL の録画が見つからないことを表す。通信の失敗とは分けて示す。
class RecordingNotFoundError extends Error {
  constructor() {
    super('recording not found');
    this.name = 'RecordingNotFoundError';
  }
}

const dateTimeFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
const minuteFormat = zonedFormat({
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
const timeFormat = zonedFormat({
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
});
// cutOffTimeFormat は、延長の上限で録画を止めた時刻を、文の中に書く形にする (#3397)。上限は分の単位で足りるので、秒は出さない。
const cutOffTimeFormat = zonedFormat({ hour: 'numeric', minute: '2-digit', hourCycle: 'h23' });
// percentFormat は、スクランブルされていたパケットの割合を、整数の百分率で書く (#1517)。
const percentFormat = new Intl.NumberFormat(undefined, {
  style: 'percent',
  maximumFractionDigits: 0,
});

// RecordingPage は、録画の詳細の画面 (設計書 10.3)。保護、タグ付け、削除と、外部プレイヤーでの再生ができる。
function RecordingPage() {
  const { t } = useTranslation();
  const { recordingId } = Route.useParams();
  // 一覧から開いたときは、同じ絞り込みの一覧に戻る (#2146)。
  const listSearch = useLocation({ select: (location) => location.state.recordingsSearch });
  // 一覧からそのまま開いたとき (一覧の項目のすぐ次の項目のとき) は、履歴で一覧の項目へ戻る (#2538)。
  // 新しく移ると、読み込んだ続きと位置を失うからである。URL を直接開いたときや、ほかの画面を挟んだときは、今までどおり新しく移る。
  const listIndex = useLocation({ select: (location) => location.state.recordingsIndex });
  const index = useLocation({ select: (location) => location.state.__TSR_index });
  const router = useRouter();
  const backToList = (event: MouseEvent<HTMLAnchorElement>) => {
    if (
      listIndex === undefined ||
      index !== listIndex + 1 ||
      event.button !== 0 ||
      event.metaKey ||
      event.ctrlKey ||
      event.shiftKey ||
      event.altKey
    ) {
      return;
    }
    event.preventDefault();
    router.history.back();
  };

  return (
    <Stack gap="sm">
      <PageBreadcrumbs
        items={[
          {
            label: t('nav.recordings'),
            renderRoot: (props) => (
              <Link {...props} to="/recordings" search={listSearch ?? {}} onClick={backToList} />
            ),
          },
          { label: t('recordings.detail') },
        ]}
      />
      {/* 履歴を飛ばして別の録画へ移ったときは、前の録画のエラーを残さず読み直す (#1422)。 */}
      <ErrorBoundary
        resetKey={recordingId}
        fallback={(error, retry) => (
          <LoadErrorAlert
            error={error}
            retry={retry}
            reason={
              error instanceof RecordingNotFoundError ||
              graphQLErrorDetails(error).code === 'NOT_FOUND'
                ? t('recordings.notFound')
                : undefined
            }
          />
        )}
      >
        <Suspense fallback={<PageLoader />}>
          <Recording key={recordingId} recordingId={recordingId} />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

// recordingChannels は、録画の詳細に関わるデータの種類。予約が変われば、続きの放送 (#1564) から予約した放送が外れる。
const recordingChannels: readonly ChangeChannel[] = ['RECORDINGS', 'RESERVATIONS'];

function Recording({ recordingId }: { recordingId: string }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const listState = useListState();
  const listSearch = listState?.recordingsSearch;
  // 録画を終えた、サムネイルができた、ほかの端末で保護やタグを変えたなど、録画が変わったら読み直す (#868)。
  const changes = useDataChanges(recordingChannels);
  // CM の区間を見分けるのを待っている間と、見分けている間は、進み具合と、終わったか失敗したかを追うため、読み直し続ける (#1571)。
  const [cmActive, setCmActive] = useState(false);
  const [cmPoll, refreshCm] = useCmDetectionPoll(cmActive);
  // 字幕の自動生成も、待っている間と生成している間は、同じ間隔で読み直す (#1682)。
  const [captionsActive, setCaptionsActive] = useState(false);
  const [captionsPoll, refreshCaptions] = useCmDetectionPoll(captionsActive);
  // 録画中は直近のビットレートを追うため、mikan が書き直す間隔 (10 秒) で読み直す (#829)。
  const [recordingActive, setRecordingActive] = useState(false);
  const [recordingPoll] = useCmDetectionPoll(recordingActive, liveStatsPollInterval);
  const data = useLazyLoadQuery<RecordingIdQuery>(
    graphql`
      query RecordingIdQuery($id: ID!) {
        viewer {
          role
        }
        # 外部プレイヤー用の URL は、管理者が有効にしているときだけ発行できる (#1755)。
        systemSettings {
          externalPlayerUrlsEnabled
          # 録画のダウンロードは、管理者が有効にしているときだけ使える (#1762)。
          recordingDownloadsEnabled
        }
        tags {
          name
        }
        node(id: $id) {
          __typename
          ... on Recording {
            id
            name
            workTitle
            description
            startAt
            endAt
            state
            reservationId
            failureReason
            failureDetail
            protected
            watched
            drops
            errors
            scrambled
            scrambleWarning
            scrambledRatio
            streamQuality {
              pid
              kind
              packets
              drops
              errors
              scrambled
              streamType
              componentTag
              role
            }
            streamStructure {
              transportStreamId
              programs {
                number
                pmtPid
                pcrPid
                cas {
                  systemId
                  pid
                }
                streams {
                  pid
                  streamType
                  componentTag
                }
              }
              network {
                networkId
                name
                transportStreams {
                  transportStreamId
                  originalNetworkId
                  satelliteFrequencyKHz
                  terrestrial {
                    areaCode
                    guardInterval
                    transmissionMode
                    frequenciesMHz
                  }
                  services {
                    serviceId
                    serviceType
                  }
                }
              }
              services {
                serviceId
                serviceType
                providerName
                name
                freeCaMode
              }
              broadcaster {
                originalNetworkId
                broadcastViewPropriety
                siParameters {
                  parameterVersion
                  updateTime
                  tables {
                    tableId
                    description
                  }
                }
                broadcasters {
                  broadcasterId
                  name
                  siParameters {
                    parameterVersion
                    updateTime
                    tables {
                      tableId
                      description
                    }
                  }
                }
              }
            }
            gaps {
              from
              to
              removedSeconds
            }
            cmSections {
              from
            }
            cmDetection {
              state
              detectedAt
              note
              videoMissingSeconds
              progress {
                ratio
                remainingSeconds
              }
            }
            autoCaptionsStatus {
              state
              generatedAt
              model
              count
              progress {
                ratio
                remainingSeconds
              }
            }
            programLost
            broadcastStartedAt
            broadcastEndedAt
            notBroadcast
            replacedProgramName
            cutOffAt
            genres {
              lv1
              lv2
            }
            # 録画を始めたときにコピーした、TMDB で結びつけた作品とエピソード (#1651、設計書 3.9)。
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
            # 録画を始めたときにコピーした、しょぼいカレンダーで結びつけたエピソード (設計書 3.8)。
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
            rule {
              id
            }
            ruleName
            thumbnailUrl
            previewUrl
            watchPositionMs
            streamUrl
            videoFormat
            jikkyoCommentsUrl
            tvtplayChapterUrl
            recordedFrom
            recordedUntil
            liveStats {
              bitrate
            }
            service {
              id
              name
              channelType {
                type
              }
              logoUrl
              jikkyo {
                id
              }
            }
            # 録画のシリーズの続きの放送 (設計書 4.4、#1564)。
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
            tags {
              id
              name
            }
            files {
              kind
              path
              size
              url
              video {
                codec
                width
                height
                interlaced
                frameRate
              }
              tuner {
                index
                name
              }
              transcodeFrameRate
            }
          }
        }
      }
    `,
    { id: recordingId },
    {
      fetchKey: `${changes}:${cmPoll}:${captionsPoll}:${recordingPoll}`,
      fetchPolicy: 'store-and-network',
    },
  );
  const [protect, protecting] = useMutation<RecordingIdProtectMutation>(graphql`
    mutation RecordingIdProtectMutation($id: ID!, $protected: Boolean!) {
      setRecordingProtected(id: $id, protected: $protected) {
        id
        protected
      }
    }
  `);
  const [setWatched, settingWatched] = useSetWatched();
  const [saveTags, savingTags] = useMutation<RecordingIdTagsMutation>(graphql`
    mutation RecordingIdTagsMutation($id: ID!, $tags: [String!]!) {
      setRecordingTags(id: $id, tags: $tags) {
        id
        tags {
          id
          name
        }
      }
    }
  `);
  const [remove, removing] = useMutation<RecordingIdDeleteMutation>(graphql`
    mutation RecordingIdDeleteMutation($id: ID!) {
      deleteRecording(id: $id)
    }
  `);
  const [regenerate, regenerating] = useMutation<RecordingIdRegenerateMutation>(graphql`
    mutation RecordingIdRegenerateMutation($id: ID!) {
      regenerateRecordingImages(id: $id)
    }
  `);
  const [reanalyze, reanalyzing] = useMutation<RecordingIdReanalyzeMutation>(graphql`
    mutation RecordingIdReanalyzeMutation($id: ID!) {
      reanalyzeRecording(id: $id)
    }
  `);
  const [detectCm, detectingCm] = useMutation<RecordingIdDetectCmMutation>(graphql`
    mutation RecordingIdDetectCmMutation($id: ID!) {
      detectRecordingCm(id: $id)
    }
  `);
  const [generateCaptions, generatingCaptions] = useMutation<RecordingIdGenerateCaptionsMutation>(
    graphql`
      mutation RecordingIdGenerateCaptionsMutation($id: ID!) {
        generateRecordingCaptions(id: $id)
      }
    `,
  );
  // regenerated は、画像の作り直しか解析のやり直しを頼んだ結果。queued は入れた、waiting は前に頼んだものを待っている。
  // CM の解析は、頼んだ結果の代わりに、CM の区間のカードに状態を出す (#1571)。
  const [regenerated, setRegenerated] = useState<{
    kind: 'images' | 'analysis';
    result: 'queued' | 'waiting';
  } | null>(null);
  const node = data.node;
  const cmNowActive = node?.__typename === 'Recording' && cmDetectionActive(node.cmDetection.state);
  if (cmNowActive !== cmActive) {
    setCmActive(cmNowActive);
  }
  const captionsNowActive =
    node?.__typename === 'Recording' && autoCaptionsActive(node.autoCaptionsStatus.state);
  if (captionsNowActive !== captionsActive) {
    setCaptionsActive(captionsNowActive);
  }
  const recordingNowActive = node?.__typename === 'Recording' && node.state === 'RECORDING';
  if (recordingNowActive !== recordingActive) {
    setRecordingActive(recordingNowActive);
  }
  // editedTags は、編集中のタグ。編集していなければ null で、サーバーのタグをそのまま出す。
  const [editedTags, setEditedTags] = useState<string[] | null>(null);
  const [deleting, setDeleting] = useState(false);
  // stopping は、録画中の録画を中止する確認を出しているかどうか。
  const [stopping, setStopping] = useState(false);
  const [unwatching, setUnwatching] = useState(false);
  // failure は、できなかった操作の理由。at は、操作したカードで、理由をそのカードの中に出す。
  const [failure, setFailure] = useState<{ at: FailedAt; message: string } | null>(null);
  const actionFailed = (at: FailedAt) => setFailure({ at, message: t('recordings.actionError') });
  useDocumentTitle([node?.__typename === 'Recording' ? toHalfWidth(node.name) : null]);
  // now は、録画中の録画の、録った割合 (サムネイルの帯) と残りの時間に使う。1 分ごとに進める。
  const now = useNow(60_000);
  const streamURL = useExternalStreamURL(node?.__typename === 'Recording' ? node.id : '');
  // savedOffline は、この録画をこの端末にオフライン保存したかどうか。保存していれば、「再生」を「オフライン再生」にする (#480)。
  const { saved: offlineSaved } = useOfflineRecordings();
  const offlineMeta =
    node?.__typename === 'Recording'
      ? offlineSaved?.find((meta) => meta.id === node.id)
      : undefined;
  const savedOffline = offlineMeta !== undefined;
  if (node?.__typename !== 'Recording') {
    throw new RecordingNotFoundError();
  }
  const recording = node;
  const canEdit = data.viewer.role !== 'VIEWER';
  const savedTags = recording.tags.map((tag) => tag.name);
  const tags = editedTags ?? savedTags;
  const tagsChanged = JSON.stringify(tags) !== JSON.stringify(savedTags);
  const segments = recording.files.filter((file) => file.kind === 'SEGMENT');
  const size = segments.reduce((sum, file) => sum + Number(file.size), 0);
  // others は、EPGStation からインポートした、エンコード済みの MP4 のような TS 以外のファイル (設計書 6.3)。
  const others = recording.files.filter((file) => file.kind === 'OTHER' && file.url != null);
  const failed = (errors: readonly unknown[] | null | undefined) =>
    errors != null && errors.length > 0;
  // start は、操作を送る前に、前の操作の結果を消す。残すと、次の操作の結果と並び、どちらの結果か見分けられない。
  const start = () => {
    setFailure(null);
    setRegenerated(null);
    clearActionNotice();
  };
  // saveSource は、端末に保存する録画 (#480)。録画を終えた録画だけを保存できる。
  const saveSource: SaveSource | null =
    segments.length > 0 && recording.state !== 'RECORDING' && recording.recordedUntil != null
      ? {
          id: recording.id,
          name: recording.name,
          serviceName: recording.service.name,
          startAt: recording.startAt,
          endAt: recording.endAt,
          recordedFrom: recording.recordedFrom,
          recordedUntil: recording.recordedUntil,
          gaps: recording.gaps,
          streamUrl: recording.streamUrl,
          // 実況のチャンネルのない局では、過去ログを読まない (設計書 7.4)。
          jikkyoCommentsUrl: recording.service.jikkyo == null ? null : recording.jikkyoCommentsUrl,
          files: recording.files,
        }
      : null;

  // CM の区間がなければ、飛ばすところがないので、TvtPlay のチャプターのファイルを出さない。
  const tvtplayChapterAvailable =
    saveSource !== null &&
    data.systemSettings.recordingDownloadsEnabled &&
    recording.cmSections.length > 0;
  // CM の区間の解析とやり直しは、カードの三点のメニューから頼む。視聴者ロールのユーザーと、初めての解析の途中には出さない。
  const cmDetected = recording.cmDetection.detectedAt != null;
  const canRequestCm = canEdit && (cmDetected || !cmDetectionActive(recording.cmDetection.state));
  // 全体や予約の設定にかかわらず、CM の区間を見分ける。前の区間は置き換える (#1209)。
  const requestCmDetection = () => {
    start();
    detectCm({
      variables: { id: recording.id },
      onCompleted: (_response, errors) => {
        if (failed(errors)) {
          actionFailed('cm');

          return;
        }
        // 変更の通知を待たずに読み直し、待っていることを CM の区間のカードに出す。
        refreshCm();
      },
      onError: () => actionFailed('cm'),
    });
  };

  // 字幕の生成とやり直しも、CM の区間と同じ形で頼む。
  // モデルが置かれていなかった後も出す。この状態は前に失敗したジョブから決まり、モデルを置いても 24 時間は変わらないため。
  const captionsGenerated = recording.autoCaptionsStatus.generatedAt != null;
  const canRequestCaptions =
    canEdit && (captionsGenerated || !autoCaptionsActive(recording.autoCaptionsStatus.state));
  // 全体や予約の設定にかかわらず、音声から字幕を自動生成する。前の字幕は置き換える (#1682)。
  const requestCaptions = () => {
    start();
    generateCaptions({
      variables: { id: recording.id },
      onCompleted: (_response, errors) => {
        if (failed(errors)) {
          actionFailed('captions');

          return;
        }
        // 変更の通知を待たずに読み直し、待っていることを字幕のカードに出す。
        refreshCaptions();
      },
      onError: () => actionFailed('captions'),
    });
  };

  // failureAlert は、カード at の操作に失敗していれば、その理由を返す。
  const failureAlert = (at: FailedAt) =>
    failure?.at === at && (
      <Alert color="red" role="alert" withCloseButton onClose={() => setFailure(null)}>
        {failure.message}
      </Alert>
    );

  return (
    <Grid>
      <Grid.Col span={{ base: 12, md: 5 }}>
        {/* 右のカラムの方が長いので、広い画面では、送っても画像と再生のボタンを画面に残す。 */}
        <Stack className={classes.side}>
          {/* ホームのカードと同じく、マウスを乗せている間はプレビュー画像を見せ、どこまで見たかを下端に示す。
              乗せていない間は前回見た位置のフレームではなく代表画像を出す。 */}
          <Card withBorder padding={0}>
            <RecordingPreviewThumbnail
              thumbnailUrl={recording.thumbnailUrl}
              previewUrl={recording.previewUrl}
              recording={recording.state === 'RECORDING'}
              // 録画中は予定の長さのうち録った割合を示す。
              // 終えた日時がなく、録画中でもない録画は、長さが分からないので、バーを出さない。
              progress={
                recording.state === 'RECORDING'
                  ? recordedRatio(recording.startAt, recording.endAt, now)
                  : watchProgress(
                      recording.watchPositionMs == null ? null : Number(recording.watchPositionMs),
                      recording.recordedUntil != null
                        ? recordingPosition(
                            recording.recordedFrom,
                            recording.gaps,
                            Date.parse(recording.recordedUntil),
                          )
                        : 0,
                    )
              }
            />
            {/* 視聴済みは終わりの近くまで見ると付く (#2183)。録画の一覧のカードと同じく、サムネイルの右下にマークを出す。
                マークを押すと、確認してから視聴済みの記録を消す。自分だけの記録なので、視聴者ロールのユーザーも消せる。
                手で視聴済みにするのは、録画の一覧のカードのボタンから。 */}
            {recording.watched && (
              <Badge
                component="button"
                type="button"
                pos="absolute"
                bottom={8}
                right={6}
                size="sm"
                color="dark"
                variant="filled"
                leftSection={<Check size={12} aria-hidden />}
                // 押すと視聴済みを取り消せることを示す。
                rightSection={<X size={12} aria-hidden />}
                style={{ cursor: 'pointer' }}
                aria-haspopup="dialog"
                onClick={() => setUnwatching(true)}
              >
                {t('recordings.watched')}
              </Badge>
            )}
          </Card>
          {segments.length > 0 && (
            <Group gap="xs" wrap="nowrap">
              <Button.Group flex={1}>
                <Button
                  flex={1}
                  leftSection={<Play size={16} fill="currentColor" aria-hidden />}
                  renderRoot={(props) =>
                    savedOffline ? (
                      <Link
                        {...props}
                        to="/play/offline/$recordingId"
                        params={{ recordingId: recording.id }}
                      />
                    ) : (
                      <Link
                        {...props}
                        to="/play/recording/$recordingId"
                        params={{ recordingId }}
                        // 再生から詳細に戻っても、開いた一覧に戻れるよう、一覧のクエリを引き継ぐ (#2146)。
                        state={listState}
                      />
                    )
                  }
                >
                  {t(savedOffline ? 'offline.playSaved' : 'recordings.play')}
                </Button>
                {/* 外部プレイヤー用の URL は、番組の詳細の「録画予約」と同じく、「再生」の ▾ のメニューから発行する。
                    管理者が外部プレイヤー用の URL を有効にしていなければ出さない (#1755)。
                    オフライン保存した録画ではサーバーから流す「再生」もこのメニューに入れる。 */}
                {(savedOffline || data.systemSettings.externalPlayerUrlsEnabled) && (
                  <Menu position="bottom-end" withinPortal>
                    <Menu.Target>
                      <Button
                        px="xs"
                        loading={streamURL.creating}
                        aria-label={t('recordings.playOptions')}
                      >
                        <ChevronDown size={16} aria-hidden />
                      </Button>
                    </Menu.Target>
                    <Menu.Dropdown>
                      {savedOffline && (
                        <Menu.Item
                          leftSection={<Play size={16} aria-hidden />}
                          renderRoot={(props) => (
                            <Link
                              {...props}
                              to="/play/recording/$recordingId"
                              params={{ recordingId }}
                              state={listState}
                            />
                          )}
                        >
                          {t('recordings.play')}
                        </Menu.Item>
                      )}
                      {data.systemSettings.externalPlayerUrlsEnabled && (
                        <Menu.Item
                          leftSection={<ExternalLink size={16} aria-hidden />}
                          onClick={streamURL.issue}
                        >
                          {t('streamURL.issue')}
                        </Menu.Item>
                      )}
                    </Menu.Dropdown>
                  </Menu>
                )}
              </Button.Group>
              {/* 「オフライン保存」と、その ▾ のメニューの「ダウンロード」。ダウンロードはセグメントをつないだ 1 つのファイルとして保存させる。
                  録画中は長さが決まらないので出さない。管理者が録画のダウンロードを有効にしていなければ出さない (#1762)。 */}
              <SaveButtons
                downloadHref={
                  recording.state !== 'RECORDING' && data.systemSettings.recordingDownloadsEnabled
                    ? `${recording.streamUrl}?download=1`
                    : null
                }
                saveSource={saveSource}
                videoFormat={recording.videoFormat}
              />
              {/* 録画中は、ここまでに録れた分を残して止められる。予約のない録画 (タイムシフトからの昇格など) には出さない。 */}
              {canEdit && recording.state === 'RECORDING' && recording.reservationId != null && (
                <Button
                  variant="default"
                  leftSection={<CircleStop size={16} aria-hidden />}
                  onClick={() => setStopping(true)}
                >
                  {t('recordings.stop.title')}
                </Button>
              )}
              {/* 作り直しや解析のような、たまにしか使わない操作は、「再生」の右の三点のメニューにまとめる。 */}
              {canEdit && recording.state !== 'RECORDING' && (
                <Menu position="bottom-end" withinPortal>
                  <Menu.Target>
                    <ActionIcon
                      variant="default"
                      size="input-sm"
                      loading={regenerating || reanalyzing}
                      aria-label={t('recordings.moreActions')}
                    >
                      <EllipsisVertical size={16} aria-hidden />
                    </ActionIcon>
                  </Menu.Target>
                  <Menu.Dropdown>
                    {/* 画像の不具合を修正したときなどに、代表画像とプレビュー画像を作り直す (#476)。作り直すまでは、今の画像を出す。 */}
                    <Menu.Item
                      leftSection={<RefreshCw size={14} aria-hidden />}
                      onClick={() => {
                        start();
                        regenerate({
                          variables: { id: recording.id },
                          onCompleted: (response, errors) => {
                            if (failed(errors)) {
                              actionFailed('quality');

                              return;
                            }
                            setRegenerated({
                              kind: 'images',
                              result: response.regenerateRecordingImages ? 'queued' : 'waiting',
                            });
                          },
                          onError: () => actionFailed('quality'),
                        });
                      }}
                    >
                      {t('recordings.regenerateImages')}
                    </Menu.Item>
                    {/* インデックスとドロップなどの集計を、録画ファイルから作り直す。終われば画像も作り直す (#476)。 */}
                    <Menu.Item
                      leftSection={<ScanSearch size={14} aria-hidden />}
                      onClick={() => {
                        start();
                        reanalyze({
                          variables: { id: recording.id },
                          onCompleted: (response, errors) => {
                            if (failed(errors)) {
                              actionFailed('quality');

                              return;
                            }
                            setRegenerated({
                              kind: 'analysis',
                              result: response.reanalyzeRecording ? 'queued' : 'waiting',
                            });
                          },
                          onError: () => actionFailed('quality'),
                        });
                      }}
                    >
                      {t('recordings.reanalyze')}
                    </Menu.Item>
                  </Menu.Dropdown>
                </Menu>
              )}
            </Group>
          )}
          {/* 外部プレイヤー用の URL は、TS のセグメントを流す。セグメントのない、インポートした録画では、「再生」ごと出さない。
              発行した URL はボタンの並びを押し下げないよう、ダイアログで出す。 */}
          <Modal opened={streamURL.shown} onClose={streamURL.hide} title={t('streamURL.label')}>
            <ExternalStreamURLResult issued={streamURL.issued} error={streamURL.error} />
          </Modal>
        </Stack>
      </Grid.Col>
      <Grid.Col span={{ base: 12, md: 7 }}>
        <Stack>
          {/* 作品名でほかのサイトを探すリンクは、番組の詳細と同じく、番組名の横のメニューにまとめる。録画の削除もここに入れる。 */}
          <Group gap="xs" wrap="nowrap" align="flex-start" justify="space-between">
            <PageTitle program>
              <ProgramTitle name={recording.name} />
            </PageTitle>
            <TitleMenu
              genres={recording.genres}
              workTitle={recording.workTitle}
              anime={recording.animeEpisodes.length > 0}
              service={recording.service}
              label={canEdit ? t('recordings.titleMenu') : undefined}
            >
              {/* 視聴者ロールのユーザーには削除の操作を出さない。項目がなく、探すサイトもなければ、メニューごと出さない。 */}
              {canEdit ? (
                <Menu.Item
                  color="red"
                  leftSection={<Trash2 size={16} aria-hidden />}
                  // 保護した録画と、録画中の録画は消せない。
                  disabled={recording.protected || recording.state === 'RECORDING'}
                  onClick={() => setDeleting(true)}
                >
                  {t('recordings.delete')}
                </Menu.Item>
              ) : null}
            </TitleMenu>
          </Group>
          <Group gap="xs">
            <Text size="sm">
              <ServiceLabel name={recording.service.name} logoUrl={recording.service.logoUrl} />
            </Text>
            <Text size="sm" c="dimmed">
              {t('range', {
                from: dateTimeFormat.format(Date.parse(recording.startAt)),
                to: minuteFormat.format(Date.parse(recording.endAt)),
              })}
            </Text>
          </Group>
          {/* ジャンルは番組の詳細と同じく「大分類／中分類」ですべて出す。局と日時の行と分け、その下の行に並べる。 */}
          {recording.genres.length > 0 && (
            <Group gap="xs">
              {programGenreLabels(t, recording.genres).map((genre) => (
                <Badge key={genre} variant="light">
                  {genre}
                </Badge>
              ))}
            </Group>
          )}
          {recording.description !== '' && (
            <Text size="sm">
              <LinkifiedText text={toHalfWidth(recording.description)} />
            </Text>
          )}
          {/* 番組名、局と日時、ジャンル、説明を続けて読めるよう、作品とルールは説明の後に置く。 */}
          {/* 作品の上書きは番組表にある番組にしか及ばないので、録画の詳細には置かない (#1651)。 */}
          <WorkPanel
            animeEpisodes={recording.animeEpisodes}
            record={{ recording: recording.id }}
            dramaEpisode={recording.dramaEpisode}
            programName={recording.name}
            canOverride={false}
          />
          {/* ルールで録った録画は、そのルールへ移れるようにする。ルールを消していても、名前は出す (#468)。 */}
          {recording.ruleName != null &&
            (recording.rule != null ? (
              <Anchor
                size="sm"
                // 文字のあるところだけを押せるようにする。
                style={{ alignSelf: 'flex-start' }}
                renderRoot={(props) => (
                  <Link
                    {...props}
                    to="/rules/$ruleId"
                    params={{ ruleId: recording.rule?.id ?? '' }}
                  />
                )}
              >
                {t('recordings.recordedByRule', { name: recording.ruleName })}
              </Anchor>
            ) : (
              <Text size="sm" c="dimmed">
                {t('recordings.recordedByDeletedRule', { name: recording.ruleName })}
              </Text>
            ))}
          <NextEpisodes
            episodes={recording.nextEpisodes}
            serviceId={recording.service.id}
            canEdit={canEdit}
          />
          <Card withBorder>
            <Stack gap={4}>
              {/* 録画の状態のマークは出さない。録画中はサムネイルで示し、ここには終わる予定までの時間と直近のビットレートを出す。
                  失敗、スクランブル、途切れた区間はこのカードの警告で理由と一緒に出し、ドロップはこのカードの数で強調する。 */}
              <CardHeading icon={Gauge}>{t('recordings.quality')}</CardHeading>
              {failureAlert('quality')}
              {regenerated !== null && (
                <Text size="xs" c="dimmed" role="status">
                  {t(
                    regenerated.kind === 'images'
                      ? regenerated.result === 'queued'
                        ? 'recordings.regenerateQueued'
                        : 'recordings.regenerateWaiting'
                      : regenerated.result === 'queued'
                        ? 'recordings.reanalyzeQueued'
                        : 'recordings.reanalyzeWaiting',
                  )}
                </Text>
              )}
              {recording.state === 'RECORDING' && (
                <Text size="sm">
                  {[
                    recordingRemainingLabel(t, Date.parse(recording.endAt) - now),
                    recording.liveStats != null &&
                      t('recordings.liveBitrate', {
                        bitrate: formatBitrate(Number(recording.liveStats.bitrate)),
                      }),
                  ]
                    .filter(Boolean)
                    .join(' ・ ')}
                </Text>
              )}
              <Text size="sm">
                {/* オフライン保存した録画では保存した大きさを品質の数の前に出す。 */}
                {offlineMeta !== undefined && `${formatBytes(offlineMeta.size)} ・ `}
                {/* 0 より大きい数は目に留まるよう強調する。 */}
                <Trans
                  i18nKey="recordings.qualityCountsMarked"
                  // PID ごとの内訳と同じく、3 桁ごとに区切る。
                  values={{
                    drops: recording.drops.toLocaleString('ja-JP'),
                    errors: recording.errors.toLocaleString('ja-JP'),
                    scrambled: recording.scrambled.toLocaleString('ja-JP'),
                  }}
                  components={{
                    drops: <QualityCount positive={recording.drops > 0} />,
                    errors: <QualityCount positive={recording.errors > 0} />,
                    scrambled: <QualityCount positive={recording.scrambled > 0} />,
                  }}
                />
              </Text>
              {recording.recordedUntil == null && recording.state === 'RECORDING' ? (
                <RecordingStreamQualityButton
                  // 読み直してパケットの数が変わったら、長さを求め直す。
                  key={recording.streamQuality.reduce((sum, stream) => sum + stream.packets, 0)}
                  streams={recording.streamQuality}
                  recordedFrom={recording.recordedFrom}
                  gaps={recording.gaps}
                />
              ) : (
                <StreamQualityButton
                  streams={recording.streamQuality}
                  // 終えた日時がなく、録画中でもない録画は、長さが分からないので、ビットレートを出さない。
                  seconds={
                    recording.recordedUntil != null
                      ? recordingPosition(
                          recording.recordedFrom,
                          recording.gaps,
                          Date.parse(recording.recordedUntil),
                        )
                      : 0
                  }
                />
              )}
              <StreamStructureButton structure={recording.streamStructure} />
              <Text size="sm" c="dimmed">
                {t('recordings.recordedRange', {
                  from: timeFormat.format(Date.parse(recording.recordedFrom)),
                  // 終えた日時がないのは、録画中か、終えた日時を記録できずに止まった録画。
                  until:
                    recording.recordedUntil != null
                      ? timeFormat.format(Date.parse(recording.recordedUntil))
                      : recording.state === 'RECORDING'
                        ? ''
                        : t('recordings.unknownEnd'),
                })}
                {segments.length > 0 &&
                  ` ・ ${t('recordings.size', { size: formatBytes(size), count: segments.length })}`}
              </Text>
              {/* 映像の形式は、セグメントの映像から読んだもの (#1310)。途中で変わった録画では、変わった順に並べる。 */}
              {distinctVideoLabels(segments.map((file) => file.video)).length > 0 && (
                <Text size="sm" c="dimmed">
                  {t('recordings.videoFormat', {
                    format: distinctVideoLabels(segments.map((file) => file.video)).join(' → '),
                  })}
                </Text>
              )}
              {/* 受信していたチューナーは、管理者にだけ返る (#1467)。途中で移った録画では、移った順に並べる。 */}
              {distinctTunerNames(segments.map((file) => file.tuner)).length > 0 && (
                <Text size="sm" c="dimmed">
                  {t('recordings.tuners', {
                    names: distinctTunerNames(segments.map((file) => file.tuner)).join(' → '),
                  })}
                </Text>
              )}
              {recording.programLost && (
                <Text size="sm" c="amber">
                  {t('recordings.programLost')}
                </Text>
              )}
              {/* 録画中の TS の EIT[p/f] で分かった、実際の放送の時刻 (#389)。 */}
              {recording.broadcastStartedAt != null && (
                <Text size="sm" c="dimmed">
                  {t('recordings.broadcastRange', {
                    from: timeFormat.format(Date.parse(recording.broadcastStartedAt)),
                    until:
                      recording.broadcastEndedAt != null
                        ? timeFormat.format(Date.parse(recording.broadcastEndedAt))
                        : t('recordings.broadcastOngoing'),
                  })}
                </Text>
              )}
              {recording.notBroadcast && (
                <Text size="sm" c="amber">
                  {t('recordings.notBroadcast')}
                </Text>
              )}
              {/* 予約した番組が別の番組に差し替わって、本来の番組は録画されなかった (#2908)。 */}
              {recording.replacedProgramName != null && (
                <Text size="sm" c="amber">
                  {t('recordings.replacedProgram', { name: recording.replacedProgramName })}
                </Text>
              )}
              {recording.state === 'STOPPED' && (
                <Text size="sm" c="dimmed">
                  {t('recordings.stop.stopped')}
                </Text>
              )}
              {/* 失敗の理由とスクランブルの警告は、品質と同じく録画の結果なので、品質のカードの末尾に出す。 */}
              {recording.failureReason != null && (
                <Alert color="red" mt={4}>
                  <Stack gap={6}>
                    <Text size="sm">{t(failureKey(recording.failureReason))}</Text>
                    {/* エラーの本文は、管理者にだけ返る (#1467)。 */}
                    {recording.failureDetail != null && (
                      <Stack gap={2}>
                        <Text size="xs" c="dimmed">
                          {t('recordings.failureDetail')}
                        </Text>
                        <Code block style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>
                          {recording.failureDetail}
                        </Code>
                      </Stack>
                    )}
                  </Stack>
                </Alert>
              )}
              {/* 途切れた区間がなくても「途切れあり」になるので、理由を出す (#3397)。 */}
              {recording.cutOffAt != null && (
                <Alert color="amber" mt={4}>
                  <Text size="sm">
                    {t('recordings.cutOff', {
                      time: cutOffTimeFormat.format(Date.parse(recording.cutOffAt)),
                    })}
                  </Text>
                </Alert>
              )}
              {/* 途切れた区間はどれだけ欠けたかと一緒に、警告にまとめて出す。冒頭や末尾が録れなかった分も、途切れた区間に入る。 */}
              {recording.gaps.length > 0 && (
                <Alert color="amber" mt={4}>
                  <Stack gap={2}>
                    <Text size="sm">
                      {t('recordings.gapsTitle', {
                        duration: gapsDurationLabel(t, recording.gaps),
                      })}
                    </Text>
                    {recording.gaps.map((gap, index) => (
                      <Text key={index} size="sm">
                        {t('recordings.gap', {
                          from: timeFormat.format(Date.parse(gap.from)),
                          to: timeFormat.format(Date.parse(gap.to)),
                        })}
                      </Text>
                    ))}
                  </Stack>
                </Alert>
              )}
              {/* スクランブルされたまま録れた録画は、失敗にしないので、理由と確認することを警告で出す (#1517)。 */}
              {recording.scrambleWarning && (
                <Alert color="amber" mt={4}>
                  <Text size="sm">
                    {t('recordings.scrambleWarning', {
                      percent: percentFormat.format(recording.scrambledRatio ?? 1),
                    })}
                  </Text>
                </Alert>
              )}
              {/* 失敗したか、途切れかドロップのある録画では、同じエピソードを録り直せる放送を、欠けた理由の下に並べる (#3275)。 */}
              {(recording.state === 'FAILED' ||
                recording.state === 'PARTIAL' ||
                recording.state === 'COMPLETED_WITH_ERRORS') && (
                <RerecordableBroadcasts recordingId={recording.id} canEdit={canEdit} />
              )}
            </Stack>
          </Card>
          {/* CM の区間を解析したか、解析しているかを出す (#1571)。見分けるのは TS のセグメントだけで、録画中は見分けない。 */}
          {segments.length > 0 && recording.state !== 'RECORDING' && (
            <Card withBorder>
              <Stack gap={4}>
                <Group gap="xs" wrap="nowrap" justify="space-between">
                  <CardHeading icon={Scissors}>{t('recordings.cm.title')}</CardHeading>
                  {/* たまにしか使わない CM の区間の操作は、カードの三点のメニューにまとめる。
                      項目がなければ、メニューごと出さない。 */}
                  {(tvtplayChapterAvailable || canRequestCm) && (
                    <Menu position="bottom-end" withinPortal>
                      <Menu.Target>
                        <ActionIcon
                          variant="subtle"
                          color="gray"
                          size="sm"
                          loading={detectingCm}
                          aria-label={t('recordings.cm.moreActions')}
                        >
                          <EllipsisVertical size={16} aria-hidden />
                        </ActionIcon>
                      </Menu.Target>
                      <Menu.Dropdown>
                        {/* ダウンロードした TS と組で使う、TvtPlay の CM のチャプターのファイル (#1737)。 */}
                        {tvtplayChapterAvailable && (
                          <Menu.Item
                            leftSection={<FileDown size={16} aria-hidden />}
                            component="a"
                            href={recording.tvtplayChapterUrl}
                            download
                          >
                            {t('recordings.downloadTvtplayChapter')}
                          </Menu.Item>
                        )}
                        {canRequestCm && (
                          <Menu.Item
                            leftSection={<ScissorsLineDashed size={16} aria-hidden />}
                            onClick={requestCmDetection}
                          >
                            {t(cmDetected ? 'recordings.redetectCm' : 'recordings.detectCm')}
                          </Menu.Item>
                        )}
                      </Menu.Dropdown>
                    </Menu>
                  )}
                </Group>
                {failureAlert('cm')}
                <CmDetectionStatus
                  detection={recording.cmDetection}
                  sections={recording.cmSections.length}
                />
              </Stack>
            </Card>
          )}
          {/* 字幕を自動生成したか、生成しているかを出す (#1682)。音声を取り出すのは TS のセグメントだけ。 */}
          {segments.length > 0 && recording.state !== 'RECORDING' && (
            <Card withBorder>
              <Stack gap={4}>
                <Group gap="xs" wrap="nowrap" justify="space-between">
                  <CardHeading icon={Captions}>{t('recordings.autoCaptions.title')}</CardHeading>
                  {canRequestCaptions && (
                    <Menu position="bottom-end" withinPortal>
                      <Menu.Target>
                        <ActionIcon
                          variant="subtle"
                          color="gray"
                          size="sm"
                          loading={generatingCaptions}
                          aria-label={t('recordings.autoCaptions.moreActions')}
                        >
                          <EllipsisVertical size={16} aria-hidden />
                        </ActionIcon>
                      </Menu.Target>
                      <Menu.Dropdown>
                        <Menu.Item
                          leftSection={<Captions size={16} aria-hidden />}
                          onClick={requestCaptions}
                        >
                          {t(
                            captionsGenerated
                              ? 'recordings.autoCaptions.regenerate'
                              : 'recordings.autoCaptions.generate',
                          )}
                        </Menu.Item>
                      </Menu.Dropdown>
                    </Menu>
                  )}
                </Group>
                {failureAlert('captions')}
                <AutoCaptionsStatus
                  status={recording.autoCaptionsStatus}
                  settingsLink={data.viewer.role === 'ADMIN' && <CaptionModelsLink />}
                />
              </Stack>
            </Card>
          )}
          {others.length > 0 && (
            <Card withBorder>
              <Stack gap="xs">
                <CardHeading icon={Files}>{t('recordings.otherFiles')}</CardHeading>
                <Text size="xs" c="dimmed">
                  {t('recordings.otherFilesDescription')}
                </Text>
                {others.map((file) => (
                  <Stack key={file.url} gap={4}>
                    <Text size="sm">
                      {file.path.split('/').pop()} ・ {formatBytes(Number(file.size))}
                      {/* Kotatsu が変換した MP4 には、出したフレームレートを添える (#1509)。 */}
                      {file.transcodeFrameRate != null &&
                        ` ・ ${t('recordings.transcodeFrameRate', { rate: file.transcodeFrameRate })}`}
                    </Text>
                    {/* ブラウザがそのコーデックに対応していれば、そのまま再生できる。 */}
                    <video
                      controls
                      preload="metadata"
                      src={file.url ?? undefined}
                      // 読み込みの前後で下の内容が動かないよう、縦横比を決めておく。
                      style={{ width: '100%', aspectRatio: '16 / 9' }}
                    >
                      <track kind="captions" />
                    </video>
                  </Stack>
                ))}
              </Stack>
            </Card>
          )}
          <Card withBorder>
            <Stack gap="xs">
              <TagsInput
                label={<CardHeading icon={Tag}>{t('recordings.tags')}</CardHeading>}
                data={data.tags.map((tag) => tag.name)}
                value={tags}
                onChange={setEditedTags}
                disabled={!canEdit}
                clearable
              />
              {failureAlert('tags')}
              {canEdit && (
                <Group justify="flex-end">
                  <Button
                    size="xs"
                    variant="default"
                    disabled={!tagsChanged}
                    loading={savingTags}
                    onClick={() => {
                      start();
                      saveTags({
                        variables: { id: recording.id, tags },
                        onCompleted: (_response, errors) => {
                          if (failed(errors)) {
                            actionFailed('tags');

                            return;
                          }
                          // 保存したら、サーバーが返したタグを出す。応答を待つ間に続けて変えたタグは、保存していないので残す。
                          setEditedTags((current) => (current === tags ? null : current));
                        },
                        onError: () => actionFailed('tags'),
                      });
                    }}
                  >
                    {t('recordings.saveTags')}
                  </Button>
                </Group>
              )}
            </Stack>
          </Card>
          {canEdit && (
            <Switch
              label={t('recordings.protect')}
              thumbIcon={
                recording.protected ? (
                  <Lock size={10} color="var(--mantine-primary-color-filled)" aria-hidden />
                ) : (
                  <LockOpen size={10} color="var(--mantine-color-gray-6)" aria-hidden />
                )
              }
              description={t('recordings.protectDescription')}
              checked={recording.protected}
              disabled={protecting}
              onChange={(e) => {
                start();
                protect({
                  variables: { id: recording.id, protected: e.currentTarget.checked },
                  onCompleted: (_response, errors) => {
                    if (failed(errors)) {
                      actionFailed('protect');
                    }
                  },
                  onError: () => actionFailed('protect'),
                });
              }}
            />
          )}
          {failureAlert('protect')}
        </Stack>
      </Grid.Col>
      {unwatching && (
        <Modal opened onClose={() => setUnwatching(false)} title={t('recordings.unwatchTitle')}>
          <Stack>
            <Text size="sm" fw={700}>
              <ProgramTitle name={recording.name} />
            </Text>
            <Text size="sm">{t('recordings.unwatchDescription')}</Text>
            <Group justify="flex-end">
              <Button variant="default" onClick={() => setUnwatching(false)}>
                {t('recordings.cancel')}
              </Button>
              <Button
                color="red"
                leftSection={<EyeOff size={16} aria-hidden />}
                loading={settingWatched}
                onClick={() => {
                  start();
                  setWatched({
                    variables: { id: recording.id, watched: false },
                    onCompleted: (_response, errors) => {
                      if (failed(errors)) {
                        notifyActionFailed(t('recordings.actionError'));
                      }
                      setUnwatching(false);
                    },
                    onError: () => {
                      notifyActionFailed(t('recordings.actionError'));
                      setUnwatching(false);
                    },
                  });
                }}
              >
                {t('recordings.unwatch')}
              </Button>
            </Group>
          </Stack>
        </Modal>
      )}
      {stopping && recording.reservationId != null && (
        <StopRecordingDialog
          reservationId={recording.reservationId}
          byRule={recording.ruleName != null}
          name={recording.name}
          onClose={() => setStopping(false)}
          onStopped={() => setStopping(false)}
        />
      )}
      {deleting && (
        <Modal opened onClose={() => setDeleting(false)} title={t('recordings.deleteTitle')}>
          <Stack>
            <Text size="sm" fw={700}>
              <ProgramTitle name={recording.name} />
            </Text>
            <Text size="sm">{t('recordings.deleteDescription')}</Text>
            <Group justify="flex-end">
              <Button variant="default" onClick={() => setDeleting(false)}>
                {t('recordings.cancel')}
              </Button>
              <Button
                color="red"
                leftSection={<Trash2 size={16} aria-hidden />}
                loading={removing}
                onClick={() => {
                  start();
                  remove({
                    variables: { id: recording.id },
                    onCompleted: (_response, errors) => {
                      if (failed(errors)) {
                        setDeleting(false);
                        notifyActionFailed(t('recordings.deleteError'));

                        return;
                      }
                      void navigate({ to: '/recordings', search: listSearch ?? {} });
                    },
                    onError: () => {
                      setDeleting(false);
                      notifyActionFailed(t('recordings.deleteError'));
                    },
                  });
                }}
              >
                {t('recordings.delete')}
              </Button>
            </Group>
          </Stack>
        </Modal>
      )}
    </Grid>
  );
}

// RecordingStreamQualityButton は、録画中の録画のビットレートを、読んだ時点の録った長さで出す (#2626)。
// パケットの数は、閉じたセグメントの分を読んだ時点のものなので、長さだけを今の時刻で伸ばすと、ビットレートが下がり続ける。
// 長さは描いたときに 1 度だけ求め、読み直してパケットの数が変わったら、呼び出し側が key を変えて求め直す。
function RecordingStreamQualityButton({
  streams,
  recordedFrom,
  gaps,
}: {
  streams: ComponentProps<typeof StreamQualityButton>['streams'];
  recordedFrom: string;
  gaps: Parameters<typeof recordingPosition>[1];
}) {
  const [readAt] = useState(Date.now);

  return (
    <StreamQualityButton
      streams={streams}
      seconds={recordingPosition(recordedFrom, gaps, readAt)}
    />
  );
}

// liveStatsPollInterval は、録画中に詳細を読み直す間隔 (ミリ秒)。mikan が直近のビットレートを書き直す間隔に合わせる。
const liveStatsPollInterval = 10_000;

// recordingRemainingLabel は、録画中の録画が終わる予定までの時間 (ミリ秒) を、画面に出す文にする。分は切り上げる。
function recordingRemainingLabel(t: TFunction, ms: number): string {
  if (ms < 60_000) {
    return t('recordings.recordingEndsSoon');
  }

  return t('recordings.recordingRemaining', { minutes: Math.ceil(ms / 60_000) });
}

// gapsDurationLabel は、途切れた区間の長さの合計を、画面に出す文にする。1 分未満は秒で、それより長ければ分を切り上げて書く。
function gapsDurationLabel(t: TFunction, gaps: readonly { from: string; to: string }[]): string {
  const seconds = Math.round(
    gaps.reduce((sum, gap) => sum + Math.max(Date.parse(gap.to) - Date.parse(gap.from), 0), 0) /
      1000,
  );
  if (seconds < 60) {
    return t('recordings.gapsSeconds', { seconds });
  }

  return t('recordings.gapsMinutes', { minutes: Math.ceil(seconds / 60) });
}

// QualityCount は、録画の品質の数の 1 つ。0 より大きければ、PID ごとの内訳と同じ色で強調する。
function QualityCount({ positive, children }: { positive?: boolean; children?: ReactNode }) {
  return (
    <Text
      component="span"
      inherit
      fw={positive ? 700 : undefined}
      c={positive ? 'amber' : undefined}
    >
      {children}
    </Text>
  );
}

// CardHeading は、カードの見出し。何のカードか目で追えるよう、アイコンを添える。
function CardHeading({ icon: Icon, children }: { icon: LucideIcon; children: ReactNode }) {
  return (
    <Group gap={6} component="span" wrap="nowrap">
      <Icon size={16} aria-hidden />
      <Text component="span" size="sm" fw={700}>
        {children}
      </Text>
    </Group>
  );
}

type SaveButtonsProps = {
  // downloadHref は、録画を 1 つのファイルとして保存させる URL。ダウンロードを出さないときは null。
  downloadHref: string | null;
  saveSource: SaveSource | null;
  videoFormat: string;
};

// SaveButtons は、「再生」の右に置く「オフライン保存」(#480) と、その ▾ のメニューの「ダウンロード」。
// 保存した録画では「ダウンロード」をボタンにし、「端末から削除」をメニューに置く。
// 保存しても見られない端末や録画では、「ダウンロード」をボタンで出す。
// どちらもできなければ、何も出さない。
// スマートフォンの幅 (576px 未満) では「再生」と三点のメニューと 1 行に収めるため、ボタンを絵だけにする。
function SaveButtons({ downloadHref, saveSource, videoFormat }: SaveButtonsProps) {
  const { t } = useTranslation();
  const offline = useSaveOffline(saveSource, videoFormat);
  const narrow = useMatches({ base: true, xs: false });
  const downloadButton = (
    <Button
      variant="default"
      flex={narrow ? undefined : 1}
      px={narrow ? 'xs' : undefined}
      leftSection={narrow ? undefined : <Download size={16} aria-hidden />}
      component="a"
      href={downloadHref ?? undefined}
      download
      aria-label={narrow ? t('recordings.download') : undefined}
    >
      {narrow ? <Download size={16} aria-hidden /> : t('recordings.download')}
    </Button>
  );
  if (!offline.supported) {
    return downloadHref === null ? null : downloadButton;
  }
  // removeSaved は、保存した録画を端末から消す項目。めったに使わないので、メニューに入れる。
  const removeSaved = offline.stored && (
    <Menu.Item color="red" leftSection={<Trash2 size={16} aria-hidden />} onClick={offline.remove}>
      {t('offline.remove')}
    </Menu.Item>
  );
  if (offline.stored && downloadHref === null) {
    return (
      <>
        <MoreMenu name={t('recordings.savedOffline')}>{removeSaved}</MoreMenu>
        {offline.removeModal}
      </>
    );
  }

  return (
    <>
      {offline.removeModal}
      <Button.Group flex={narrow ? undefined : 1}>
        {offline.stored ? (
          downloadButton
        ) : (
          <Button
            variant="default"
            flex={narrow ? undefined : 1}
            px={narrow ? 'xs' : undefined}
            leftSection={narrow ? undefined : <HardDriveDownload size={16} aria-hidden />}
            disabled={offline.disabled}
            onClick={offline.save}
            aria-label={narrow ? t('offline.save') : undefined}
          >
            {narrow ? <HardDriveDownload size={16} aria-hidden /> : t('offline.save')}
          </Button>
        )}
        {downloadHref !== null && (
          <Menu position="bottom-end" withinPortal>
            <Menu.Target>
              <Button variant="default" px="xs" aria-label={t('recordings.saveOptions')}>
                <ChevronDown size={16} aria-hidden />
              </Button>
            </Menu.Target>
            <Menu.Dropdown>
              {offline.stored ? (
                removeSaved
              ) : (
                <Menu.Item
                  leftSection={<Download size={16} aria-hidden />}
                  component="a"
                  href={downloadHref}
                  download
                >
                  {t('recordings.download')}
                </Menu.Item>
              )}
            </Menu.Dropdown>
          </Menu>
        )}
      </Button.Group>
    </>
  );
}
