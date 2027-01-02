import { Alert, Anchor } from '@mantine/core';
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router';
import { useListState } from '../../../recordings/listSearch';
import { Suspense, useEffect, useEffectEvent, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useMutation, useRelayEnvironment } from 'react-relay';
import { useLazyLoadQuery } from '../../../relay/useLazyLoadQuery';

import {
  ErrorBoundary,
  PageLoader,
  ProgramTitle,
  useNow,
  PageBreadcrumbs,
  clearActionNotice,
  notifyActionFailed,
} from '../../../futon';
import { graphQLErrorDetails } from '../../../relay/environment';
import {
  autoCaptionsActive,
  CaptionModelsLink,
  type AutoCaptionsControl,
} from '../../../recordings/AutoCaptions';
import { NextRecordedEpisode } from '../../../recordings/NextRecordedEpisode';
import { RuleRecordingList } from '../../../recordings/RuleRecordingList';
import { broadcastTime, recordingPosition, formatDuration } from '../../../yunomi/position';
import { toVideoFormat } from '../../../yunomi/route';
import { useWatchPositionSaver } from '../../../yunomi/useWatchPositionSaver';
import { useStartSeek } from '../../../yunomi/useStartSeek';
import { usePlaybackReporter } from '../../../animeRecords/usePlaybackReporter';
import { averageBitrate } from '../../../yunomi/streamMeter';
import { kindBitrates } from '../../../recordings/streamQuality';
import { loadCmAutoSkip } from '../../../yunomi/cmAutoSkip';
import { cmMergeGap, cmSectionAt, mergeCmSections } from '../../../yunomi/cmSkip';
import { browserStorage } from '../../../yunomi/volume';
import type { SleepSelection } from '../../../yunomi/sleepTimer';
import { playableStart } from '../../../yunomi/reconnect';
import { resumePosition } from '../../../yunomi/resume';
import { parseStartSeconds } from '../../../yunomi/shareUrl';
import type { RecordingIdPlayGenerateCaptionsMutation } from './__generated__/RecordingIdPlayGenerateCaptionsMutation.graphql';
import type { RecordingIdPlayQuery } from './__generated__/RecordingIdPlayQuery.graphql';
import { PlayerFallback } from '../../../yunomi/PlayerFallback';
import { useHostedWatch, useWatchMini } from '../../../yunomi/WatchHost';
import { WatchPage } from '../../../yunomi/WatchLayout';
import { readableParams } from '../../../futon/readableId';
import { VodPlayer } from '../../../yunomi/VodPlayer';
import { autoCaptionPositions } from '../../../yunomi/AutoCaptionOverlay';
import type { PlayerMedia } from '../../../yunomi/playerMedia';
import { LoadErrorAlert } from '../../../relay/LoadErrorAlert';

// PlaySearch は、再生の画面の URL のクエリ。t は、再生を始める位置 (録画の始まりからの秒)。キャプチャの履歴から撮った場面を開くのと、今の位置の URL の共有に使う (#457)。
type PlaySearch = { t?: number };

export const Route = createFileRoute('/play/recording/$recordingId')({
  // URL には素の ID を出し、画面には GraphQL の ID を渡す (#1346)。
  params: readableParams('recordingId', 'Recording'),
  // 右のカラムを置くので、本文の幅の上限を外し、WatchLayout で映像が画面の高さに収まる幅までにする。
  staticData: { fluid: true },
  validateSearch: (search: Record<string, unknown>): PlaySearch => {
    const t = parseStartSeconds(search.t);

    return t === undefined ? {} : { t };
  },
  component: PlayPage,
});

// PlayPage は、録画を再生する画面。ブラウザの中で変換するか、kyusu の HLS で再生する (設計書 7.1)。
// 画面は、アプリのルートで描く (#1602)。
function PlayPage() {
  const { recordingId } = Route.useParams();
  const { t: start } = Route.useSearch();

  return useHostedWatch(<PlayWatch recordingId={recordingId} start={start} />);
}

// PlayWatch は、録画 recordingId を、位置 start (秒) から再生する画面の内容。
function PlayWatch({ recordingId, start }: { recordingId: string; start: number | undefined }) {
  const { t } = useTranslation();
  // 小さなプレイヤー (#1602) では、戻るリンクを出さず、映像だけにする。
  const mini = useWatchMini();
  // 詳細に戻ったときに、開いた一覧に戻れるよう、一覧のクエリを引き継ぐ (#2146)。
  const listState = useListState();
  // carriedSleep は、次のエピソードへ移るときに、移った先でも続けるスリープタイマーの選択 (#3273)。プレイヤーは録画ごとに作り直すので、
  // ここで持つ。
  const [carriedSleep, setCarriedSleep] = useState<CarriedSleep | null>(null);

  return (
    <WatchPage
      header={
        mini ? undefined : (
          <PageBreadcrumbs
            items={[
              {
                label: t('nav.recordings'),
                renderRoot: (props) => (
                  <Link {...props} to="/recordings" search={listState?.recordingsSearch ?? {}} />
                ),
              },
              {
                label: t('recordings.detail'),
                renderRoot: (props) => (
                  <Link
                    {...props}
                    to="/recordings/$recordingId"
                    params={{ recordingId }}
                    state={listState}
                  />
                ),
              },
              { label: t('breadcrumbs.play') },
            ]}
          />
        )
      }
    >
      {/* 同じルートのまま別の録画へ移ったときは、前の録画のエラーを残さず読み直す (#1453)。 */}
      <ErrorBoundary
        resetKey={recordingId}
        fallback={(error, retry) => (
          <PlayerFallback>
            <LoadErrorAlert
              error={error}
              retry={retry}
              reason={
                graphQLErrorDetails(error).code === 'NOT_FOUND'
                  ? t('recordings.notFound')
                  : undefined
              }
              rememberReturn
            />
          </PlayerFallback>
        )}
      >
        <Suspense fallback={<PageLoader />}>
          <Player
            key={recordingId}
            recordingId={recordingId}
            start={start}
            carriedSleep={carriedSleep}
            onCarrySleep={setCarriedSleep}
          />
        </Suspense>
      </ErrorBoundary>
    </WatchPage>
  );
}

// CarriedSleep は、録画 recordingId へ移るときに引き継ぐ、スリープタイマーの選択。
type CarriedSleep = SleepSelection & { readonly recordingId: string };

// playQuery は、再生する録画。録画中は、録画を終えた時刻 (recordedUntil) を知るために読み直す。
const playQuery = graphql`
  query RecordingIdPlayQuery($id: ID!) {
    node(id: $id) {
      __typename
      ... on Recording {
        name
        description
        extended {
          heading
          text
        }
        startAt
        endAt
        eventId
        streamUrl
        videoFormat
        recordedFrom
        recordedUntil
        nextRecordedEpisode {
          id
        }
        gaps {
          from
          to
          removedSeconds
        }
        cmSections {
          from
          to
        }
        autoCaptions {
          from
          to
          text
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
        jikkyoCommentsUrl
        jikkyoOtherCommentsUrl
        jikkyoNicologCommentsUrl
        rule {
          id
          name
        }
        watchPositionMs
        thumbnailUrl
        previewUrl
        audios {
          componentType
          languages
          samplingRate
        }
        files {
          kind
          size
        }
        drops
        errors
        scrambled
        streamQuality {
          kind
          packets
        }
        service {
          id
          name
          logoUrl
          jikkyoChannelId
          jikkyo {
            id
            name
          }
        }
      }
    }
    viewer {
      role
    }
    transcoding {
      available
      presets {
        name
        codec
        passthrough
        videoBitrate
      }
    }
  }
`;

// recordingRefreshMs は、録画中の録画を追っかけ再生している間に、録画を読み直す間隔 (#671)。
// 録画を終えた時刻が分かるまでは、録画の長さを今の時刻まで伸ばして扱うので、終えたら読み直して止める。
const recordingRefreshMs = 30_000;

function Player({
  recordingId,
  start,
  carriedSleep,
  onCarrySleep,
}: {
  recordingId: string;
  start: number | undefined;
  carriedSleep: CarriedSleep | null;
  // onCarrySleep は、carriedSleep を替える。
  onCarrySleep: (sleep: CarriedSleep | null) => void;
}) {
  const { t } = useTranslation();
  // initialSleep は、前のエピソードから引き継いだ選択。1 回だけ使い、履歴で戻ったときなど、この後に開く画面では使わない。
  const [initialSleep] = useState(() =>
    carriedSleep?.recordingId === recordingId ? carriedSleep : undefined,
  );
  useEffect(() => onCarrySleep(null), [onCarrySleep]);
  const [sleep, setSleep] = useState<SleepSelection | null>(null);
  const carrySleepTo = (nextId: string) => {
    if (sleep !== null) {
      onCarrySleep({ ...sleep, recordingId: nextId });
    }
  };
  // 再生を始める位置は、開いたときに一度だけ決める。ほかの端末で進めた位置から始めるよう、必ずサーバーから読む。
  const data = useLazyLoadQuery<RecordingIdPlayQuery>(
    playQuery,
    { id: recordingId },
    { fetchPolicy: 'network-only' },
  );
  const navigate = useNavigate();
  const listState = useListState();
  const recording = data.node?.__typename === 'Recording' ? data.node : null;
  // 録画中なら、録画を終えるまで読み直し、終えた時刻を受け取ったら、録画の長さを伸ばすのをやめる (#671)。
  const environment = useRelayEnvironment();
  const stillRecording = recording !== null && recording.recordedUntil == null;
  // 字幕の自動生成を待っているか生成している間も読み直し、進み具合と、でき上がった字幕を受け取る (#2835)。
  const generatingCaptions =
    recording !== null && autoCaptionsActive(recording.autoCaptionsStatus.state);
  const refresh = useEffectEvent(() => {
    fetchQuery<RecordingIdPlayQuery>(
      environment,
      playQuery,
      { id: recordingId },
      { fetchPolicy: 'network-only' },
    )
      .toPromise()
      .catch(() => {});
  });
  useEffect(() => {
    if (!stillRecording && !generatingCaptions) {
      return;
    }
    const timer = setInterval(() => refresh(), recordingRefreshMs);

    return () => clearInterval(timer);
  }, [stillRecording, generatingCaptions]);
  // requested は、字幕の自動生成を頼んだ回数。頼んだら、次の読み直しを待たずに、待っていることを出す。
  const [requested, setRequested] = useState(0);
  useEffect(() => {
    if (requested > 0) {
      refresh();
    }
  }, [requested]);
  const [generateCaptions, requestingCaptions] =
    useMutation<RecordingIdPlayGenerateCaptionsMutation>(graphql`
      mutation RecordingIdPlayGenerateCaptionsMutation($id: ID!) {
        generateRecordingCaptions(id: $id)
      }
    `);
  // now は、今の時刻。録画中の録画の長さを、再生している間も 1 秒ごとに伸ばす。
  const now = useNow(1000);
  // duration は、録画の長さ (秒)。ファイルには途切れた区間の分の映像がないので、その分を差し引く。
  const duration =
    recording === null
      ? 0
      : recordingPosition(
          recording.recordedFrom,
          recording.gaps,
          recording.recordedUntil == null ? now : Date.parse(recording.recordedUntil),
        );
  // cmPositions は、CM とみなした区間 (#479) を、途切れた分を詰めた再生の位置にしたもの。録画の時間軸の日時で受け取る。
  const cmPositions =
    recording === null
      ? []
      : recording.cmSections.map((section) => ({
          from: recordingPosition(recording.recordedFrom, recording.gaps, Date.parse(section.from)),
          to: recordingPosition(recording.recordedFrom, recording.gaps, Date.parse(section.to)),
        }));
  // resumeAt は、再生を始める位置 (秒)。URL で位置を渡されたらそこから、なければ前回の続きから、続きもなければ 0 (設計書 7.5)。
  // Int64 は Relay の型では any になるので、数に直す。
  const savedMs = recording?.watchPositionMs == null ? null : Number(recording.watchPositionMs);
  // CM を自動で飛ばす設定で、URL で位置を渡されずに開いた位置が CM の中なら、最初から CM の終わりを求める (#1512)。
  // 開いてから飛ぶと、頭の CM を飛んでから続きへ移ったり、読み直すたびに通知が出たりする。CM の区間も開始位置も、
  // 開いた時点で揃っているので、ここで一度だけ決める。URL で渡された位置は、自分でシークしたときと同じく飛ばさない。
  const [opening] = useState(() => {
    if (start !== undefined) {
      return { at: Math.min(start, duration), skipped: false, resumed: false };
    }
    const at = resumePosition(savedMs, duration);
    const span = loadCmAutoSkip(browserStorage())
      ? cmSectionAt(mergeCmSections(cmPositions, cmMergeGap), at)
      : null;

    return span === null
      ? { at, skipped: false, resumed: at > 0 }
      : { at: Math.min(span.to, duration), skipped: true, resumed: at > 0 };
  });
  // 終わりの直前から読むと、映像のフレームが届かずに失敗するので、映像が入るだけ手前から始める (#1576)。
  const resumeAt = playableStart(opening.at, duration);

  if (recording === null) {
    return (
      <PlayerFallback>
        <Alert color="amber">{t('recordings.notFound')}</Alert>
      </PlayerFallback>
    );
  }
  // 再生するのは TS のセグメントなので、MP4 などのその他のファイルしかない録画では、それを再生できる録画の画面へ案内する (#3301)。
  if (
    !stillRecording &&
    recording.files.length > 0 &&
    recording.files.every((file) => file.kind === 'OTHER')
  ) {
    return (
      <Alert color="amber">
        {t('recordings.otherFilesOnly')}{' '}
        <Anchor
          inherit
          renderRoot={(props) => (
            <Link {...props} to="/recordings/$recordingId" params={{ recordingId }} />
          )}
        >
          {t('recordings.openDetail')}
        </Anchor>
      </Alert>
    );
  }
  const { recordedFrom, gaps } = recording;
  // gapMarks は、録画が途切れた位置のマーク (#479)。途切れた区間はシークバーの長さに含めないので (#754)、長さのないマークにし、
  // カーソルを乗せたら、途切れていた長さを出す。
  const gapMarks = gaps.map((gap) => {
    const at = recordingPosition(recordedFrom, gaps, Date.parse(gap.from));
    const length = Math.max((Date.parse(gap.to) - Date.parse(gap.from)) / 1000, 0);

    return { from: at, to: at, label: t('player.gapMark', { duration: formatDuration(length) }) };
  });
  // autoCaptionsControl は、字幕の自動生成の状態と、生成を頼む操作。録画の詳細と同じく、音声を取り出せるのは TS のセグメントだけで、
  // 録画中は頼めない。視聴者ロールのユーザーには、生成を頼ませない。
  const autoCaptionsControl: AutoCaptionsControl | null =
    stillRecording || !recording.files.some((file) => file.kind === 'SEGMENT')
      ? null
      : {
          status: recording.autoCaptionsStatus,
          settingsLink: data.viewer.role === 'ADMIN' && <CaptionModelsLink />,
          onGenerate:
            data.viewer.role === 'VIEWER'
              ? null
              : () => {
                  clearActionNotice();
                  generateCaptions({
                    variables: { id: recordingId },
                    onCompleted: (_response, errors) => {
                      if ((errors ?? []).length > 0) {
                        notifyActionFailed(t('recordings.actionError'));
                      } else {
                        setRequested((count) => count + 1);
                      }
                    },
                    onError: () => notifyActionFailed(t('recordings.actionError')),
                  });
                },
          requesting: requestingCaptions,
        };
  // channelId は、実況のチャンネルの ID。実況を切っているユーザーにもボタンを出すため、外部へ問い合わせずに返る値を使う (設計書 7.4)。
  const channelId = recording.service.jikkyoChannelId ?? null;
  const nextEpisodeId = recording.nextRecordedEpisode?.id;

  return (
    <VodPlayer
      source={{
        kind: 'RECORDING',
        target: recordingId,
        program: { id: recordingId, name: recording.name },
        title: <ProgramTitle name={recording.name} />,
        serviceName: recording.service.name,
        serviceLogoUrl: recording.service.logoUrl ?? null,
        // 右の枠に、放送当時の同じ局の番組表を出す。
        guide: {
          serviceId: recording.service.id,
          startAt: recording.startAt,
          endAt: recording.endAt,
          eventId: recording.eventId ?? null,
        },
        time: recording,
        description: { text: recording.description, extended: recording.extended },
        artwork: recording.thumbnailUrl ?? null,
        previewUrl: recording.previewUrl ?? null,
        // BS4K と 8K の録画では、経路の選び方が変わる (#806)。
        transcoding: data.transcoding,
        videoFormat: toVideoFormat(recording.videoFormat),
        // デコードが追いつかずにほかの画面で下げた段階の上限は、段階を下げる追っかけ再生でだけ引き継ぐ (#1513)。
        inheritCap: stillRecording,
        streamUrl: recording.streamUrl,
        // kyusu の HLS は、録画の全体を 1 つのプレイリストで表すので、video の時刻がそのまま録画の中の位置になる。
        hlsUrl: recording.streamUrl,
        // kyusu の経路では、録画を始めたときの番組の音声の構成から選ぶ。
        audios: recording.audios,
        duration,
        seekLimit: duration,
        opening,
        initialSeek: start === undefined ? null : resumeAt,
        initial: resumeAt,
        // 終わりの直前から読むと、映像のフレームが届かずに失敗するので、映像が入るだけ手前から読む (#1576)。
        // CM の区間が終わりまで続く録画で、CM を飛ばすと、ここに来る。
        restartFrom: (seconds) => playableStart(seconds, duration),
        growing: stillRecording,
        clockAt: (seconds) => broadcastTime(recordedFrom, gaps, seconds),
        bands: gapMarks,
        cmSections: cmPositions,
        jikkyo:
          channelId === null
            ? null
            : {
                url: recording.jikkyoCommentsUrl,
                // 録画中の録画を追っかけ再生している間は、リアルタイムのコメントも流す (#667)。
                live: stillRecording ? { channelId, recordedFrom, gaps } : null,
                others: recording.jikkyoOtherCommentsUrl,
                // 上映会のコメント (NICOLOG) は、録画自身の過去ログの `OP` で合わせるので、CM の区間があるときだけ読む (#1363)。
                nicolog:
                  cmPositions.length === 0
                    ? null
                    : { url: recording.jikkyoNicologCommentsUrl, cmSections: cmPositions },
                growing: false,
                recordedFrom,
                gaps,
              },
        autoCaptions: autoCaptionPositions(recordedFrom, gaps, recording.autoCaptions),
        autoCaptionsControl,
        // 同じアカウントのほかの端末から、このプレイヤーを操作できるようにする (#459、設計書 7.7)。
        remote: true,
        // データ放送は、HD の映像なら、映像と同じ位置から読んで出す (#2270)。
        dataBroadcast: true,
        // 録画は先に読むので、受け取りの速さで余裕を確認して上げる。オリジナルのビットレートは、録画の平均で比較する。
        topBitrate: averageBitrate(recording, now),
        streamInfo: {
          average: averageBitrate(recording, now),
          recordedKinds: kindBitrates(recording.streamQuality, duration),
          transport: {
            dropped: Number(recording.drops),
            errors: Number(recording.errors),
            scrambled: Number(recording.scrambled),
          },
        },
        recordingId,
        stop: () =>
          void navigate({
            to: '/recordings/$recordingId',
            params: { recordingId },
            state: listState,
          }),
        onNextEpisode:
          nextEpisodeId === undefined
            ? undefined
            : () => {
                carrySleepTo(nextEpisodeId);
                void navigate({
                  to: '/play/recording/$recordingId',
                  params: { recordingId: nextEpisodeId },
                  state: listState,
                });
              },
        initialSleep,
        onSleepChange: setSleep,
        // 読み込めなくても、見終えた映像のままにする。次のエピソードは、見終えた後の案内にすぎないからである。
        endScreen: (
          <ErrorBoundary resetKey={recordingId} fallback={() => null}>
            <Suspense fallback={null}>
              <NextRecordedEpisode recordingId={recordingId} onMove={carrySleepTo} />
            </Suspense>
          </ErrorBoundary>
        ),
        side: recording.rule != null && (
          // 一覧は読み込みを待たず、映像を先に出す。
          <Suspense fallback={null}>
            <RuleRecordingList
              ruleId={recording.rule.id}
              ruleName={recording.rule.name}
              recordingId={recordingId}
            />
          </Suspense>
        ),
      }}
    >
      {(api) => (
        <>
          <RecordingPlaybackTracker
            recordingId={recordingId}
            media={api.media}
            currentPosition={api.currentPosition}
            playing={!api.paused}
            clockAt={(seconds) => broadcastTime(recordedFrom, gaps, seconds)}
          />
          {/* 小さなプレイヤーのまま同じ録画の別の場面を開いたら、その場面へ移る (#2393、設計書 7.5)。 */}
          <StartSeek start={start} seek={(seconds) => api.seek(playableStart(seconds, duration))} />
        </>
      )}
    </VodPlayer>
  );
}

// StartSeek は、開いたままのプレイヤーに URL で別の位置 start (秒) を渡されたら、その位置へシークする (#2393)。
function StartSeek({
  start,
  seek,
}: {
  start: number | undefined;
  seek: (seconds: number) => void;
}) {
  useStartSeek(start, seek);

  return null;
}

// RecordingPlaybackTracker は、録画の再生位置を保存し (設計書 7.5)、実際に再生した区間を送って、見たアニメを記録させる (#927)。
function RecordingPlaybackTracker({
  recordingId,
  media,
  currentPosition,
  playing,
  clockAt,
}: {
  recordingId: string;
  media: PlayerMedia | null;
  currentPosition: () => number;
  playing: boolean;
  clockAt: (seconds: number) => number;
}) {
  useWatchPositionSaver(recordingId, currentPosition, playing);
  usePlaybackReporter({ recordingId }, media, () => clockAt(currentPosition()));

  return null;
}
