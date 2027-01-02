import {
  ActionIcon,
  Alert,
  Anchor,
  Box,
  Button,
  Group,
  Menu,
  Modal,
  ScrollArea,
  Stack,
  Text,
} from '@mantine/core';
import type { PlayerState } from '@mpeg2toh264/player';
import { Link, useNavigate } from '@tanstack/react-router';
import {
  Captions,
  CircleDot,
  EllipsisVertical,
  ExternalLink,
  History,
  MessageSquareText,
  Share2,
  Tv,
} from 'lucide-react';
import { useEffect, useEffectEvent, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';

import { ProgramTitle, splitProgramMarks, toHalfWidth, useWakeAt } from '../futon';
import { CommentList } from '../jikkyo/CommentList';
import { WatchPanel } from './WatchPanel';
import { ProgramDetail } from '../guide/ProgramDetail';
import { LiveServiceGuide } from '../guide/LiveServiceGuide';
import { LiveServiceList } from '../guide/LiveServiceList';
import { watchCommentsHeight, WatchDescription, WatchHeading, WatchLayout } from './WatchLayout';
import { isSurroundAudio, useVirtualSurround } from './useVirtualSurround';
import { useResetAudioDelayOnChannel } from './audioDelay';
import { CaptionHistory } from './CaptionHistory';
import { useDRCSReplacements } from './useDRCSReplacements';
import { appendLiveCaption, normalizeCaption, type CaptionEntry } from './captionHistory';
import { formatClock, type Gap } from './position';
import { SeekBar } from './SeekBar';
import { usePausedTimeshift } from './usePausedTimeshift';
import { liveThresholdSeconds, useLiveTimeshift } from './useLiveTimeshift';
import { JikkyoPanel, JikkyoStatusBar, statusBarHeight } from '../jikkyo/JikkyoPanel';
import { useLiveJikkyo } from '../jikkyo/useLiveJikkyo';
import { HlsPlayer } from './HlsPlayer';
import { DataBroadcastRemote, DataBroadcastRemoteOverlay } from './DataBroadcastRemote';
import {
  CommandButton,
  LiveStatus,
  PlayButton,
  PlayerAlert,
  PlayerControls,
  PlayerNotice,
  SettingsButton,
  VolumeControl,
} from './PlayerControls';
import { PlayerFallback } from './PlayerFallback';
import {
  QualitySelect,
  qualityHintMessage,
  CropSelect,
  AudioDelaySetting,
  NormalizeVolumeToggle,
  SleepTimerSelect,
  VirtualSurroundToggle,
} from './QualitySelect';
import { useDataChanges, useStreamsDrains } from '../changes/DataChanges';
import {
  type BrokenMediaSkip,
  canRetryImmediately,
  reconnectDelay,
  recordingsThatTookTuner,
  skipBrokenMedia,
} from './reconnect';
import { dataBroadcastSource, hlsURL, toVideoFormat, type Transcoding } from './route';
import { useLiveScrambled } from './useLiveScrambled';
import type { PlayerSnapshot } from './playerState';
import { useLiveCatchUp, useLowLatency } from './liveCatchUp';
import { usePlayerAudio } from './usePlayerAudio';
import { usePictureInPictureReturn } from './usePictureInPictureReturn';
import { TsPlayer } from './TsPlayer';
import { DecodePlayer } from './DecodePlayer';
import { usePlaybackRoute } from './usePlaybackRoute';
import { useAdaptiveQuality } from './useAdaptiveQuality';
import { usePlayerSettings } from './usePlayerSettings';
import { isUnauthenticated } from '../relay/environment';
import { ExternalStreamURL } from '../streams/ExternalStreamURL';
import { runCommand, type PlayerCommands } from './commands';
import { copyPageUrl } from './shareUrl';
import { useCapture } from './PlayerTools';
import { TileBarItem, TileMenuItems } from './TileControls';
import { decodeVideoLag } from './decodeReading';
import { StreamInfo, type StreamAudio, useStreamMeter } from './StreamInfo';
import { useServerClockOffset } from './serverClock';
import { useBroadcastClock } from './useBroadcastClock';
import { browserStorage } from './volume';
import { usePlaybackReporter } from '../animeRecords/usePlaybackReporter';
import { useLiveLag } from './useLiveLag';
import { ProgramOverlay } from './ProgramOverlay';
import { useProgramOsd } from './programOsd';
import { isTerrestrial, neighborServices, serviceByNumber } from './channels';
import {
  loadRecentChannels,
  otherRecentChannels,
  recordChannel,
  saveRecentChannels,
} from './recentChannels';
import {
  PlayerBox,
  PlayerFeedback,
  PlayerFrame,
  PlayerToolButtons,
  usePlayerInputs,
  usePlayerPresence,
  usePlayerShell,
} from './playerShell';
import { useChannelNumberKeys } from './useChannelNumberKeys';
import { useDataBroadcastFeature } from './useDataBroadcastFeature';
import { useEventRelay } from './useEventRelay';
import { useRefreshOnMissing } from './useRefreshOnMissing';
import { usePlayerTile } from './playerTile';
import { type RelayedSleep, useProgramEndSleep } from './useProgramEndSleep';
import { useWatchMini } from './WatchHost';
import { EventRelayAlert, EventRelayOverlay } from './EventRelayNotice';

// LivePlayer は、ライブ視聴のプレイヤー (設計書 7.1)。画面は、サービスと番組を読んで、再生元として渡す (#2244)。

// LiveTunerRecording は、視聴が切れたときに、チューナーを使っていた理由とみなす録画中の録画。
export type LiveTunerRecording = { name: string; recordedFrom: string; serviceName: string };

// LiveService は、視聴するサービスと、そのタイムシフトのバッファ (設計書 5.7)。
export type LiveService = {
  readonly __typename: 'Service';
  readonly name: string;
  readonly logoUrl: string | null | undefined;
  readonly streamUrl: string;
  readonly videoFormat: string;
  readonly jikkyoChannelId: string | null | undefined;
  readonly jikkyo: { readonly id: string; readonly name: string } | null | undefined;
  // timeshiftPrograms は、タイムシフトのバッファにある番組。メニューから一覧を開けるかを決める。
  readonly timeshiftPrograms: readonly { readonly startAt: string }[];
  // timeshiftBuffer は、バッファの範囲と配信。ライブ視聴から過去へシークするのに使う。
  readonly timeshiftBuffer:
    | {
        readonly from: string;
        readonly gaps: readonly Gap[];
        readonly streamUrl: string;
        readonly hlsUrl: string;
      }
    | null
    | undefined;
};

// LiveProgram は、放送中と、その次の番組。
export type LiveProgram = {
  readonly id: string;
  readonly name: string;
  readonly description: string;
  readonly extended: readonly { readonly heading: string; readonly text: string }[];
  readonly startAt: string;
  readonly endAt: string;
  readonly endUndecided: boolean;
  readonly audios: readonly StreamAudio[];
};

// LiveData は、ライブ視聴に要る、サービスと番組と設定。
export type LiveData = {
  // node は、視聴するサービス。サービスでなければ、視聴できないことを示す。
  readonly node: LiveService | { readonly __typename: '%other' } | null | undefined;
  readonly guide: readonly { readonly programs: readonly LiveProgram[] }[];
  readonly transcoding: Transcoding;
  readonly systemSettings: {
    // dataBroadcastIpEnabled は、データ放送の文書の双方向の通信を、tenban に中継させるか (#501)。
    readonly dataBroadcastIpEnabled: boolean;
    // externalPlayerUrlsEnabled は、外部プレイヤー用の URL を発行できるか (#1755)。
    readonly externalPlayerUrlsEnabled: boolean;
    // timeshiftWhileWatching は、視聴している間だけタイムシフトで録るか (#1408)。
    readonly timeshiftWhileWatching: boolean;
  };
  // services は、番組表と同じ並びのサービス。前と次の局と、データ放送の選局で移る先と、数字キーで選ぶ局を探す (#493、#440、#2923)。
  readonly services: readonly {
    readonly id: string;
    readonly name: string;
    readonly networkId: number;
    readonly serviceId: number;
    readonly remoteControlKeyId?: number | null;
    readonly channelType: { readonly type: string };
  }[];
};

// LiveSource は、ライブ視聴の再生元。
export type LiveSource = {
  serviceId: string;
  data: LiveData;
  // range は、番組を読んだ時間帯。
  range: { now: number; from: string; to: string };
  // onProgramEnd は、番組が終わったときに、次の番組を読み直す。
  onProgramEnd: () => void;
  // fetchRecordings は、録画中の録画を読む。視聴が切れたときに、理由として示す。
  fetchRecordings: () => Promise<LiveTunerRecording[]>;
  // relayedSleep は、イベントリレーで画面を移るときに、移った先でも続けるスリープタイマーの選択。画面を開いたときにだけ読む。
  // 続けるものがなければ null。リレー先へ移らない、並べた画面では省く。
  relayedSleep?: RelayedSleep | null;
  // onRelaySleep は、relayedSleep を替える。
  onRelaySleep?: (sleep: RelayedSleep | null) => void;
};

// Disconnection は、視聴が切れたことと、つなぎ直すまでの秒と、切れた理由とみなす録画。
// stopped は、自動ではつなぎ直さない理由。つなぎ直しても映らないときに入れ、つなぎ直すなら null にする。
// scrambled は、スクランブルされたまま届くと決まったとき (#1517)。signedOut は、ログインが切れていたとき (#3031)。
// tooLarge は、映像の解像度が高すぎて、サーバーで変換できないとき。
type Disconnection = {
  at: number;
  retryIn: number;
  recordings: { name: string; serviceName: string }[];
  stopped: 'scrambled' | 'signedOut' | 'tooLarge' | null;
};

// DisconnectionReason は、視聴が切れた理由と、つなぎ直すまでの秒を示す。ページの通知と、映像に重ねる通知で使う。
function DisconnectionReason({ disconnection }: { disconnection: Disconnection }) {
  const { t } = useTranslation();

  if (disconnection.stopped === 'scrambled') {
    return <Text size="sm">{t('live.scrambled')}</Text>;
  }
  if (disconnection.stopped === 'tooLarge') {
    return <Text size="sm">{t('player.tooLarge')}</Text>;
  }
  if (disconnection.stopped === 'signedOut') {
    // 映像に重ねる通知は黒い地なので、リンクの色を使わず、周りの文字の色と下線で示す。
    return (
      <Anchor component={Link} to="/login" size="sm" c="inherit" underline="always">
        {t('guide.signedOut')}
      </Anchor>
    );
  }

  return (
    <Stack gap={4}>
      {disconnection.recordings.length > 0 ? (
        <Text size="sm">
          {t('live.tunerTaken', {
            recordings: disconnection.recordings
              .map((recording) =>
                toHalfWidth(
                  `${recording.serviceName}「${splitProgramMarks(recording.name).name}」`,
                ),
              )
              .join('、'),
          })}
        </Text>
      ) : (
        <Text size="sm">{t('live.streamEnded')}</Text>
      )}
      <Text size="sm" opacity={0.75}>
        {t('live.retryIn', { seconds: disconnection.retryIn })}
      </Text>
    </Stack>
  );
}

// undecidedRecheckMs は、終了時刻が未定の番組や、番組がないときに、放送中の番組を読み直す間隔。
const undecidedRecheckMs = 60_000;

export function LivePlayer({ source }: { source: LiveSource }) {
  const { serviceId, data, range, onProgramEnd, onRelaySleep } = source;
  const { t } = useTranslation();
  const navigate = useNavigate();
  const neighbors = neighborServices(data.services, serviceId);
  // tile は、並べた画面 (#2925) のプレイヤーなら、その枚の状態。並べた画面では、局を替えても画面を移らず、その枚の局を替える。
  const tile = usePlayerTile();
  const activeTile = tile === null || tile.active;
  // relayedSleep は、イベントリレーで移ってくる前のスリープタイマーの選択。1 回だけ使い、この後に開く画面では使わない。
  const [relayedSleep] = useState(() =>
    source.relayedSleep?.serviceId === serviceId ? source.relayedSleep : null,
  );
  useEffect(() => onRelaySleep?.(null), [onRelaySleep]);
  const tune = (id: string) =>
    tile === null
      ? void navigate({ to: '/play/live/$serviceId', params: { serviceId: id } })
      : tile.tune(id);
  // lastService は、この局の前に見ていた局 (#816)。局を変えると画面ごと作り直すので、開いたときの履歴から決める。
  const [recent] = useState(() => loadRecentChannels(browserStorage()));
  const lastService =
    otherRecentChannels(
      recent,
      serviceId,
      new Set(data.services.map((service) => service.id)),
    )[0] ?? null;
  // 開いた局を、履歴の先頭に置く。並べた画面の枚は、1 つの局を見るときの「前に見ていた局」を変えないよう、履歴に入れない。
  const inTile = tile !== null;
  useEffect(() => {
    if (inTile) {
      return;
    }
    const storage = browserStorage();
    saveRecentChannels(storage, recordChannel(loadRecentChannels(storage), serviceId));
  }, [serviceId, inTile]);
  // shell は、再生元によらないプレイヤーの外側 (#2244)。別のウィンドウに出している間は、このページが隠れても、
  // 実況のコメントなどを描き続ける (設計書 7.5)。
  const shell = usePlayerShell();
  const {
    mediaRef,
    media,
    setMedia,
    pip,
    visible,
    fullscreen,
    overlaid,
    controls,
    videoState,
    videoLoading,
    flash,
    showFlash,
  } = shell;
  // videoFormat は、放送中の番組の映像の種類。BS4K と 8K では、経路の選び方が変わる (#806)。
  const videoFormat =
    data.node?.__typename === 'Service' ? toVideoFormat(data.node.videoFormat) : 'HD';
  // chasing は、タイムシフトのバッファを再生しているか (下の timeshift.behind をコピーしたもの)。経路を決めるのに使うので、
  // timeshift より前に要る。音声だけの画質 (#1513) は、ライブを流している間だけ使う。
  const [chasing, setChasing] = useState(false);
  const playback = usePlaybackRoute(data.transcoding, videoFormat, { audioOnly: !chasing });
  const { route, choices, quality, setQuality } = playback;
  // browserRates は、ブラウザが TS を受け取る経路 (ブラウザの中での変換、詰め替え、デコード) か。
  const browserRates =
    route.kind === 'convert' || route.kind === 'remux' || route.kind === 'decode';
  // BS4K と 8K のデータ放送は、BML でなく HTML5 で作られていて、web-bml では描けないので出さない (設計書 7.4)。
  const dataBroadcastAvailable = videoFormat === 'HD';
  const {
    captionsEnabled: captions,
    setCaptionsEnabled: setCaptions,
    jikkyoEnabled,
    setJikkyoEnabled,
    comments: commentSettings,
    muteUser,
    captions: captionSettings,
  } = usePlayerSettings();
  // channelId は、実況のチャンネルの ID。実況を切っているユーザーにもボタンを出すため、外部へ問い合わせずに返る値を使う (設計書 7.4)。
  const channelId =
    data.node?.__typename === 'Service' ? (data.node.jikkyoChannelId ?? null) : null;
  // channelName は、実況の欄に出すチャンネルの名前。NX-Jikkyo から名前を読めていなければ、サービスの名前を使う。
  const channelName =
    data.node?.__typename === 'Service' ? (data.node.jikkyo?.name ?? data.node.name) : '';
  // timeshift は、タイムシフトのバッファへのシーク (設計書 5.7)。ブラウザ内で変換する経路では TS を、kyusu の経路では仮想 HLS を流す。
  // バッファを見ていた位置は、サービスごとに端末に保存し、戻ったときにその位置から再開する (#1600)。
  const timeshift = useLiveTimeshift(
    data.node?.__typename === 'Service' ? (data.node.timeshiftBuffer ?? null) : null,
    media,
    route.kind === 'convert' || route.kind === 'decode' || route.kind === 'remux'
      ? route.kind
      : route.kind === 'kyusu'
        ? 'hls'
        : null,
    serviceId,
  );
  // 一時停止している間も、止めた位置から続きを見られるよう、タイムシフトを録り続けさせる (#3381)。
  usePausedTimeshift(serviceId, media);
  // 実際に再生した区間を送り、見たアニメを記録させる (#927)。バッファを再生している間は、その位置の放送時刻を使う。
  // 並べた画面では、アクティブな枚 (音を出している枚) だけが送る (#2925)。並べただけの枚を、見たものとして記録しないためである。
  usePlaybackReporter(
    data.node?.__typename === 'Service' && activeTile ? { serviceId } : null,
    media,
    () => (timeshift.behind ? timeshift.clockAt(timeshift.currentPosition()) : Date.now()),
  );
  // seeking は、シークバーを動かしている間の位置。
  const [seeking, setSeeking] = useState<number | null>(null);
  // 低遅延モードなら、貯める量を止まり方と届き方から決め、再生の速さで寄せて、放送からの遅れを小さくする (#495、#1514)。
  const [lowLatency] = useLowLatency();
  // kyusu の経路は、hls.js が追いつくので、ブラウザが TS を受け取る経路でだけ、再生の速さを変える (#2884)。
  // バッファを再生している間は追いつかない。
  // 映像だけの遅れを飛び直しで修正し、デコードが追いつかなければ、画質が「自動」の間は段階を下げる (#1513)。
  // 段階を下げるのは、ライブを流している間だけ。バッファの再生でも飛び直しはする。
  if (chasing !== timeshift.behind) {
    setChasing(timeshift.behind);
  }
  // 回線が足りなければ段階を下げ、余裕が戻れば上げる (#1513)。ライブは実時間でしか届かないのでプローブのデータで、
  // バッファの再生は先に読むので受け取りの速さで、余裕を確認する。
  const adaptive = useAdaptiveQuality(
    media,
    {
      ...playback,
      // バッファを再生している間に段階を替えるときは、画質のメニューと同じく、今の位置から読み直す。
      setNetworkStep: (name) => {
        if (timeshift.behind) {
          restartBehind();
        }
        playback.setNetworkStep(name);
      },
    },
    {
      stepDown: !timeshift.behind,
      network: {
        mode: timeshift.behind ? 'rate' : 'probe',
        convert: route.kind === 'convert' || route.kind === 'remux',
        topBitrate: null,
        ends: false,
      },
      pictureInPicture: pip.container !== null,
    },
  );
  // ライブの追いつきは、ブラウザの中で変換する経路と、詰め替える経路と、デコードする経路 (#2884) で行う。デコードの経路はシークできないので、
  // 溜まりすぎたら、放送の今から読み直す。
  const liveCatchUp = useLiveCatchUp(media, lowLatency && browserRates && !timeshift.behind, {
    pictureInPicture: pip.container !== null,
    videoLag: adaptive.videoLag,
    ...(route.kind === 'decode' ? { jump: () => reload() } : {}),
  });
  // session は、つなぎ直すたびに増やし、URL を変えて読み直させる。
  const [session, setSession] = useState(0);
  const attempt = useRef(0);
  // preempted は、録画のためにチューナーを使われて切れたかどうか。つなぎ直せない間の理由に使う。
  const preempted = useRef(false);
  const [disconnection, setDisconnection] = useState<Disconnection | null>(null);
  // retryingImmediately は、通知を出さずにすぐつなぎ直している最中かどうか。lastImmediateRetry は、その時刻 (#1083)。
  const retryingImmediately = useRef(false);
  const lastImmediateRetry = useRef<number | null>(null);
  // lastBrokenSkip は、バッファの再生で、壊れた所を最後に飛び越えたもの。
  const lastBrokenSkip = useRef<BrokenMediaSkip | null>(null);

  // 視聴が切れたら、まず通知を出さずにすぐつなぎ直す。tenban の入れ替えや回線の瞬断なら、これで戻る (#1083)。
  // ブラウザ内での変換では、切れる前に受け取った映像を流したまま、裏でつなぎ直して切り替える。
  // すぐのつなぎ直しでも戻れなければ、理由を調査し、通知を出して、間隔を延ばしながらつなぎ直す。
  const disconnected = () => {
    if (disconnection !== null) {
      return;
    }
    const at = Date.now();
    if (
      !retryingImmediately.current &&
      attempt.current === 0 &&
      canRetryImmediately(lastImmediateRetry.current, at)
    ) {
      retryingImmediately.current = true;
      lastImmediateRetry.current = at;
      setSession((n) => n + 1);

      return;
    }
    retryingImmediately.current = false;
    // 録画にチューナーを使われて切れた後は、録画が続いている間はつなぎ直せない。
    const retried = attempt.current > 0 && preempted.current;
    const delay = reconnectDelay(attempt.current);
    setDisconnection({ at, retryIn: delay, recordings: [], stopped: null });
    void source
      .fetchRecordings()
      .then((result) => {
        const inProgress = result;
        // 最初に切れたときは、その前後に始まった録画を理由とみなす。つなぎ直せなかったときは、
        // 録画が続いている間はチューナーが空かないので、録画中のものをすべて示す。
        const recordings = retried ? inProgress : recordingsThatTookTuner(inProgress, at);
        if (recordings.length > 0) {
          preempted.current = true;
        }
        setDisconnection((prev) => (prev?.at === at ? { ...prev, recordings } : prev));
      })
      .catch((error: unknown) => {
        // ログインが切れていたら、つなぎ直しても拒否されるので、やめて理由を出す (#3031)。
        // ほかの失敗なら、理由を調査できなくても、つなぎ直しは続ける。
        if (isUnauthenticated(error)) {
          setDisconnection((prev) => (prev?.at === at ? { ...prev, stopped: 'signedOut' } : prev));
        }
      });
  };

  // reconnectNow は、数え終わるのを待たずに、すぐにつなぎ直す。スクランブルされたまま届いて止めたときも、カードや契約を確認した後に試せる。
  // ログインが切れて止めたときも、ほかのタブでログインし直した後に試せる。
  const reconnectNow = () =>
    setDisconnection((prev) => (prev === null ? null : { ...prev, retryIn: 0, stopped: null }));

  // スクランブルされたまま届くと決まったら、つなぎ直すのをやめて、理由を出す (#1517)。
  // バッファの再生 (タイムシフト) は数えないので、ライブを流している間だけ扱う。
  useLiveScrambled(serviceId, () => {
    if (timeshift.behind) {
      return;
    }
    retryingImmediately.current = false;
    setDisconnection({ at: Date.now(), retryIn: 0, recordings: [], stopped: 'scrambled' });
  });

  // onTooLarge は、サーバーで変換できない解像度の映像なら、つなぎ直すのをやめて、理由を出す。
  // バッファの映像も同じ解像度なので、バッファを再生していたら、ライブに戻して止める。
  const onTooLarge = () => {
    if (timeshift.behind) {
      timeshift.goLive();
    }
    retryingImmediately.current = false;
    setDisconnection({ at: Date.now(), retryIn: 0, recordings: [], stopped: 'tooLarge' });
  };

  // つなぎ直すまでを数える。数え終えたら、タイマーの処理の中でつなぎ直す (#2626)。
  // 残りが 0 で始まったら、待たずにつなぎ直す。
  useEffect(() => {
    if (disconnection === null || disconnection.stopped !== null) {
      return;
    }
    const { retryIn } = disconnection;
    const timer = setTimeout(
      () => {
        if (retryIn <= 1) {
          attempt.current += 1;
          setDisconnection(null);
          setSession((n) => n + 1);

          return;
        }
        setDisconnection((prev) => (prev === null ? null : { ...prev, retryIn: prev.retryIn - 1 }));
      },
      retryIn <= 0 ? 0 : 1000,
    );

    return () => clearTimeout(timer);
  }, [disconnection]);

  // 一時停止したら、放送から遅れる。ブラウザ内での変換では、長く止めていたら再開するときに読み直す。
  // kyusu の経路は、プレイヤーが読み直す (設計書 7.3)。どちらの経路でも、遅れている間は「ライブに戻る」で読み直せる (#449)。
  const reload = () => setSession((n) => n + 1);
  // reloadHere は、プレイヤーを読み直す。バッファを再生している間は、放送中の位置へ戻さず、今の位置から読み直す。
  // バッファの URL は session を含まないので、reload では読み直せない。
  const reloadHere = () => {
    if (timeshift.behind) {
      timeshift.restart(timeshift.currentPosition());
    } else {
      reload();
    }
  };
  // 別のウィンドウから戻した映像は、フレームの通知が止まったままになるので、読み直す (#2611)。
  // 読み直すと再生を始めるので、一時停止している間は待ち、再生を始めたところで読み直す。
  usePictureInPictureReturn(pip.container !== null, reloadHere, media);
  // tenban が止まる前に通知してきたら、ブラウザ内での変換では、新しい接続を張ってから切り替える (#1085)。
  // 詰め替えとデコードの経路では、裏で読み込まずに、すぐ読み直す (設計書 7.2)。
  // kyusu の経路は、セグメントごとに読むので、止まる tenban を避けて次のセグメントを読む。つなぎ直さなくてよい。
  const drains = useStreamsDrains();
  const reloadOnDrain = useEffectEvent(() => {
    if (!browserRates) {
      return;
    }
    if (timeshift.behind) {
      timeshift.restart(timeshift.currentPosition());

      return;
    }
    // つなぎ直すのを待っている間は、ライブを読んでいない。
    if (disconnection !== null) {
      return;
    }
    // デコードの経路のライブは、一時停止している間は配信を受け取らず、再開するときに読み直す。ここで読み直すと、
    // 止めた映像が動き出す (#3071)。
    if (route.kind === 'decode' && mediaRef.current?.paused === true) {
      return;
    }
    reload();
  });
  const seenDrains = useRef(drains);
  useEffect(() => {
    if (drains === seenDrains.current) {
      return;
    }
    seenDrains.current = drains;
    reloadOnDrain();
  }, [drains]);
  // streamMeter は、右のカラムの「情報」に出す、届いた映像のビットレートと放送の形式を保持する (#828)。
  // タイムシフトのバッファは測れないので、バッファへ移ったときと、放送中の位置へ戻ったときに、それまでの分を破棄する。
  // 局を替えても、前の局の様子を出し続けないよう、局も含める。
  const streamMeter = useStreamMeter(`${serviceId}:${playback.current}:${timeshift.behind}`);
  // 局を変えたら、音ずれ補正を戻す。
  useResetAudioDelayOnChannel(serviceId);
  // captionEntries は、字幕の履歴 (#450)。局を変えたら、画面ごと作り直すので破棄する。
  const [captionEntries, setCaptionEntries] = useState<readonly CaptionEntry[]>([]);
  // currentCaption は、今出ている字幕の文。キャプチャに書き込む (#458)。
  const currentCaption = useRef<string | null>(null);
  // 字幕の外字を置き換えるテーブルを読む (#825)。
  const drcs = useDRCSReplacements();
  const onCaptionText = (text: string) => {
    const normalized = normalizeCaption(text);
    currentCaption.current = normalized === '' ? null : normalized;
    // バッファを再生している間は、映像の放送時刻で並べる。
    const at = timeshift.behind ? timeshift.clockAt(timeshift.currentPosition()) : Date.now();
    setCaptionEntries((list) => appendLiveCaption(list, at, text));
  };
  // externalOpen は、外部プレイヤー用の URL を発行するダイアログを出しているかどうか (#487)。
  const [externalOpen, setExternalOpen] = useState(false);
  // detailOpen は、放送中の番組の詳細 (録画予約のボタンがある) を出しているかどうか (#826)。
  const [detailOpen, setDetailOpen] = useState(false);
  // tuneRequest は、データ放送の文書が選局しようとしたサービス。確認してから移る (#440)。
  const [tuneRequest, setTuneRequest] = useState<{ id: string; name: string } | null>(null);
  // バッファへシークできるなら、長く止めた後も、止めた位置からバッファで続けるので、読み直さない。
  const behind = useLiveLag(media, {
    reloadOnResume: (route.kind === 'convert' || route.kind === 'remux') && !timeshift.available,
    onReload: reload,
  });
  // バッファの範囲は、伸びたり、古いチャンクを破棄して縮んだりするので、1 分ごとに読み直す。
  // バッファを再生している間も、シークや読み直しのときに、起点を最新のバッファに移すので読み直す。
  // 視聴している間だけ録る設定なら、視聴を始めてからチャンクができるまでバッファがないので、短い間隔で読み直して待つ (設計書 5.7)。
  const timeshiftAvailable = timeshift.available;
  const waitingForBuffer =
    data.systemSettings.timeshiftWhileWatching &&
    data.node?.__typename === 'Service' &&
    data.node.timeshiftBuffer == null;
  useEffect(() => {
    if (!timeshiftAvailable && !waitingForBuffer) {
      return;
    }
    const timer = setInterval(onProgramEnd, waitingForBuffer ? 10_000 : 60_000);

    return () => clearInterval(timer);
  }, [timeshiftAvailable, waitingForBuffer, onProgramEnd]);
  // 時間帯に重なる番組のうち、読み直した時刻に放送中のものと、その次のもの。
  const programs = data.guide[0]?.programs ?? [];
  const program =
    programs.find(
      (candidate) =>
        Date.parse(candidate.startAt) <= range.now &&
        (candidate.endUndecided || Date.parse(candidate.endAt) > range.now),
    ) ?? null;
  const nextProgram =
    program === null || program.endUndecided
      ? null
      : (programs.find((candidate) => Date.parse(candidate.startAt) >= Date.parse(program.endAt)) ??
        null);
  // 放送中の番組がなければ、EPG が変わったときにも読み直す。リレー先の番組は、移った時点で初めて EPG に出ることがあり、
  // 切り替えた直後に読んだ番組には、まだないからである (#2791)。
  // 放送中の番組がなくなったときも、すぐに読み直す。ほかの画面が読み直した番組で、放送中の番組の終了時刻が縮むことがある。その変化は
  // EPG の変化より後に届くので、EPG の変化のときにはまだ番組があり、読み直さずに 1 分待っていた (#2813)。
  useRefreshOnMissing(program === null, range.now, onProgramEnd);
  const epg = useDataChanges(['EPG']);
  const seenEpg = useRef(epg);
  useEffect(() => {
    if (epg === seenEpg.current) {
      return;
    }
    seenEpg.current = epg;
    if (program === null) {
      onProgramEnd();
    }
  }, [epg, program, onProgramEnd]);
  // 番組が終わる時刻に、放送中の番組を読み直す。終了時刻が未定か、番組がなければ、読んでから 1 分後に読み直す。
  // 読み直すと range が変わるので、次に起こす時刻も決め直す。端末がスリープから戻ったときも、時刻を過ぎていれば読み直す。
  const programEnd = program === null || program.endUndecided ? null : program.endAt;
  useWakeAt(
    programEnd === null ? range.now + undecidedRecheckMs : Date.parse(programEnd),
    onProgramEnd,
  );
  // mini は、小さなプレイヤー (#1602) で見ているか。
  const mini = useWatchMini();
  // 音声は、経路ごとのメニューで選び、画質を変えても同じ音声を保つ。kyusu の経路では、番組の音声の構成から選ぶ。
  // バッファを再生している間に画質か音声を替えたら、それまでの位置から読み直す。
  const restartBehind = () => {
    if (timeshift.behind) {
      timeshift.restart(timeshift.currentPosition());
    }
  };
  const audio = usePlayerAudio(route, program?.audios ?? null, restartBehind);
  // kyusu の経路でライブの端を見ている間は、放送の内訳と時計を、見ているセッションの kyusu が数えたものにする (#2665)。
  // タイムシフトのバッファを再生している間は、kyusu はバッファを先まで変換するので、tenban が、再生している位置の TS をバッファから数える。
  const kyusuPreset = route.kind === 'kyusu' && !timeshift.behind ? route.preset : null;
  const bufferAt =
    route.kind === 'kyusu' && timeshift.behind
      ? () => timeshift.clockAt(timeshift.currentPosition())
      : undefined;
  // ブラウザが TS を受け取る経路では、放送の内訳と時計を、ブラウザが受け取った TS から数え、tenban にストリームを別に開かせない (#2665)。
  // 実況のコメントの時刻と比較するため、tenban の時計とのずれを計測する。
  const serverOffset = useServerClockOffset(browserRates);
  // 実況のコメントは、ライブの端を見ている間、放送の時計で場面に合わせる (#1515)。kyusu の経路も、ライブのセグメントは放送の PTS のままなので合わせられる。
  const broadcast = useBroadcastClock(
    jikkyoEnabled && channelId !== null && visible && !timeshift.behind ? serviceId : null,
    media,
    streamMeter.meter,
    kyusuPreset,
    audio.kyusuAudio,
    browserRates ? serverOffset : null,
  );
  const jikkyo = useLiveJikkyo(
    jikkyoEnabled ? channelId : null,
    mediaRef,
    visible,
    commentSettings,
    broadcast,
  );
  // 仮想サラウンド (#454)。5.1ch の番組を、ブラウザの中での変換か詰め替えで見ているときだけ使える。
  const surroundAvailable =
    (route.kind === 'convert' || route.kind === 'remux') &&
    isSurroundAudio(program?.audios ?? null);
  useVirtualSurround(media, surroundAvailable);
  const programName = program?.name ?? null;
  const serviceName = data.node?.__typename === 'Service' ? data.node.name : '';
  const serviceLogoUrl = data.node?.__typename === 'Service' ? (data.node.logoUrl ?? null) : null;
  const capture = useCapture({
    crop: shell.crop,
    frameRef: shell.playerBoxRef,
    media: () => mediaRef.current,
    serviceName,
    programName,
    captureTime: () =>
      timeshift.behind ? timeshift.clockAt(timeshift.currentPosition()) : Date.now(),
    caption: () => currentCaption.current,
    showFlash,
  });
  const saveCapture = async () => {
    if ((await capture.capture('save')) === 'saved') {
      showFlash(t('player.flash.captured'));
    }
  };
  // playingAt は、シークの起点にする今の位置。ライブならライブの端にする。timeshift.currentPosition は、バッファを再生している間しか使えない。
  const playingAt = () => (timeshift.behind ? timeshift.currentPosition() : timeshift.edge);
  // skip は、今の位置から seconds 秒だけ進むか戻る。
  const skip = (seconds: number) => timeshift.seekTo(playingAt() + seconds);
  const service = data.node?.__typename === 'Service' ? data.node : null;
  // dataBroadcast は、データ放送 (設計書 7.4)。データ放送のない映像 (HD でないもの) では、出し入れできない。
  // 視聴が切れている間と、映像が見えていない間は、データ放送の TS も読まない。
  const dataBroadcast = useDataBroadcastFeature({
    source:
      service !== null && dataBroadcastAvailable ? dataBroadcastSource(service.streamUrl) : null,
    receiving: visible && disconnection === null,
    mediaRef,
    ipEnabled: data.systemSettings.dataBroadcastIpEnabled,
    handlers: {
      // 文書が勝手に局を変えないよう、移る先を出して確認してから移る (#440)。
      onTune: (networkId, sid) => {
        const target = data.services.find(
          (candidate) => candidate.networkId === networkId && candidate.serviceId === sid,
        );
        if (target === undefined) {
          return false;
        }
        if (target.id !== serviceId) {
          setTuneRequest({ id: target.id, name: toHalfWidth(target.name) });
        }

        return true;
      },
      // 音声の切り替えは、確認せずに従う。
      onSelectAudio: audio.selectComponent,
    },
    showFlash,
    pipWindow: shell.pip.window,
  });
  // dataBroadcastEnabled は、データ放送を出しているかどうか。映像を覆うので、既定では出さない。
  const dataBroadcastEnabled = dataBroadcast.enabled;
  // テレビのリモコンと同じく、数字キーで、同じ種別の局を番号で選ぶ (#2923)。地上波はリモコンのボタンの番号、BS と CS は 3 桁のサービスの番号。
  // データ放送を出している間は、読み込んでいる途中も含めて、数字キーをデータ放送のリモコンの数字に譲る (#441)。
  const currentService = data.services.find((candidate) => candidate.id === serviceId);
  useChannelNumberKeys({
    enabled: !mini && activeTile && currentService !== undefined && !dataBroadcastEnabled,
    terrestrial: isTerrestrial(currentService?.channelType.type ?? ''),
    resetKey: serviceId,
    onInput: (digits) => showFlash(t('player.flash.channelNumber', { number: digits })),
    onSelect: (number) => {
      const target = serviceByNumber(data.services, serviceId, number);
      if (target === null) {
        showFlash(t('player.flash.channelNotFound', { number }));

        return;
      }
      if (target.id !== serviceId) {
        tune(target.id);
      }
    },
    pipWindow: shell.pip.window,
  });
  // commands は、この画面で今使える操作 (#809)。キー、OS のメディア操作、ほかの端末からの操作は、どれもここから呼ぶ。
  const commands: PlayerCommands = {
    ...shell.commands,
    // バッファへシークできるなら、録画と同じく、← と → で戻ったり進んだりする。データ放送の矢印は ⌥ と一緒に押すので、
    // データ放送を出している間も使える。
    ...(timeshift.available
      ? {
          seekBackward: () => {
            skip(-10);
            showFlash(t('player.flash.seekBackward'));
          },
          seekForward: () => {
            skip(10);
            showFlash(t('player.flash.seekForward'));
          },
          seekBackwardLong: () => {
            skip(-30);
            showFlash(t('player.flash.seekBackwardLong'));
          },
          seekForwardLong: () => {
            skip(30);
            showFlash(t('player.flash.seekForwardLong'));
          },
        }
      : {}),
    toggleCaptions: () => setCaptions(!captions),
    ...(channelId === null ? {} : { toggleJikkyo: () => setJikkyoEnabled(!jikkyoEnabled) }),
    capture: () => void saveCapture(),
    ...dataBroadcast.commands,
    // r で読み直す。映像が止まったり乱れたりしたときに、ページを読み直さずに直す (#499)。
    restart: () => {
      reloadHere();
      showFlash(t('player.flash.restarted'));
    },
    selectAudio: audio.remote.select,
    // 並べた画面では、止める操作 (スリープタイマー) で画面を離れない。
    ...(tile === null ? { stop: () => void navigate({ to: '/live' }) } : {}),
    // 同じ種別の前後の局へ移る (#493)。移る先がなければ、使えない。
    ...(neighbors.previous === null ? {} : { previousChannel: () => tune(neighbors.previous!.id) }),
    ...(neighbors.next === null ? {} : { nextChannel: () => tune(neighbors.next!.id) }),
    // 直前に見ていた局へ戻る (#816)。履歴がなければ、使えない。
    ...(lastService === null ? {} : { lastChannel: () => tune(lastService) }),
  };
  // 映像を長押ししたまま横に滑らせて、再生位置を動かす (#1601)。バッファへシークできるときだけ受け付ける。
  const seekLabel = (value: number) =>
    value >= timeshift.edge - liveThresholdSeconds
      ? t('player.live')
      : formatClock(timeshift.clockAt(value));
  const inputs = usePlayerInputs(shell, commands, {
    slideSeek: {
      enabled: timeshift.available,
      range: () =>
        timeshift.available ? { position: playingAt(), duration: timeshift.edge } : null,
      onScrub: setSeeking,
      onCommit: (target) => {
        setSeeking(null);
        timeshift.seekTo(target);
      },
      onCancel: () => setSeeking(null),
    },
    sleep: relayedSleep ?? undefined,
  });
  // sleep は、スリープタイマー (#821)。時間になるか、番組が終わったら、プレイヤーを閉じてチューナーを手放す。
  const { sleep, scrub } = inputs;
  // 見ている番組がイベントリレーで別のサービスに移ったら、リレー先へ切り替える (#2791)。
  // バッファを再生している間は、再生している位置の放送時刻で、番組が終わったかを決める。
  const relay = useEventRelay({
    serviceId,
    serviceName: data.node?.__typename === 'Service' ? data.node.name : '',
    bufferFrom:
      data.node?.__typename === 'Service' ? (data.node.timeshiftBuffer?.from ?? null) : null,
    refreshAt: range.now,
    behind: timeshift.behind,
    // 並べた画面の枚は、リレー先へ自動では移らない。移ると、並べた画面を離れるからである。
    mini: mini || tile !== null,
    clock: () => (timeshift.behind ? timeshift.clockAt(timeshift.currentPosition()) : Date.now()),
    onFollow: (to) => onRelaySleep?.({ choice: sleep.choice, deadline: sleep.deadline, ...to }),
    onGiveUp: (from) => {
      // 番組の続きを見られないので、番組が終わったときと同じく止める。
      if (sleep.choice === 'programEnd') {
        sleep.fire();

        return false;
      }
      onRelaySleep?.({
        choice: sleep.choice,
        deadline: sleep.deadline,
        serviceId: from,
        programId: null,
      });

      return true;
    },
  });
  // イベントリレーで移ってきた画面で、再生が始まらずに切れたら (すぐのつなぎ直しでも戻れなかったら)、元のサービスへ戻る。
  const relayFailed = relay.failed;
  useEffect(() => {
    if (disconnection !== null) {
      relayFailed();
    }
  }, [disconnection, relayFailed]);
  // player は、プレイヤーの今の状態 (#811)。タブの題名、OS のメディア操作、ほかの端末は、どれもこれを読む。
  const player = {
    kind: 'LIVE',
    target: serviceId,
    serviceName,
    program: program === null ? null : { id: program.id, name: program.name },
    artwork: serviceLogoUrl,
    paused: videoState.paused,
    // ライブはシークできないので、再生位置は通知しない。
    position: null,
    duration: null,
    playbackRate: 1,
    volume: videoState.volume,
    muted: videoState.muted,
    audios: audio.remote.choices,
    audio: audio.remote.selected,
    dataBroadcast: dataBroadcastEnabled,
    keyGroups: [...dataBroadcast.keyGroups],
  } satisfies PlayerSnapshot;
  // タブの題名、OS のメディア操作、ほかの端末に、プレイヤーの状態を通知する。ほかの端末には、映像が出てから通知する。
  const playerEvents = usePlayerPresence(player, commands, media === null ? null : player);
  useProgramEndSleep(sleep, playerEvents, {
    awaitsRelay: relay.awaits,
    relayedProgramId: relayedSleep?.programId ?? null,
  });
  // osd は、選局したときと番組が変わったときに、番組の情報を映像に重ねて出しているか (#815)。
  // バッファを再生している間は、放送中の番組と映像の番組が違うので出さない。
  const osd = useProgramOsd(playerEvents, media !== null && !videoLoading, !timeshift.behind);

  // commentRows は、右のカラムのコメントの一覧の行。操作バーの出し入れなどで描き直すたびに作らず、コメントが届いたときだけ作り直す。
  const commentRows = useMemo(
    () =>
      jikkyo.comments.map((comment) => ({
        key: comment.key,
        label: formatClock(comment.at),
        content: comment.content,
        ...(comment.userId === undefined ? {} : { userId: comment.userId }),
      })),
    [jikkyo.comments],
  );

  if (service === null) {
    return (
      <PlayerFallback>
        <Alert color="amber">{t('live.notFound')}</Alert>
      </PlayerFallback>
    );
  }
  // resumeBehind は、バッファの配信が切れたら、通知を出さずに今の位置から読み直す (#1083)。続けて切れるなら、ライブに戻る。
  // 映像の要素が復号に失敗して止まったなら、壊れた所を飛び越えて読み直す。
  const resumeBehind = () => {
    const position = timeshift.positionRef.current;
    if (mediaRef.current?.error != null) {
      const next = skipBrokenMedia(position, lastBrokenSkip.current);
      if (next !== null) {
        lastBrokenSkip.current = next;
        timeshift.restart(next.to);

        return;
      }
    }
    const at = Date.now();
    if (!canRetryImmediately(lastImmediateRetry.current, at)) {
      timeshift.goLive();

      return;
    }
    lastImmediateRetry.current = at;
    timeshift.restart(position);
  };
  // session を付けて、つなぎ直すたびに URL を変える。
  const withSession = (base: string) =>
    `${base}${base.includes('?') ? '&' : '?'}session=${session}`;
  const onLoaded = () => {
    relay.started();
    attempt.current = 0;
    preempted.current = false;
    retryingImmediately.current = false;
  };

  // onCatchUp は、放送から遅れているときに、放送中の位置へ戻る操作。遅れていなければ undefined。
  const onCatchUp = timeshift.behind ? timeshift.goLive : behind ? reload : undefined;
  const controlBar = (
    <PlayerControls
      visible={controls.visible}
      // バッファへシークできるなら、バッファの始まりからライブの端までのシークバーを出す (設計書 5.7)。
      seek={
        timeshift.available ? (
          <SeekBar
            bands={[]}
            duration={timeshift.edge}
            value={seeking ?? timeshift.position}
            previewUrl={null}
            label={seekLabel}
            onChange={setSeeking}
            onChangeEnd={(value) => {
              setSeeking(null);
              timeshift.seekTo(value);
            }}
          />
        ) : undefined
      }
      start={
        timeshift.available ? (
          <>
            <PlayButton video={videoState} commands={commands} />
            <VolumeControl video={videoState} commands={commands} />
          </>
        ) : (
          <VolumeControl video={videoState} commands={commands} />
        )
      }
      status={
        timeshift.behind ? (
          <>
            <LiveStatus onCatchUp={onCatchUp} />
            {` · ${formatClock(timeshift.clockAt(timeshift.position))}`}
          </>
        ) : (
          <LiveStatus onCatchUp={onCatchUp} />
        )
      }
      end={
        <>
          <TileBarItem>
            <CommandButton
              commands={commands}
              command="toggleCaptions"
              label={t('player.captions')}
              icon={Captions}
              active={captions}
            />
            <CommandButton
              commands={commands}
              command="toggleJikkyo"
              label={t('jikkyo.toggle')}
              icon={MessageSquareText}
              active={jikkyoEnabled}
            />
          </TileBarItem>
          <CommandButton
            commands={commands}
            command="toggleDataBroadcast"
            label={t('player.dataBroadcast')}
            icon={Tv}
            active={dataBroadcastEnabled}
            optional
          />
          <SettingsButton
            commands={commands}
            attention={
              adaptive.hint === null || choices.length < 2
                ? null
                : qualityHintMessage(t, adaptive.hint)
            }
          >
            <TileMenuItems
              commands={commands}
              video={videoState}
              playButton={timeshift.available}
              captions={captions}
              jikkyo={jikkyoEnabled}
              capture={capture}
              onCatchUp={onCatchUp}
            />
            <QualitySelect
              choices={choices}
              quality={quality}
              current={playback.current}
              currentCodec={playback.currentCodec}
              hint={adaptive.hint}
              onChange={(next) => {
                restartBehind();
                // 変換できない解像度で止めていても、変換しない画質なら再生できるので、読み直す。
                setDisconnection((prev) => (prev?.stopped === 'tooLarge' ? null : prev));
                setQuality(next);
              }}
            />
            {audio.menu}
            <CropSelect value={shell.crop} onChange={shell.setCrop} />
            <NormalizeVolumeToggle />
            <AudioDelaySetting resettable />
            <SleepTimerSelect timer={sleep} programEnd />
            {surroundAvailable && <VirtualSurroundToggle />}
          </SettingsButton>
          <PlayerToolButtons
            shell={shell}
            commands={commands}
            capture={capture}
            captureOptional={false}
            dataBroadcast
            channelNumbers
          />
        </>
      }
    />
  );

  // overlays は、映像の外の通知が見えないときに、映像に重ねるもの。全画面と別のウィンドウでは、切断の通知と
  // データ放送のリモコンを重ね (#435)、切れていなければ、イベントリレーの追従で出す通知も重ねる (#2791)。
  // 並べた画面 (#2925) の枚は、映像の外に通知を出さないので、いつも切断の通知を重ねる。
  const overlays = (
    <>
      {overlaid && disconnection === null && relay.notice !== null && (
        <EventRelayOverlay relay={relay} notice={relay.notice} />
      )}
      {(overlaid || tile !== null) && disconnection !== null && (
        <PlayerAlert
          title={t('live.disconnected')}
          action={{ label: t('live.reconnectNow'), onClick: reconnectNow }}
        >
          <DisconnectionReason disconnection={disconnection} />
        </PlayerAlert>
      )}
      {overlaid && dataBroadcastEnabled && (
        <DataBroadcastRemoteOverlay
          state={dataBroadcast.state}
          receiving={dataBroadcast.receiving}
          keyGroups={dataBroadcast.keyGroups}
          onPress={(key) => runCommand(commands, 'pressKey', key)}
        />
      )}
    </>
  );

  // videoOverlay は、映像に重ねるもの。どの経路のプレイヤーにも、同じものを渡す。
  const videoOverlay = (
    <>
      {/* データ放送と実況のコメントは、ライブのものなので、バッファを再生している間は重ねない。 */}
      {!timeshift.behind && dataBroadcast.layer}
      {!timeshift.behind && jikkyo.overlay}
      {/* 番組名は映像の下に出すので、操作バーと一緒に重ねるのは、映像の下が見えない別のウィンドウでだけにする。
          選局したときと番組が変わったときは、どこでも数秒だけ重ねる。バッファを再生している間は、映像の番組と違うので重ねない。 */}
      <ProgramOverlay
        visible={osd || (pip.container !== null && controls.visible && !timeshift.behind)}
        serviceName={serviceName}
        current={program}
        next={nextProgram}
      />
      <PlayerFeedback
        shell={shell}
        flash={flash}
        notice={adaptive.notice}
        scrub={
          scrub === null ? null : { seconds: scrub, label: seekLabel(scrub), previewUrl: null }
        }
        receiving={
          dataBroadcast.receiving && (
            <PlayerNotice loading>{t('player.dataBroadcastReceiving')}</PlayerNotice>
          )
        }
        loadingHidden={disconnection !== null}
      />
      {overlays}
    </>
  );
  // onStreamLost は、配信が切れたときに呼ぶ。バッファを再生している間は今の位置から読み直し、ライブならつなぎ直す。
  const onStreamLost = timeshift.behind ? resumeBehind : disconnected;
  // ライブのストリームもバッファも終わらないので、読み終えたのは、切れたということ。
  const onStreamState = (state: PlayerState) => {
    if (state === 'completed' || state === 'error') {
      onStreamLost();
    }
  };

  const playerBox = (
    // マウスで映像を押しても、再生と一時停止は切り替えない。データ放送を出している間は、ダブルクリックをデータ放送の操作に譲る。
    <PlayerBox
      shell={shell}
      inputs={inputs}
      clickToPlay={false}
      doubleClickFullscreen={!dataBroadcastEnabled}
    >
      {(route.kind === 'convert' || route.kind === 'remux') && (
        <TsPlayer
          key={route.kind}
          engine={route.kind}
          url={
            timeshift.behind
              ? timeshift.stream.url
              : disconnection === null
                ? withSession(service.streamUrl)
                : null
          }
          // シークしたときは、すぐに読み直す。ライブのつなぎ直しは、裏で読み込んでから切り替える。
          // バッファからライブに戻るのもシークなので、範囲を分けて、すぐ読み直す (#1729)。
          // 詰め替える経路では、再生しながら裏でもう 1 本 4K の映像をデコードできない端末があると見込んで、裏で読み込まない。
          handover={route.kind === 'convert' && !timeshift.behind}
          handoverScope={timeshift.behind ? 'buffer' : 'live'}
          // バッファの再生は録画と同じく、一時停止していれば、読み直しても止めたままにする (#2565)。
          keepPaused={timeshift.behind}
          mediaRef={mediaRef}
          onMedia={setMedia}
          controls={controlBar}
          captions={captions}
          superimpose={captionSettings.superimposeLive}
          captionStyle={captionSettings}
          crop={shell.shownCrop}
          brightness={inputs.brightness}
          onCaptionText={onCaptionText}
          onLoaded={() => {
            if (timeshift.behind) {
              timeshift.stream.onLoaded();
            }
            onLoaded();
          }}
          overlay={videoOverlay}
          onState={onStreamState}
          onError={onStreamLost}
          onAudio={audio.onAudio}
          // 詰め替えでは鳴らせない音声なら、鳴らせる kyusu に移す。
          onUnsupportedAudio={playback.abandonRemux}
          onReading={(reading) => {
            streamMeter.onReading(reading);
            adaptive.network.onReading(reading);
          }}
          onBroadcastRates={streamMeter.onBroadcastRates}
          audio={audio.playerAudio}
        />
      )}
      {route.kind === 'decode' && (
        <DecodePlayer
          // ブラウザの中でデコードする経路は、自分ではシークできないので、バッファを再生している間は、録画の再生と同じく、
          // シークした位置からバッファの配信を読み直す (#2885)。
          url={
            timeshift.behind
              ? timeshift.stream.url
              : disconnection === null
                ? withSession(service.streamUrl)
                : null
          }
          // バッファを再生している間は、止めた後に再開すると、止めた位置からバッファを読み直す。一時停止したまま読み直したら、
          // 止まったまま待つ。ライブの端では、放送の今から読み直す。
          keepPaused={timeshift.behind}
          {...(timeshift.behind
            ? { onResume: () => timeshift.restart(timeshift.currentPosition()) }
            : {})}
          mediaRef={mediaRef}
          onMedia={setMedia}
          controls={controlBar}
          captions={captions}
          superimpose={captionSettings.superimposeLive}
          captionStyle={captionSettings}
          crop={shell.shownCrop}
          brightness={inputs.brightness}
          onCaptionText={onCaptionText}
          onLoaded={() => {
            if (timeshift.behind) {
              timeshift.stream.onLoaded();
            }
            onLoaded();
          }}
          onFallback={adaptive.decodeFallback}
          onBroadcastRates={streamMeter.onBroadcastRates}
          onReading={streamMeter.onReading}
          onAudio={audio.onAudio}
          audio={audio.playerAudio}
          overlay={videoOverlay}
          onState={onStreamState}
          onError={onStreamLost}
        />
      )}
      {route.kind === 'kyusu' && (
        <HlsPlayer
          lowLatency={lowLatency && !timeshift.behind}
          url={
            // バッファを再生している間は、起点にしているバッファの仮想 HLS を、読み直すたびに URL を変えて読む。
            timeshift.behind && timeshift.frame !== null
              ? `${hlsURL(timeshift.frame.hlsUrl, route.preset, audio.kyusuAudio)}#${timeshift.hlsLoads}`
              : disconnection === null
                ? withSession(hlsURL(service.streamUrl, route.preset, audio.kyusuAudio))
                : null
          }
          mediaRef={mediaRef}
          onMedia={setMedia}
          onSegment={(segment) => {
            streamMeter.onSegment(segment);
            adaptive.network.onSegment(segment);
          }}
          onCaughtUp={adaptive.network.onCaughtUp}
          controls={controlBar}
          captions={captions}
          superimpose={captionSettings.superimposeLive}
          captionStyle={captionSettings}
          crop={shell.shownCrop}
          brightness={inputs.brightness}
          onCaptionText={onCaptionText}
          live={!timeshift.behind}
          startPosition={timeshift.hlsStart}
          onLoaded={onLoaded}
          overlay={videoOverlay}
          // チューナーを使われて切れると、hls.js が読み直しを諦めたところで、致命的なエラーになる。
          onError={onStreamLost}
          onTooLarge={onTooLarge}
        />
      )}
    </PlayerBox>
  );

  // tuneRequestModal は、データ放送の文書が局を替えようとしたときに、移るかを確認する (#440)。
  const tuneRequestModal = (
    <Modal
      opened={tuneRequest !== null}
      onClose={() => setTuneRequest(null)}
      title={t('live.tuneRequest.title')}
    >
      <Stack>
        <Text size="sm">{t('live.tuneRequest.body', { name: tuneRequest?.name ?? '' })}</Text>
        <Group justify="flex-end">
          <Button variant="default" onClick={() => setTuneRequest(null)}>
            {t('live.tuneRequest.stay')}
          </Button>
          <Button
            onClick={() => {
              if (tuneRequest !== null) {
                tune(tuneRequest.id);
              }
              setTuneRequest(null);
            }}
          >
            {t('live.tuneRequest.go')}
          </Button>
        </Group>
      </Stack>
    </Modal>
  );
  // 並べた画面 (#2925) の枚は、映像と、映像に重ねるもの (字幕、実況のコメント、データ放送、操作バー、切断の通知) だけを描く。
  // 番組の情報、番組表、局の一覧は出さない。枚を並べる場所を、映像に使うためである。
  if (tile !== null) {
    return (
      <>
        {tuneRequestModal}
        <PlayerFrame shell={shell} route={route}>
          {playerBox}
        </PlayerFrame>
      </>
    );
  }

  return (
    <>
      {tuneRequestModal}
      {/* 放送中の番組の詳細。番組表と同じく、録画予約やルールの作成をここからできる (#826)。 */}
      <ProgramDetail
        programId={detailOpen && program !== null ? program.id : undefined}
        onClose={() => setDetailOpen(false)}
      />
      {/* VLC や mpv で開く URL。開いている間は、ブラウザの視聴とは別にチューナーを使う (#487)。 */}
      <Modal
        opened={externalOpen}
        onClose={() => setExternalOpen(false)}
        title={t('streamURL.open')}
      >
        <ExternalStreamURL target={serviceId} />
      </Modal>
      <WatchLayout
        player={
          // 画面の外に出たときと、タブが隠れたときも再生は続け、データ放送の受信と、実況のコメントの描画だけを止める (設計書 7.2)。
          <PlayerFrame shell={shell} route={route}>
            {playerBox}
          </PlayerFrame>
        }
        info={
          <>
            <WatchHeading
              title={
                programName === null ? t('live.noProgram') : <ProgramTitle name={programName} />
              }
              serviceName={service.name}
              serviceLogoUrl={service.logoUrl}
              time={program}
              // 使うことの少ない操作は、メニューにまとめる (#487)。
              actions={
                <Menu position="bottom-end">
                  <Menu.Target>
                    <ActionIcon variant="default" size="md" aria-label={t('live.moreActions')}>
                      <EllipsisVertical size={16} aria-hidden />
                    </ActionIcon>
                  </Menu.Target>
                  <Menu.Dropdown>
                    <Menu.Item
                      leftSection={<Share2 size={14} aria-hidden />}
                      onClick={() => {
                        copyPageUrl(shell.playerBoxRef.current).then(
                          () => showFlash(t('player.flash.pageUrlCopied')),
                          () => showFlash(t('player.flash.urlCopyFailed')),
                        );
                      }}
                    >
                      {t('player.share')}
                    </Menu.Item>
                    {program !== null && (
                      <Menu.Item
                        leftSection={<CircleDot size={14} aria-hidden />}
                        onClick={() => setDetailOpen(true)}
                      >
                        {t('live.programDetail')}
                      </Menu.Item>
                    )}
                    {data.systemSettings.externalPlayerUrlsEnabled && (
                      <Menu.Item
                        leftSection={<ExternalLink size={14} aria-hidden />}
                        onClick={() => setExternalOpen(true)}
                      >
                        {t('streamURL.open')}
                      </Menu.Item>
                    )}
                    {service.timeshiftPrograms.length > 0 && (
                      <Menu.Item
                        leftSection={<History size={14} aria-hidden />}
                        renderRoot={(props) => (
                          <Link {...props} to="/timeshift/$serviceId" params={{ serviceId }} />
                        )}
                      >
                        {t('timeshift.list')}
                      </Menu.Item>
                    )}
                  </Menu.Dropdown>
                </Menu>
              }
            />
            {relay.notice !== null && <EventRelayAlert relay={relay} notice={relay.notice} />}
            {disconnection !== null && (
              <Alert color="amber" role="alert">
                <Group justify="space-between" gap="sm" wrap="nowrap">
                  <Stack gap={4} miw={0}>
                    <Text size="sm" fw={700}>
                      {t('live.disconnected')}
                    </Text>
                    <DisconnectionReason disconnection={disconnection} />
                  </Stack>
                  <Button size="xs" variant="default" flex="none" onClick={reconnectNow}>
                    {t('live.reconnectNow')}
                  </Button>
                </Group>
              </Alert>
            )}
            {program !== null && (
              <WatchDescription text={program.description} extended={program.extended} />
            )}
          </>
        }
        // 実況のコメントの一覧と字幕の履歴と再生の情報 (#828) を、見出しで切り替える。実況を切っていれば、実況のコメントの一覧を出さない。
        panel={
          <WatchPanel
            label={t('player.sidePanel')}
            tabs={[
              ...(channelId !== null && jikkyoEnabled
                ? [
                    {
                      value: 'jikkyo',
                      label: t('jikkyo.toggle'),
                      content: (
                        <>
                          <JikkyoStatusBar
                            channelId={channelId}
                            status={jikkyo.status}
                            force={jikkyo.force}
                          />
                          <CommentList
                            rows={commentRows}
                            // 全画面の間は一覧が見えないので、コメントが届いても描き直さない。
                            frozen={fullscreen.active}
                            onMuteUser={muteUser}
                            // 一覧の上の行の分だけ低くし、行と一覧を合わせて枠の高さに収める。
                            height={`calc(${watchCommentsHeight} - ${statusBarHeight}px)`}
                          />
                        </>
                      ),
                      footer: (
                        <JikkyoPanel
                          channelName={channelName}
                          status={jikkyo.status}
                          onPost={jikkyo.post}
                        />
                      ),
                    },
                  ]
                : []),
              {
                value: 'captions',
                label: t('captionHistory.tab'),
                content: (
                  <CaptionHistory
                    entries={captionEntries}
                    label={(entry) => formatClock(entry.at)}
                    canRegisterDRCS={drcs.canRegister}
                    height={watchCommentsHeight}
                  />
                ),
              },
              // 見ているサービスの番組表 (設計書 7.4)。放送中の番組から先を並べ、押すと番組の詳細を開く。
              {
                value: 'guide',
                label: t('live.guide.tab'),
                content: <LiveServiceGuide serviceId={serviceId} height={watchCommentsHeight} />,
              },
              {
                value: 'info',
                label: t('player.streamInfo.tab'),
                content: (
                  <StreamInfo
                    videoLag={route.kind === 'decode' ? decodeVideoLag(media) : adaptive.videoLag}
                    network={adaptive.network}
                    meter={streamMeter.meter}
                    media={media}
                    quality={playback.current}
                    kind={route.kind === 'unavailable' ? null : route.kind}
                    audios={program?.audios ?? null}
                    serviceId={serviceId}
                    kyusuPreset={kyusuPreset}
                    kyusuAudio={audio.kyusuAudio}
                    {...(bufferAt === undefined ? {} : { bufferAt })}
                    // タイムシフトのバッファを再生している間は、内訳はバッファの TS のものを出し、放送の時計は使わない。
                    {...(browserRates
                      ? { browserRates: { clock: !timeshift.behind, serverOffset } }
                      : {})}
                    liveCatchUp={liveCatchUp}
                    // タイムシフトのバッファは、プレイヤーが先まで読むので測れない。平均も分からないので出さない。
                    {...(timeshift.behind ? { average: null } : {})}
                    height={watchCommentsHeight}
                  />
                ),
              },
              // データ放送のリモコン (設計書 7.4)。データ放送を出していなくても置き、d ボタンで出せるようにする。データ放送のない映像では置かない。
              ...(dataBroadcast.commands.pressKey !== undefined
                ? [
                    {
                      value: 'remote',
                      label: t('player.remote.title'),
                      content: (
                        <ScrollArea h={watchCommentsHeight} type="auto">
                          <Box p="sm">
                            <DataBroadcastRemote
                              shown={dataBroadcastEnabled}
                              state={dataBroadcast.state}
                              receiving={dataBroadcast.receiving}
                              keyGroups={dataBroadcast.keyGroups}
                              onPress={(key) => runCommand(commands, 'pressKey', key)}
                            />
                          </Box>
                        </ScrollArea>
                      ),
                    },
                  ]
                : []),
            ]}
          />
        }
        side={<LiveServiceList serviceId={serviceId} />}
      />
    </>
  );
}
