import type Hls from 'hls.js';
import {
  useEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
  useInsertionEffect,
} from 'react';

import { brightnessStyle } from './brightness';
import { type Crop, cropStyle, isCropped, noCrop, scales } from './crop';
import { catchUpRate } from './liveCatchUp';
import { createCaptions, type Captions } from './captions';
import { defaultCaptionStyle, type CaptionStyle } from './captionStyle';
import { useInterpolation, useInterpolationRate } from './frameInterpolation';
import { usePlayerCover, type PlayerCover } from './playerCover';
import { followSlidingPlaylist } from './slidingPlaylist';
import type { HlsSegment } from './streamMeter';
import { createPictureUpscaler } from './pictureUpscaler';
import {
  useSuperResolution,
  useSuperResolutionMethod,
  useSuperResolutionStrength,
} from './superResolution';
import classes from './TsPlayer.module.css';
import { attachVideoOverlay, type VideoOverlay } from './videoOverlay';
import { mediaOf, type PlayerMedia } from './playerMedia';

type Props = {
  // url は、kyusu の HLS のプレイリストの URL。null なら、何も読まない。
  url: string | null;
  // mediaRef には、映している経路を入れる。
  mediaRef: RefObject<PlayerMedia | null>;
  // live は、ライブ視聴かどうか。ライブは最新の位置から、録画は startPosition から読む。
  live: boolean;
  // lowLatency は、ライブで、放送からの遅れが広がったら少し速く再生して追いつくかどうか (#495)。
  lowLatency?: boolean;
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
  // startPosition は、録画で、読み始める位置 (秒)。画質を変えたときに、それまでの位置から続けるのに使う。
  startPosition?: number;
  onError?: (error: Error) => void;
  // onTooLarge は、映像の解像度が高すぎて、kyusu が変換を拒んだときに、onError の代わりに呼ぶ。読み直しても結果は変わらない。
  onTooLarge?: () => void;
  // onLoaded は、プレイリストを読み、再生を始められるようになったときに呼ぶ。
  onLoaded?: () => void;
  // underlay は、映像の上で、蓋 (coverRef) の下に重ねるもの (録画のデータ放送の層)。
  underlay?: ReactNode;
  // overlay は、映像と蓋の上に重ねるもの (実況のコメント)。
  overlay?: ReactNode;
  // controls は、映像の上に重ねる操作バー。重ねたもの (overlay) より上に置き、操作を受ける。
  controls?: ReactNode;
  // onMedia は、映す経路を作ったときと、取り除いたとき (null) に呼ぶ。
  onMedia?: (media: PlayerMedia | null) => void;
  // onSegment は、映像のセグメントを読み終えるたびに、その大きさと長さと画質を受け取る (#828)。
  onSegment?: (segment: HlsSegment) => void;
  // onCaughtUp は、ライブで、kyusu がプレイリストに載せたセグメントをすべて読み終えているかを、変わるたびに受け取る (#2524)。
  // 読み終えた後の詰まりは、kyusu が次のセグメントを書くのを待っているもので、回線のせいではない。
  onCaughtUp?: (caughtUp: boolean) => void;
  // coverRef は、映像の上に重ねる蓋 (#1512) を出し入れする口を受け取る。
  coverRef?: RefObject<PlayerCover | null>;
};

// liveResumeLimitMs は、ライブを一時停止してから、続きから読めるとみなす時間。
// kyusu は、セグメントの要求が 10 秒途絶えたらセッションを止める (設計書 7.3) ので、それより短くする。
const liveResumeLimitMs = 8_000;
// liveHoldIntervalMs と liveHoldMs は、ライブを一時停止している間に、kyusu にセッションを残すよう求める間隔と、求め続ける時間 (#2524、付録 A)。
// 間隔は、kyusu がセッションを止めるまでの 10 秒より短くする。残している間に再開すれば、セッションを起動し直さずに最新の位置から読める。
const liveHoldIntervalMs = 4_000;
const liveHoldMs = 60_000;

// liveHoldUrl は、ライブのプレイリストの URL から、セッションを残す要求の URL を作る。プレイリストと同じディレクトリの hold。
export function liveHoldUrl(playlist: string): string {
  const url = new URL(playlist, window.location.href);
  url.pathname = url.pathname.replace(/[^/]*$/, 'hold');
  url.search = '';
  url.hash = '';

  return url.toString();
}

// liveSyncConfig は、低遅延モードの hls.js の設定を返す (#495)。ライブの端から 2 セグメント (4 秒) 後ろを保ち、
// 遅れが広がったら 1.1 倍の速さで追いつく。切ったときは、hls.js の既定 (3 セグメント後ろで、追いつかない) に戻す。
function liveSyncConfig(lowLatency: boolean): {
  liveSyncDuration: number | undefined;
  liveMaxLatencyDuration: number | undefined;
  maxLiveSyncPlaybackRate: number;
} {
  return lowLatency
    ? { liveSyncDuration: 4, liveMaxLatencyDuration: 12, maxLiveSyncPlaybackRate: catchUpRate }
    : {
        liveSyncDuration: undefined,
        liveMaxLatencyDuration: undefined,
        maxLiveSyncPlaybackRate: 1,
      };
}

// tooLargeStatus は、映像の解像度が高すぎて変換しないときに、kyusu が返す状態コード (設計書 7.3)。
const tooLargeStatus = 415;

// HlsPlayer は、kyusu がトランスコードした HLS を hls.js で再生する (設計書 7.3)。
// iPhone の Safari では、ManagedMediaSource の上で hls.js が動く。
export function HlsPlayer({
  url,
  mediaRef,
  live,
  lowLatency = false,
  captions,
  superimpose = true,
  captionStyle = defaultCaptionStyle,
  crop = noCrop,
  brightness = 1,
  onCaptionText,
  startPosition,
  onError,
  onTooLarge,
  onLoaded,
  underlay,
  overlay,
  controls,
  onMedia,
  onSegment,
  onCaughtUp,
  coverRef,
}: Props) {
  const hlsRef = useRef<Hls | null>(null);
  // lowLatencyRef は、hls.js を作るときに読む低遅延モードの設定。変えたら、作り直さずに、動いている hls.js の設定を変える。
  const lowLatencyRef = useRef(lowLatency);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    lowLatencyRef.current = lowLatency;
  });
  // catchingUp は、遅れが広がったら速めて追いつくか。
  const catchingUp = live && lowLatency;
  useEffect(() => {
    if (hlsRef.current !== null) {
      Object.assign(hlsRef.current.config, liveSyncConfig(catchingUp));
    }
    if (!catchingUp) {
      return;
    }

    // 追いつかない設定に変えても、hls.js は速めていた再生を等速に戻さないので、ここで戻す。
    // 追いつく再生をしていなければ、利用者が選んだ速さを変えないよう、何もしない。
    return () => {
      if (mediaRef.current !== null) {
        mediaRef.current.playbackRate = 1;
      }
    };
  }, [catchingUp, mediaRef]);
  const handlers = useRef({ onError, onTooLarge, onLoaded, onMedia, onSegment, onCaughtUp });
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    handlers.current = { onError, onTooLarge, onLoaded, onMedia, onSegment, onCaughtUp };
  });
  // 読み始める位置は、読み直すときにだけ使う。位置が変わるたびに読み直さないよう、ref で渡す。
  const start = useRef(startPosition);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    start.current = startPosition;
  });
  const frameRef = useRef<HTMLDivElement | null>(null);
  const captionsRef = useRef<Captions | null>(null);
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
  // covered は、蓋を出しているかどうか。出している間は、CM の字幕を残さないよう、字幕を消す (#1512)。
  const covered = useRef(false);
  // 蓋の要素の ref と、蓋の操作を分けて受け取る。ref を含むオブジェクトのまま操作を読むと、描く間に ref を読むとみなされる (#2626)。
  const { ref: coverElementRef, cover } = usePlayerCover(mediaRef, (shown) => {
    covered.current = shown;
    captionsRef.current?.setVisible(showCaptions.current && !shown);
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
  // interpolation は、video に重ねた、フレームの補間 (#1655)。端末ごとの設定で入れ切りする。
  const [interpolate] = useInterpolation();
  const interpolateRef = useRef(interpolate);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    interpolateRef.current = interpolate;
  });
  const overlayRef = useRef<VideoOverlay | null>(null);
  // interpolationRate は、補間したフレームを出す回数の上限。描くたびに読むので、ref で渡す。
  const [interpolationRate] = useInterpolationRate();
  const interpolationRateRef = useRef(interpolationRate);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    interpolationRateRef.current = interpolationRate;
  });
  // superResolution は、video のフレームを、映す大きさへ拡大して描くか (#1654、#2113)。補間と同じ canvas で描く。
  const [superResolution] = useSuperResolution();
  const superResolutionRef = useRef(superResolution);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    superResolutionRef.current = superResolution;
  });
  // 鮮鋭化の強さと拡大の方式は、描くたびに読むので、ref で渡す。
  const [superResolutionStrength] = useSuperResolutionStrength();
  const superResolutionStrengthRef = useRef(superResolutionStrength);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    superResolutionStrengthRef.current = superResolutionStrength;
  });
  const [superResolutionMethod] = useSuperResolutionMethod();
  const superResolutionMethodRef = useRef(superResolutionMethod);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    superResolutionMethodRef.current = superResolutionMethod;
  });
  // zoom は、切り抜き (#496) の拡大率。拡大する大きさを決めるたびに読むので、ref で渡す。
  const zoomRef = useRef(scales(crop));
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    zoomRef.current = scales(crop);
  });
  // generation を変えると、hls.js を作り直して読み直す。ライブを長く一時停止してから再開したときに使う。
  const [generation, setGeneration] = useState(0);
  // keepPaused は、読み直す前に、利用者が一時停止していたかどうか。読み直しても、一時停止のまま待つ (#1969)。
  // 配信が切れて今の位置から読み直すときや、画質を変えたときに、勝手に再生を始めない。
  const keepPaused = useRef(false);

  // video の要素は、TsPlayer と同じく React に持たせずに作り、どちらの経路でも同じ見た目にする。
  useEffect(() => {
    const frame = frameRef.current;
    if (frame === null) {
      return;
    }
    const video = document.createElement('video');
    video.className = classes.video ?? '';
    video.playsInline = true;
    video.autoplay = true;
    frame.append(video);
    mediaRef.current = mediaOf(video);
    handlers.current.onMedia?.(mediaRef.current);
    // 字幕は、aribb24.js を読み終えるまでバッファしておくので、最初のセグメントの字幕も落とさない。
    const renderer = createCaptions(video, frame, (text) => captionText.current?.(text));
    renderer.setVisible(showCaptions.current && !covered.current);
    renderer.setSuperimposeVisible(superimposeRef.current);
    renderer.setStyle(styleRef.current);
    // 補間と拡大の canvas は、video のすぐ後ろに入るので、字幕の canvas より下に重なる。
    const overlay = attachVideoOverlay(video, {
      className: classes.video ?? '',
      maxRate: () => interpolationRateRef.current,
      upscaler: createPictureUpscaler({
        zoom: () => zoomRef.current,
        strength: () => superResolutionStrengthRef.current,
        method: () => superResolutionMethodRef.current,
        onUnavailable: (error) => {
          console.warn('super resolution is unavailable; showing the video as it is', error);
        },
        onAnime4KUnavailable: (error) => {
          console.warn('Anime4K is unavailable; upscaling with FSR 1 alone', error);
        },
      }),
      onUnavailable: (error) => {
        console.warn('the video overlay is unavailable; showing the video as it is', error);
      },
    });
    overlay.setInterpolate(interpolateRef.current);
    overlay.setUpscale(superResolutionRef.current);
    overlayRef.current = overlay;
    captionsRef.current = renderer;

    return () => {
      overlay.destroy();
      overlayRef.current = null;
      captionsRef.current?.destroy();
      captionsRef.current = null;
      mediaRef.current = null;
      handlers.current.onMedia?.(null);
      frame.replaceChildren();
    };
  }, [mediaRef]);

  useEffect(() => {
    // 前の読み込みから引き継いだ一時停止は、読まないときやライブに変えたときにも、ここで使い切る。残すと、後で別の録画やライブを
    // 開いたときに、止まったまま始まる。
    const stayPaused = !live && keepPaused.current;
    keepPaused.current = false;
    // hls.js に渡すのは <video> の要素。
    const video = mediaRef.current?.video ?? null;
    if (video === null || url === null) {
      return;
    }
    let destroyed = false;
    let unfollow = () => {};
    // parsed は、この hls.js がプレイリストを読み終えたかどうか。それまでの pause は、前の hls.js を video から外したときに
    // ブラウザが出すものなので、一時停止とみなさない。
    let parsed = false;
    // autoplay のままだと、プレイリストを読み終えたときに、ブラウザが再生を始める。
    // oxlint-disable-next-line react/immutability -- DOM の要素は書き換えて使うもので、effect や操作の処理の中で書き換えているため (#2626)
    video.autoplay = !stayPaused;
    const startHls = async () => {
      const { default: HlsClass } = await import('hls.js');
      if (destroyed) {
        return;
      }
      const instance = new HlsClass({
        startPosition: live ? -1 : (start.current ?? -1),
        // 低遅延モードでは、ライブの端から 2 セグメント (4 秒) 後ろを保ち、遅れが広がったら 1.1 倍の速さで追いつく。
        // 既定は 3 セグメント後ろで、追いつかない。
        ...liveSyncConfig(live && lowLatencyRef.current),
        // 字幕は、FRAG_PARSING_METADATA で受け取った ID3 から描く。hls.js の字幕と、ID3 を入れる TextTrack は使わない。
        // TextTrack は、CSP で禁じた data: の URL を読もうとする。
        enableID3MetadataCues: false,
        enableEmsgMetadataCues: false,
        enableDateRangeMetadataCues: false,
        enableWebVTT: false,
        enableCEA708Captions: false,
      });
      if (!live && start.current !== undefined) {
        unfollow = followSlidingPlaylist(instance, HlsClass.Events, video, start.current);
      }
      // tsreadex が、字幕と文字スーパーを ID3 に入れて運ぶ (設計書 7.3)。時刻は、video の時刻にそろっている。
      instance.on(HlsClass.Events.FRAG_PARSING_METADATA, (_event, data) => {
        for (const sample of data.samples) {
          captionsRef.current?.feedID3(sample.data, sample.pts);
        }
      });
      // エンコードした後のビットレートは、セグメントの大きさを長さで割って出す (#828)。
      // kyusu のプレイリストは画質ごとに 1 本で、解像度とコーデックを書かないので、コーデックは読んだセグメントから取る。
      let codecs: { video: string | null; audio: string | null } = { video: null, audio: null };
      instance.on(HlsClass.Events.BUFFER_CODECS, (_event, data) => {
        codecs = { video: data.video?.codec ?? null, audio: data.audio?.codec ?? null };
      });
      // 画面の時刻 0 に当たる放送の時刻 (#1515)。hls.js は、最初に読んだセグメントの PTS から、画面の時刻 0 に置く PTS (initPTS) を決める。
      // kyusu はライブのセグメントの PTS を放送の PTS のままにするので、これが放送の時刻の起点になる。録画の仮想 HLS は放送の PTS ではないので使わない。
      let origin: number | null = null;
      instance.on(HlsClass.Events.INIT_PTS_FOUND, (_event, data) => {
        if (live && data.id === 'main') {
          origin = Math.round((data.initPTS * 90_000) / data.timescale);
        }
      });
      // ライブで、kyusu がプレイリストに載せた最後のセグメント (endSN) を読み終えているか (#2524)。
      // 番号が等しいかで見るので、kyusu がセッションを起こし直して番号が 0 に戻っても、読み終えたことにはならない。
      let endSN: number | null = null;
      let loadedSN: number | null = null;
      let loadingFrag = false;
      let caughtUp = false;
      const reportCaughtUp = () => {
        const next = live && endSN !== null && loadedSN === endSN && !loadingFrag;
        if (next !== caughtUp) {
          caughtUp = next;
          handlers.current.onCaughtUp?.(next);
        }
      };
      // lastEndSN は、これまでに読んだライブのプレイリストの、最後のセグメントの番号。番号が戻ったら (#2814)、kyusu がセッションを起こし直した
      // (サーバーが入れ替わった) とみなす。hls.js は、戻った番号のセグメントを読み終えたものとして 1 つも読まないので、映像が止まったまま
      // 戻らない。読まれない kyusu はセッションを止めて番号を 0 に戻すので、待っても前の番号を超えない。
      let lastEndSN: number | null = null;
      let restarted = false;
      instance.on(HlsClass.Events.LEVEL_LOADED, (_event, data) => {
        endSN = data.details.live ? data.details.endSN : null;
        reportCaughtUp();
        if (!live || endSN === null) {
          return;
        }
        // 読み直して hls.js を作り直すまでに、次のプレイリストが届くことがあるので、通知するのは 1 回だけにする。
        if (!restarted && lastEndSN !== null && endSN < lastEndSN) {
          restarted = true;
          instance.stopLoad();
          handlers.current.onError?.(new Error('the live session was restarted'));
        }
        lastEndSN = endSN;
      });
      instance.on(HlsClass.Events.FRAG_LOADING, (_event, data) => {
        if (data.frag.type === 'main') {
          loadingFrag = true;
          reportCaughtUp();
        }
      });
      instance.on(HlsClass.Events.FRAG_LOADED, (_event, data) => {
        if (data.frag.type === 'main') {
          loadingFrag = false;
          loadedSN = typeof data.frag.sn === 'number' ? data.frag.sn : loadedSN;
          reportCaughtUp();
        }
        const level = instance.levels[data.frag.level];
        if (data.frag.type !== 'main' || level === undefined) {
          return;
        }
        const bandwidth = instance.bandwidthEstimate;
        // 読むのにかかった時間は、最初のバイトが届いてから読み終えるまで。往復の待ちは数えない (#1513)。
        const { first, end } = data.frag.stats.loading;
        handlers.current.onSegment?.({
          bytes: data.payload.byteLength,
          seconds: data.frag.duration,
          transferMs: end > first && first > 0 ? end - first : null,
          encoded: {
            width: level.width,
            height: level.height,
            videoCodec: level.videoCodec ?? codecs.video,
            audioCodec: level.audioCodec ?? codecs.audio,
            bandwidth: Number.isFinite(bandwidth) && bandwidth > 0 ? bandwidth : null,
          },
          mediaOrigin: origin,
        });
      });
      instance.on(HlsClass.Events.MANIFEST_PARSED, () => {
        parsed = true;
        handlers.current.onLoaded?.();
        if (!stayPaused) {
          void video.play().catch(() => {});
        }
      });
      instance.on(HlsClass.Events.ERROR, (_event, data) => {
        // 読めなかったセグメントは、hls.js が読み直すまで、読んでいる最中とはみなさない。
        if (data.frag?.type === 'main') {
          loadingFrag = false;
          reportCaughtUp();
        }
        // プレイリストを読めなかったら、次のセグメントが載ったかが分からないので、読み終えたとはみなさない。
        // 回線が切れて読み直しが続く間に、送り手を待っているとみなして詰まりを数えなくなるのを避けるため。
        if (data.type === HlsClass.ErrorTypes.NETWORK_ERROR && data.frag === undefined) {
          endSN = null;
          reportCaughtUp();
        }
        if (data.response?.code === tooLargeStatus && handlers.current.onTooLarge !== undefined) {
          instance.stopLoad();
          handlers.current.onTooLarge();

          return;
        }
        // 致命的でないエラーは、hls.js が読み直して回復する。
        if (data.fatal) {
          handlers.current.onError?.(new Error(`${data.type}: ${data.details}`));
        }
      });
      // 読み直したら、前の hls.js が読み終えていたことを引き継がない。
      handlers.current.onCaughtUp?.(false);
      // ライブを読み直すと、video の時刻の基準が変わるので、前の字幕を破棄する。
      captionsRef.current?.reset();
      instance.loadSource(url);
      instance.attachMedia(video);
      hlsRef.current = instance;
    };
    // hls.js のコードを読めなければ (通信が切れたときなど)、切れたときと同じく通知し、画面につなぎ直させる。
    startHls().catch((error: unknown) => {
      if (!destroyed) {
        handlers.current.onError?.(error instanceof Error ? error : new Error(String(error)));
      }
    });

    // ライブを一時停止したら、プレイリストもセグメントも読まない (#534)。読み続けると、kyusu はセグメントを要求されないので
    // セッションを止め、プレイリストの要求でまたチューナーと FFmpeg を起動する、を繰り返す。
    // すぐに再開したら続きから読み、長く止めていたら、最新の位置から読み直す。
    // 止めている間は一定の時間まで、kyusu にセッションを残すよう求め続ける (#2524)。セッションがもう無ければ (404)、求めるのをやめる。
    let pausedAt: number | null = null;
    let holdTimer: number | null = null;
    const stopHolding = () => {
      if (holdTimer !== null) {
        window.clearInterval(holdTimer);
        holdTimer = null;
      }
    };
    const pause = () => {
      if (!live || !parsed) {
        return;
      }
      pausedAt = Date.now();
      hlsRef.current?.stopLoad();
      stopHolding();
      const target = liveHoldUrl(url);
      const timer = window.setInterval(() => {
        if (pausedAt === null || Date.now() - pausedAt >= liveHoldMs) {
          stopHolding();

          return;
        }
        void fetch(target, { cache: 'no-store' }).then(
          (response) => {
            // 前の一時停止の応答が遅れて届いても、次の一時停止の要求は止めない。
            if (!response.ok && holdTimer === timer) {
              stopHolding();
            }
          },
          () => {},
        );
      }, liveHoldIntervalMs);
      holdTimer = timer;
    };
    const play = () => {
      stopHolding();
      if (pausedAt === null) {
        return;
      }
      const paused = Date.now() - pausedAt;
      pausedAt = null;
      if (paused < liveResumeLimitMs) {
        hlsRef.current?.startLoad();
      } else {
        setGeneration((n) => n + 1);
      }
    };
    video.addEventListener('pause', pause);
    video.addEventListener('play', play);

    return () => {
      destroyed = true;
      stopHolding();
      unfollow();
      video.removeEventListener('pause', pause);
      video.removeEventListener('play', play);
      // hls.js を外すと、ブラウザは video を止めるので、外す前に見る。終わりまで再生して止まったのは、一時停止とみなさない。
      // プレイリストを読み終える前に読み直すなら、まだ video は止まったままなので、前から引き継いだ値をそのまま渡す。
      // ライブは、止めたまま読み直すのがチャンネルか画質を変えたときだけなので、読み直したら再生する。次の読み込みで見る。
      keepPaused.current = parsed ? video.paused && !video.ended : stayPaused;
      hlsRef.current?.destroy();
      hlsRef.current = null;
    };
  }, [mediaRef, url, live, generation]);

  useEffect(() => {
    overlayRef.current?.setInterpolate(interpolate);
  }, [interpolate]);

  useEffect(() => {
    overlayRef.current?.setUpscale(superResolution);
  }, [superResolution]);

  // 切り抜きと、鮮鋭化の強さ、拡大の方式を変えたら、拡大する大きさを決め直し、止めている間のフレームも描き直す。
  const { scale: cropScale, stretchX: cropStretchX } = crop;
  useEffect(() => {
    overlayRef.current?.refresh();
  }, [cropScale, cropStretchX, superResolutionStrength, superResolutionMethod]);

  useEffect(() => {
    captionsRef.current?.setVisible(captions && !covered.current);
  }, [captions]);

  useEffect(() => {
    captionsRef.current?.setSuperimposeVisible(superimpose);
  }, [superimpose]);

  const { stroke, backgroundOpacity } = captionStyle;
  useEffect(() => {
    captionsRef.current?.setStyle({ stroke, backgroundOpacity });
  }, [stroke, backgroundOpacity]);

  return (
    <div className={classes.frame}>
      {/* 切り抜き (#496) で拡大した映像と字幕を、枠の外に出さない。 */}
      {/* 画面いっぱいに広げるときは (#1599)、枠の外まで広げ、全画面の画面の端で切る。 */}
      <div
        className={classes.clip}
        data-fill={crop.fill === true && isCropped(crop) ? '' : undefined}
      >
        <div
          ref={frameRef}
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
