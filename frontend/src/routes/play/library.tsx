import { Menu, Text } from '@mantine/core';
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router';
import { HardDriveDownload, Play, Trash2 } from 'lucide-react';
import { Suspense, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useMutation, useRelayEnvironment } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';

import {
  ErrorBoundary,
  PageLoader,
  ProgramTitle,
  formatBytes,
  PageBreadcrumbs,
  clearActionNotice,
  notifyActionFailed,
} from '../../futon';
import { graphQLErrorDetails } from '../../relay/environment';
import { broadcastTime, formatDuration } from '../../yunomi/position';
import { toVideoFormat } from '../../yunomi/route';
import { loadCmAutoSkip } from '../../yunomi/cmAutoSkip';
import { cmMergeGap, mergeCmSections } from '../../yunomi/cmSkip';
import { useSaveOffline } from '../../offline/SaveOffline';
import type { SaveSource } from '../../offline/store';
import {
  autoCaptionsActive,
  CaptionModelsLink,
  type AutoCaptionsControl,
} from '../../recordings/AutoCaptions';
import type { libraryPlayGenerateCaptionsMutation } from './__generated__/libraryPlayGenerateCaptionsMutation.graphql';
import { browserStorage } from '../../yunomi/volume';
import { useStartSeek } from '../../yunomi/useStartSeek';
import { usePlaybackReporter } from '../../animeRecords/usePlaybackReporter';
import type { PlayerMedia } from '../../yunomi/playerMedia';
import { playableStart } from '../../yunomi/reconnect';
import { parseStartSeconds } from '../../yunomi/shareUrl';
import { useLibraryPositionSaver } from '../../yunomi/useWatchPositionSaver';
import { PlayerFallback } from '../../yunomi/PlayerFallback';
import { useHostedWatch, useWatchMini } from '../../yunomi/WatchHost';
import { WatchPage } from '../../yunomi/WatchLayout';
import {
  clampSeek,
  fileDuration,
  libraryOpening,
  parentPath,
  seekLimit,
} from '../../library/library';
import type { libraryPlayFileQuery } from './__generated__/libraryPlayFileQuery.graphql';
import { VodPlayer } from '../../yunomi/VodPlayer';
import { LoadErrorAlert } from '../../relay/LoadErrorAlert';

// noGaps は、ライブラリのファイルの途切れた区間。ファイル 1 本を流すので、録画のセグメントの間のような区間はない。
const noGaps: readonly { from: string; to: string }[] = [];

// PlaySearch は、再生の画面の URL のクエリ。library と path は再生するファイル、t は再生を始める位置 (ファイルの始まりからの秒)。
type PlaySearch = { library: string; path: string; t?: number };

export const Route = createFileRoute('/play/library')({
  // 右のカラムを置くので、本文の幅の上限を外し、WatchLayout で映像が画面の高さに収まる幅までにする。
  staticData: { fluid: true },
  validateSearch: (search: Record<string, unknown>): PlaySearch => {
    const t = parseStartSeconds(search.t);

    return {
      library: typeof search.library === 'string' ? search.library : '',
      path: typeof search.path === 'string' ? search.path : '',
      ...(t === undefined ? {} : { t }),
    };
  },
  component: PlayPage,
});

// PlayPage は、ライブラリのファイル (録画として登録していない TS) を再生する画面 (設計書 5.8、#1734)。
// 録画と同じく、ブラウザの中で変換するか、kyusu の仮想 HLS で再生する。画面は、アプリのルート要素に描く (#1602)。
function PlayPage() {
  const { library, path, t: start } = Route.useSearch();

  return useHostedWatch(<PlayWatch library={library} path={path} start={start} />);
}

function PlayWatch({
  library,
  path,
  start,
}: {
  library: string;
  path: string;
  start: number | undefined;
}) {
  const { t } = useTranslation();
  // 小さなプレイヤー (#1602) では、戻るリンクを出さず、映像だけにする。
  const mini = useWatchMini();
  const parent = parentPath(path);

  return (
    <WatchPage
      header={
        mini ? undefined : (
          <PageBreadcrumbs
            items={[
              {
                label: t('nav.library'),
                renderRoot: (props) => (
                  <Link
                    {...props}
                    to="/library"
                    search={{ library, ...(parent === '' ? {} : { path: parent }) }}
                  />
                ),
              },
              { label: t('breadcrumbs.play') },
            ]}
          />
        )
      }
    >
      {/* 同じルートのまま別のファイルへ移ったときは、前のファイルのエラーを残さず読み直す (#1453)。 */}
      <ErrorBoundary
        resetKey={`${library}:${path}`}
        fallback={(error, retry) => (
          <PlayerFallback>
            <LoadErrorAlert
              error={error}
              retry={retry}
              reason={
                graphQLErrorDetails(error).code === 'NOT_FOUND'
                  ? t('library.fileNotFound')
                  : graphQLErrorDetails(error).code === 'BAD_USER_INPUT'
                    ? t('library.unsupported')
                    : undefined
              }
              message={
                // ほかの端末の処理が終われば読めるので、再試行を置く。
                graphQLErrorDetails(error).code === 'CONFLICT'
                  ? t('library.busy')
                  : t('viewer.error')
              }
              rememberReturn
            />
          </PlayerFallback>
        )}
      >
        <Suspense fallback={<PageLoader />}>
          <Player key={`${library}:${path}`} library={library} path={path} start={start} />
        </Suspense>
      </ErrorBoundary>
    </WatchPage>
  );
}

// playQuery は、再生するファイル。シークのインデックスを作っている間は、進み具合を知るために読み直す。
const playQuery = graphql`
  query libraryPlayFileQuery($library: String!, $path: String!) {
    libraryFile(library: $library, path: $path) {
      id
      fileId
      name
      size
      modifiedAt
      videoFormat
      watchPositionMs
      streamUrl
      hlsUrl
      library {
        name
        kind
      }
      jikkyoCommentsUrl
      thumbnailUrl
      previewUrl
      cmSections {
        startSeconds
        endSeconds
      }
      autoCaptions {
        startSeconds
        endSeconds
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
      broadcast {
        serviceName
        jikkyoChannelId
        recordedFrom
        recordedUntil
        service {
          id
          name
          logoUrl
        }
        guideAvailable
        program {
          eventId
          name
          description
          extended {
            heading
            text
          }
          startAt
          endAt
        }
      }
      audios {
        componentType
        languages
        samplingRate
      }
      quality {
        drops
        errors
        scrambled
      }
      index {
        complete
        writing
        seekableSeconds
        durationSeconds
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

// refreshMs は、シークのインデックスを作っている間に、ファイルを読み直す間隔。
const refreshMs = 5_000;

// probeRefreshMs は、インデックスを作り始めてから、放送の情報 (実況のチャンネルと時間帯) が分かるまで、ファイルを読み直す間隔。
// 放送の情報は、ファイルの先頭と終わりだけを読んで、インデックスを作り終えるよりずっと早く分かるので、過去ログを早く読み始めるために縮める (#1910)。
const probeRefreshMs = 1_000;

// imagesRefreshMs は、インデックスを作り終えた後、シークバーの画像 (nekonote のジョブで作る) が届くまで、ファイルを読み直す間隔。
const imagesRefreshMs = 30_000;

function Player({
  library,
  path,
  start,
}: {
  library: string;
  path: string;
  start: number | undefined;
}) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const variables = { library, path };
  // 再生を始める位置は、開いたときに一度だけ決める。ほかの端末で進めた位置から始めるよう、必ずサーバーから読む。
  const {
    libraryFile: file,
    transcoding,
    viewer,
  } = useLazyLoadQuery<libraryPlayFileQuery>(playQuery, variables, { fetchPolicy: 'network-only' });
  const autoCaptions = file.autoCaptions.map((caption) => ({
    from: caption.startSeconds,
    to: caption.endSeconds,
    text: caption.text,
  }));
  const [generateCaptions, generatingCaptions] = useMutation<libraryPlayGenerateCaptionsMutation>(
    graphql`
      mutation libraryPlayGenerateCaptionsMutation($id: ID!) {
        generateLibraryCaptions(id: $id) {
          id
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
        }
      }
    `,
  );
  // シークのインデックスを作り終えるまで、読み直して、シークできる所と長さを伸ばす (設計書 5.8)。
  const environment = useRelayEnvironment();
  // 書いている途中のファイルは、インデックスを作らないので、読み直さない (設計書 5.8)。
  const indexing = !file.index.complete && !file.index.writing;
  // インデックスを作り終えた後も、シークバーの画像と CM の区間が届くまで、間を空けて読み直す。
  // CM の区間は、映像と音声を取り出すサービスが TS から分かったファイルだけで見分ける。
  // 頼まれた字幕の自動生成も、待っているか生成している間は読み直す。
  const waitingJobs =
    (file.index.complete &&
      (file.thumbnailUrl == null || (file.broadcast != null && file.cmSections == null))) ||
    autoCaptionsActive(file.autoCaptionsStatus.state);
  const interval = indexing
    ? file.broadcast == null
      ? probeRefreshMs
      : refreshMs
    : waitingJobs
      ? imagesRefreshMs
      : null;
  useEffect(() => {
    if (interval === null) {
      return;
    }
    const timer = setInterval(() => {
      fetchQuery<libraryPlayFileQuery>(
        environment,
        playQuery,
        { library, path },
        {
          fetchPolicy: 'network-only',
        },
      )
        .toPromise()
        .catch(() => {});
    }, interval);

    return () => clearInterval(timer);
  }, [environment, interval, library, path]);
  // duration は、シークバーの長さ (秒)。インデックスを作っている途中は見込みの長さ。limit は、シークできる所。
  const duration = fileDuration(file.index);
  const limit = seekLimit(file.index);
  // cmPositions は、CM とみなした区間 (設計書 5.8)。再生の 0 秒からの秒で受け取る。まだ見分けていなければ空。
  const cmPositions = (file.cmSections ?? []).map((section) => ({
    from: section.startSeconds,
    to: section.endSeconds,
  }));
  // cmSpans は、自動で飛ばすときに使う、続いた区間をまとめた CM の区間 (#1512)。
  const cmSpans = mergeCmSections(cmPositions, cmMergeGap);
  // opening は、再生を始める位置 (秒)。URL で位置を渡されたらそこから、なければ前回の続きから (設計書 7.5)。
  // CM を自動で飛ばす設定で、URL で位置を渡されずに開いた位置が CM の中なら、録画と同じく、最初から CM の終わりを求める (#1512)。
  // Int64 は Relay の型では any になるので、数に直す。
  const [opening] = useState(() =>
    libraryOpening(
      start,
      file.watchPositionMs == null ? null : Number(file.watchPositionMs),
      file.index,
      loadCmAutoSkip(browserStorage()) ? cmSpans : [],
    ),
  );
  const initialPosition = opening.at;
  // broadcast は、TS の中の SDT、EIT[p/f]、TOT から読んだ放送の情報 (設計書 5.8)。再生の 0 秒を、録り始め (recordedFrom) の放送時刻とみなす。
  // ファイルは 1 本なので、途切れた区間は数えない。
  const broadcast = file.broadcast ?? null;
  const recordedFrom = broadcast?.recordedFrom ?? null;
  const clockAt = (seconds: number): number | null =>
    recordedFrom == null ? null : broadcastTime(recordedFrom, noGaps, seconds);
  const serviceName = broadcast?.service?.name ?? (broadcast?.serviceName || file.library.name);
  const program = broadcast?.program ?? null;
  // channelId は、実況のチャンネルの ID。Kotatsu にない局でも、ネットワークとサービス ID で検索する (設計書 7.4)。
  const channelId = broadcast?.jikkyoChannelId ?? null;
  // spanKnown は、インデックスを作り終える前に、放送の情報から過去ログの時間帯が分かるかどうか (#1910)。
  // 終わりの TOT が録り始めより後なら分かる。短いファイルでは後にならないことがあるので、インデックスから長さが分かるまで待つ。
  const recordedUntil = broadcast?.recordedUntil ?? null;
  const spanKnown =
    recordedFrom != null &&
    recordedUntil != null &&
    new Date(recordedUntil).getTime() > new Date(recordedFrom).getTime();
  // guide は、右の枠に出す放送当時の同じ局の番組表 (#2933)。録画と同じく、録った範囲を放送の時間とし、番組が分かればイベント ID で帯を付ける。
  // Kotatsu にない局のファイルや、録った範囲の番組が番組表にも過去の番組にもないファイルでは、空の番組表になるので出さない。
  const guide =
    broadcast?.service != null &&
    broadcast.guideAvailable &&
    recordedFrom != null &&
    recordedUntil != null
      ? {
          serviceId: broadcast.service.id,
          startAt: recordedFrom,
          // 短いファイルでは、終わりの TOT が録り始めより後にならないことがあるので、インデックスから分かる長さの終わりと遅い方にする。
          endAt: new Date(
            Math.max(Date.parse(recordedUntil), Date.parse(recordedFrom) + duration * 1000),
          ).toISOString(),
          eventId: program?.eventId ?? null,
        }
      : null;
  const backToFolder = () =>
    void navigate({
      to: '/library',
      search: { library, ...(parentPath(path) === '' ? {} : { path: parentPath(path) }) },
    });
  // saveSource は、端末に保存するファイル (設計書 7.8)。録画と同じく、配信の TS をそのまま書く。端末での再生は、録り始めと録り終わりの
  // 放送時刻で時計と長さを出すので、TOT から読めたファイルだけを保存できる。書いている途中か、インデックスを作り終えていない
  // ファイルは、長さが決まらないので保存できない。
  const saveSource: SaveSource | null =
    file.index.complete &&
    !file.index.writing &&
    broadcast?.recordedFrom != null &&
    broadcast.recordedUntil != null
      ? {
          // 端末に保存するときの名前。GraphQL の ID はパスを含んで長いので、パスを含まないファイルの ID を使う。
          id: `library-${file.fileId}`,
          name: program?.name ?? file.name,
          serviceName,
          startAt: program?.startAt ?? broadcast.recordedFrom,
          endAt: program?.endAt ?? broadcast.recordedUntil,
          recordedFrom: broadcast.recordedFrom,
          recordedUntil: broadcast.recordedUntil,
          gaps: noGaps,
          streamUrl: file.streamUrl,
          // 実況のチャンネルのない局では、過去ログを読まない (設計書 7.4)。
          jikkyoCommentsUrl: channelId === null ? null : file.jikkyoCommentsUrl,
          // 配信が Content-Length を返す前に空きを見積もれるよう、ファイルの大きさを渡す。
          files: [{ kind: 'SEGMENT', size: file.size }],
        }
      : null;
  const offline = useSaveOffline(saveSource, file.videoFormat);
  // menuItems は、見出しの横の三点のメニューに足す、端末への保存 (#2835)。
  const menuItems = (
    <>
      {offline.supported && !offline.stored && (
        <Menu.Item
          leftSection={<HardDriveDownload size={14} aria-hidden />}
          disabled={offline.disabled}
          onClick={offline.save}
        >
          {t('offline.save')}
        </Menu.Item>
      )}
      {offline.supported && offline.stored && saveSource !== null && (
        <>
          <Menu.Item
            leftSection={<Play size={14} aria-hidden />}
            renderRoot={(props) => (
              <Link
                {...props}
                to="/play/offline/$recordingId"
                params={{ recordingId: saveSource.id }}
              />
            )}
          >
            {t('offline.playSaved')}
          </Menu.Item>
          <Menu.Item
            color="red"
            leftSection={<Trash2 size={14} aria-hidden />}
            onClick={offline.remove}
          >
            {t('offline.remove')}
          </Menu.Item>
        </>
      )}
    </>
  );
  // descriptionHeader は、説明のカードの先頭に出す、インデックスの様子、ファイルの場所と大きさ、端末に保存した大きさ。
  const descriptionHeader = (
    <>
      {indexing && (
        <Text size="sm" role="status">
          {t('library.indexingStatus', { seconds: formatDuration(limit) })}
        </Text>
      )}
      {file.index.writing && (
        <Text size="sm" role="status">
          {t('library.writing')}
        </Text>
      )}
      <Text size="sm" c="dimmed" style={{ overflowWrap: 'anywhere' }}>
        {/* Google Drive では、ファイルの名前だけを出す (#1902)。 */}
        {file.library.kind === 'GOOGLE_DRIVE' ? file.name : path} · {formatBytes(Number(file.size))}
      </Text>
      {offline.supported && offline.storedSize !== null && (
        <Text size="sm" c="dimmed">
          {t('offline.savedSize', { size: formatBytes(offline.storedSize) })}
        </Text>
      )}
    </>
  );
  // autoCaptionsControl は、字幕の自動生成の状態と、生成を頼む操作 (設計書 5.8)。
  // 音声を取り出すサービスが分からないファイルには作れないので、出さない。視聴者ロールのユーザーには、生成を頼ませない。
  const autoCaptionsControl: AutoCaptionsControl | null =
    broadcast === null
      ? null
      : {
          status: file.autoCaptionsStatus,
          settingsLink: viewer.role === 'ADMIN' && <CaptionModelsLink />,
          onGenerate:
            viewer.role === 'VIEWER'
              ? null
              : () => {
                  clearActionNotice();
                  generateCaptions({
                    variables: { id: file.id },
                    onCompleted: (_response, errors) => {
                      if ((errors ?? []).length > 0) {
                        notifyActionFailed(t('recordings.actionError'));
                      }
                    },
                    onError: () => notifyActionFailed(t('recordings.actionError')),
                  });
                },
          requesting: generatingCaptions,
        };

  return (
    <>
      {offline.removeModal}
      <VodPlayer
        source={{
          kind: 'RECORDING',
          target: file.id,
          program: { id: file.id, name: program?.name ?? file.name },
          title: program === null ? file.name : <ProgramTitle name={program.name} />,
          serviceName,
          serviceLogoUrl: broadcast?.service?.logoUrl ?? null,
          guide,
          time:
            program?.startAt != null && program.endAt != null
              ? { startAt: program.startAt, endAt: program.endAt }
              : null,
          description:
            program === null ? null : { text: program.description, extended: program.extended },
          descriptionHeader,
          autoCaptionsControl,
          menuItems,
          // 録画と同じく、代表画像を OS のメディアの表示に出す。作り終えるまでは null で、読み直したら替わる。
          artwork: file.thumbnailUrl ?? null,
          previewUrl: file.previewUrl ?? null,
          // 録画と同じく、ブラウザの中で変換するか、kyusu の仮想 HLS で再生する (設計書 7.1)。
          transcoding,
          videoFormat: toVideoFormat(file.videoFormat),
          // 終わりが伸びないので、デコードが追いつかずにほかの画面で下げた段階の上限は引き継がない (#1513)。録画を終えた録画と同じ。
          inheritCap: false,
          streamUrl: file.streamUrl,
          // kyusu は、インデックスの I フレームが 1 つもない間は、プレイリストを作れずに 503 を返す。インデックスができ始めるまで読まない。
          hlsUrl: indexing && file.index.durationSeconds == null ? null : file.hlsUrl,
          audios: file.audios.length === 0 ? null : file.audios,
          duration,
          seekLimit: limit,
          opening,
          initialSeek: start === undefined ? null : initialPosition,
          initial: initialPosition,
          // シークできる所 (インデックスのできた所) より先へは移らない。インデックスを作っている途中は、長さが見込みなので、
          // 途中で切れたかを見分けない。
          clampSeek: (seconds) => clampSeek(seconds, file.index),
          // 録画と同じく、終わりの直前からは読まない。CM の区間が終わりまで続くと、CM を飛ばした先が終わりになる (#1576)。
          restartFrom: (seconds) =>
            file.index.complete ? playableStart(seconds, duration) : seconds,
          endKnown: !indexing,
          growing: false,
          clockAt,
          // bands は、インデックスをまだ作っている所。シークできないので帯で示す。
          bands:
            indexing && duration > limit
              ? [{ from: limit, to: duration, label: t('library.indexing') }]
              : [],
          // cmSections は、CM とみなした区間 (設計書 5.8)。まだ見分けていなければ空。
          cmSections: cmPositions,
          jikkyo:
            channelId === null
              ? null
              : {
                  // 過去ログは、時間帯が分かったら、インデックスを作り終える前でも読む。作っている途中は、終わりがインデックスの長さまで
                  // 伸びうるので、作り終えたら再取得して、足りなかったコメントを足す (設計書 5.8)。
                  url: file.index.complete || spanKnown ? file.jikkyoCommentsUrl : null,
                  live: null,
                  others: null,
                  nicolog: null,
                  growing: !file.index.complete,
                  recordedFrom,
                  gaps: noGaps,
                },
          autoCaptions,
          // ライブラリのファイルは、ほかの端末から操作させない。
          remote: false,
          // データ放送は、HD の映像なら、映像と同じ位置から読んで出す (#2270)。
          dataBroadcast: true,
          topBitrate: null,
          streamInfo: {
            average: null,
            transport:
              file.quality == null
                ? null
                : {
                    dropped: Number(file.quality.drops),
                    errors: Number(file.quality.errors),
                    scrambled: Number(file.quality.scrambled),
                  },
          },
          recordingId: null,
          // キャプチャに撮ったファイルを添え、一覧から撮った場面を開けるようにする (#2931)。
          libraryFile: file.id,
          // スリープタイマーと「再生を停止」のキーは、プレイヤーを閉じて、ファイルのあったフォルダへ戻る (#1426)。
          stop: backToFolder,
        }}
      >
        {/* 再生位置を、録画と同じく、ユーザーごとに保存する。 */}
        {(api) => (
          <>
            <LibraryPlaybackTracker
              fileId={file.id}
              media={api.media}
              currentPosition={api.currentPosition}
              playing={!api.paused}
              clockAt={clockAt}
            />
            {/* 小さなプレイヤーのまま同じファイルの別の場面を開いたら、その場面へ移る (#2931、録画と同じ。#2393)。 */}
            <StartSeek
              start={start}
              seek={(seconds) =>
                api.seek(file.index.complete ? playableStart(seconds, duration) : seconds)
              }
            />
          </>
        )}
      </VodPlayer>
    </>
  );
}

// LibraryPlaybackTracker は、ライブラリのファイルの再生位置を、ユーザーごとに保存し、実際に再生した区間を送って、
// 見たアニメとドラマを記録させる (#2930)。録り始めの放送時刻が分からないファイルは、区間を放送の時刻にできないので送らない。
function LibraryPlaybackTracker({
  fileId,
  media,
  currentPosition,
  playing,
  clockAt,
}: {
  fileId: string;
  media: PlayerMedia | null;
  currentPosition: () => number;
  playing: boolean;
  clockAt: (seconds: number) => number | null;
}) {
  useLibraryPositionSaver(fileId, currentPosition, playing);
  usePlaybackReporter({ libraryFileId: fileId }, media, () => clockAt(currentPosition()));

  return null;
}

// StartSeek は、開いたままのプレイヤーに URL で別の位置 start (秒) を渡されたら、その位置へシークする (#2931)。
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
