import type { BroadcastRatesSnapshot } from './broadcastRates';
import type { AudioTracks, PlayerState, PrivateStream, Stats } from '@mpeg2toh264/player';
import type { Deinterlacer, DeinterlaceStats } from '@mpeg2toh264/yadif';
import {
  useEffect,
  useEffectEvent,
  useRef,
  type ReactNode,
  useState,
  type RefObject,
  useInsertionEffect,
} from 'react';

import { audioChoices, currentAudioChoice } from './audio';
import { brightnessStyle } from './brightness';
import { type Crop, cropStyle, isCropped, noCrop, scales } from './crop';
import { createCaptions, type Captions } from './captions';
import { defaultCaptionStyle, type CaptionStyle } from './captionStyle';
import { prefersManagedMediaSource } from './capabilities';
import { createDeinterlacer, deinterlacerCanvas, enableFilm } from './deinterlacer';
import { createLateWatch, useFieldRate } from './fieldRate';
import {
  type InterpolationRate,
  useInterpolation,
  useInterpolationRate,
} from './frameInterpolation';
import { advanceBeforeHandover } from './handoverAdvance';
import { useHDRDisplay, useHDROutput } from './hdr';
import { hdrOutputSupported } from './hdrDrawing';
import { fitMedia } from './mediaFit';
import { usePlayerCover, type PlayerCover } from './playerCover';
import type { SourcePicture, TsPlayerReading } from './streamMeter';
import { createPictureUpscaler, type PictureUpscaler } from './pictureUpscaler';
import {
  useSuperResolution,
  useSuperResolutionMethod,
  useSuperResolutionStrength,
} from './superResolution';
import type { StreamPlayer } from './remuxPlayer';
import classes from './TsPlayer.module.css';
import { createYadifInterpolation, type YadifInterpolation } from './yadifInterpolation';
import { mediaOf, type PlayerMedia } from './playerMedia';

// wasmURL は、変換に使う WebAssembly の URL。Vite にワーカーへ埋め込ませず、明示的な URL で配信して、
// ストリーミングコンパイルを効かせる (設計書 7.2)。
const wasmURL = `${import.meta.env.BASE_URL}mpeg2toh264/mpeg2toh264_wasm_bg.wasm`;

// stallTimeoutMs は、再生しているのに、映像がこれより長く進まなければ、配信が切れたとみなす時間 (#1083)。
// 変換のプレイヤーは、読むのを止めている間に接続が切れると、エラーも終わりも通知せずに待ち続けるので、映像の進みで見張る。
const stallTimeoutMs = 5_000;

// userPaused は、利用者が一時停止しているか (#2565)。再生したことがあり、止めているなら、一時停止とみなす。
// 読み込んで最初のフレームを出す前は、まだ再生していない。止めたまま読み直した読み込み (autoplay を切った) は、
// 再生していなくても、止めたままの続きとみなす。
function userPaused(video: HTMLVideoElement): boolean {
  return video.paused && !video.ended && (video.played.length > 0 || !video.autoplay);
}

type Props = {
  // url は、流す TS の URL。null なら、何も読まない。
  url: string | null;
  // engine は、MPEG-2 を変換して映すか (convert)、HEVC を詰め替えて映すか (remux)。
  engine?: 'convert' | 'remux';
  // handover は、URL が変わったときに、今の映像を流したまま裏で読み込み、映像が出てから切り替えるかどうか (#1083)。
  handover?: boolean;
  // keepPaused は、読み直す前に利用者が一時停止していたら、読み直しても止まったまま待つかどうか (#2565)。
  // 録画とタイムシフトの再生で、止めたままシークしたときに、勝手に再生を始めない。ライブは、読み直したら再生する。
  keepPaused?: boolean;
  // handoverScope は、裏で読み込んで切り替えてよい範囲。前の読み込みと範囲が違えば、handover でもすぐ読み直す (#1729)。
  // ライブ視聴で、タイムシフトのバッファとライブを行き来するのは、つなぎ直しではなくシークなので、範囲を分ける。
  handoverScope?: string;
  // mediaRef には、映している経路を入れる。画質の切り替えなどで作り直すたびに入れ替える。
  mediaRef: RefObject<PlayerMedia | null>;
  // captions は、字幕と文字スーパーを出すかどうか。
  captions: boolean;
  // superimpose は、文字スーパーを出すかどうか (#491)。captions を切っていれば、出さない。
  superimpose?: boolean;
  // captionStyle は、字幕の見た目 (#491)。
  captionStyle?: CaptionStyle;
  // crop は、L 字放送の切り抜きと表示の比率 (#496、#824)。映像と字幕をまとめて拡大する。
  crop?: Crop;
  // brightness は、映像と字幕の明るさ (#1598)。1 ならそのまま。
  brightness?: number;
  // onCaptionText は、字幕が出るたびに、その文を受け取る (#450)。字幕を出さない設定でも受け取る。
  onCaptionText?: (text: string) => void;
  // onState は、映っている組のプレイヤーの状態が変わったときに呼ぶ。続けられなくなったことは、onError で通知する。
  // ただし、裏で読み込んだ組を、失敗した後に切り替えたときは、その状態 (error) を onState で渡す。
  onState?: (state: PlayerState) => void;
  onError?: (error: Error) => void;
  // onLoaded は、最初のデータが入り、再生を始められるようになったときに呼ぶ。
  // 裏で読み込んで切り替えたときは、裏で読み込んだ映像の最初のフレームの時刻 (base) と、切り替えたときの時刻 (current) を渡す (#1728)。
  onLoaded?: (handover?: HandoverLoaded) => void;
  // handoverTarget は、裏で読み込んだ映像を、切り替える前に進める先の video の時刻を返す (#1728)。
  // base は、裏で読み込んだ映像の最初のフレームの時刻。今の映像が進んだ分だけ進め、切り替えで巻き戻らないようにする。
  // null なら進めない。
  handoverTarget?: (base: number) => number | null;
  // underlay は、映像の上で、蓋 (coverRef) の下に重ねるもの (録画のデータ放送の層)。
  underlay?: ReactNode;
  // overlay は、映像と蓋の上に重ねるもの (実況のコメント)。
  overlay?: ReactNode;
  // controls は、映像の上に重ねる操作バー。重ねたもの (overlay) より上に置き、操作を受ける。
  controls?: ReactNode;
  // onMedia は、映す経路を作ったときと、取り除いたとき (null) に呼ぶ。
  onMedia?: (media: PlayerMedia | null) => void;
  // onAudio は、番組の音声と、今どれを聞いているかが分かったとき、変わったときに呼ぶ。
  onAudio?: (tracks: AudioTracks) => void;
  // onUnsupportedAudio は、聞いている音声を、今の engine では鳴らせないと分かったときに呼ぶ (remux だけ)。
  onUnsupportedAudio?: () => void;
  // audio は、聞く音声 (audioChoices の値)。null なら、プレイヤーに任せる。
  audio?: string | null;
  // onReading は、映っている組の読み込みが進んだときに、読んだバイト数と放送の形式を受け取る (#828)。
  onReading?: (reading: TsPlayerReading) => void;
  // onBroadcastRates は、映っている組のプレイヤーが、読んだ TS の内訳と放送の時計を数えたとき、1 秒ごとに受け取る (#2665)。
  onBroadcastRates?: (rates: BroadcastRatesSnapshot) => void;
  // coverRef は、映像の上に重ねる蓋 (#1512) を出し入れする口を受け取る。
  coverRef?: RefObject<PlayerCover | null>;
  // settings は、端末ごとの設定 (フィールドごとの表示、フレームの補間、補間したフレームを出す回数の上限、映像の拡大) の代わりに使う値 (#1771)。
  // 「この端末の性能を計測」が、利用者の設定を書き換えずに、経路ごとに表示を切り替えるために使う。省いた値は、設定から読む。
  settings?: PlayerSettingsOverride;
  // onDeinterlaceStats は、yadif が統計を通知するたびに、その統計と、フィールドごとの表示をやめたかを受け取る (#1771)。
  onDeinterlaceStats?: (stats: DeinterlaceStats, fieldRateDropped: boolean) => void;
};

// HandoverLoaded は、裏で読み込んで切り替えたときに onLoaded へ渡す、切り替えた映像の時刻 (#1728)。
export type HandoverLoaded = {
  // base は、最初のフレームの時刻。
  base: number;
  // current は、切り替えたときの時刻。切り替える前に進めていれば、base より後ろになる。
  current: number;
};

// PlayerSettingsOverride は、TsPlayer が端末ごとの設定の代わりに使う値 (#1771)。
export type PlayerSettingsOverride = {
  fieldRate?: boolean;
  interpolate?: boolean;
  interpolationRate?: InterpolationRate;
  superResolution?: boolean;
  hdrOutput?: boolean;
};

// Slot は、映像を 1 本読み込むための、video と変換のプレイヤーと字幕の組。切り替えのときだけ、裏でもう 1 つ作る (#1083)。
type Slot = {
  // container は、video と字幕の canvas を入れる要素。yadif が video を包む要素も、この中に入る。
  container: HTMLDivElement;
  video: HTMLVideoElement;
  captions: Captions;
  // player は、変換のプレイヤー。モジュールを読み終えるまでは null。
  player: StreamPlayer | null;
  // load は、読み込みを見分ける番号。読み直すたびに変わる。
  load: number;
  // pictured は、この読み込みで映像を出したか。止まったときの見張りは、映像を出した後から始める。
  pictured: boolean;
  // stats は、この読み込みでプレイヤーが最後に通知した統計。
  stats: Stats | null;
  // film は、yadif が 2:3 プルダウンを見つけ、24p で出していること (#1284)。
  film: boolean;
  // shownFps は、yadif がフレームを出す時刻を決めている間 (24p で出すときと、フィールドごとに表示するとき) に、
  // 実際に出したフレームレート。video の要素が数えるフレームの数と違うので、再生の情報にはこちらを出す。それ以外は null。
  shownFps: number | null;
  // yadif は、作ったデインタレーサー。作れなかったか、まだ作っていなければ null。
  yadif: Deinterlacer | null;
  // fieldRateDropped は、表示が追いつかないので、この組ではフィールドごとの表示をやめたこと (#1655)。
  // シークしても組は変わらないのでやめたままにし、つなぎ直しなどで組を作り直したら、もう一度試す。
  fieldRateDropped: boolean;
  // interpolation は、yadif に渡すフレームの補間 (#1655)。設定で切っている間は、yadif に渡さない。
  interpolation: YadifInterpolation;
  // upscaler は、yadif に渡す映像の拡大 (#1654)。設定で切っている間は、yadif に渡さない。
  upscaler: PictureUpscaler;
  // unfiltered は、yadif を作れず (WebGL2 がないなど)、インターレースを解除せずに出していること (#1617)。
  unfiltered: boolean;
  // bytesRead は、この読み込みで読んだバイト数。
  bytesRead: number;
  // origin は、この読み込みで、画面の時刻 0 に当たる放送の時刻 (90 kHz の単位、#1515)。まだ分からなければ null。
  origin: number | null;
  destroyed: boolean;
};

// loads は、読み込みに振った番号の最後。
let loads = 0;

// bufferedEnd は、今の位置を含む、読み込んである範囲の終わり。なければ、最後の範囲の終わり。
function bufferedEnd(video: HTMLVideoElement): number {
  const { buffered, currentTime } = video;
  for (let i = 0; i < buffered.length; i++) {
    if (buffered.start(i) <= currentTime && currentTime <= buffered.end(i)) {
      return buffered.end(i);
    }
  }

  return buffered.length > 0 ? buffered.end(buffered.length - 1) : 0;
}

// sourcePicture は、今の位置で映している放送の映像の大きさと走査の方式を、yadif が持つ映像の切り替わりのテーブルから読む。
function sourcePicture(
  player: StreamPlayer,
  {
    film,
    shownFps,
    unfiltered,
    fieldRateDropped,
    yadif,
    upscaler,
  }: Pick<Slot, 'film' | 'shownFps' | 'unfiltered' | 'fieldRateDropped' | 'yadif' | 'upscaler'>,
): SourcePicture | null {
  // 詰め替えの経路は、プログレッシブの映像をそのまま映し、yadif を通さない。
  if (player.picture != null) {
    return {
      ...player.picture,
      interlaced: false,
      film: false,
      shownFps: null,
      unfiltered: false,
      fieldRateDropped: false,
      interpolated: false,
      upscaled: null,
      upscaledWithAnime4K: false,
      hdr: false,
      notUpscaled: null,
    };
  }
  const timeline = player.deinterlacer?.videoTimeline ?? [];
  const now = player.video.currentTime;
  const state = timeline.findLast((entry) => entry.start <= now) ?? timeline[0];
  if (state?.codedSize === undefined) {
    return null;
  }

  // プログレッシブの区間では、yadif はフレームをそのまま出す。そこでは video の要素から計測した値を使う。
  const progressive = state.scan?.interlaced === false;

  return {
    width: state.codedSize.width,
    height: state.codedSize.height,
    interlaced: state.scan?.interlaced ?? null,
    film,
    shownFps: progressive ? null : shownFps,
    unfiltered,
    fieldRateDropped,
    // yadif が補間するのは、24p で出すときと、フレームごとに出すときだけ (#1655)。
    // 補間をやめた (作れなかった、失敗した) ときは、wants が false を返す。
    interpolated:
      !progressive &&
      yadif !== null &&
      (film
        ? yadif.interpolator?.wants('film') === true
        : !yadif.doubleRate && yadif.interpolator?.wants('frame') === true),
    // 拡大して描いている大きさ (#1654)。設定を切っている間と、元の大きさ以下に映している間は null。
    upscaled: yadif !== null && yadif.scaler === upscaler ? upscaler.output() : null,
    // 拡大を、先に Anime4K で 2 倍にしてから行っていること (#1653)。
    upscaledWithAnime4K: yadif !== null && yadif.scaler === upscaler && upscaler.anime4k(),
    // 擬似 HDR で描いていること (#1656)。
    hdr: yadif !== null && yadif.scaler === upscaler && upscaler.hdr(),
    // 拡大を入れているのに拡大していないとき (映す大きさが元の大きさ以下) は、映す大きさを添えて、理由を分かるようにする。
    notUpscaled:
      yadif !== null && yadif.scaler === upscaler && upscaler.output() === null
        ? upscaler.shown()
        : null,
  };
}

// CreatePlayer は、組のプレイヤーを作る。createYadif は、読み終えた yadif から、組に合わせて設定したものを作る。
type CreatePlayer = (
  slot: Slot,
  createYadif: (Yadif: typeof Deinterlacer, element: HTMLVideoElement) => Deinterlacer,
) => StreamPlayer;

// loadConvertPlayer は、変換のプレイヤーと yadif を読む。yadif は LGPL なので、別のチャンクとして読む。
async function loadConvertPlayer(): Promise<CreatePlayer> {
  const [{ Mpeg2TsPlayer: Player }, { Deinterlacer: Yadif }] = await Promise.all([
    import('@mpeg2toh264/player'),
    import('@mpeg2toh264/yadif'),
  ] as const);

  return (slot, createYadif) =>
    new Player(slot.video, {
      wasmUrl: wasmURL,
      // iPhone のように MediaSource がなく ManagedMediaSource だけがある端末では、ManagedMediaSource で再生する (#1256)。
      preferManagedMediaSource: prefersManagedMediaSource(),
      deinterlace: true,
      deinterlacer: (element) => {
        // WebGL2 がなければ yadif を作れない。投げるとプレイヤーがエラーとして通知し、画面はつなぎ直しを繰り返すので、
        // 解除せずに再生を続け、再生の情報で通知する (#1617)。フラグは、次の読み込みの通知 (progress) で画面に届く。
        const created = createDeinterlacer(() => createYadif(Yadif, element));
        slot.unfiltered = !created.available;

        return created.deinterlacer;
      },
    });
}

// loadRemuxPlayer は、詰め替えのプレイヤーを読む。4K の番組でしか使わないので、別のチャンクとして読む。
async function loadRemuxPlayer(onUnsupportedAudio: (slot: Slot) => void): Promise<CreatePlayer> {
  const { RemuxPlayer } = await import('./remuxPlayer');

  return (slot) =>
    new RemuxPlayer(slot.video, {
      preferManagedMediaSource: prefersManagedMediaSource(),
      onUnsupportedAudio: () => onUnsupportedAudio(slot),
    });
}

// TsPlayer は、放送の TS をブラウザの中で <video> が再生できる形にして再生する (設計書 7.2)。
// engine が convert (既定) なら MPEG-2 を H.264 に変換し、1080i のインターレースは yadif で解除する。
// remux なら HEVC を変換せずに fMP4 に詰め替える。プログレッシブなので、yadif も、yadif に載せた補間と拡大も使わない。
// どちらでも、字幕、音声の選択、つなぎ直しは同じように扱う。engine は、途中で変えない。
//
// handover なら、URL が変わったときに、今の映像を流したまま、裏で新しい URL を読み込み、映像が出てから切り替える (#1083)。
// つなぎ直しで、映像が途切れたり黒くなったりしないようにする。今の映像が出ていなければ (切れて空になったときなど)、すぐ読み直す。
export function TsPlayer({
  url,
  engine = 'convert',
  handover = false,
  keepPaused = false,
  handoverScope = '',
  mediaRef,
  captions,
  superimpose = true,
  captionStyle = defaultCaptionStyle,
  crop = noCrop,
  brightness = 1,
  onCaptionText,
  onState,
  onError,
  onLoaded,
  underlay,
  overlay,
  controls,
  onMedia,
  onAudio,
  onUnsupportedAudio,
  audio = null,
  onReading,
  onBroadcastRates,
  coverRef,
  settings,
  onDeinterlaceStats,
  handoverTarget,
}: Props) {
  // active は、映っている組。pending は、切り替えるために裏で読み込んでいる組。
  const activeRef = useRef<Slot | null>(null);
  const pendingRef = useRef<Slot | null>(null);
  const showCaptions = useRef(captions);
  // captionText は、字幕の文を渡す先。字幕は作り直さずに、渡す先だけを差し替える。
  const captionText = useRef(onCaptionText);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    captionText.current = onCaptionText;
    showCaptions.current = captions;
  });
  // 字幕を作り直したときに、今の設定から始めるよう、ref でも持つ。
  const superimposeRef = useRef(superimpose);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    superimposeRef.current = superimpose;
  });
  const styleRef = useRef(captionStyle);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    styleRef.current = captionStyle;
  });
  const [ready, setReady] = useState(false);
  const handlers = useRef({
    onState,
    onError,
    onLoaded,
    onAudio,
    onUnsupportedAudio,
    onMedia,
    onReading,
    onBroadcastRates,
    onDeinterlaceStats,
    handoverTarget,
  });
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    handlers.current = {
      onState,
      onError,
      onLoaded,
      onAudio,
      onUnsupportedAudio,
      onMedia,
      onReading,
      onBroadcastRates,
      onDeinterlaceStats,
      handoverTarget,
    };
  });
  const audioRef = useRef(audio);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    audioRef.current = audio;
  });
  // fieldRate は、1080i をフィールドごとに 59.94p で表示するか (#1655)。端末ごとの設定から読む。
  const [savedFieldRate] = useFieldRate();
  const fieldRate = settings?.fieldRate ?? savedFieldRate;
  // interpolate は、24p と 29.97p のフレームの間を補間するか (#1655)。端末ごとの設定から読む。
  const [savedInterpolate] = useInterpolation();
  const interpolate = settings?.interpolate ?? savedInterpolate;
  const interpolateRef = useRef(interpolate);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    interpolateRef.current = interpolate;
  });
  // interpolationRate は、補間したフレームを出す回数の上限。描くたびに読むので、ref で渡す。
  const [savedInterpolationRate] = useInterpolationRate();
  const interpolationRate =
    settings?.interpolationRate === undefined ? savedInterpolationRate : settings.interpolationRate;
  const interpolationRateRef = useRef(interpolationRate);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    interpolationRateRef.current = interpolationRate;
  });
  const fieldRateRef = useRef(fieldRate);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    fieldRateRef.current = fieldRate;
  });
  // superResolution は、解除したフレームを、描く大きさへ拡大して描くか (#1654)。端末ごとの設定から読む。
  const [savedSuperResolution] = useSuperResolution();
  const superResolution = settings?.superResolution ?? savedSuperResolution;
  const superResolutionRef = useRef(superResolution);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    superResolutionRef.current = superResolution;
  });
  // superResolutionStrength は、拡大した後の鮮鋭化の強さ。描くたびに読むので、ref で渡す。
  const [superResolutionStrength] = useSuperResolutionStrength();
  const superResolutionStrengthRef = useRef(superResolutionStrength);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    superResolutionStrengthRef.current = superResolutionStrength;
  });
  // superResolutionMethod は、拡大の方式 (#1653)。描くたびに読むので、ref で渡す。
  const [superResolutionMethod] = useSuperResolutionMethod();
  const superResolutionMethodRef = useRef(superResolutionMethod);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    superResolutionMethodRef.current = superResolutionMethod;
  });
  // hdrOutput は、解除したフレームを擬似 HDR で描くか (#1656)。端末ごとの設定で入れていても、ブラウザが対応し、
  // 画面が HDR を出せるときだけ描く。描くたびに読むので、ref で渡す。
  const [savedHDROutput] = useHDROutput();
  const hdrDisplay = useHDRDisplay();
  const hdrOutput = (settings?.hdrOutput ?? savedHDROutput) && hdrDisplay && hdrOutputSupported();
  const hdrOutputRef = useRef(hdrOutput);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    hdrOutputRef.current = hdrOutput;
  });
  // zoom は、切り抜き (#496) の拡大率。拡大する大きさを決めるたびに読むので、ref で渡す。
  const zoomRef = useRef(scales(crop));
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    zoomRef.current = scales(crop);
  });
  // handover は、URL が変わったときにだけ読む。変えただけで読み直さないよう、ref で持つ。
  const handoverRef = useRef(handover);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    handoverRef.current = handover;
  });
  const keepPausedRef = useRef(keepPaused);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    keepPausedRef.current = keepPaused;
  });
  // pausedBeforeReload は、前の読み込みを止める直前に、利用者が一時停止していたか (#2565)。
  // 止めると、映像の要素は空になり、再生したことも一時停止していたことも読めなくなるので、止める前に見ておく。
  const pausedBeforeReload = useRef(false);
  // attachFailed は、最初の組に、プレイヤーを付けられなかったか。
  const attachFailed = useRef(false);
  const scopeRef = useRef(handoverScope);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    scopeRef.current = handoverScope;
  });
  // loadedScope は、今の読み込みを始めたときの handoverScope。
  const loadedScope = useRef(handoverScope);
  // covered は、蓋を出しているかどうか。出している間は、CM の字幕を残さないよう、字幕を消す (#1512)。
  const covered = useRef(false);
  // 蓋の要素の ref と、蓋の操作を分けて受け取る。ref を含むオブジェクトのまま操作を読むと、描く間に ref を読むとみなされる (#2626)。
  const { ref: coverElementRef, cover } = usePlayerCover(mediaRef, (shown) => {
    covered.current = shown;
    for (const slot of [activeRef.current, pendingRef.current]) {
      slot?.captions.setVisible(showCaptions.current && !shown);
    }
  });
  useEffect(() => {
    if (coverRef === undefined) {
      return;
    }
    coverRef.current = cover;

    return () => {
      cover.hide();
      coverRef.current = null;
    };
  }, [coverRef, cover]);

  // boxRef は、組 (createSlot) を入れる要素。
  const boxRef = useRef<HTMLDivElement | null>(null);

  // createSlot は、組を作って box に入れる。hidden なら、切り替えるまで見せず、音も出さない。
  // video の要素は、React に持たせずに作る。yadif は、video を別の要素で包んで動かすので、
  // React が持っていると、外すときに元の親から取り除こうとして失敗する。
  // 変換のプレイヤーのイベントは、映っている組のものだけを渡す。裏で読み込んでいる組の失敗は、load の失敗で受け取る。
  const createSlot = (box: HTMLElement, hidden: boolean): Slot => {
    const container = document.createElement('div');
    container.className = classes.slot ?? '';
    // データ放送は、映像の要素を外の CSS が届かない所へ移すので、隠すのはインラインで指定する。
    container.style.visibility = hidden ? 'hidden' : '';
    const video = document.createElement('video');
    video.className = classes.video ?? '';
    video.playsInline = true;
    video.autoplay = true;
    video.muted = hidden;
    container.append(video);
    box.append(container);
    // 字幕は、aribb24.js を読み終えるまでバッファしておくので、プレイヤーより先に作る。
    const renderer = createCaptions(video, container, (text) => {
      if (activeRef.current === slot) {
        captionText.current?.(text);
      }
    });
    renderer.setVisible(showCaptions.current && !covered.current);
    renderer.setSuperimposeVisible(superimposeRef.current);
    renderer.setStyle(styleRef.current);
    const slot: Slot = {
      container,
      video,
      captions: renderer,
      player: null,
      load: 0,
      pictured: false,
      stats: null,
      film: false,
      shownFps: null,
      yadif: null,
      fieldRateDropped: false,
      interpolation: createYadifInterpolation({
        maxRate: () => interpolationRateRef.current,
        onUnavailable: (error) => {
          console.warn(
            'frame interpolation is unavailable; showing the pictures as they are',
            error,
          );
        },
      }),
      upscaler: createPictureUpscaler({
        zoom: () => zoomRef.current,
        strength: () => superResolutionStrengthRef.current,
        method: () => superResolutionMethodRef.current,
        upscale: () => superResolutionRef.current,
        hdr: () => hdrOutputRef.current,
        onUnavailable: (error) => {
          console.warn('upscaling is unavailable; showing the pictures as they are', error);
        },
        onHDRUnavailable: (error) => {
          console.warn('HDR output is unavailable; showing the pictures in SDR', error);
        },
        onAnime4KUnavailable: (error) => {
          console.warn('Anime4K is unavailable; upscaling with FSR only', error);
        },
      }),
      unfiltered: false,
      bytesRead: 0,
      origin: null,
      destroyed: false,
    };
    // 映像を出したことは、出た時点で控える。見張りは 1 秒ごとにしか見ないので、その間に映像が出て、映せる映像がなくなる
    // ことがある。
    video.addEventListener('loadeddata', () => {
      slot.pictured = true;
    });
    // 壊れた音声のフレームなどで、映像の要素が復号に失敗すると、ブラウザは再生を止める。止まると読み込みの止まりも
    // 見張れないので、通知して読み直させる。
    video.addEventListener('error', () => {
      if (!slot.destroyed && activeRef.current === slot && video.error !== null) {
        handlers.current.onError?.(new Error(video.error.message || 'the media element failed'));
      }
    });

    return slot;
  };

  // attachPlayer は、組の変換のプレイヤーを作る。モジュールを読み終えるまで待つ。
  // effect からだけ呼び、依存に入れずに最新の状態を読む (#2626)。
  const attachPlayer = useEffectEvent(async (slot: Slot): Promise<StreamPlayer | null> => {
    const createPlayer =
      engine === 'remux'
        ? await loadRemuxPlayer((slot) => {
            if (activeRef.current === slot) {
              handlers.current.onUnsupportedAudio?.();
            }
          })
        : await loadConvertPlayer();
    if (slot.destroyed) {
      return null;
    }
    const isActive = () => activeRef.current === slot;
    const createYadif = (Yadif: typeof Deinterlacer, element: HTMLVideoElement) => {
      const lateWatch = createLateWatch();
      // reported は、最後に通知したときの、戻したフラグと、yadif がフレームを出す時刻を決めていたか。
      // 戻したときと設定を切ったときは、24p でもなくなり、progress も来ない (読み込みを終えた録画) ことがあるので、
      // 変わったことを見て通知する。設定の切り替えは、組を直に書き換えるので、次の通知でここが拾う。
      let reported = { dropped: false, scheduled: false };
      const deinterlacer: Deinterlacer = new Yadif(element, {
        // 1080i を、フィールドごとに 1 フレームにして 59.94p で出す (#1655)。放送そのものの動きのなめらかさになる。
        doubleRate: fieldRateRef.current,
        // 24p と 29.97p のフレームの間を補間する (#1655)。補間するフレームは、yadif が 1 枚遅らせて出す。
        interpolator: interpolateRef.current ? slot.interpolation : null,
        // 解除したフレームを、映像を描く矩形の端末の画素の大きさへ拡大して描く (#1654)。擬似 HDR (#1656) も、ここで描く。
        // 擬似 HDR で描画先の形式を変えるには alpha のあるコンテキストが要るが、yadif は常に alpha のある
        // コンテキストで描く。どのフレームも不透明に描くので、見え方は変わらない。
        scaler: superResolutionRef.current || hdrOutputRef.current ? slot.upscaler : null,
        // 2:3 プルダウンを見つけて 24p で出しているかを、再生の情報に出す (#1284)。
        // 読み込みを終えた録画では progress が来ないので、変わったときと、yadif がフレームを出す時刻を決めている間はここで通知する。
        onStats: (stats) => {
          // 表示が追いつかない端末では、フレームが間に合わずにかえってがたつくので、この組ではフレームごとの表示に戻す。
          // 設定で切っている間は数えず、入れ直したら、そこから数え直す。
          if (!deinterlacer.doubleRate) {
            lateWatch.reset();
          } else if (lateWatch.observe({ ...stats, playbackRate: element.playbackRate })) {
            console.warn('fields are shown late; showing a picture for every frame instead', stats);
            deinterlacer.doubleRate = false;
            slot.fieldRateDropped = true;
          }
          // フレームの間を補間している間 (#1655) も、yadif が出したフレームの数は video の要素の数と違う。
          const scheduled =
            stats.film ||
            deinterlacer.doubleRate ||
            deinterlacer.interpolator?.wants('frame') === true;
          const changed =
            slot.film !== stats.film ||
            reported.dropped !== slot.fieldRateDropped ||
            reported.scheduled !== scheduled;
          slot.film = stats.film;
          slot.shownFps = scheduled ? stats.fps : null;
          if (isActive()) {
            handlers.current.onDeinterlaceStats?.(stats, slot.fieldRateDropped);
          }
          reported = { dropped: slot.fieldRateDropped, scheduled };
          if (changed || scheduled) {
            report();
          }
        },
      });
      slot.yadif = deinterlacer;
      // アニメのように 2:3 プルダウンで 24 フレームを 60 フィールドに載せた映像は、プルダウンを見つけたら
      // フィールドを組み直して 24p で出す (#1284)。縞が残らず、フレームの間隔も元の映像どおりになる。
      // プルダウンでない映像は、これまでどおり yadif で解除する。浮動小数点の描画先を持たない GPU では使えないので、そのままにする。
      enableFilm(deinterlacer);
      // yadif は、解除した映像を描く canvas の位置と大きさを、video に合わせて自分で決める。
      // データ放送の中へ映像を移すときに、この canvas の大きさを変えないようマークを付ける。
      deinterlacer.canvas.dataset[deinterlacerCanvas] = '';

      return deinterlacer;
    };
    const player = createPlayer(slot, createYadif);
    player.addEventListener('statechange', (event) => {
      // プレイヤーはエラーのとき、状態を error にした直後に error のイベントも出す。画面が 1 回のエラーで
      // 2 回つなぎ直しに進まないよう、エラーは error のイベントだけで通知する (#2333)。
      if (isActive() && event.detail.state !== 'error') {
        handlers.current.onState?.(event.detail.state);
      }
    });
    player.addEventListener('error', (event) => {
      if (isActive()) {
        handlers.current.onError?.(event.detail.error);
      }
    });
    // 読んだバイト数と、変換を終えたメディアの長さから、ビットレートを出す (#828)。
    // 最初の progress までは、読んだバイト数が分からないので通知しない。
    const report = () => {
      if (isActive() && slot.bytesRead > 0) {
        handlers.current.onReading?.({
          load: slot.load,
          bytesRead: slot.bytesRead,
          mediaOrigin: slot.origin,
          mediaEnd: bufferedEnd(slot.video),
          seeking: player.state === 'seeking',
          transport:
            slot.stats === null
              ? null
              : {
                  dropped: slot.stats.dropped,
                  errors: slot.stats.errors,
                  scrambled: slot.stats.scrambled,
                },
          source: sourcePicture(player, slot),
          decoder: null,
        });
      }
    };
    // 画面の時刻を放送の時刻に直すために、読み込みごとの起点を控える (#1515)。
    player.addEventListener('origin', (event) => {
      slot.origin = event.detail.ticks;
      report();
    });
    player.addEventListener('progress', (event) => {
      slot.bytesRead = event.detail.bytesRead;
      report();
    });
    player.addEventListener('stats', (event) => {
      slot.stats = event.detail;
      report();
    });
    // プレイヤーのワーカーが、TS を読んだところで数えた内訳と放送の時計 (#2665)。
    player.addEventListener('rates', (event) => {
      if (isActive()) {
        handlers.current.onBroadcastRates?.(event.detail);
      }
    });
    // 字幕は private_stream_1、文字スーパーは private_stream_2 で届く。時刻は、video の時刻にそろっている。
    const feed = (event: CustomEvent<PrivateStream>) => {
      if (event.detail.pts !== null) {
        slot.captions.feedB24(event.detail.data, event.detail.pts);
      }
    };
    player.addEventListener('audio', (event) => {
      // 読み直すと、プレイヤーは、新しいストリームの音声が分かったところで既定の音声に戻る。
      // 選んでいた音声がそのストリームにあれば、選び直す。選び直すと、もう一度このイベントが届く。
      const wanted = audioRef.current;
      if (
        wanted !== null &&
        wanted !== currentAudioChoice(event.detail) &&
        audioChoices(event.detail).some((choice) => choice.value === wanted)
      ) {
        selectAudio(player, wanted);
      }
      if (isActive()) {
        handlers.current.onAudio?.(event.detail);
      }
    });
    player.addEventListener('private_stream_1', feed);
    player.addEventListener('private_stream_2', feed);
    slot.player = player;

    return player;
  });

  // 設定を変えたら、読み直さずに、映している組と裏で読み込んでいる組の表示を切り替える (#1655)。
  // 追いつかずにやめた組も、設定を入れ直したら、もう一度フィールドごとに表示する。
  useEffect(() => {
    for (const slot of [activeRef.current, pendingRef.current]) {
      if (slot?.yadif != null) {
        slot.yadif.doubleRate = fieldRate;
        slot.fieldRateDropped = false;
      }
    }
  }, [fieldRate]);

  // 補間の設定も、読み直さずに切り替える (#1655)。
  useEffect(() => {
    for (const slot of [activeRef.current, pendingRef.current]) {
      if (slot?.yadif != null) {
        slot.yadif.interpolator = interpolate ? slot.interpolation : null;
      }
    }
  }, [interpolate]);

  // 拡大の設定も、読み直さずに切り替える (#1654)。切り抜きを変えたときは、映る大きさが変わるので、大きさを決め直させる。
  // yadif は、同じものを渡し直すと、大きさを決め直し、拡大していれば最後のフレームを描き直す。
  // 鮮鋭化の強さと拡大の方式 (#1653) を変えたときも渡し直し、止めている間でも、今のフレームを新しい設定で描き直させる。
  // 擬似 HDR (#1656) の切り替えも同じ。擬似 HDR で描いていた間に拡大と擬似 HDR のどちらも切ったときは、拡大の処理を
  // 外さずに渡し直し、描画先を SDR に戻して最後のフレームを描き直させる。外すと、yadif は描き直さないので、止めている間は
  // 伸ばしたフレームが残る。外すのは、次に設定を変えたときになる。
  const { scale: cropScale, stretchX: cropStretchX } = crop;
  useEffect(() => {
    for (const slot of [activeRef.current, pendingRef.current]) {
      if (slot?.yadif != null) {
        slot.yadif.scaler =
          superResolution || hdrOutput || slot.upscaler.hdr() ? slot.upscaler : null;
      }
    }
  }, [
    superResolution,
    superResolutionStrength,
    superResolutionMethod,
    hdrOutput,
    cropScale,
    cropStretchX,
  ]);

  // destroySlot は、組を破棄する。yadif が包んだ要素ごと取り除く。
  const destroySlot = (slot: Slot) => {
    slot.destroyed = true;
    // 補間と拡大の GL の資源は、yadif がコンテキストを手放す (プレイヤーを破棄するとき) より先に片付ける。
    slot.interpolation.destroy();
    slot.upscaler.destroy();
    slot.player?.destroy();
    slot.player = null;
    slot.captions.destroy();
    slot.container.remove();
  };

  // promote は、裏で読み込んだ組を映し、それまで映っていた組を破棄する。音量、再生の速さ、一時停止は、前の映像から引き継ぐ。
  const promote = useEffectEvent((slot: Slot) => {
    const previous = activeRef.current;
    if (previous !== null) {
      slot.video.volume = previous.video.volume;
      slot.video.muted = previous.video.muted;
      slot.video.playbackRate = previous.video.playbackRate;
      // 裏で読み込んでいる間に利用者が一時停止したら、止めたまま待つ (#2565)。裏の映像は、再生しながら待っているか、
      // これから再生を始めるところなので、自動再生も切る。
      if (keepPausedRef.current && userPaused(previous.video)) {
        slot.video.autoplay = false;
        slot.video.pause();
      }
    } else {
      slot.video.muted = false;
    }
    slot.container.style.visibility = '';
    // データ放送が、映っていた組を自分の中へ移しているなら、新しい組を同じ所に置く。外の CSS が届かないので、大きさをインラインで整える。
    if (previous !== null && previous.container.parentNode !== boxRef.current) {
      fitMedia([slot.container]);
      previous.container.replaceWith(slot.container);
    }
    pendingRef.current = null;
    activeRef.current = slot;
    mediaRef.current = mediaOf(slot.video);
    handlers.current.onMedia?.(mediaRef.current);
    if (previous !== null) {
      destroySlot(previous);
    }
    const player = slot.player;
    if (player !== null) {
      handlers.current.onState?.(player.state);
      if (player.audio !== null) {
        handlers.current.onAudio?.(player.audio);
      }
    }
  });

  // startPlayer は、最初の組にプレイヤーを付ける。プレイヤーのコードを読めなければ (通信が切れたときなど)、切れたときと同じく
  // 通知し、画面につなぎ直させる。つなぎ直しで URL が変わったら、読み込みからやり直す。
  const startPlayer = useEffectEvent((slot: Slot) => {
    attachFailed.current = false;
    attachPlayer(slot).then(
      (player) => {
        if (player !== null) {
          setReady(true);
        }
      },
      (error: unknown) => {
        if (slot.destroyed) {
          return;
        }
        attachFailed.current = true;
        handlers.current.onError?.(error instanceof Error ? error : new Error(String(error)));
      },
    );
  });

  useEffect(() => {
    const box = boxRef.current;
    if (box === null) {
      return;
    }
    const slot = createSlot(box, false);
    activeRef.current = slot;
    mediaRef.current = mediaOf(slot.video);
    handlers.current.onMedia?.(mediaRef.current);
    startPlayer(slot);

    return () => {
      for (const current of [pendingRef.current, activeRef.current]) {
        if (current !== null) {
          destroySlot(current);
        }
      }
      pendingRef.current = null;
      activeRef.current = null;
      mediaRef.current = null;
      handlers.current.onMedia?.(null);
      setReady(false);
    };
  }, [mediaRef]);

  useEffect(() => {
    for (const slot of [activeRef.current, pendingRef.current]) {
      slot?.captions.setVisible(captions && !covered.current);
    }
  }, [captions]);

  useEffect(() => {
    for (const slot of [activeRef.current, pendingRef.current]) {
      slot?.captions.setSuperimposeVisible(superimpose);
    }
  }, [superimpose]);

  const { stroke, backgroundOpacity } = captionStyle;
  useEffect(() => {
    for (const slot of [activeRef.current, pendingRef.current]) {
      slot?.captions.setStyle({ stroke, backgroundOpacity });
    }
  }, [stroke, backgroundOpacity]);

  // 聞く音声を選ぶ。切り替えは、これから変換する部分から効く (設計書 12 章のデュアルモノ)。
  // 読み直すとプレイヤーが既定の音声に戻ることがあるので、読み直すたびにも選び直す。
  // 裏で読み込んでいる組にも選ばせる。選ばせないと、切り替えたときに前の音声に戻る。
  useEffect(() => {
    if (!ready) {
      return;
    }
    for (const slot of [activeRef.current, pendingRef.current]) {
      if (slot !== null && slot.player !== null) {
        selectAudio(slot.player, audio);
      }
    }
  }, [ready, audio]);

  // URL が変わったら読み直す。URL がなければ、読み込みを止めて、帯域とチューナーを使わない。
  useEffect(() => {
    const active = activeRef.current;
    const player = active?.player ?? null;
    const box = boxRef.current;
    if (attachFailed.current && active !== null && url !== null) {
      startPlayer(active);

      return;
    }
    if (!ready || active === null || player === null || box === null) {
      return;
    }
    if (url === null) {
      player.stop();

      return;
    }
    let cancelled = false;
    // 今の映像が出ていれば、流したまま裏で読み込む。出ていなければ、待たせる映像がないので、すぐ読み直す。
    // 範囲が変わったら (シークしたら)、裏で読み込まずに、すぐ読み直す (#1729)。
    const sameScope = loadedScope.current === scopeRef.current;
    loadedScope.current = scopeRef.current;
    // 利用者が一時停止しているなら、裏で読み込んで切り替えると再生を始めるので、すぐ読み直して止めたままにする (#2565)。
    const stayPaused =
      keepPausedRef.current && (pausedBeforeReload.current || userPaused(active.video));
    pausedBeforeReload.current = false;
    if (handoverRef.current && sameScope && hasPicture(active.video) && !stayPaused) {
      const slot = createSlot(box, true);
      pendingRef.current = slot;
      void attachPlayer(slot)
        .then(async (next) => {
          if (next === null || cancelled) {
            return;
          }
          selectAudio(next, audioRef.current);
          slot.load = ++loads;
          slot.pictured = false;
          slot.stats = null;
          slot.bytesRead = 0;
          slot.origin = null;
          await next.load(url);
          // 映像が出る前に、読み込みが失敗するか終わったら、切り替えずに失敗として通知する。
          await Promise.race([firstPicture(slot.video), failureBeforePicture(next)]);
          // 切り替える前に、今の映像が進んだ分だけ進める。進めないと、裏で読み込んでいた間の分だけ巻き戻る (#1728)。
          // 裏で読み込んだ映像が失敗するか流し終えたら、進める先を待たずに切り替える。
          const base = slot.video.currentTime;
          let ended = false;
          next.addEventListener('error', () => {
            ended = true;
          });
          next.addEventListener('statechange', (event) => {
            ended ||= event.detail.state === 'completed' || event.detail.state === 'error';
          });
          await advanceBeforeHandover(
            slot.video,
            () => handlers.current.handoverTarget?.(base) ?? null,
            () => cancelled || ended,
          );
          if (!cancelled) {
            promote(slot);
            handlers.current.onLoaded?.({ base, current: slot.video.currentTime });
          }
        })
        .catch((error: unknown) => {
          if (cancelled || pendingRef.current !== slot) {
            return;
          }
          pendingRef.current = null;
          destroySlot(slot);
          handlers.current.onError?.(error instanceof Error ? error : new Error(String(error)));
        });

      return () => {
        cancelled = true;
        // 切り替える前に URL が変わったら、裏で読み込んでいた組を破棄する。
        if (pendingRef.current === slot) {
          pendingRef.current = null;
          destroySlot(slot);
        }
      };
    }
    active.captions.reset();
    selectAudio(player, audioRef.current);
    // 前の読み込みで利用者が一時停止していたら、読み直しても止めたままにする (#2565)。
    active.video.autoplay = !stayPaused;
    active.load = ++loads;
    active.pictured = false;
    active.stats = null;
    active.bytesRead = 0;
    // 新しい読み込みの起点が届くまで、前の読み込みの起点で放送からの遅れを計測しない (#1733)。
    active.origin = null;
    player.load(url).then(
      () => {
        if (!cancelled) {
          handlers.current.onLoaded?.();
        }
      },
      // 失敗は error のイベントでも届くので、ここでは破棄する。
      () => {},
    );

    return () => {
      cancelled = true;
      // 裏で読み込んで切り替えるなら、前の読み込みは、次の URL を裏で読み込んで切り替えるまで流し続ける。
      // 次の実行が裏で読み込まないとき (映像が出ていない、URL がない) は、そこで止めるか読み直すので、ここでは止めない。
      // そうでなければ、前の読み込みを止めて、サーバーに無駄な読み込みをさせない。
      if (!handoverRef.current || scopeRef.current !== loadedScope.current) {
        pausedBeforeReload.current = userPaused(active.video);
        player.stop();
      }
    };
  }, [ready, url]);

  // 再生しているのに映像が進まなければ、配信が切れたとみなして、エラーとして通知する。利用者が止めたとき、シークしているとき、
  // 終わりまで再生したときは見張らない。読み込んで映像が出るまでも見張らない。
  // 映像が出たかは、今映せる映像があるかではなく、この読み込みで一度でも出したかで見る。以前に並べていた
  // フォークのプレイヤー (#2287) は、seeking を立てずに readyState を HAVE_METADATA に下げたまま止まった。今映せる映像があるかで
  // 見ると、そのときに見張りから外れる。
  useEffect(() => {
    if (!ready || url === null) {
      return;
    }
    let last: { slot: Slot; time: number; since: number } | null = null;
    let reported = false;
    const timer = setInterval(() => {
      const slot = activeRef.current;
      const video = slot?.video;
      const player = slot?.player;
      if (slot === null || video === undefined || player === undefined || player === null) {
        return;
      }
      if (hasPicture(video)) {
        slot.pictured = true;
      }
      const now = Date.now();
      const watching =
        !video.paused &&
        !video.seeking &&
        !video.ended &&
        player.state !== 'loading' &&
        player.state !== 'seeking' &&
        slot.pictured;
      if (!watching || last?.slot !== slot || last.time !== video.currentTime) {
        last = { slot, time: video.currentTime, since: now };
        reported = false;

        return;
      }
      if (!reported && now - last.since >= stallTimeoutMs) {
        reported = true;
        handlers.current.onError?.(new Error('the stream stalled'));
      }
    }, 1000);

    return () => clearInterval(timer);
  }, [ready, url]);

  return (
    <div className={classes.frame}>
      {/* 切り抜き (#496) で拡大した映像と字幕を、枠の外に出さない。 */}
      {/* 画面いっぱいに広げるときは (#1599)、枠の外まで広げ、全画面の画面の端で切る。 */}
      <div
        className={classes.clip}
        data-fill={crop.fill === true && isCropped(crop) ? '' : undefined}
      >
        <div
          ref={boxRef}
          className={classes.media}
          style={{ ...cropStyle(crop), ...brightnessStyle(brightness) }}
        />
      </div>
      {underlay !== undefined && <div className={classes.overlay}>{underlay}</div>}
      {/* 蓋 (#1512) は、切り抜きの外に置き、映像が実際に出ている矩形に合わせて置く。データ放送を出している間は、
          映像がデータ放送の層 (underlay) の中へ移るので、その層より上に重ねる (#2270)。 */}
      <div ref={coverElementRef} className={classes.cover} hidden>
        <canvas />
      </div>
      {overlay !== undefined && <div className={classes.overlay}>{overlay}</div>}
      {controls}
    </div>
  );
}

// hasPicture は、video に、今映せる映像があるかどうかを返す。
function hasPicture(video: HTMLVideoElement): boolean {
  return video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA;
}

// handoverTimeoutMs は、裏で読み込んだ映像が出るのを待つ時間の上限。
const handoverTimeoutMs = 15_000;

// failureBeforePicture は、裏で読み込んでいるプレイヤーが、失敗するか、流し終えるか、handoverTimeoutMs が過ぎたら、失敗で終わる。
// 映像が出る前に終わったら、待ち続けずに、通知を出して間隔を延ばすほうに回す。
function failureBeforePicture(player: StreamPlayer): Promise<never> {
  return new Promise((_, reject) => {
    const timer = setTimeout(
      () => reject(new Error('the new stream did not show a picture in time')),
      handoverTimeoutMs,
    );
    player.addEventListener('error', (event) => {
      clearTimeout(timer);
      reject(event.detail.error);
    });
    player.addEventListener('statechange', (event) => {
      if (event.detail.state === 'completed' || event.detail.state === 'error') {
        clearTimeout(timer);
        reject(new Error(`the new stream ended before a picture (${event.detail.state})`));
      }
    });
  });
}

// firstPicture は、video に最初の映像が入るのを待つ。
function firstPicture(video: HTMLVideoElement): Promise<void> {
  if (hasPicture(video)) {
    return Promise.resolve();
  }

  return new Promise((resolve) => {
    video.addEventListener('loadeddata', () => resolve(), { once: true });
  });
}

// selectAudio は、audioChoices の値 choice の音声を、プレイヤーに選ばせる。null なら、何もしない。
function selectAudio(player: StreamPlayer, choice: string | null): void {
  if (choice === null) {
    return;
  }
  const [kind, value] = choice.split(':');
  if (kind === 'stream') {
    player.selectAudio(Number(value));
  } else if (kind === 'dualMono') {
    player.selectDualMono(value === 'sub');
  }
}
