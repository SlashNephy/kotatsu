/// <reference lib="webworker" />
// ブラウザ内でデコードする経路 (#1516、設計書 7.2) の worker。
// TS を読んで PES に分け (tsDemux)、映像を利用者が選んだ WASM のデコーダ (decodeVideo) で、音声を WASM の FFmpeg で
// デコードする。映像は OffscreenCanvas に WebGL2 で描き (pictureRenderer)、音声はメインスレッドへ渡す。時計は、メインスレッドが鳴らしている音 (decodeClock) で、
// フレームを出す間合いは、メインスレッドから届く画面の切り替わりの時刻で決める (fieldPacer)。
// 間に合っているかは decodeJudge で判定し、少し遅れたら B フレームを省き、間に合わなければメインスレッドへ通知する。
// 映像の拡大 (#1654、#2276) は、変換の経路と同じ処理 (pictureUpscaler) を、メインスレッドから届く設定と大きさで使う。
// 2:3 プルダウンの放送 (#2276) は、フィールドの差から位相を決め (telecine)、同じフレームのフィールドを組み合わせた 24p のフレームを映す。
// フレームの補間 (#1655) は、変換の経路と同じく 24p と 29.97p (インタレースでないフレーム) だけで、次のフレームとの間を作って映す。
import createFFmpegModule, { type DecoderModule as FFmpegModule } from '@kotatsu/ffmpeg-decoder';

import { AdtsSplitter } from './adtsFrames';
import { BroadcastRates } from './broadcastRates';
import { chooseAudioPid, type DualMonoChannel, routeDualMono, startsWithPce } from './decodeAudio';
import { AudioStretch } from './audioStretch';
import { DecodeClock } from './decodeClock';
import { DecodeJudge, type Verdict } from './decodeJudge';
import { decodeThreads, openBuiltinVideo, openFFmpegVideo, type VideoDecoder } from './decodeVideo';
import type {
  DecodeAudioStream,
  DecodeDisplay,
  DecodeLagStats,
  DecodePictureStats,
  DecodeStats,
  FromDecodeWorker,
  ToDecodeWorker,
} from './decodeProtocol';
import { FieldPacer } from './fieldPacer';
import { createDrawPacer } from './interpolationTiming';
import { PictureQueue, type QueuedPicture, referenceOf } from './pictureQueue';
import {
  type ColorMatrix,
  type DrawRequest,
  type PictureSlot,
  PictureRenderer,
  type PlanePointer,
} from './pictureRenderer';
import {
  createPictureUpscaler,
  defaultSuperResolutionStrength,
  type PictureUpscaler,
} from './pictureUpscaler';
import { PtsTimeline, ptsTicksPerSecond } from './ptsTimeline';
import { decodeStreamEndpoint } from './route';
import { ReadWait } from './readWait';
import {
  assembleFilm,
  type FieldFrame,
  FieldSampler,
  maxCombing,
  TelecineDetector,
} from './telecine';
import { type TsPes, TsDemuxer } from './tsDemux';
import type { VideoDecoderName } from './videoDecoder';
import { VsyncGate } from './vsyncGate';

declare const self: DedicatedWorkerGlobalScope;

// params は、#1516 の「決めるパラメーター」のうち、worker が使うもの (PTS の単位)。
const params = {
  // lookahead は、映す PTS のこれだけ前までデコードしておく量。重いフレームのデコード時間より長くする。
  lookahead: 0.2 * ptsTicksPerSecond,
  // maxDecoded は、デコードして待たせるフレームの上限。並べ替え (B フレーム) と先読みに要る枚数より多くする。
  maxDecoded: 8,
  // audioAhead は、鳴っている位置のこれだけ先まで、音をデコードして渡す量。
  audioAhead: 1 * ptsTicksPerSecond,
  // maxCompressed は、デコードしていない映像の PES を持つ長さの上限。止めている間にバッファし続けない。
  maxCompressed: 10 * ptsTicksPerSecond,
  // audioKeep は、鳴っている位置より前の音声のフレームを残す長さ。選び直したら、鳴っている位置から渡し直すのに使う (#2165)。
  audioKeep: 0.5 * ptsTicksPerSecond,
  // readAhead は、映している位置より先に読んでおく映像の長さの上限。録画の配信は等速より速く届くので、
  // これを超えたら、映して減るまで読むのを待つ (#2166)。maxCompressed より短くし、映す前のデータを破棄しない。
  readAhead: 5 * ptsTicksPerSecond,
};

// wasmURLs は、デコーダの WebAssembly の URL。Vite にワーカーへ埋め込ませず、明示的な URL で配信して、
// ストリーミングコンパイルを効かせる (設計書 7.2、#1516)。builtin は MPEG-2 のデコーダ (vendor/mpeg2-decoder) で、
// threaded は複数のスレッドでデコードするもの。
// ffmpeg は FFmpeg で、音声にはいつも使い、映像には利用者が選んだときに使う。
const wasmURLs = {
  builtin: {
    single: `${import.meta.env.BASE_URL}mpeg2-decoder/decoder.wasm`,
    threaded: `${import.meta.env.BASE_URL}mpeg2-decoder/threads/decoder.wasm`,
  },
  ffmpeg: `${import.meta.env.BASE_URL}ffmpeg/decoder.wasm`,
};

// AV_SAMPLE_FMT_FLTP (libavutil/samplefmt.h)。AAC のデコーダは、この形で出す。
const sampleFormatFloatPlanar = 8;
// matrix_coefficients (ITU-T H.262 Table 6-9) のうち、BT.601 のもの (BT.470 System B/G、SMPTE 170M) と、指定のないもの。
const bt601Matrices = new Set([5, 6]);
const matrixUnspecified = 2;
// 映像の PES に sequence_header_code (00 00 01 B3) があれば、そこから GOP が始まる (I フレームから映せる)。
const sequenceHeader = [0x00, 0x00, 0x01, 0xb3];

type CompressedVideo = { pts: number | null; data: Uint8Array; keyframe: boolean };
// CompressedAudio は、デコードしていない ADTS のフレーム。channels は channel_configuration (0 はデュアルモノ)。
type CompressedAudio = { pts: number; duration: number; channels: number; data: Uint8Array };

// AudioEs は、番組の音声の ES 1 つの、デコードしていないフレーム。鳴らさない ES も、選び直したときのために少し残す (#2165)。
type AudioEs = {
  componentTag: number | null;
  adts: AdtsSplitter;
  frames: CompressedAudio[];
  // dualMono は、デュアルモノ (channel_configuration が 0) のフレームが届いたか。
  dualMono: boolean;
};

// Holder は、デコードしたフレームを上げたテクスチャと、それを使っているものの数。0 になったら renderer に返す。
// 2:3 プルダウンから組み直したフレームは、2 つのデコードしたフレームのフィールドを使う。
type Holder = { slot: PictureSlot; refs: number };

// Shown は、待ち行列に入れる、映すフレーム。上のフィールドの行は top から、下のフィールドの行は bottom から取る。
// 組み直したフレームでなければ、top と bottom は同じで、film は false。
type Shown = { top: Holder; bottom: Holder; film: boolean };

// Telecine は、2:3 プルダウンを見分けるための、読み込みごとの状態。
type Telecine = {
  detector: TelecineDetector;
  sampler: FieldSampler;
  // previous は、1 つ前にデコードしたフレーム。組み直すときに、そのフィールドを使うので、参照を 1 つ持つ。
  previous: FieldFrame<Holder> | null;
  // duration は、デコードしたフレーム 1 つの長さ (隣り合うフレームの PTS の差のうち、いちばん小さいもの)。
  duration: number | null;
  // pushedUntil は、待ち行列に最後に入れたフレームの PTS。組み直したフレームと、そのままのフレームを入れ替えるときに、時刻が戻らないようにする。
  pushedUntil: number | null;
};

type Loading = {
  load: number;
  abort: AbortController;
  demuxer: TsDemuxer;
  timeline: PtsTimeline;
  video: CompressedVideo[];
  // audios は、番組の音声の ES (PMT の順)。
  audios: Map<number, AudioEs>;
  origin: number | null;
  // audioSentUntil は、渡した音の終わりの PTS。
  audioSentUntil: number | null;
  // audioCursor は、デコーダに渡したフレームの終わりの PTS。これより後のフレームから渡す。
  audioCursor: number | null;
  // cutting は、選び直した音をどこから渡すか、メインスレッドの返事 (audioFrom) を待っている切り替えの番号。
  // 待っていなければ null。待つ間は音を渡さない。続けて選び直したら、前の切り替えの返事は使わない。
  cutting: number | null;
  // receivedPostedAt は、届いた音の終わりを最後に送った時刻 (performance の時刻)。
  receivedPostedAt: number;
  // stretch は、渡す音を再生の速さに合わせて伸び縮みさせるもの (#2884)。速さを変えたら、切った位置から作り直す。
  stretch: AudioStretch;
  // pceSeen は、デュアルモノの ES で、チャンネルの構成 (PCE) をデコーダに渡したか。渡すまでは、デコードできないフレームを渡さない。
  // デコーダは、dec_flush でやり直しても、読んだ構成を保持している。デュアルモノでないフレームを渡したら、その構成に替わるので戻す。
  pceSeen: boolean;
  presented: boolean;
  shape: string | null;
  bytesRead: number;
  // rates は、読んだ TS から数える放送の内訳と放送の時計 (#2665)。ratesPostedAt は、最後に送った時刻 (performance.now)。
  rates: BroadcastRates;
  ratesPostedAt: number;
  // waitKeyframe は、I フレームから始まる PES まで映像を破棄するか (読み始め、見えるようになった直後)。
  waitKeyframe: boolean;
  // audioPid は、鳴らす音声の ES の PID。選んだ ES (audioSelection) が番組になければ、PMT の最初の音声。
  audioPid: number | null;
  // audioStart は、時計が動く前に渡し始めた音の PTS。時計が動くまでは、ここから先読みの分だけ渡す。
  audioStart: number | null;
  // lastVideoPts は、最後に届いた映像の PES の PTS。時刻を持たない文字スーパーの時刻に使う。
  lastVideoPts: number | null;
  // firstVideoPts は、最初の I フレームの PTS。時計が動く前に、どれだけ先まで読んだかを数える起点にする。
  firstVideoPts: number | null;
  // nextPts は、PTS のないフレームに当てる時刻。
  nextPts: number | null;
  telecine: Telecine;
  // shownUntil は、最後に描いたフレームの終わりの PTS。映すフレームが時計からどれだけ遅れたかを出すのに使う。
  shownUntil: number | null;
  // picture は、最後にデコードしたフレームの、符号化された大きさと走査の方式。再生の情報に出す。
  picture: { width: number; height: number; interlaced: boolean } | null;
  // interpolating は、最後に映したときに、フレームの間を補間していたか。
  interpolating: boolean;
  // lag は、映像だけの遅れの様子。再生の情報に出す。
  lag: DecodeLagStats;
  // shownSamples は、様子を送るたびに記録した、映したフィールドとフレームの数 (frames) と、そのときの時刻 (time、秒)。
  // フレームレートを、数えた時点と同じ時点の時刻で計測するのに使う。
  shownSamples: { frames: number; time: number }[];
  // droppedSeen は、判定へ渡し終えた、映さずに破棄したフレームの数。
  droppedSeen: number;
  // drained は、先読みが上限を超えて読むのを待っている間の、待ちを解く関数。待っていなければ null。
  drained: (() => void) | null;
  // readWait は、読むのを待ったかを数えるもの。様子を送るたびに確認する。
  readWait: ReadWait;
  // eof は、配信を読み終えたか。読み終えても、読んだ分を映し終えるまでは ended を送らない。
  eof: boolean;
  endedSent: boolean;
};

type Engine = {
  video: VideoDecoder;
  // audio は、音声のデコーダを持つ FFmpeg のモジュール。
  audio: FFmpegModule;
  audioDecoder: number;
  renderer: PictureRenderer;
  // upscaler は、フレームを拡大か擬似 HDR で描く処理 (#1654、#1656)。どちらも切っている間は、renderer に渡さない。
  upscaler: PictureUpscaler;
  queue: PictureQueue<Shown>;
  // input は、音声のデコーダの WASM へデータを渡す領域。
  input: { pointer: number; size: number };
  matrix: ColorMatrix;
};

let engine: Engine | null = null;
// display は、メインスレッドから届いた、フレームを映す大きさと拡大の設定。届くまでは拡大しない。
let display: DecodeDisplay = {
  box: null,
  zoom: { x: 1, y: 1 },
  superResolution: false,
  strength: defaultSuperResolutionStrength,
  method: 'fsr',
  hdr: false,
  interpolate: false,
  maxRate: null,
};
// drawPacer は、補間したフレームを出す回数を、上限 (display.maxRate) までに抑える。
const drawPacer = createDrawPacer();
// lastDrawn は、最後に描いたフレーム。拡大の設定や大きさを変えて canvas が消えたときに、止めていても描き直すのに使う。
// 待ち行列は、映しているフレームを次のフレームに替えるまで残すので、slot はそれまで使える。
let lastDrawn: DrawRequest | null = null;
// hdrFailed は、擬似 HDR で描けなかったと upscaler が通知したこと。描いた後に、描く大きさを決め直す。
let hdrFailed = false;
// lastShown は、lastDrawn で描いたフレーム。
let lastShown: Shown | null = null;
// retained は、待ち行列を空にしても (録画を止めると、読み込みも止める)、描き直すために残した lastShown。
// 別のフレームを描いたら、返す。
let retained: Shown | null = null;
// mainOrigin は、メインスレッドの performance.timeOrigin。mainNow で、メインスレッドの performance の時刻にそろえる。
let mainOrigin = performance.timeOrigin;

// mainNow は、今の時刻を、メインスレッドの performance の時刻で返す。時計 (decodeClock) はメインスレッドの時刻で合わせるため。
function mainNow(): number {
  return performance.now() + performance.timeOrigin - mainOrigin;
}
let loading: Loading | null = null;
// cuts は、音声を選び直した回数。メインスレッドとの切り替えのやり取りに番号として付ける。
let cuts = 0;
// playbackRate は、再生の速さ (#2884)。読み込み直しても保つ。
let playbackRate = 1;
// audioSelection は、利用者が選んだ音声 (#2165)。読み込み直しても保ち、番組にその ES がなければ最初の ES を鳴らす。
const audioSelection: { pid: number | null; dualMono: DualMonoChannel } = {
  pid: null,
  dualMono: 'main',
};
const clock = new DecodeClock();
const pacer = new FieldPacer();
const vsyncs = new VsyncGate(onVsync);
let visible = true;
let presented = 0;
// helping は、デコードを手伝っている worker の数 (decodeHelpers.ts)。
let helping = 0;
// shownWindow は、フレームレートを平均する、様子を送る回数 (再生の情報の fpsWindow と同じ)。
const shownWindow = 5;
const decodeTimes: number[] = [];
const judge = new DecodeJudge();
let statsTimer: ReturnType<typeof setInterval> | null = null;
// supplyInterval は、画面の書き換えを待たずに、音を渡して続きを読ませる間隔 (ミリ秒)。先に渡しておく音 (audioAhead) より短くする。
const supplyInterval = 250;
let supplyTimer: ReturnType<typeof setInterval> | null = null;

// primeTicks は、音を渡し直すときに、デコーダを慣らすために手前からデコードし直す量 (PTS の単位)。AAC の 1 フレーム
// (48kHz で約 21ms) より長くする。
const primeTicks = 0.05 * ptsTicksPerSecond;

// receivedIntervalMs は、届いた音の終わりを画面へ送る最短の間隔。ライブでは、届くたびに送る (届く間隔を低遅延モードが数える)。
// 録画は等速より速く届くので、間を空けて送る量を抑える。
const receivedIntervalMs = 50;

// postReceived は、鳴らす音声の、届いた音の終わりの PTS を、メインスレッドへ送る (#2884)。低遅延モードが、
// 届いた量 (バッファ) と届く間隔を数えるのに使う。予約した音は鳴っている位置の少し先までなので、それでは届いた量が分からない。
function postReceived(current: Loading): void {
  const es = current.audioPid === null ? undefined : current.audios.get(current.audioPid);
  const last = es?.frames.at(-1);
  if (last === undefined || performance.now() - current.receivedPostedAt < receivedIntervalMs) {
    return;
  }
  current.receivedPostedAt = performance.now();
  post({ type: 'received', load: current.load, pts: last.pts + last.duration });
}

// fastRateLimit は、これより速く再生している間は、間に合わないことでほかの経路へ移さない速さ。低遅延モードで寄せる速さ。
const fastRateLimit = 1.1;

// ratesIntervalMs は、読んだ TS から数えた内訳を、画面へ送る間隔 (#2665)。
const ratesIntervalMs = 1_000;

function post(message: FromDecodeWorker, transfer: Transferable[] = []): void {
  self.postMessage(message, transfer);
}

self.onmessage = (event: MessageEvent<ToDecodeWorker>) => {
  // 専用の Worker に送れるのは、作った画面のスレッドだけで、そのメッセージの origin は空になる (Chromium と Firefox)。
  // 空にしないブラウザでも通るよう、同じ origin も受け、ほかの origin のものは読まない。
  if (event.origin !== '' && event.origin !== self.location.origin) {
    return;
  }
  const message = event.data;
  switch (message.type) {
    case 'start':
      mainOrigin = message.timeOrigin;
      void start(message.canvas, message.videoDecoder);
      break;
    case 'helping':
      helping += 1;
      break;
    case 'load':
      load(message.load, message.url, message.serviceId);
      break;
    case 'stop':
      stop();
      break;
    case 'clock':
      if (loading?.load === message.load) {
        const started = clock.at(mainNow()) === null;
        // 配信を読み終え、音をすべて鳴らし終えたら、時計を音の終わりで止めずに進める。止めると、音より長い映像の残りを
        // 映せず、映し終えたことも分からないので、ended を送れない。
        if (message.finished && loading.eof && audioFed(loading)) {
          clock.continuePast(message.pts, message.perf, playbackRate);
          // 見えていない間は映像を映さないので、音を鳴らし終えたら終わりとする。
          if (!visible) {
            sendEnded(loading);
          }
        } else {
          clock.observe(message.pts, message.perf, message.rate);
        }
        // 時計が動き出したときは、映す時刻が飛ぶ。追いつくまでの間は、間に合っているかを数えない。
        // 合わせ直したときは数える。間に合わない端末では、音が途切れて合わせ直しが続き、数えないままになるため。
        if (started && visible) {
          judge.resume(performance.now());
        }
      }
      break;
    case 'vsync':
      vsyncs.push(message.time);
      break;
    case 'visible':
      setVisible(message.visible);
      break;
    case 'selectAudio':
      selectAudio(message.pid, message.dualMono);
      break;
    case 'rate':
      setPlaybackRate(message.rate);
      break;
    case 'audioFrom':
      if (loading?.load === message.load && loading.cutting === message.cut) {
        resumeAudio(loading, message.pts);
      }
      break;
    case 'display': {
      const { type: _, ...next } = message;
      display = next;
      applyDisplay();
      break;
    }
  }
};

async function start(canvas: OffscreenCanvas, videoDecoder: VideoDecoderName): Promise<void> {
  try {
    const ffmpeg = createFFmpegModule({ locateFile: () => wasmURLs.ffmpeg });
    const [video, audio] = await Promise.all([
      videoDecoder === 'ffmpeg'
        ? ffmpeg.then(openFFmpegVideo)
        : openBuiltinVideo(
            wasmURLs.builtin,
            decodeThreads(self.crossOriginIsolated, navigator.hardwareConcurrency),
          ),
      ffmpeg,
    ]);
    const audioDecoder = audio._dec_open(1);
    if (audioDecoder === 0) {
      throw new Error('failed to open the audio decoder');
    }
    const renderer = new PictureRenderer(canvas);
    canvas.addEventListener('webglcontextlost', () => {
      post({ type: 'error', load: loading?.load ?? null, message: 'the WebGL context was lost' });
    });
    engine = {
      video,
      audio,
      audioDecoder,
      renderer,
      upscaler: createPictureUpscaler({
        zoom: () => display.zoom,
        strength: () => display.strength,
        method: () => display.method,
        upscale: () => display.superResolution,
        hdr: () => display.hdr,
        onUnavailable: (error) => {
          console.warn('upscaling is unavailable; showing the pictures as they are', error);
        },
        onHDRUnavailable: (error) => {
          console.warn('HDR output is unavailable; showing the pictures in SDR', error);
          hdrFailed = true;
        },
        onAnime4KUnavailable: (error) => {
          console.warn('Anime4K is unavailable; upscaling with FSR only', error);
        },
      }),
      queue: new PictureQueue((shown) => releaseShown(renderer, shown)),
      input: { pointer: 0, size: 0 },
      matrix: 'bt709',
    };
    // 用意している間に届いた設定を当てる。
    applyDisplay();
    // 音声のデコーダか WebGL を用意できずに終わるときは、手伝う worker を立てない。
    if (video.help !== null) {
      post({ type: 'help', help: video.help });
    }
    post({ type: 'ready' });
  } catch (error) {
    console.error('failed to start the decoder', error);
    post({ type: 'error', load: null, message: errorMessage(error) });
  }
}

function load(load: number, url: string, serviceId: number | null): void {
  stop();
  const timeline = new PtsTimeline();
  const abort = new AbortController();
  const current: Loading = {
    load,
    abort,
    timeline,
    video: [],
    audios: new Map(),
    origin: null,
    audioSentUntil: null,
    audioCursor: null,
    cutting: null,
    stretch: new AudioStretch(playbackRate),
    receivedPostedAt: Number.NEGATIVE_INFINITY,
    pceSeen: false,
    presented: false,
    shape: null,
    bytesRead: 0,
    rates: new BroadcastRates(serviceId),
    ratesPostedAt: Number.NEGATIVE_INFINITY,
    waitKeyframe: true,
    nextPts: null,
    telecine: newTelecine(),
    shownUntil: null,
    picture: null,
    interpolating: false,
    lag: { lag: null, maxLag: 0, jumps: 0 },
    shownSamples: [],
    droppedSeen: 0,
    drained: null,
    readWait: new ReadWait(),
    eof: false,
    endedSent: false,
    audioPid: null,
    audioStart: null,
    lastVideoPts: null,
    firstVideoPts: null,
    demuxer: new TsDemuxer({
      serviceId,
      onProgram: (program) => {
        // 番組の音声の ES を読み直す。番組から消えた ES のフレームは破棄する。
        const audios = new Map<number, AudioEs>();
        for (const stream of program.audios) {
          audios.set(
            stream.pid,
            current.audios.get(stream.pid) ?? {
              componentTag: stream.componentTag,
              adts: new AdtsSplitter(),
              frames: [],
              dualMono: false,
            },
          );
        }
        current.audios = audios;
        // 鳴らすのは 1 つの ES だけ。複数の ES を 1 つのデコーダに混ぜると、音が壊れる。
        const pid = chooseAudioPid([...audios.keys()], audioSelection.pid);
        if (current.audioPid !== pid) {
          current.audioPid = pid;
          restartAudio(current);
        }
        postAudioTracks(current);
      },
      onPes: (pes) => onPes(current, pes),
    }),
  };
  loading = current;
  judge.start(performance.now());
  if (!visible) {
    judge.hide();
  }
  statsTimer = setInterval(() => {
    sendStats(current);
    judgeTick(current);
  }, 1_000);
  supplyTimer = setInterval(() => supply(current), supplyInterval);
  void read(current, url);
}

function stop(): void {
  if (statsTimer !== null) {
    clearInterval(statsTimer);
    statsTimer = null;
  }
  if (supplyTimer !== null) {
    clearInterval(supplyTimer);
    supplyTimer = null;
  }
  if (loading !== null) {
    loading.abort.abort();
    if (engine !== null) {
      resetTelecine(engine, loading);
    }
    loading = null;
  }
  clock.reset();
  pacer.reset();
  presented = 0;
  decodeTimes.length = 0;
  if (engine !== null) {
    if (judge.skippingB) {
      engine.video.setSkipB(false);
    }
    clearQueue(engine);
    // 映さずに破棄した数は、読み込みごとに数え直す (getVideoPlaybackQuality と同じ)。
    engine.queue.dropped = 0;
    engine.video.reset();
    engine.audio._dec_flush(engine.audioDecoder);
  }
}

async function read(current: Loading, url: string): Promise<void> {
  try {
    // 受け取った URL をそのまま読まずに、ライブ視聴か録画の TS のパスへ組み直し、ほかのホストやパスを読まないようにする。
    const endpoint = decodeStreamEndpoint(url);
    if (endpoint === null) {
      throw new Error('the stream is neither a live stream nor a recording');
    }
    const response = await fetch(endpoint, {
      signal: current.abort.signal,
      cache: 'no-store',
      credentials: 'same-origin',
    });
    if (!response.ok || response.body === null) {
      throw new Error(`failed to read the stream: ${response.status}`);
    }
    const reader = response.body.getReader();
    current.abort.signal.addEventListener('abort', () => wakeReader(current));
    for (;;) {
      // 先に読んだ分が上限を超えたら、映して減るまで待つ。ライブは等速で届くので、待つことはない。
      while (readAheadOf(current) > params.readAhead && !current.abort.signal.aborted) {
        current.readWait.start();
        await new Promise<void>((resolve) => {
          current.drained = resolve;
        });
      }
      current.readWait.stop();
      const { done, value } = await reader.read();
      if (done) {
        break;
      }
      current.bytesRead += value.length;
      // 受け取ったところで数え、受け取った時刻と PCR の組を作る。デコードで待った時間を、放送の時計に入れないためである。
      current.rates.push(value, Date.now());
      if (performance.now() - current.ratesPostedAt >= ratesIntervalMs) {
        current.ratesPostedAt = performance.now();
        post({ type: 'rates', load: current.load, rates: current.rates.snapshot() });
      }
      current.demuxer.push(value);
      postReceived(current);
    }
    current.demuxer.flush();
    // 読み終えたら、読んだ分を映し終えたとき (onVsync) か、見えていない間は音を鳴らし終えたときに ended を送る。
    // 読むものが残っていないので、映し終えるまでは、読むのを待っているのと同じに扱う。
    current.eof = true;
    current.readWait.start();
  } catch (error) {
    if (!current.abort.signal.aborted) {
      post({ type: 'error', load: current.load, message: errorMessage(error) });
    }
  }
}

// sendEnded は、終わりまで再生したことを 1 度だけ通知する。
function sendEnded(current: Loading): void {
  if (!current.endedSent) {
    current.endedSent = true;
    post({ type: 'ended', load: current.load });
  }
}

// supply は、音を先読みの分まで渡し、先読みが減っていれば続きを読ませる。見えていない間は画面の書き換え (onVsync) が
// 来ないので、これだけが再生を続けさせる。
function supply(current: Loading): void {
  if (loading !== current) {
    return;
  }
  feedAudio(current, clock.at(mainNow()));
  if (current.drained !== null && readAheadOf(current) <= params.readAhead) {
    wakeReader(current);
  }
}

// setOrigin は、画面の時刻 0 に当たる PTS を決めて通知する。
function setOrigin(current: Loading, pts: number): void {
  if (current.origin === null) {
    current.origin = pts;
    post({ type: 'origin', load: current.load, pts });
  }
}

// readAheadOf は、映している位置より先に読んである映像の長さ (PTS の単位)。時計が動く前は、最初の映像から数える。
function readAheadOf(current: Loading): number {
  const newest = current.video.at(-1)?.pts ?? null;
  const now = clock.at(mainNow()) ?? current.firstVideoPts;

  return newest === null || now === null ? 0 : newest - now;
}

// wakeReader は、先読みが上限を超えて待っている読み込みに、先読みの長さを確認し直させる。
function wakeReader(current: Loading): void {
  const drained = current.drained;
  current.drained = null;
  drained?.();
}

function onPes(current: Loading, pes: TsPes): void {
  const pts = pes.pts === null ? null : current.timeline.extend(pes.pts);
  switch (pes.kind) {
    case 'video': {
      // sequence_header は PES の先頭に置かれるので、先頭の方だけを探す。
      const keyframe = includes(pes.data.subarray(0, 512), sequenceHeader);
      if (current.waitKeyframe) {
        // I フレームが来るまで映像を渡さない。P や B を先に渡すと、灰色の映像が出る。
        if (!keyframe) {
          return;
        }
        current.waitKeyframe = false;
      }
      if (pts !== null) {
        current.lastVideoPts = pts;
        current.firstVideoPts ??= pts;
        // 見えていない間はデコードしないので、最初の I フレームの時刻を起点にする。起点がないと、再生の位置を数えられない。
        if (!visible) {
          setOrigin(current, current.firstVideoPts);
        }
      }
      judge.onVideo(performance.now());
      current.video.push({ pts, data: pes.data, keyframe });
      trimVideo(current);
      // まだ時計がなければ、最初のフレームを出すために、ここでデコードを進める。
      if (clock.at(mainNow()) === null) {
        decodeVideo(current, null);
      }
      break;
    }
    case 'audio': {
      // 鳴らさない ES も、選び直したときに鳴っている位置から渡せるよう、フレームに分けて少し残す (#2165)。
      const es = current.audios.get(pes.pid);
      if (es === undefined) {
        return;
      }
      const playing = pes.pid === current.audioPid;
      for (const frame of es.adts.push(pes.data, pts)) {
        // 鳴らす ES の ADTS のフレームを切り出せたときだけ、音が届いたとみなす (ADTS でない内容なら、音が来ていない)。
        if (playing) {
          judge.onAudio();
        }
        es.frames.push({
          pts: frame.pts,
          duration: frame.duration,
          channels: frame.channels,
          data: frame.data,
        });
        // 番組や CM が替わると、同じ ES がデュアルモノになったり、ならなくなったりする。
        const dualMono = frame.channels === 0;
        if (dualMono !== es.dualMono) {
          es.dualMono = dualMono;
          postAudioTracks(current);
        }
      }
      trimAudio(current);
      if (playing) {
        feedAudio(current, clock.at(mainNow()));
      }
      break;
    }
    case 'captions':
    case 'superimpose': {
      // 文字スーパーは時刻を持たないので、届いたときの映像の時刻で出す。
      const time = pts ?? current.lastVideoPts;
      if (time !== null) {
        const data = pes.data.slice().buffer;
        post({ type: 'caption', load: current.load, kind: pes.kind, pts: time, data }, [data]);
      }
      break;
    }
  }
}

// trimAudio は、音声のフレームを、要らなくなった古い方から破棄する。時計が動いていれば、鳴っている位置より audioKeep 前まで残す。
// 時計が動く前 (鳴らし始める前) も、最新から maxCompressed を超えた分は破棄する。音ありの自動再生を拒否されている間に、
// バッファし続けないため。
function trimAudio(current: Loading): void {
  const now = clock.at(mainNow());
  for (const es of current.audios.values()) {
    const newest = es.frames.at(-1)?.pts ?? null;
    while (es.frames.length > 0) {
      const oldest = es.frames[0]!;
      const played = now !== null && oldest.pts + oldest.duration < now - params.audioKeep;
      const overflow = newest !== null && newest - oldest.pts > params.maxCompressed;
      if (!played && !overflow) {
        break;
      }
      es.frames.shift();
    }
  }
}

// selectAudio は、鳴らす音声を選び直す (#2165)。鳴らす ES かデュアルモノの振り分けが変わったら、鳴っている位置から渡し直す。
function selectAudio(pid: number | undefined, dualMono: DualMonoChannel | undefined): void {
  const before = { ...audioSelection };
  if (pid !== undefined) {
    audioSelection.pid = pid;
  }
  if (dualMono !== undefined) {
    audioSelection.dualMono = dualMono;
  }
  const current = loading;
  if (current === null) {
    return;
  }
  const next = chooseAudioPid([...current.audios.keys()], audioSelection.pid);
  const remixed =
    audioSelection.dualMono !== before.dualMono &&
    next !== null &&
    current.audios.get(next)?.dualMono === true;
  if (next !== current.audioPid || remixed) {
    current.audioPid = next;
    restartAudio(current);
  }
  postAudioTracks(current);
}

// restartAudio は、鳴らす音声を選び直したときに、デコーダをやり直し、メインスレッドに予約した音を破棄させる。
// どこから渡し直すかは、メインスレッドの返事 (audioFrom) で決める。
function restartAudio(current: Loading): void {
  if (engine !== null) {
    engine.audio._dec_flush(engine.audioDecoder);
  }
  cuts += 1;
  current.cutting = cuts;
  post({ type: 'audioCut', load: current.load, cut: cuts });
}

// setPlaybackRate は、再生の速さを変える (#2884)。予約した音はもとの速さなので、音声を選び直したときと同じく、
// メインスレッドに少し先から後の音を破棄させ、その位置から新しい速さで渡し直す。
function setPlaybackRate(rate: number): void {
  if (rate === playbackRate) {
    return;
  }
  playbackRate = rate;
  if (loading !== null) {
    restartAudio(loading);
  }
}

// resumeAudio は、メインスレッドが予約した音を破棄した位置 pts から、選び直した音声を渡し直す。
// pts が null なら、まだ鳴らし始めていないので、渡し始めた位置から渡し直す。
function resumeAudio(current: Loading, pts: number | null): void {
  current.cutting = null;
  current.stretch = new AudioStretch(playbackRate);
  // デコーダをやり直した直後のフレームは、前のフレームと重ね合わせられず乱れるので、少し手前のフレームからデコードし直す。
  // 手前の分は、メインスレッドが予約した音と重なるので、予約するときに切り落とされる (#2884)。
  const from = pts === null ? null : pts - primeTicks;
  current.audioCursor = from;
  current.audioSentUntil = from;
  if (pts === null) {
    // 鳴らし始める前なら、選び直した ES のデコードできる最初のフレームから、渡し始めの位置を決め直す。
    current.audioStart = null;
  }
  feedAudio(current, clock.at(mainNow()));
}

// postAudioTracks は、番組の音声の ES と、鳴らしているものを、メインスレッドへ通知する。
function postAudioTracks(current: Loading): void {
  const streams: DecodeAudioStream[] = [...current.audios].map(([pid, es]) => ({
    pid,
    componentTag: es.componentTag,
    dualMono: es.dualMono,
  }));
  post({
    type: 'audioTracks',
    load: current.load,
    streams,
    current: current.audioPid,
    dualMono: audioSelection.dualMono,
  });
}

// resumeKeyframe は、見えたときにデコードし直す I フレームの、待っている映像の中での番号を返す。今の位置より前で最も新しい
// I フレームにする。録画は位置より先まで読んであるので、最新の I フレームから映すと、その時刻まで映像が止まる。
// 今の位置より前になければ最初の I フレーム、1 つもなければ -1。
function resumeKeyframe(current: Loading): number {
  const now = clock.at(mainNow());
  const latest =
    now === null
      ? -1
      : current.video.findLastIndex(
          (item) => item.keyframe && (item.pts === null || item.pts <= now),
        );

  return latest >= 0 ? latest : current.video.findIndex((item) => item.keyframe);
}

// trimVideo は、デコードしていない映像が上限を超えたら、古い GOP から破棄する。見えていない間は、今の位置の GOP より前も破棄する。
function trimVideo(current: Loading): void {
  if (!visible) {
    const keyframe = resumeKeyframe(current);
    if (keyframe > 0) {
      current.video.splice(0, keyframe);
    }
  }
  const newest = current.video.at(-1)?.pts ?? null;
  const limit = params.maxCompressed;
  while (current.video.length > 1) {
    const first = current.video[0]!;
    const nextKeyframe = current.video.findIndex((item, i) => i > 0 && item.keyframe);
    if (nextKeyframe < 0) {
      return;
    }
    const tooLong = newest !== null && first.pts !== null && newest - first.pts > limit;
    if (!tooLong) {
      return;
    }
    current.video.splice(0, nextKeyframe);
  }
}

// ensureInput は、音声のデコーダの WASM へデータを渡す領域を size バイト以上にする。
function ensureInput(size: number): number {
  const target = engine!;
  if (target.input.size < size) {
    if (target.input.pointer !== 0) {
      target.audio._buf_free(target.input.pointer);
    }
    const next = Math.max(size, target.input.size * 2, 1 << 16);
    target.input.pointer = target.audio._buf_alloc(next);
    target.input.size = next;
  }

  return target.input.pointer;
}

// decodeVideo は、映す PTS target の先読みの分まで、待たせる上限を超えない範囲で映像をデコードする。
// target が null (まだ時計がない) なら、最初のフレームを出すまでデコードする。
function decodeVideo(current: Loading, target: number | null): void {
  if (engine === null || !visible) {
    return;
  }
  const { video, queue } = engine;
  while (current.video.length > 0) {
    if (queue.length >= params.maxDecoded) {
      return;
    }
    const newest = queue.newest;
    if (
      target === null ? queue.length >= 1 : newest !== null && newest > target + params.lookahead
    ) {
      return;
    }
    const item = current.video.shift()!;
    const started = performance.now();
    video.push(item.data, item.pts);
    receivePictures(current);
    const elapsed = performance.now() - started;
    judge.onDecode(elapsed);
    decodeTimes.push(elapsed);
    if (decodeTimes.length > 120) {
      decodeTimes.shift();
    }
  }
}

// receivePictures は、デコードしたフレームを受け取り、テクスチャに上げて待ち行列に足す。
function receivePictures(current: Loading): void {
  const target = engine!;
  const { video, renderer, queue } = target;
  for (let frame = video.next(); frame !== null; frame = video.next()) {
    const { width, height, interlaced, topFieldFirst, matrixCoefficients, heap, planes } = frame;
    const pts = frame.pts ?? current.nextPts;
    if (pts === null) {
      continue;
    }
    const telecine = current.telecine;
    const last = telecine.previous?.pts ?? null;
    if (last !== null && pts <= last) {
      // 前より古い時刻のフレーム。映さずに破棄する (待ち行列に入れたときと同じく、フレーム落ちとして数える)。
      queue.dropped += 1;
      continue;
    }
    if (last !== null && (telecine.duration === null || pts - last < telecine.duration)) {
      telecine.duration = pts - last;
    }
    current.nextPts = pts + (telecine.duration ?? 3003);
    const displayWidth = Math.round(width * frame.sampleAspectRatio);
    current.picture = { width, height, interlaced };
    target.matrix =
      bt601Matrices.has(matrixCoefficients) ||
      (matrixCoefficients === matrixUnspecified && height < 720)
        ? 'bt601'
        : 'bt709';
    // 大きさが変わったときだけ通知する (走査の方式は、プルダウンの素材ではフレームごとに変わりうるので含めない)。
    // 元の大きさも含める。映す大きさが同じでも (1920×1080 と、画素の縦横比が 4:3 の 1440×1080)、拡大のもとが変わる。
    const shape = `${displayWidth}x${height}/${width}`;
    if (current.shape !== shape) {
      current.shape = shape;
      renderer.resize({ width: displayWidth, height }, { width, height });
      post({ type: 'picture', load: current.load, width: displayWidth, height, interlaced });
    }
    const holder: Holder = { slot: renderer.acquire(width, height), refs: 0 };
    renderer.upload(holder.slot, heap, planes);
    judge.onPicture();
    for (const item of pulldown(target, current, holder, {
      pts,
      interlaced,
      topFieldFirst,
      heap,
      luma: planes[0],
    })) {
      setOrigin(current, item.pts);
      if (!current.presented && clock.at(mainNow()) === null) {
        // 時計が動く前 (音を貯めている間) は、最初のフレームを出して待つ。
        present(current, item.pts);
      }
    }
  }
}

// DecodedPicture は、デコードしたフレームの、2:3 プルダウンの見分けに使う情報。
type DecodedPicture = {
  pts: number;
  interlaced: boolean;
  topFieldFirst: boolean;
  // heap は、映像のデコーダの WASM のメモリ。luma は、その中の輝度の面。
  heap: Uint8Array;
  luma: PlanePointer;
};

// pulldown は、デコードしたフレームを 2:3 プルダウンの見分けに渡し、待ち行列に入れたフレームを返す。
// 位相が決まっていれば、同じフレームのフィールドを組み合わせた 24p のフレームを入れ、決まっていなければ、デコードしたフレームをそのまま入れる。
// フレームが欠けたとき (時刻が 1 フレーム分より離れた、B フレームを省いている) と、インタレースでないフレームは、見分けを数え直す。
function pulldown(
  target: Engine,
  current: Loading,
  holder: Holder,
  picture: DecodedPicture,
): { pts: number }[] {
  const { renderer, queue } = target;
  const telecine = current.telecine;
  const previous = telecine.previous;
  const duration = telecine.duration;
  const contiguous =
    picture.interlaced &&
    !judge.skippingB &&
    previous !== null &&
    previous.source.slot.width === holder.slot.width &&
    previous.source.slot.height === holder.slot.height &&
    duration !== null &&
    Math.abs(picture.pts - previous.pts - duration) < duration / 4;
  if (!contiguous) {
    telecine.detector.reset();
    telecine.sampler.reset();
  }
  const frame: FieldFrame<Holder> = {
    index: contiguous ? previous.index + 1 : 0,
    pts: picture.pts,
    topFieldFirst: picture.topFieldFirst,
    source: holder,
  };
  if (picture.interlaced) {
    const diffs = telecine.sampler.sample(
      picture.heap,
      picture.luma.pointer,
      picture.luma.stride,
      holder.slot.width,
      holder.slot.height,
    );
    if (diffs !== null) {
      const [first, second] = picture.topFieldFirst
        ? [diffs.top, diffs.bottom]
        : [diffs.bottom, diffs.top];
      telecine.detector.push(2 * frame.index, first);
      telecine.detector.push(2 * frame.index + 1, second);
    }
  }
  const phase = telecine.detector.phase;
  let films = contiguous && phase !== null ? assembleFilm(phase, frame, previous, duration) : null;
  // 組み合わせるとくしが出るなら、同じ絵のフィールドではない (60i の場面に替わったのに、位相の判定がまだ追いついていない)。
  // 位相を破棄し、このフレームからフィールドごとに映す。
  const sideOf = (source: Holder) => (source === holder ? 'current' : 'previous');
  if (
    films?.some(
      (film) => telecine.sampler.combing(sideOf(film.top), sideOf(film.bottom)) > maxCombing,
    ) === true
  ) {
    telecine.detector.reset();
    films = null;
  }
  const items: (Shown & { pts: number; interlaced: boolean; topFieldFirst: boolean })[] =
    films !== null
      ? films.map((film) => ({
          pts: film.pts,
          interlaced: false,
          topFieldFirst: true,
          top: film.top,
          bottom: film.bottom,
          film: true,
        }))
      : [
          {
            pts: picture.pts,
            interlaced: picture.interlaced,
            topFieldFirst: picture.topFieldFirst,
            top: holder,
            bottom: holder,
            film: false,
          },
        ];
  const pushed: { pts: number }[] = [];
  for (const item of items) {
    // 組み直したフレームとそのままのフレームを入れ替えた直後は、もう入れた時刻より前のフレームが出ることがある。破棄せずに飛ばす
    // (待ち行列に入れると、フレーム落ちとして数えてしまう)。
    if (telecine.pushedUntil !== null && item.pts <= telecine.pushedUntil) {
      continue;
    }
    const shown: Shown = { top: item.top, bottom: item.bottom, film: item.film };
    retain(shown);
    queue.push({
      pts: item.pts,
      interlaced: item.interlaced,
      topFieldFirst: item.topFieldFirst,
      // フィールドを分ける時刻は、デコードしたフレームの長さで決める (組み直したフレームとの時刻の差を使わない)。
      ...(duration === null ? {} : { duration }),
      slot: shown,
    });
    telecine.pushedUntil = item.pts;
    pushed.push(item);
  }
  // 次のフレームを組み直すときに使うので、このフレームを持ち、1 つ前のフレームを放す。
  holder.refs += 1;
  if (previous !== null) {
    release(renderer, previous.source);
  }
  telecine.previous = frame;

  return pushed;
}

function newTelecine(): Telecine {
  return {
    detector: new TelecineDetector(),
    sampler: new FieldSampler(),
    previous: null,
    duration: null,
    pushedUntil: null,
  };
}

// resetTelecine は、2:3 プルダウンの見分けを数え直し、持っていた 1 つ前のフレームを放す。デコーダを空にしたときに呼ぶ。
function resetTelecine(target: Engine, current: Loading): void {
  const { previous } = current.telecine;
  if (previous !== null) {
    release(target.renderer, previous.source);
  }
  current.telecine = newTelecine();
}

// retain は、映すフレームが使うテクスチャの参照を足す。
function retain(shown: Shown): void {
  shown.top.refs += 1;
  if (shown.bottom !== shown.top) {
    shown.bottom.refs += 1;
  }
}

// releaseShown は、映すフレームが使うテクスチャの参照を放す。
function releaseShown(renderer: PictureRenderer, shown: Shown): void {
  release(renderer, shown.top);
  if (shown.bottom !== shown.top) {
    release(renderer, shown.bottom);
  }
}

// release は、テクスチャの参照を 1 つ放し、使うものがなくなったら renderer に返す。
function release(renderer: PictureRenderer, holder: Holder): void {
  holder.refs -= 1;
  if (holder.refs === 0) {
    renderer.release(holder.slot);
  }
}

// feedAudio は、鳴っている位置 now の少し先までの音をデコードし、メインスレッドへ渡す。
// まだ時計がなければ (鳴らし始める前)、先読みの分だけ渡す。
function feedAudio(current: Loading, now: number | null): void {
  if (engine === null || current.audioPid === null || current.cutting !== null) {
    return;
  }
  const es = current.audios.get(current.audioPid);
  if (es === undefined) {
    return;
  }
  const { audio, audioDecoder } = engine;
  // 時計が動く前は、渡し始めた位置から先読みの分だけ渡す。届くたびに基準をずらすと、際限なく渡してしまう。
  // 渡し始める位置は、デコードできる最初のフレームにする。デュアルモノの ES で、PCE より前のフレームから数えると、
  // PCE が遅く届いたときに、鳴らし始めに要る分を渡す前に先読みの分を使い切り、鳴らし始められなくなる。
  if (now === null && current.audioStart === null) {
    const first = es.frames.find((item) => decodable(current, item));
    if (first === undefined) {
      return;
    }
    current.audioStart = first.pts;
  }
  // 速いときは、鳴らす時間で同じだけ先まで渡すよう、元の音の長さで速さの分だけ先まで渡す。
  const until = (now ?? current.audioStart ?? 0) + params.audioAhead * Math.max(1, playbackRate);
  // まだ渡していないフレームから渡す。フレームの中ほどが、渡した位置より後なら、まだ渡していない。
  const cursor = current.audioCursor;
  let index =
    cursor === null ? 0 : es.frames.findIndex((item) => item.pts + item.duration / 2 > cursor);
  if (index < 0) {
    return;
  }
  while (
    index < es.frames.length &&
    (current.audioSentUntil === null || current.audioSentUntil < until)
  ) {
    const frame = es.frames[index]!;
    index += 1;
    current.audioCursor = frame.pts + frame.duration;
    // デュアルモノの ES は、チャンネルの構成 (PCE) を読むまでデコードできない。失敗を数えないよう、PCE のあるフレームまで渡さない。
    if (!decodable(current, frame)) {
      continue;
    }
    // デュアルモノでないフレームを渡すと、デコーダはその構成に替わるので、次のデュアルモノは PCE から渡し直す。
    current.pceSeen = frame.channels === 0;
    const pointer = ensureInput(frame.data.length);
    audio.HEAPU8.set(frame.data, pointer);
    const sent = audio._dec_send(audioDecoder, pointer, frame.data.length, frame.pts) >= 0;
    judge.onAudioDecoded(sent);
    if (!sent) {
      // 壊れたフレームは飛ばす。続けて失敗したら、判定がほかの経路へ移す。
      continue;
    }
    while (audio._dec_receive(audioDecoder) === 0) {
      if (audio._frame_format(audioDecoder) !== sampleFormatFloatPlanar) {
        post({ type: 'error', load: current.load, message: 'unexpected audio sample format' });

        return;
      }
      const samples = audio._frame_nb_samples(audioDecoder);
      const sampleRate = audio._frame_sample_rate(audioDecoder);
      const channels = audio._frame_channels(audioDecoder);
      const plane = (index: number) =>
        new Float32Array(
          audio.HEAPU8.buffer,
          audio._frame_data(audioDecoder, index),
          samples,
        ).slice();
      // 5.1ch は前の左右の 2 つだけを鳴らす (ダウンミックスは持たない)。AAC のデコーダは、前の左右を先に並べる。
      // デュアルモノは、左が主音声、右が副音声の 2ch で出るので、選んだ方に振り分ける (#2165)。
      const decoded = { left: plane(0), right: channels >= 2 ? plane(1) : null };
      const { left, right } =
        decoded.right === null
          ? { left: decoded.left, right: decoded.left.slice() }
          : frame.channels === 0
            ? routeDualMono(decoded.left, decoded.right, audioSelection.dualMono)
            : { left: decoded.left, right: decoded.right };
      const pts =
        audio._frame_has_pts(audioDecoder) !== 0 ? audio._frame_pts(audioDecoder) : frame.pts;
      current.audioSentUntil = pts + (samples * ptsTicksPerSecond) / sampleRate;
      // 再生の速さに合わせて伸び縮みさせる。伸び縮みの処理は少し貯めてから返すので、返せる量がなければ次の音を待つ。
      const stretched = current.stretch.push(pts, sampleRate, left, right);
      if (stretched === null) {
        continue;
      }
      post(
        {
          type: 'audio',
          load: current.load,
          pts: stretched.pts,
          sampleRate,
          rate: current.stretch.rate,
          left: stretched.left,
          right: stretched.right,
        },
        [stretched.left.buffer, stretched.right.buffer],
      );
    }
  }
}

// audioFed は届いた音をすべて渡し終えたかを返す。鳴らす音声がなければ true。
function audioFed(current: Loading): boolean {
  if (current.cutting !== null) {
    return false;
  }
  const es = current.audioPid === null ? undefined : current.audios.get(current.audioPid);
  const last = es?.frames.at(-1);
  if (last === undefined) {
    return true;
  }

  return current.audioCursor !== null && last.pts + last.duration / 2 <= current.audioCursor;
}

// decodable は、フレームを今のデコーダでデコードできるかどうか。デュアルモノのフレームは、PCE を読んだ後か、PCE を持つものだけ。
function decodable(current: Loading, frame: CompressedAudio): boolean {
  return frame.channels !== 0 || current.pceSeen || startsWithPce(frame.data);
}

function onVsync(time: number): void {
  const current = loading;
  if (current === null || engine === null) {
    return;
  }
  const target = pacer.onVsync(time, (perf) => clock.at(perf), clock.rate);
  feedAudio(current, clock.at(time));
  if (target === null) {
    return;
  }
  // hold は、デコードしたフレーム 1 つを映し続ける長さ。B フレームを省いている間は、I と P だけ (3 フレームに 1 つ) になる。
  // 2:3 プルダウンから組み直している間は、フレーム 1 つを 5/4 フレーム分映し続ける。
  const film = current.telecine.detector.phase !== null;
  const hold = (current.telecine.duration ?? 3003) * (judge.skippingB ? 3 : film ? 5 / 4 : 1);
  // デコードに回すデータが無く、映すフレームも尽きた (回線が詰まった)。データが来るまで判定で数えない。
  // 配信を読み終えていれば、映し終えたので ended を送る。
  if (current.video.length === 0 && (engine.queue.newest ?? -Infinity) + hold < target) {
    if (current.eof) {
      sendEnded(current);

      return;
    }
    judge.starve(performance.now());
  }
  decodeVideo(current, target);
  if (current.drained !== null && readAheadOf(current) <= params.readAhead) {
    wakeReader(current);
  }
  const choice = engine.queue.choose(target);
  if (current.shownUntil !== null) {
    judge.onLag(Math.max(0, target - current.shownUntil) / 90);
  }
  if (choice === null) {
    // 映すフレームがなければ、前に映したフレームの終わりからの遅れを、再生の情報に出す。
    recordLag(current, target);

    return;
  }
  // 組み直したフレームは、デコードしたフレームの 5/4 の長さを映す。
  current.shownUntil =
    choice.picture.pts +
    (choice.picture.slot.film ? ((current.telecine.duration ?? 3003) * 5) / 4 : hold);
  // 再生の情報には、今映すフレームの終わりからの遅れを出す。前のフレームの終わりを基準にすると、間に合っていても
  // 画面の書き換えの間隔の分だけ遅れて見える。
  recordLag(current, target);
  const request = requestOf(engine, choice.picture, choice.parity);
  request.neighbors = neighborsOf(
    engine.queue,
    choice.picture,
    choice.second,
    current.telecine.duration,
  );
  // 画面の書き換えごとに描き直すので、新しいフィールドかフレームを映したときと、補間したフレームを描いたときだけ数える。
  // 数えた数は、再生の情報のフレームレートになる。
  const fresh = lastDrawn === null || !sameShown(lastDrawn, request);
  const interpolated = interpolate(engine, choice.picture, request, target);
  if (interpolated === 'fallback') {
    draw(engine, choice.picture.slot, request);
  }
  current.interpolating = interpolated !== 'fallback';
  if (interpolated === 'drawn' || (interpolated === 'fallback' && fresh)) {
    presented += 1;
  }
  if (!current.presented) {
    current.presented = true;
    post({ type: 'presented', load: current.load });
  }
}

// present は、時計が動く前に、待ち行列の最初のフレームを描いて待つ。
function present(current: Loading, pts: number): void {
  const choice = engine?.queue.choose(pts) ?? null;
  if (engine === null || choice === null) {
    return;
  }
  draw(engine, choice.picture.slot, requestOf(engine, choice.picture, choice.parity));
  current.presented = true;
  post({ type: 'presented', load: current.load });
}

// shownRate は、2 つの記録の間に映したフィールドとフレームの、再生位置の進みあたりの数を返す。計測できなければ null。
// 再生の情報の frameRate (streamMeter.ts) と同じく、小数第 2 位に丸める。streamMeter.ts は画面の側のモジュールを読むので、
// worker では読まない。
function shownRate(
  first: { frames: number; time: number },
  last: { frames: number; time: number },
): number | null {
  const time = last.time - first.time;
  const frames = last.frames - first.frames;
  if (time <= 0 || frames < 0) {
    return null;
  }

  return Math.round((frames / time) * 100) / 100;
}

// recordLag は、映す時刻 target が、映しているフレームの終わりからどれだけ遅れたかを、再生の情報のために記録する。
function recordLag(current: Loading, target: number): void {
  if (current.shownUntil === null) {
    return;
  }
  current.lag.lag = Math.max(0, target - current.shownUntil) / ptsTicksPerSecond;
  current.lag.maxLag = Math.max(current.lag.maxLag, current.lag.lag);
}

// sameShown は、2 つの描く求めが、同じフレームの同じフィールドを映すか。フィールドごとに映すのは、組み直していない
// インタレースのフレームだけなので、それ以外ではフィールドの違いを見ない。
function sameShown(a: DrawRequest, b: DrawRequest): boolean {
  return (
    a.slot === b.slot &&
    a.bottom === b.bottom &&
    (!b.interlaced || b.bottom !== null || a.parity === b.parity)
  );
}

// requestOf は、待ち行列のフレーム picture のフィールド parity を描く求めを返す。前後のフレームは比較に使わない。
function requestOf(target: Engine, picture: QueuedPicture<Shown>, parity: 0 | 1): DrawRequest {
  return {
    slot: picture.slot.top.slot,
    bottom: picture.slot.film ? picture.slot.bottom.slot : null,
    neighbors: null,
    interlaced: picture.interlaced,
    parity,
    matrix: target.matrix,
  };
}

// neighborsOf は、映すフレーム picture の前後のフレームと、そのうちどちらと比較するかを返す。インタレースでないフレームは比較しない。
// 次のフレームは、先にデコードしてあるものを使う。表示を遅らせて待つことはしない。
// 2:3 プルダウンから組み直したフレームは、上下のフィールドを別のテクスチャに持つので、比較に使わない。
// 大きさの違うフレーム (番組と CM の境目など) も、比較に使わない。
function neighborsOf(
  queue: PictureQueue<Shown>,
  picture: QueuedPicture<Shown>,
  second: boolean,
  duration: number | null,
): DrawRequest['neighbors'] {
  if (!picture.interlaced) {
    return null;
  }
  const { width, height } = picture.slot.top.slot;
  const usable = (other: QueuedPicture<Shown> | null) =>
    other !== null &&
    !other.slot.film &&
    other.slot.top.slot.width === width &&
    other.slot.top.slot.height === height
      ? other
      : null;
  const previous = usable(queue.previous);
  const next = usable(queue.following);
  const reference = referenceOf(picture, second, { previous, next }, duration);

  return reference === null
    ? null
    : {
        previous: previous?.slot.top.slot ?? null,
        next: next?.slot.top.slot ?? null,
        reference,
      };
}

// interpolate は、補間を入れていて、映すフレームと次のフレームがどちらもインタレースでなく (24p か 29.97p)、間が空きすぎていなければ、
// 映す時刻 target のフレームを、2 フレームの間から作って描き、drawn を返す。補間したフレームを出す回数の上限で描かない書き換えは、
// 前に描いたフレームを残し、skipped を返す。補間しないときは fallback を返し、呼ぶ側がフレームをそのまま描く。
// インタレースのフレームは、フィールドごとに映すので補間しない (変換の経路と同じ)。
function interpolate(
  target: Engine,
  picture: QueuedPicture<Shown>,
  request: DrawRequest,
  pts: number,
): 'drawn' | 'skipped' | 'fallback' {
  const next = target.queue.following;
  const duration = loading?.telecine.duration ?? null;
  if (
    !display.interpolate ||
    !target.renderer.canInterpolate ||
    picture.interlaced ||
    next === null ||
    next.interlaced ||
    duration === null ||
    next.pts - picture.pts > (duration * 5) / 4 + duration / 4
  ) {
    drawPacer.reset();

    return 'fallback';
  }
  const t = (pts - picture.pts) / (next.pts - picture.pts);
  if (t <= 0) {
    return 'fallback';
  }
  const now = performance.now();
  if (
    lastDrawn !== null &&
    !drawPacer.shouldDraw(now, display.maxRate, pacer.interval ?? 1_000 / 60)
  ) {
    // 描かなくても、映しているフレームを保持し直す。前に描いたフレームは、待ち行列が先に進むと返すので、描き直すのに使えない。
    remember(target, picture.slot, request);

    return 'skipped';
  }
  const hdr = target.upscaler.hdr();
  const drawn = target.renderer.drawBetween(
    request,
    requestOf(target, next, 0),
    Math.min(t, 1),
    (error) => {
      console.warn('frame interpolation is unavailable; showing the pictures as they are', error);
    },
  );
  if (!drawn) {
    return 'fallback';
  }
  settleHDR(target, hdr);
  remember(target, picture.slot, request);

  return 'drawn';
}

// draw は、フレームを描き、描き直せるよう保持する。残していたフレームと別のフレームを描いたら、残していたフレームを返す。
// 描いて擬似 HDR の状態が変わったら (切った後で SDR に戻して描いた、擬似 HDR で描けなかった)、描く大きさを決め直す。
// 擬似 HDR のために upscaler を通していた分を、通さずに描けるようにする。
function draw(target: Engine, shown: Shown, request: DrawRequest): void {
  const hdr = target.upscaler.hdr();
  target.renderer.draw(request);
  settleHDR(target, hdr);
  remember(target, shown, request);
}

// settleHDR は、描いて擬似 HDR の状態が変わったら (切った後で SDR に戻して描いた、擬似 HDR で描けなかった)、描く大きさを決め直す。
// 擬似 HDR のために upscaler を通していた分を、通さずに描けるようにする。before は、描く前の upscaler.hdr()。
function settleHDR(target: Engine, before: boolean): void {
  if (hdrFailed || before !== target.upscaler.hdr()) {
    hdrFailed = false;
    target.renderer.setScaler(
      usesUpscaler(target) ? target.upscaler : null,
      display.box,
      display.superResolution,
    );
  }
}

// remember は、描いたフレームを、描き直せるよう保持する。残していたフレームと別のフレームを描いたら、残していたフレームを返す。
function remember(target: Engine, shown: Shown, request: DrawRequest): void {
  lastDrawn = request;
  lastShown = shown;
  if (retained !== null && retained !== shown) {
    releaseShown(target.renderer, retained);
    retained = null;
  }
}

// clearQueue は、待ち行列を空にする。映していたフレームは、止めている間に描き直せるよう残す。
// 前後のフレームは返すので、描き直すときは比較に使わない。
function clearQueue(target: Engine): void {
  const keep = lastShown;
  target.queue.clear(keep);
  if (retained !== null && retained !== keep) {
    releaseShown(target.renderer, retained);
  }
  retained = keep;
  lastDrawn = lastDrawn === null ? null : { ...lastDrawn, neighbors: null };
}

// applyDisplay は、届いた大きさと拡大の設定を renderer に当て、要れば最後のフレームを描き直す。
// canvas の大きさが変わると描いたものは消え、鮮鋭化の強さなどは描くときに読むので、止めている間も新しい設定で映す
// (止めている間は、画面の切り替わりで描き直さないことがある)。前後のフレームは、もう返しているかもしれないので、比較に使わない。
function applyDisplay(): void {
  if (engine === null) {
    return;
  }
  const redraw = engine.renderer.setScaler(
    usesUpscaler(engine) ? engine.upscaler : null,
    display.box,
    display.superResolution,
  );
  if (redraw && lastDrawn !== null && lastShown !== null) {
    draw(engine, lastShown, { ...lastDrawn, neighbors: null });
  }
}

// usesUpscaler は、upscaler で描くか。拡大か擬似 HDR を入れている間と、擬似 HDR を切った後で、描画先を SDR に戻して
// 描き直すまでの間 (upscaler が擬似 HDR で描いたままの間)。
function usesUpscaler(target: Engine): boolean {
  return display.superResolution || display.hdr || target.upscaler.hdr();
}

function setVisible(next: boolean): void {
  visible = next;
  // 見え方が変わる前の切り替わりを、変わった後の状態で処理しない。
  vsyncs.clear();
  const current = loading;
  if (current === null || engine === null) {
    return;
  }
  // 見えていない間に破棄した分を読めるよう、待っている読み込みに、先読みの長さを確認し直させる。
  wakeReader(current);
  if (!next) {
    // 見えていない間は映像をデコードしない。裏のタブでデコードし続けると、見ているタブが間に合わなくなる。
    // 映像をデコードしないので、間に合っているかも数えない。
    judge.hide();
    // 見えたことが届く前に画面の書き換えが戻ると、隠れていた間の長さを遅れとして数えるので、映したフレームを忘れる。
    current.shownUntil = null;
    clearQueue(engine);
    trimVideo(current);
    if (current.firstVideoPts !== null) {
      setOrigin(current, current.firstVideoPts);
    }

    return;
  }
  // 見えたら、今の位置の I フレームからデコードし直す。再生の情報には、飛び直しとして数える。
  current.lag.jumps += 1;
  engine.video.reset();
  const keyframe = resumeKeyframe(current);
  if (keyframe > 0) {
    current.video.splice(0, keyframe);
  } else if (keyframe < 0) {
    // I フレームがなければ、崩れたフレームを出さないよう、次の I フレームまで待つ。
    current.video.length = 0;
    current.waitKeyframe = true;
  }
  // デコーダを空にしたので、PTS のないフレームの時刻と、2:3 プルダウンの見分けも数え直す。
  current.nextPts = null;
  resetTelecine(engine, current);
  current.shownUntil = null;
  pacer.reset();
  // I フレームまで飛んでデコードし直す間は、間に合っているかを数えない。
  judge.resume(performance.now());
}

function sendStats(current: Loading): void {
  if (loading !== current || engine === null) {
    return;
  }
  const sorted = [...decodeTimes].sort((a, b) => a - b);
  // 映したフィールドとフレームの数と時刻を、同じ時点で記録する。時刻は再生の速さを掛け、再生位置の進みにそろえる。
  const samples = current.shownSamples;
  samples.push({ frames: presented, time: (performance.now() / 1_000) * playbackRate });
  if (samples.length > shownWindow) {
    samples.shift();
  }
  const first = samples[0]!;
  const last = samples.at(-1)!;
  const stats: DecodeStats = {
    decodeMs:
      sorted.length === 0
        ? null
        : {
            median: sorted[Math.floor(sorted.length / 2)]!,
            p95: sorted[Math.min(sorted.length - 1, Math.floor(sorted.length * 0.95))]!,
          },
    presented,
    dropped: engine.queue.dropped,
    bytesRead: current.bytesRead,
    waited: current.readWait.take(),
    finished: current.eof,
    skippingB: judge.skippingB,
    decoder: { name: engine.video.name, threads: 1 + helping },
    picture: pictureStats(current, engine),
    lag: { ...current.lag },
    shownFps: shownRate(first, last),
  };
  post({ type: 'stats', load: current.load, stats });
}

// pictureStats は、映している放送の映像と、描き方の様子を返す。まだデコードしていなければ null。
function pictureStats(current: Loading, target: Engine): DecodePictureStats | null {
  if (current.picture === null) {
    return null;
  }
  const { upscaler } = target;
  // 拡大は、設定で入れていて、upscaler で描いている間だけ。作れなかったり失敗したりしたら、output は null になる。
  const scaling = display.superResolution;
  const upscaled = scaling ? upscaler.output() : null;

  return {
    ...current.picture,
    film: current.telecine.detector.phase !== null,
    interpolated: current.interpolating,
    upscaled,
    anime4K: upscaled !== null && upscaler.anime4k(),
    notUpscaled: scaling && upscaled === null ? upscaler.shown() : null,
    hdr: upscaler.hdr(),
  };
}

// judgeTick は、判定に今の様子を渡し、B フレームを省くかを切り替え、間に合わなければメインスレッドへ通知する。
function judgeTick(current: Loading): void {
  if (loading !== current || engine === null) {
    return;
  }
  const { queue, video } = engine;
  judge.onDropped(queue.dropped - current.droppedSeen);
  current.droppedSeen = queue.dropped;
  // 1 フレームの長さは、デコードしたフレームで数える (組み直した 24p のフレームの間隔ではない)。
  // 速く再生している間は、1 フレームに使える時間が速さの分だけ短くなる (#2884)。
  // 音が止まっている間は時計の速さが 0 になるので、選んだ速さで数える。
  const rate = clock.rate || playbackRate;
  const duration = current.telecine.duration;
  const frameMs = duration === null ? null : duration / 90 / rate;
  // 低遅延モードで寄せる速さ (1.1 倍) より速い間 (倍速、早回し) は、ほかの経路へ移さない。速いと、遅くない端末でも
  // 間に合わなくなるので、変換の経路と同じく判定しない (設計書 7.2)。B フレームを省くかは、速さに合わせて切り替える。
  const movable = rate <= fastRateLimit;
  for (const verdict of judge.tick(performance.now(), frameMs, movable)) {
    applyVerdict(current, verdict, video);
  }
}

function applyVerdict(current: Loading, verdict: Verdict, video: VideoDecoder): void {
  switch (verdict.type) {
    case 'skipB':
      video.setSkipB(verdict.on);
      break;
    case 'fallback':
      post({ type: 'fallback', load: current.load, reason: verdict.reason });
      break;
  }
}

// includes は、data の中に pattern があるかを返す。
function includes(data: Uint8Array, pattern: readonly number[]): boolean {
  outer: for (let i = 0; i + pattern.length <= data.length; i++) {
    for (let j = 0; j < pattern.length; j++) {
      if (data[i + j] !== pattern[j]) {
        continue outer;
      }
    }

    return true;
  }

  return false;
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
