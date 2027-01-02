import { ActionIcon, Alert, Box, Button, Group, Menu, ScrollArea, Text } from '@mantine/core';
import { Captions, EllipsisVertical, MessageSquareText, Share2, Tv } from 'lucide-react';
import {
  type ComponentProps,
  type ReactNode,
  useEffect,
  useEffectEvent,
  useRef,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';

import { useTimeZone } from '../futon/timeZone';
import { CommentOffsetSetting } from '../jikkyo/CommentOffsetSetting';
import { formatCommentOffset, useCommentOffsetCommands } from '../jikkyo/commentOffset';
import {
  jikkyoListedCount,
  jikkyoPartBands,
  RecordedJikkyoList,
  recordedJikkyoLabel,
} from '../jikkyo/RecordedJikkyoList';
import { type RecordedJikkyoLive, useRecordedJikkyo } from '../jikkyo/useRecordedJikkyo';
import {
  AutoCaptionsHeader,
  AutoCaptionsMenuItem,
  type AutoCaptionsControl,
} from '../recordings/AutoCaptions';
import type { ProgramAudio } from './audio';
import {
  CaptionTrackControl,
  CaptionTrackSelect,
  PositionedAutoCaptionOverlay,
  type AutoCaption,
} from './AutoCaptionOverlay';
import { loadCaptionTrack, saveCaptionTrack, type CaptionTrack } from './captionTrack';
import type { CmSection } from './cmSkip';
import { runCommand, type PlayerCommands } from './commands';
import { DataBroadcastRemote, DataBroadcastRemoteOverlay } from './DataBroadcastRemote';
import { useDataBroadcastFeature } from './useDataBroadcastFeature';
import { useFastForward } from './fastForward';
import { latestPosition } from './latestPosition';
import { DecodePlayer } from './DecodePlayer';
import { HlsPlayer } from './HlsPlayer';
import {
  CommandButton,
  PlayButton,
  PlayerControls,
  PlayerNotice,
  PositionStatus,
  SeekStepButtons,
  SettingsButton,
  VolumeControl,
} from './PlayerControls';
import {
  PlayerBox,
  PlayerErrorOverlay,
  PlayerFeedback,
  PlayerFrame,
  PlayerToolButtons,
  usePlayerInputs,
  usePlayerPresence,
  usePlayerShell,
} from './playerShell';
import type { PlayerMedia } from './playerMedia';
import type { PlayerSnapshot } from './playerState';
import { useCapture } from './PlayerTools';
import { defaultCaptionStyle } from './captionStyle';
import { defaultCommentSettings } from '../jikkyo/comments';
import { formatClock, formatDuration } from './position';
import {
  AudioDelaySetting,
  CropSelect,
  NormalizeVolumeToggle,
  QualitySelect,
  qualityHintMessage,
  RateSelect,
  SleepTimerSelect,
  VirtualSurroundToggle,
} from './QualitySelect';
import { loadPlaybackRate, savePlaybackRate, stepPlaybackRate } from './playbackRate';
import { replayBackSeconds, replayRate, replaying, useReplaySlowly } from './replaySlowly';
import { hlsURL, type Transcoding, type VideoFormat, vodDataBroadcastURL } from './route';
import { SeekBar } from './SeekBar';
import type { SeekBand } from './seekHover';
import { decodeVideoLag } from './decodeReading';
import { StreamInfo, type StreamAudio, useStreamMeter } from './StreamInfo';
import { browserStorage } from './volume';
import type { SleepSelection } from './sleepTimer';
import { TsPlayer } from './TsPlayer';
import { useAdaptiveQuality } from './useAdaptiveQuality';
import { type CmOpening, useCmSkip } from './useCmSkip';
import { usePictureInPictureReturn } from './usePictureInPictureReturn';
import { usePlaybackRoute } from './usePlaybackRoute';
import { usePlayedToEnd } from './usePlayedToEnd';
import { usePlayerAudio } from './usePlayerAudio';
import { usePlayerSettings } from './usePlayerSettings';
import { useAutoCaptionEntries, useRecordedCaptions } from './useRecordedCaptions';
import { isSurroundAudio, useVirtualSurround } from './useVirtualSurround';
import type { ResolvedStream } from './useSeekableStream';
import { useVodTimeline } from './useVodTimeline';
import { WatchDescription, WatchHeading, WatchLayout, watchCommentsHeight } from './WatchLayout';
import { WatchPanel } from './WatchPanel';
import { RecordingServiceGuide, type GuideRecording } from '../guide/RecordingServiceGuide';

// 録画、タイムシフトのバッファ、ライブラリのファイルのように、位置を指定して読み直せる再生元を再生するプレイヤー (#2244)。
// 画面は、再生元の情報と、使える機能を VodSource にまとめて渡すだけにする。使えない機能は、null を渡して入れない。

// dataJumpSeconds は、再生位置がこれより先へ一度に進んだら、シークしたとみなす秒数。早回しの進みより長くする。
const dataJumpSeconds = 5;

// VodSource は、録画型の再生元。
export type VodSource = {
  // kind と target は、OS のメディア操作とほかの端末に通知するプレイヤーの種類と対象 (#811)。
  kind: 'RECORDING' | 'TIMESHIFT';
  target: string;
  // program は、番組の ID と名前。名前は、タブの題名とキャプチャの名前に使う。
  program: { id: string; name: string };
  // title は、見出しに出す番組名。
  title: ReactNode;
  serviceName: string;
  serviceLogoUrl: string | null;
  // time は、見出しに出す放送の時間。分からなければ null。
  time: ComponentProps<typeof WatchHeading>['time'];
  // description は、見出しの下に出す番組の説明。なければ null。
  description: {
    text: string;
    extended: ComponentProps<typeof WatchDescription>['extended'];
  } | null;
  // descriptionHeader は、説明のカードの先頭に足す、再生元ごとの情報。説明がなくても出す (#2835)。
  descriptionHeader?: ReactNode;
  // autoCaptionsControl は、字幕の自動生成の状態と、生成を頼む操作。生成できない再生元では渡さない。
  autoCaptionsControl?: AutoCaptionsControl | null;
  // menuItems は、見出しの横の三点のメニューに足す、再生元ごとの項目 (Menu.Item)。
  menuItems?: ReactNode;
  // guide は、録画の局と放送の時間。渡されたときだけ、放送当時の同じ局の番組表のタブを足す。録画とライブラリのファイルの再生が渡す。
  guide?: (GuideRecording & { serviceId: string }) | null;
  artwork: string | null;
  // previewUrl は、シークバー用のプレビュー画像。なければ null。
  previewUrl: string | null;
  // transcoding と videoFormat は、経路の選び方 (設計書 7.1)。inheritCap は、ほかの画面で下げた段階の上限を引き継ぐか (#1513)。
  transcoding: Transcoding;
  videoFormat: VideoFormat;
  inheritCap: boolean;
  // streamUrl は、変換の経路で流す配信。hlsUrl は、kyusu の仮想 HLS。まだ読めなければ null。
  streamUrl: string;
  hlsUrl: string | null;
  // audios は、番組の音声の構成。分からなければ null で、プレイヤーに任せる。
  audios: readonly (ProgramAudio & StreamAudio)[] | null;
  // duration は、シークバーの長さ (秒)。seekLimit は、シークできる所。インデックスを作っている間は、長さより手前になる。
  duration: number;
  seekLimit: number;
  // opening は、開いた位置。initialSeek は、URL で位置を渡されて開いたときの、読み始めた位置。
  opening: CmOpening;
  initialSeek: number | null;
  // initial は、最初に読み始める位置。clampSeek、restartFrom、endKnown は、useVodTimeline に渡す。clampSeek の既定は、
  // 0 からシークできる所 (seekLimit) まで。
  initial: number;
  clampSeek?: (seconds: number) => number;
  restartFrom?: (seconds: number) => number;
  endKnown?: boolean;
  // growing は、再生元の終わりが伸びているか (録画中、放送中)。早回しを端の手前で止め、デコードが追いつかなければ段階を下げる。
  growing: boolean;
  // pauseAtEnd は、終わりまで再生したら、次へ進まずに止めるか。タイムシフトのバッファは、番組の後も続いているので止める。
  pauseAtEnd?: boolean;
  // clockAt は、再生の位置に当たる放送時刻。分からなければ null。
  clockAt: (seconds: number) => number | null;
  // shareSeconds は、共有する URL に入れる位置。既定は、再生の位置。
  shareSeconds?: (seconds: number) => number;
  // bands は、シークバーに重ねる、再生元の帯とマーク (途切れた区間、インデックスを作っている所など)。
  bands: readonly SeekBand[];
  // cmSections は、CM とみなした区間。CM を扱わない再生元は null。
  cmSections: readonly CmSection[] | null;
  // jikkyo は、実況の過去ログ (設計書 7.4)。実況のチャンネルがなければ null。
  jikkyo: {
    // url は、過去ログ。まだ読めなければ null。
    url: string | null;
    // live は、録画中の追っかけ再生で流すリアルタイムのコメント (#667)。
    live: RecordedJikkyoLive | null;
    // others は、同じエピソードの別の放送の過去ログ (#1361)。
    others: string | null;
    // nicolog は、上映会のコメント (#1363)。設定でオプトインしていれば読む。
    nicolog: { url: string; cmSections: readonly CmSection[] } | null;
    // growing は、過去ログの時間帯がまだ伸びるか (#1910)。
    growing: boolean;
    // recordedFrom と gaps は、一覧の時刻を放送時刻で出すための録り始めと途切れた区間。録り始めが分からなければ null。
    recordedFrom: string | null;
    gaps: ComponentProps<typeof RecordedJikkyoList>['gaps'];
  } | null;
  // autoCaptions は、自動生成した字幕 (#1682)。再生の位置で渡す。
  autoCaptions: readonly AutoCaption[];
  // remote は、ほかの端末から操作させるか (#459)。
  remote: boolean;
  // topBitrate は、画質を自動で上げるときに比較する、オリジナルのビットレート。分からなければ null。
  topBitrate: number | null;
  // streamInfo は、右の欄の「情報」に添える、再生元ごとの値 (#828)。
  streamInfo: Pick<ComponentProps<typeof StreamInfo>, 'average' | 'recordedKinds' | 'transport'>;
  // recordingId は、キャプチャに添える録画 (#457)。録画でなければ null。
  recordingId: string | null;
  // libraryFile は、キャプチャに添えるライブラリのファイルの ID (#2931)。ライブラリのファイルでなければ省くか null。
  libraryFile?: string | null;
  // stop は、スリープタイマーと「再生を停止」のキーで、プレイヤーを閉じて移る先へ移る (#1426)。
  stop: () => void;
  // initialSleep は、開いたときのスリープタイマーの選択。省くと、切った状態から始める。onSleepChange は、選択が変わったら呼ぶ。
  // どちらも、次のエピソードへ移った後もタイマーを続けるのに使う (#3273)。
  initialSleep?: SleepSelection | undefined;
  onSleepChange?: (sleep: SleepSelection) => void;
  // onNextEpisode は、録ってある次のエピソードの再生へ移る (#3273)。録っていなければ undefined。
  onNextEpisode?: (() => void) | undefined;
  // endScreen は、終わりまで再生して止まっている間、映像に重ねるもの (#3273)。もう一度再生するか、シークしたら外す。
  endScreen?: ReactNode;
  // side は、右の欄の下に足す、再生元ごとの部品。
  side?: ReactNode;
  // dataBroadcast は、データ放送 (設計書 7.4) を出せる再生元か (#2270)。HD の映像で、サーバーの配信のときだけ出す。
  dataBroadcast?: boolean;
  // streamFrom は、端末に保存した録画を、指定した位置から読ませる URL を返す。この端末でデコードする経路は、
  // 映像の要素がシークできないので、ファイルを切り出して読み直す (#2166)。
  streamFrom?: (seconds: number) => Promise<ResolvedStream>;
  // local は、端末に保存した録画か (設計書 7.8)。サーバーを読まず、プレイヤーの設定はその場限りにする。
  // 映像は、保存したファイルを Range で読むので、映像の要素が自分でシークする。
  local?: boolean;
};

// VodPlayerApi は、再生元ごとの部品 (位置の保存など) に渡す、プレイヤーの今の様子。
export type VodPlayerApi = {
  media: PlayerMedia | null;
  currentPosition: () => number;
  paused: boolean;
  // seek は、利用者の操作と同じく、指定の位置に移る。移った先が CM の中でも、自動では飛ばさない。
  seek: (target: number) => void;
};

// VodSettings は、VodPlayer が使うプレイヤーの設定 (字幕と実況の出し入れ、実況のコメントの見た目、字幕の見た目)。
// muteUser は、実況のコメントを書いたユーザーをミュートする。使えなければ null で、メニューに出さない。
export type VodSettings = Pick<
  ReturnType<typeof usePlayerSettings>,
  | 'captionsEnabled'
  | 'setCaptionsEnabled'
  | 'jikkyoEnabled'
  | 'setJikkyoEnabled'
  | 'commentSources'
  | 'comments'
  | 'captions'
> & { muteUser: ((userId: string) => void) | null };

// VodPlayerProps は、VodPlayer が受け取るもの。children は、再生元ごとの部品 (位置の保存など) を、プレイヤーの様子から描く。
type VodPlayerProps = {
  source: VodSource;
  children?: (api: VodPlayerApi) => ReactNode;
};

// VodPlayer は、録画型の再生元を再生する。プレイヤーの設定は、端末をまたいで同期する設定 (設計書 9.1) を使う。
// 端末に保存した録画では、サーバーを読まないので、その場限りの設定を使う。
export function VodPlayer(props: VodPlayerProps) {
  return props.source.local === true ? (
    <LocalVodPlayer {...props} />
  ) : (
    <SyncedVodPlayer {...props} />
  );
}

// SyncedVodPlayer は、端末をまたいで同期する設定で再生する。
function SyncedVodPlayer(props: VodPlayerProps) {
  const settings = usePlayerSettings();

  return <VodPlayerBody {...props} settings={settings} />;
}

// localCaptionSettings は、その場限りの設定で使う字幕の見た目。文字スーパーを出し、放送の指定どおりに描く。
const localCaptionSettings: VodSettings['captions'] = {
  superimposeLive: true,
  superimposeRecorded: true,
  ...defaultCaptionStyle,
};

// LocalVodPlayer は、その場限りの設定で再生する。字幕と実況は出しておき、切り替えはこのページの間だけ保つ。
function LocalVodPlayer(props: VodPlayerProps) {
  const [captionsEnabled, setCaptionsEnabled] = useState(true);
  const [jikkyoEnabled, setJikkyoEnabled] = useState(true);
  const settings: VodSettings = {
    captionsEnabled,
    setCaptionsEnabled: (enabled) => setCaptionsEnabled(enabled),
    jikkyoEnabled,
    setJikkyoEnabled: (enabled) => setJikkyoEnabled(enabled),
    commentSources: [],
    comments: defaultCommentSettings,
    // ミュートの一覧はサーバーに保存するので、使えない。
    muteUser: null,
    captions: localCaptionSettings,
  };

  return <VodPlayerBody {...props} settings={settings} />;
}

// VodPlayerBody は、受け取った設定で、録画型の再生元を再生する。
function VodPlayerBody({ source, children, settings }: VodPlayerProps & { settings: VodSettings }) {
  const { t } = useTranslation();
  const zone = useTimeZone();
  const local = source.local === true;
  // shell は、再生元によらないプレイヤーの外側。別のウィンドウに出している間は、このページが隠れても、実況のコメントなどを描き続ける (設計書 7.5)。
  const shell = usePlayerShell();
  const {
    mediaRef,
    media,
    setMedia,
    visible,
    fullscreen,
    overlaid,
    controls,
    videoState,
    showFlash,
  } = shell;
  const playback = usePlaybackRoute(source.transcoding, source.videoFormat, {
    inheritCap: source.inheritCap,
  });
  const { route, choices, quality, setQuality } = playback;
  // decoding は、ブラウザの中でデコードする経路か。この経路の映像の要素は自分でシークできないので、
  // シークしたときと、止めた後に再開するときは、その位置から配信を読み直す (設計書 7.2、#2166)。
  const decoding = route.kind === 'decode';
  // remuxing は、ブラウザの中で HEVC を詰め替える経路か。再生しながら裏でもう 1 本 4K の映像をデコードできない端末があると見込んで、
  // 裏で読み込んで切り替えることはしない。
  const remuxing = route.kind === 'remux';
  // selfSeeking は、端末に保存した録画で、映像の要素が自分でシークする経路か。変換のプレイヤーだけが、ファイルの途中から読める。
  const selfSeeking = local && !decoding && !remuxing;
  const hls = route.kind === 'kyusu';
  const {
    captionsEnabled: captions,
    setCaptionsEnabled: setCaptions,
    jikkyoEnabled,
    commentSources,
    setJikkyoEnabled,
    comments: commentSettings,
    muteUser,
    captions: captionSettings,
  } = settings;
  const { duration } = source;
  // clampSeek は、シークの行き先を、シークできる範囲に収める。
  const clampSeek =
    source.clampSeek ?? ((seconds: number) => Math.min(Math.max(seconds, 0), source.seekLimit));
  const timeline = useVodTimeline({
    streamUrl: source.streamUrl,
    media,
    mediaRef,
    convert: route.kind === 'convert' || decoding || remuxing,
    hls,
    // 端末に保存した録画は、変換の経路では映像の要素が自分でシークし、この端末でデコードする経路と詰め替える経路では切り出して読み直す。
    native: selfSeeking,
    local,
    ...(local && !selfSeeking && source.streamFrom !== undefined
      ? { resolve: source.streamFrom }
      : {}),
    // この端末でデコードする経路と詰め替える経路は、裏で読み込んで切り替えないので、配信が止まる前の通知でも、すぐ読み直す。
    handover: !decoding && !remuxing,
    initial: source.initial,
    duration,
    clampSeek,
    ...(source.restartFrom === undefined ? {} : { restartFrom: source.restartFrom }),
    ...(source.endKnown === undefined ? {} : { endKnown: source.endKnown }),
  });
  const {
    stream,
    hlsStream,
    position,
    positionRef,
    currentPosition,
    restartAt,
    jumpTo,
    retry,
    error,
  } = timeline;
  // 別のウィンドウから戻した映像は、フレームの通知が止まったままになるので、今の位置から読み直す (#2611)。
  // エラーで止まっている間は、「再試行」に任せる。
  usePictureInPictureReturn(shell.pip.container !== null, () => {
    if (error === null) {
      restartAt(positionRef.current);
    }
  });
  const [seeking, setSeeking] = useState<number | null>(null);
  // cm は、CM とみなした区間 (#479) の帯と、飛ばすボタンと、自動で飛ばす判定 (#1512)。CM を扱わない再生元では、区間がない。
  const cm = useCmSkip({
    sections: source.cmSections ?? [],
    media,
    mediaRef,
    framePosition: (time) =>
      hls || selfSeeking ? hlsStream.framePosition(time) : stream.framePosition(time),
    jumpTo,
    currentPosition,
    scrubbing: seeking !== null,
    showFlash,
    opening: source.opening,
    initialSeek: source.initialSeek,
  });
  // seek は、利用者の操作で、指定の位置に移る。skip は、今の位置から相対に移り、CM を飛んだら true を返す。
  // 自分でシークしたら、聞き直し (#2614) をやめる。シークバー、長押しのシーク、ダブルタップ、キー、ほかの端末は、どれもここを通る。
  const replay = useReplaySlowly(position);
  const seek = (target: number) => {
    replay.cancel();
    cm.seek(target);
  };
  const skip = (seconds: number) => {
    replay.cancel();

    return cm.skip(seconds);
  };
  // captionTrack は、出す字幕の種類 (#1682)。既定は放送の字幕にし、選んだ種類は端末ごとに保存する (#2835)。
  const [captionTrack, setCaptionTrack] = useState(() => loadCaptionTrack(browserStorage()));
  const chooseCaptionTrack = (track: CaptionTrack) => {
    setCaptionTrack(track);
    saveCaptionTrack(browserStorage(), track);
  };
  const hasAutoCaptions = source.autoCaptions.length > 0;
  const autoCaptionsShown = captions && hasAutoCaptions && captionTrack === 'auto';
  // captionTrackChoosable は、字幕の履歴の上で種類を選べるか。自動生成の字幕がまだなくても、一度頼んでいれば、
  // 「自動生成」の側で、生成の進み具合や、できなかった理由を見られるようにする。
  const autoCaptionsControl = source.autoCaptionsControl ?? null;
  const captionTrackChoosable =
    hasAutoCaptions ||
    (autoCaptionsControl !== null && autoCaptionsControl.status.state !== 'NOT_GENERATED');
  const autoTrackListed = captionTrackChoosable && captionTrack === 'auto';
  // 実況は、チャンネルがあるときだけボタンを出す。実況を切っている間は、過去ログを読まない。
  const jikkyoSource = source.jikkyo;
  const jikkyoOn = jikkyoSource !== null && jikkyoEnabled;
  const jikkyo = useRecordedJikkyo(
    jikkyoOn ? jikkyoSource.url : null,
    currentPosition,
    visible,
    jikkyoOn ? jikkyoSource.live : null,
    commentSettings,
    jikkyoOn ? jikkyoSource.others : null,
    // 上映会のコメントは、設定でオプトインしているときだけ読む。
    jikkyoOn && commentSources.includes('NICOLOG') ? jikkyoSource.nicolog : null,
    jikkyoSource?.growing ?? false,
  );
  // listedCount は、再生位置までに流れた過去ログの数 (#489)。一覧は、この数が変わったときだけ作り直す。
  const listedCount = jikkyoListedCount(jikkyo.comments, position, jikkyo.offset);
  // partBands は、実況のコメントから見つけた番組の区切りのマーク (#1358)。
  const partBands = jikkyoPartBands(t, jikkyo.ownComments, jikkyo.offset);
  // 実況の過去ログの読み込み具合は、実況のボタンのツールチップで示す。
  const jikkyoLabel = recordedJikkyoLabel(t, jikkyo.state);
  // streamMeter は、右のカラムの「情報」に出す、届いた映像のビットレートと放送の形式をバッファに保持する (#828)。
  const streamMeter = useStreamMeter(playback.current);
  // 仮想サラウンド (#454)。5.1ch の番組を、ブラウザの中での変換か詰め替えで見ているときだけ使える。
  const surroundAvailable =
    (route.kind === 'convert' || remuxing) && isSurroundAudio(source.audios);
  useVirtualSurround(media, surroundAvailable);
  // captionHistory は、字幕の履歴 (#450) と、キャプチャに書き込む今の字幕の文 (#458)。
  const captionHistory = useRecordedCaptions(currentPosition, !local);
  // autoCaptionEntries は、「自動生成」を選んでいる間に、放送の字幕の代わりに履歴に並べる字幕。
  const autoCaptionEntries = useAutoCaptionEntries(
    source.autoCaptions,
    currentPosition,
    autoTrackListed,
  );
  // changeQuality は、画質を変え、それまでの位置から続ける。
  const changeQuality = (next: string) => {
    restartAt(positionRef.current);
    setQuality(next);
  };
  // 映像だけの遅れを飛び直しで修正する (#1513)。デコードが追いつかなければ、画質が「自動」の間は段階を下げ、それまでの位置から続ける。
  // 段階を下げるのは、終わりが伸びている再生元 (録画中の追っかけ再生と、放送中の番組) でだけ。
  const adaptive = useAdaptiveQuality(
    media,
    {
      automatic: playback.automatic,
      lowerAvailable: playback.lowerAvailable,
      // この端末でデコードする経路が間に合わなければ、ほかの経路へ移し、それまでの位置から続ける。
      abandonDecode: () => {
        const abandoned = playback.abandonDecode();
        if (abandoned) {
          restartAt(positionRef.current);
        }

        return abandoned;
      },
      stepDownForDecode: () => {
        const next = playback.stepDownForDecode();
        if (next !== null) {
          restartAt(positionRef.current);
        }

        return next;
      },
      current: playback.current,
      networkLadder: playback.networkLadder,
      setNetworkStep: (name) => {
        restartAt(positionRef.current);
        playback.setNetworkStep(name);
      },
    },
    {
      stepDown: source.growing,
      pictureInPicture: shell.pip.container !== null,
      // 先に読むので、受け取りの速さで余裕を確認して上げる。終わりが伸びている間は、端に追いつくと伸びるのを待つので、終わりがない。
      network: {
        mode: 'rate',
        convert: route.kind === 'convert' || remuxing,
        topBitrate: source.topBitrate,
        ends: !source.growing,
      },
    },
  );
  // 音声は、経路ごとのメニューで選び、画質を変えても同じ音声を保つ。kyusu の音声を変えるときも、それまでの位置から続ける。
  const audio = usePlayerAudio(route, source.audios, () => restartAt(positionRef.current));
  // dataStart は、データ放送の配信を読み始めた位置と、読み直した回数。データ放送を受け取っていない間は、今の位置に
  // 合わせておき、受け取り始めたら今の位置から読む。シークして位置が飛んだら、その位置から読み直す (#2270)。
  // 読み直した回数を URL の fragment に入れ、同じ位置へ戻ったときも読み直させる。
  const [dataStart, setDataStart] = useState({ at: source.initial, loads: 0 });
  const lastPosition = useRef(source.initial);
  const dataBroadcastAvailable =
    source.dataBroadcast === true && !local && source.videoFormat === 'HD';
  // dataBroadcast は、データ放送 (設計書 7.4)。配信は等速より速く届くので、読み始めた位置からの放送時刻の経過に
  // 合わせて文書に渡す。放送時刻が分からない再生元では、再生位置の差で数える。
  // 録画の文書は過ぎた放送のものなので、双方向の通信と選局はさせない。
  const dataBroadcast = useDataBroadcastFeature({
    source: dataBroadcastAvailable
      ? {
          url: `${vodDataBroadcastURL(source.streamUrl, dataStart.at)}#${dataStart.loads}`,
          serviceId: null,
          elapsed: () => {
            const position = currentPosition();
            const now = source.clockAt(position);
            const from = source.clockAt(dataStart.at);

            return now === null || from === null ? position - dataStart.at : (now - from) / 1000;
          },
        }
      : null,
    receiving: visible && error === null,
    mediaRef,
    ipEnabled: false,
    handlers: { onTune: () => false, onSelectAudio: audio.selectComponent },
    showFlash,
    pipWindow: shell.pip.window,
  });
  // データ放送を受け取っていない間は位置に合わせ、シークで飛んだら読み直す (上の dataStart)。
  // dataBroadcast の状態を読むので、その宣言より後に置く。受け取りを止めたときも、今の位置に合わせる。
  useEffect(() => {
    const previous = lastPosition.current;
    lastPosition.current = position;
    if (position < previous - 1 || position > previous + dataJumpSeconds) {
      // oxlint-disable-next-line react/set-state-in-effect -- 再生位置の動きに応えて、データ放送を読み始める位置を決め直すため (#2626)
      setDataStart((current) => ({ at: position, loads: current.loads + 1 }));
    } else if (dataBroadcast.state === 'off') {
      // oxlint-disable-next-line react/set-state-in-effect -- 受け取っていない間は、再生位置の動きに合わせて読み始める位置を進めるため (#2626)
      setDataStart((current) => ({ at: position, loads: current.loads }));
    }
  }, [position, dataBroadcast.state]);
  // 再生速度は、video の要素を作り直したときにも当て直す。早回し (#1572) の間は、選んだ速さより速く再生する。
  // 選んだ速さは端末ごとに保存し、次に開いたときも使う (#2615)。
  const [chosenRate, setRate] = useState(() => loadPlaybackRate(browserStorage()));
  // chooseRate は、利用者が選んだ速さにし、保存する。設定のメニューとキーは、どちらもここを通る。
  // 聞き直し (#2614) の間に選んだら、聞き直しをやめて、選んだ速さにする。聞き直しや早回しの間だけの速さは、ここを通らないので保存しない。
  const chooseRate = (next: number) => {
    replay.cancel();
    setRate(next);
    savePlaybackRate(browserStorage(), next);
  };
  // stepRate は、選択肢の 1 つ速い速さか遅い速さにし、その速さを映像の上に短く出す。端でも今の速さを出す。
  const stepRate = (direction: 1 | -1) => {
    const next = stepPlaybackRate(chosenRate, direction);
    chooseRate(next);
    showFlash(t('player.flash.playbackRate', { rate: next }));
  };
  // この端末でデコードする経路も、音程を保ったまま速さを変えられる (#2884)。
  const rate = chosenRate;
  const fastForward = useFastForward(rate, { growing: source.growing, position, duration });
  // 聞き直し (#2614) の区間の中では、ゆっくり再生する。早回しを押している間は、早回しを優先する。
  const slow = !fastForward.active && replaying(replay.range, position);
  const playbackRate = slow ? replayRate(rate) : fastForward.playbackRate;
  useEffect(() => {
    if (media !== null) {
      // 聞き直しは、戻るシークで映像を読み直す経路がある。読み込みは、速さを既定の速さに戻すので、既定の速さもゆっくりにしておく。
      // oxlint-disable-next-line react/immutability -- DOM の要素は書き換えて使うもので、effect や操作の処理の中で書き換えているため (#2626)
      media.defaultPlaybackRate = slow ? playbackRate : rate;
      media.playbackRate = playbackRate;
    }
  }, [rate, slow, playbackRate, media, stream.url, hlsStream.loads]);
  // 早回しと聞き直しの間は、その間ずっと、速さを映像の上に出しておく。
  const shownFlash = fastForward.active
    ? t('player.flash.fastForward', { rate: playbackRate })
    : slow
      ? t('player.flash.replaySlowly', { rate: playbackRate })
      : shell.flash;
  const capture = useCapture({
    crop: shell.crop,
    frameRef: shell.playerBoxRef,
    media: () => mediaRef.current,
    serviceName: source.serviceName,
    programName: source.program.name,
    captureTime: () => source.clockAt(currentPosition()) ?? Date.now(),
    recordingId: source.recordingId,
    libraryFile: source.libraryFile ?? null,
    ...(source.recordingId === null && (source.libraryFile ?? null) === null
      ? {}
      : { position: currentPosition }),
    caption: captionHistory.currentCaption,
    upload: !local,
    showFlash,
  });
  const saveCapture = async () => {
    if ((await capture.capture('save')) === 'saved') {
      showFlash(t('player.flash.captured'));
    }
  };
  // commentOffsetCommands は、実況のコメントの位置 (#1357) の操作。変えたら、ずらした量を映像の上に短く出す。
  const commentOffsetCommands = useCommentOffsetCommands((ms) =>
    showFlash(t('player.flash.commentOffset', { seconds: formatCommentOffset(ms) })),
  );
  const shareSeconds = source.shareSeconds ?? ((seconds: number) => seconds);
  // commands は、この画面で今使える操作 (#809)。キー、OS のメディア操作、ほかの端末からの操作は、どれもここから呼ぶ。
  const { copyPositionUrl, restart, ...seekCommands } = shell.seekCommands({
    skip,
    seekTo: seek,
    currentPosition: () => shareSeconds(currentPosition()),
    retry,
  });
  const commands: PlayerCommands = {
    ...shell.commands,
    ...seekCommands,
    restart,
    // 端末に保存した録画の位置は、ほかの端末では開けないので、共有しない。
    ...(local ? {} : { copyPositionUrl }),
    // シークできない間は、聞き直し (#2614) を出さない。
    ...(source.seekLimit <= 0
      ? {}
      : {
          replaySlowly: () => {
            // 区間は、シークできる範囲に収めた後の、実際に戻る位置から数える。
            const from = clampSeek(currentPosition() - replayBackSeconds);
            replay.start(from);
            cm.seek(from);
          },
        }),
    playbackRateUp: () => stepRate(1),
    playbackRateDown: () => stepRate(-1),
    ...(jikkyoOn ? commentOffsetCommands : {}),
    toggleCaptions: () => setCaptions(!captions),
    ...(jikkyoSource === null ? {} : { toggleJikkyo: () => setJikkyoEnabled(!jikkyoEnabled) }),
    capture: () => void saveCapture(),
    selectAudio: audio.remote.select,
    ...(source.onNextEpisode === undefined ? {} : { nextEpisode: source.onNextEpisode }),
    stop: source.stop,
    ...dataBroadcast.commands,
  };
  // seekLabel は、シークバーと滑らせている間の吹き出しに出す、経過時間と放送時刻。
  const seekLabel = (value: number) => {
    const at = source.clockAt(value);

    return at === null
      ? formatDuration(value)
      : `${formatDuration(value)} (${formatClock(at, zone)})`;
  };
  const inputs = usePlayerInputs(shell, commands, {
    // タッチで映像の左右の 3 分の 1 をダブルタップすると、10 秒戻るか進む (#452)。CM を飛んだら、シークの結果は出さない。
    onDoubleTap: (side) => {
      if (!skip(side === 'left' ? -10 : 10)) {
        showFlash(t(side === 'left' ? 'player.flash.seekBackward' : 'player.flash.seekForward'));
      }
    },
    // 映像を長押ししたまま横に滑らせて、再生位置を動かす (#1601)。離したら、自分でシークしたものとして扱う。
    slideSeek: {
      enabled: source.seekLimit > 0,
      range: () => ({ position: currentPosition(), duration }),
      onScrub: (value) => setSeeking(value === null ? null : Math.min(value, source.seekLimit)),
      onCommit: (target) => {
        setSeeking(null);
        seek(target);
      },
      onCancel: () => setSeeking(null),
    },
    ...(source.initialSleep === undefined ? {} : { sleep: source.initialSleep }),
  });
  const { sleep, scrub } = inputs;
  const notifySleep = useEffectEvent((next: SleepSelection) => source.onSleepChange?.(next));
  useEffect(() => {
    notifySleep({ choice: sleep.choice, deadline: sleep.deadline });
  }, [sleep.choice, sleep.deadline]);
  // player は、プレイヤーの今の状態 (#811)。タブの題名、OS のメディア操作、ほかの端末は、どれもこれを読む。
  const player = {
    kind: source.kind,
    target: source.target,
    serviceName: source.serviceName,
    program: source.program,
    artwork: source.artwork,
    paused: videoState.paused,
    position,
    duration,
    playbackRate,
    volume: videoState.volume,
    muted: videoState.muted,
    audios: audio.remote.choices,
    audio: audio.remote.selected,
    dataBroadcast: dataBroadcast.enabled,
    keyGroups: [...dataBroadcast.keyGroups],
  } satisfies PlayerSnapshot;
  usePlayerPresence(
    player,
    commands,
    source.remote && source.kind === 'RECORDING' && media !== null
      ? { ...player, kind: 'RECORDING' }
      : null,
  );

  // 終わりまで再生したら、次へ進まずに止める。終わりが伸びている間は止めない。
  const pauseAtEnd = source.pauseAtEnd === true && !source.growing;
  useEffect(() => {
    if (pauseAtEnd && position >= duration && media !== null && !media.paused) {
      media.pause();
    }
  }, [pauseAtEnd, position, duration, media]);

  const shown = seeking ?? position;
  const shownClock = source.clockAt(shown);
  // skipButton は、いま再生している CM の中で出す、区間の終わりへ飛ばすボタン (#1300)。
  const skipButton = seeking === null && cm.button(position, controls.visible);
  const controlBar = (
    <PlayerControls
      visible={controls.visible}
      seek={
        <SeekBar
          // CM の帯を先に並べ、途切れた位置のマークを上に重ねる。
          bands={[...cm.bands, ...source.bands, ...partBands]}
          duration={duration}
          value={shown}
          previewUrl={source.previewUrl}
          label={seekLabel}
          onChange={(value) => setSeeking(Math.min(value, source.seekLimit))}
          onChangeEnd={(value) => {
            setSeeking(null);
            seek(value);
          }}
        />
      }
      start={
        <>
          <PlayButton video={videoState} commands={commands} />
          <SeekStepButtons commands={commands} onFastForward={fastForward.setHeld} />
          {/* 狭い画面 (スマートフォン) では、再生位置を出す幅を空けるため、ミュートのボタンを外す。本体の音量キーで操作できる。 */}
          <VolumeControl video={videoState} commands={commands} optional />
        </>
      }
      status={
        <PositionStatus
          position={formatDuration(shown)}
          rest={`${duration > 0 ? ` / ${formatDuration(duration)}` : ''}${
            shownClock === null ? '' : ` · ${formatClock(shownClock, zone)}`
          }`}
          // 伸び続けている再生では再生位置を押すと、最新の位置へ移る (#2904)。行き先はシークできる範囲に収め、
          // 今の位置より先のときだけ移る。シークできない間は、押せる所にしない。
          onLatest={
            source.growing && source.seekLimit > 0
              ? () => {
                  const target = clampSeek(latestPosition(duration));
                  if (currentPosition() < target) {
                    seek(target);
                  }
                }
              : undefined
          }
        />
      }
      end={
        <>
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
            label={jikkyoLabel}
            icon={MessageSquareText}
            active={jikkyoEnabled}
          />
          <CommandButton
            commands={commands}
            command="toggleDataBroadcast"
            label={t('player.dataBroadcast')}
            icon={Tv}
            active={dataBroadcast.enabled}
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
            <QualitySelect
              choices={choices}
              quality={quality}
              current={playback.current}
              currentCodec={playback.currentCodec}
              hint={adaptive.hint}
              onChange={changeQuality}
            />
            {audio.menu}
            <CaptionTrackSelect
              available={hasAutoCaptions}
              value={captionTrack}
              onChange={chooseCaptionTrack}
            />
            <RateSelect value={chosenRate} onChange={chooseRate} />
            {commands.replaySlowly !== undefined && (
              <Button variant="default" size="xs" onClick={commands.replaySlowly}>
                {t('player.commands.replaySlowly')}
              </Button>
            )}
            <CropSelect value={shell.crop} onChange={shell.setCrop} />
            <NormalizeVolumeToggle />
            <AudioDelaySetting />
            {jikkyoOn && <CommentOffsetSetting />}
            <SleepTimerSelect timer={sleep} />
            {surroundAvailable && <VirtualSurroundToggle />}
          </SettingsButton>
          <PlayerToolButtons
            shell={shell}
            commands={commands}
            capture={capture}
            dataBroadcast={dataBroadcastAvailable}
          />
        </>
      }
    />
  );
  const playedToEnd = usePlayedToEnd(media, currentPosition, duration, source.growing);
  // underlay は、CM を飛ぶ間の蓋 (#1512) より下に重ねるもの。データ放送を出すと、映像はデータ放送の層の中へ移るので、
  // 蓋をその層より上に重ねて、小さなウィンドウの中の映像も隠す。自動生成の字幕も、放送の字幕と同じく、蓋を出している間は見せない。
  const underlay = (
    <>
      {autoCaptionsShown && (
        <PositionedAutoCaptionOverlay captions={source.autoCaptions} clock={currentPosition} />
      )}
      {dataBroadcast.layer}
    </>
  );
  const overlay = (
    <>
      {jikkyo.overlay}
      <PlayerFeedback
        shell={shell}
        flash={shownFlash}
        notice={adaptive.notice}
        scrub={
          scrub === null
            ? null
            : { seconds: scrub, label: seekLabel(scrub), previewUrl: source.previewUrl }
        }
        receiving={
          dataBroadcast.receiving && (
            <PlayerNotice loading>{t('player.dataBroadcastReceiving')}</PlayerNotice>
          )
        }
        loadingHidden={error !== null}
      />
      {skipButton}
      {playedToEnd && error === null && source.endScreen}
      <PlayerErrorOverlay shell={shell} error={error} onRetry={retry} />
      {/* 全画面と別のウィンドウでは、映像の下が見えないので、データ放送のリモコンを映像に重ねる (#435)。 */}
      {overlaid && dataBroadcast.enabled && (
        <DataBroadcastRemoteOverlay
          state={dataBroadcast.state}
          receiving={dataBroadcast.receiving}
          keyGroups={dataBroadcast.keyGroups}
          onPress={(key) => runCommand(commands, 'pressKey', key)}
        />
      )}
    </>
  );
  const playerBox = (
    // データ放送を出している間は、映像の上のクリックとダブルクリックを、データ放送の操作に譲る。
    <PlayerBox
      shell={shell}
      inputs={inputs}
      clickToPlay={!dataBroadcast.enabled}
      doubleClickFullscreen={!dataBroadcast.enabled}
    >
      {(route.kind === 'convert' || remuxing) && (
        <TsPlayer
          key={route.kind}
          engine={route.kind === 'convert' ? 'convert' : 'remux'}
          // 端末に保存した録画は、ファイルをそのまま読む。読み直すたびに fragment を変え、TsPlayer に読み直させる。
          url={selfSeeking ? `${source.streamUrl}#${hlsStream.loads}` : stream.url}
          handover={!local && !remuxing && timeline.handover}
          keepPaused
          mediaRef={mediaRef}
          onMedia={setMedia}
          controls={controlBar}
          // 自動生成した字幕を出している間は、放送の字幕を重ねない。
          captions={captions && !autoCaptionsShown}
          superimpose={captionSettings.superimposeRecorded}
          captionStyle={captionSettings}
          crop={shell.shownCrop}
          brightness={inputs.brightness}
          onCaptionText={captionHistory.onCaptionText}
          onLoaded={timeline.onConvertLoaded}
          {...(local ? {} : { handoverTarget: stream.handoverTarget })}
          onError={timeline.onError}
          onState={timeline.onConvertState}
          onAudio={audio.onAudio}
          // 詰め替えでは鳴らせない音声なら、鳴らせる kyusu に移し、それまでの位置から続ける。
          onUnsupportedAudio={() => {
            if (playback.abandonRemux()) {
              restartAt(positionRef.current);
            }
          }}
          onReading={(reading) => {
            streamMeter.onReading(reading);
            adaptive.network.onReading(reading);
          }}
          audio={audio.playerAudio}
          underlay={underlay}
          overlay={overlay}
          coverRef={cm.coverRef}
        />
      )}
      {decoding && (
        <DecodePlayer
          url={stream.url}
          keepPaused
          mediaRef={mediaRef}
          onMedia={setMedia}
          controls={controlBar}
          captions={captions && !autoCaptionsShown}
          superimpose={captionSettings.superimposeRecorded}
          captionStyle={captionSettings}
          crop={shell.shownCrop}
          brightness={inputs.brightness}
          onCaptionText={captionHistory.onCaptionText}
          onLoaded={timeline.onConvertLoaded}
          onError={timeline.onError}
          onState={timeline.onConvertState}
          onFallback={adaptive.decodeFallback}
          onReading={streamMeter.onReading}
          onResume={() => restartAt(positionRef.current)}
          onAudio={audio.onAudio}
          audio={audio.playerAudio}
          underlay={underlay}
          overlay={overlay}
          coverRef={cm.coverRef}
        />
      )}
      {route.kind === 'kyusu' && (
        <HlsPlayer
          // 読み直すたびに URL を変え、hls.js を作り直す。fragment は、サーバーへは送られない。
          url={
            source.hlsUrl === null
              ? null
              : `${hlsURL(source.hlsUrl, route.preset, audio.kyusuAudio)}#${hlsStream.loads}`
          }
          mediaRef={mediaRef}
          onMedia={setMedia}
          onSegment={(segment) => {
            streamMeter.onSegment(segment);
            adaptive.network.onSegment(segment);
          }}
          controls={controlBar}
          // 自動生成した字幕を出している間は、放送の字幕を重ねない。
          captions={captions && !autoCaptionsShown}
          superimpose={captionSettings.superimposeRecorded}
          captionStyle={captionSettings}
          crop={shell.shownCrop}
          brightness={inputs.brightness}
          onCaptionText={captionHistory.onCaptionText}
          live={false}
          startPosition={hlsStream.start}
          underlay={underlay}
          overlay={overlay}
          onLoaded={timeline.onHlsLoaded}
          onError={timeline.onError}
          coverRef={cm.coverRef}
        />
      )}
    </PlayerBox>
  );
  // 実況の過去ログがあれば、右のカラムで字幕の履歴と切り替えて出す。
  const commentsShown = jikkyo.comments !== null && jikkyo.comments.length > 0;

  return (
    <>
      {children?.({ media, currentPosition, paused: videoState.paused, seek })}
      <WatchLayout
        player={
          <PlayerFrame shell={shell} route={route}>
            {playerBox}
          </PlayerFrame>
        }
        info={
          <>
            <WatchHeading
              title={source.title}
              serviceName={source.serviceName}
              serviceLogoUrl={source.serviceLogoUrl}
              time={source.time}
              // ライブ視聴と同じく、操作は三点のメニューにまとめる。
              actions={
                commands.copyPositionUrl !== undefined && (
                  <Menu position="bottom-end">
                    <Menu.Target>
                      <ActionIcon variant="default" size="md" aria-label={t('live.moreActions')}>
                        <EllipsisVertical size={16} aria-hidden />
                      </ActionIcon>
                    </Menu.Target>
                    <Menu.Dropdown>
                      <Menu.Item
                        leftSection={<Share2 size={14} aria-hidden />}
                        onClick={commands.copyPositionUrl}
                      >
                        {t('player.share')}
                      </Menu.Item>
                      {source.menuItems}
                      {autoCaptionsControl !== null && (
                        <AutoCaptionsMenuItem control={autoCaptionsControl} />
                      )}
                    </Menu.Dropdown>
                  </Menu>
                )
              }
            />
            {/* エラーは、説明が長くても気づけるよう、説明のカードの上に出す (#2835)。 */}
            {error !== null && (
              <Alert color="amber" role="alert">
                <Group justify="space-between" gap="sm" wrap="nowrap">
                  <Text size="sm">{error}</Text>
                  <Button size="xs" variant="default" flex="none" onClick={retry}>
                    {t('player.retry')}
                  </Button>
                </Group>
              </Alert>
            )}
            <WatchDescription
              text={source.description?.text ?? ''}
              extended={source.description?.extended ?? []}
              header={source.descriptionHeader}
            />
          </>
        }
        // 録画した局の放送当時の番組表と、実況の過去ログのうち再生位置までに流れたもの (#489)、字幕の履歴、再生の情報 (#828)、
        // データ放送のリモコンを、見出しで切り替える。過去ログがなければ、コメントの一覧を出さない。
        panel={
          <WatchPanel
            label={t('player.sidePanel')}
            tabs={[
              ...(source.guide == null
                ? []
                : [
                    {
                      value: 'guide',
                      label: t('live.guide.tab'),
                      content: (
                        <RecordingServiceGuide
                          serviceId={source.guide.serviceId}
                          recording={source.guide}
                          height={watchCommentsHeight}
                        />
                      ),
                    },
                  ]),
              ...(commentsShown && jikkyo.comments !== null
                ? [
                    {
                      value: 'jikkyo',
                      label: t('jikkyo.toggle'),
                      content: (
                        <RecordedJikkyoList
                          comments={jikkyo.comments}
                          count={listedCount}
                          offset={jikkyo.offset}
                          recordedFrom={jikkyoSource?.recordedFrom ?? null}
                          gaps={jikkyoSource?.gaps ?? []}
                          // 全画面の間は一覧が見えないので、コメントが届いても描き直さない。
                          frozen={fullscreen.active}
                          {...(muteUser === null ? {} : { onMuteUser: muteUser })}
                        />
                      ),
                    },
                  ]
                : []),
              {
                ...captionHistory.tab(
                  (entry) => {
                    const at = source.clockAt(entry.at);

                    return at === null ? formatDuration(entry.at) : formatClock(at, zone);
                  },
                  (entry) => seek(entry.at),
                  autoCaptionEntries,
                  autoTrackListed && autoCaptionsControl !== null ? (
                    <AutoCaptionsHeader control={autoCaptionsControl} />
                  ) : undefined,
                ),
                // どちらの字幕を出すかを、一覧のすぐ上で切り替えられるようにする。一覧をスクロールしても動かさない。
                header: captionTrackChoosable ? (
                  <CaptionTrackControl value={captionTrack} onChange={chooseCaptionTrack} />
                ) : undefined,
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
                    audios={source.audios}
                    {...source.streamInfo}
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
                              shown={dataBroadcast.enabled}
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
        side={source.side ?? null}
      />
    </>
  );
}
