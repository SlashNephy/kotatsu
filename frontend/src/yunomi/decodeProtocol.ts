// ブラウザ内でデコードする経路 (#1516) の、メインスレッドと worker の間のメッセージ。
// 時刻は、どれも伸ばした PTS (ptsTimeline.ts、90kHz) で受け渡す。読み込みごとに番号 (load) を振り、
// 古い読み込みのメッセージは、受け取った側で破棄する (選局したあとに、前の局の音や字幕が混ざらないように)。

import type { BroadcastRatesSnapshot } from './broadcastRates';
import type { DualMonoChannel } from './decodeAudio';
import type { DecodeHelp } from './decodeHelpers';
import type { FallbackReason } from './decodeJudge';
import type { SuperResolutionMethod, SuperResolutionStrength } from './pictureUpscaler';
import type { VideoDecoderName } from './videoDecoder';

// ToDecodeWorker は、メインスレッドから worker へのメッセージ。
export type ToDecodeWorker =
  // start は、最初に 1 度だけ送る。canvas は、DOM の canvas から transferControlToOffscreen したもの。
  // timeOrigin は、メインスレッドの performance.timeOrigin。worker の performance の時刻は worker を作った時刻が 0 なので、
  // メインスレッドから届く時刻 (clock と vsync) とそろえるのに使う。
  // videoDecoder は、映像に使うデコーダ。
  | {
      type: 'start';
      canvas: OffscreenCanvas;
      videoDecoder: VideoDecoderName;
      timeOrigin: number;
    }
  // helping は、help で頼まれた worker の 1 つが、デコードを手伝えるようになった。
  | { type: 'helping' }
  // load は、url の TS を読み始める。前の読み込みは止める。serviceId は、選ぶ番組 (null なら最初の番組)。
  | { type: 'load'; load: number; url: string; serviceId: number | null }
  // stop は、読み込みを止め、待っているものを破棄する。
  | { type: 'stop' }
  // clock は、いま耳に届いている音の PTS と、その時の performance の時刻の組。rate は、その時の再生の速さ (#2884)。
  // 音が止まっている間は 0。finished は、予約した音を鳴らし終えて止まっているか。
  | {
      type: 'clock';
      load: number;
      pts: number;
      perf: number;
      rate: number;
      finished: boolean;
    }
  // vsync は、映しているウィンドウの画面が切り替わった時刻 (requestAnimationFrame の時刻)。
  | { type: 'vsync'; time: number }
  // visible は、映像が見えているか。見えていない間は、映像をデコードしない。
  | { type: 'visible'; visible: boolean }
  // selectAudio は、鳴らす音声を選ぶ (#2165)。pid は鳴らす ES、dualMono はデュアルモノの ES の振り分け。
  // 省いた方は、今のままにする。選んだものは、読み込み直しても保つ。
  | { type: 'selectAudio'; pid?: number; dualMono?: DualMonoChannel }
  // audioFrom は、audioCut への返事。pts から後に予約した音を破棄したので、pts から渡し直してほしい (#2165)。
  // pts が null なら、まだ鳴らし始めていないので、貯めた音をすべて破棄した。渡し始めた位置から渡し直してほしい。
  // cut は、audioCut の番号。続けて選び直したときに、前の切り替えの返事と見分ける。
  | { type: 'audioFrom'; load: number; cut: number; pts: number | null }
  // rate は、再生の速さを変える (#2884)。読み込み直しても保つ。
  | { type: 'rate'; rate: number }
  // display は、フレームを映す大きさと、映像の拡大 (#1654、#2276)、擬似 HDR (#1656)、フレームの補間 (#1655) の設定。大きさか設定が変わるたびに送る。
  // worker は、画面の大きさも端末ごとの設定も読めないので、メインスレッドが計測して渡す。
  | ({ type: 'display' } & DecodeDisplay);

// DecodeDisplay は、フレームを映す大きさと、映像の拡大、擬似 HDR、フレームの補間の設定。
export type DecodeDisplay = {
  // box は、絵を枠に収めた (object-fit: contain) 矩形の、端末の画素での大きさ。計測できていなければ null。
  box: { width: number; height: number } | null;
  // zoom は、切り抜き (#496) で掛けている CSS の拡大率。
  zoom: { x: number; y: number };
  superResolution: boolean;
  strength: SuperResolutionStrength;
  method: SuperResolutionMethod;
  // hdr は、擬似 HDR (#1656) で描くか。端末ごとの設定で入れていて、ブラウザが対応し、画面が HDR を出せるときだけ true。
  hdr: boolean;
  // interpolate は、フレームの間を補間するか (#1655)。maxRate は、補間したフレームを出す回数の上限 (1 秒あたり)。null なら上限なし。
  interpolate: boolean;
  maxRate: number | null;
};

// DecodeAudioStream は、番組の音声の ES。dualMono は、届いた ES がデュアルモノ (channel_configuration が 0) だったか。
export type DecodeAudioStream = { pid: number; componentTag: number | null; dualMono: boolean };

// DecodeStats は、worker が 1 秒ごとに通知する様子。
export type DecodeStats = {
  // decodeMs は、直近の 1 フレームのデコードの時間の分位 (中央値と 95 パーセンタイル)。
  decodeMs: { median: number; p95: number } | null;
  // presented は、新しく映したフィールドとフレーム (補間したフレームを含む) の数の累計。同じものを描き直した分は数えない。
  // dropped は、映さずに破棄したフレームの数の累計。
  presented: number;
  dropped: number;
  // bytesRead は、読んだ TS のバイト数の累計。
  bytesRead: number;
  // waited は、前に通知してから、先読みが上限を超えたか配信を読み終えたために、読むのを待ったか。回線が遅くて届くのを待つ間は含めない。
  waited: boolean;
  // finished は、配信を終わりまで読み終えたか。
  finished: boolean;
  // skippingB は、間に合わないために B フレームのデコードを省いているか。
  skippingB: boolean;
  // decoder は、映像に使っているデコーダと、そのスレッドの数。
  decoder: DecoderInUse;
  // picture は、映している映像の様子 (再生の情報の「放送の映像」に出す)。まだデコードしていなければ null。
  picture: DecodePictureStats | null;
  // lag は、映像だけの遅れの様子 (#1513)。
  lag: DecodeLagStats;
  // shownFps は、直近の数秒に映したフィールドとフレームの、再生位置の進みあたりの数。まだ計測できなければ null。
  shownFps: number | null;
};

// DecoderInUse は、映像に使っているデコーダと、今デコードしているスレッドの数。
export type DecoderInUse = { name: VideoDecoderName; threads: number };

// DecodePictureStats は、映している放送の映像と、描き方の様子。
export type DecodePictureStats = {
  // width と height は、符号化された大きさ (地上波なら 1440×1080)。
  width: number;
  height: number;
  interlaced: boolean;
  // film は、2:3 プルダウンを見つけ、24p に組み直して映していること (#2276)。
  film: boolean;
  // interpolated は、フレームの間を補間して映していること (#2276)。
  interpolated: boolean;
  // upscaled は、拡大して描いている大きさ。拡大していなければ null。
  upscaled: { width: number; height: number } | null;
  // anime4K は、先に Anime4K で 2 倍にしてから拡大していること。
  anime4K: boolean;
  // notUpscaled は、拡大を入れているのに、映す大きさが元の大きさ以下なので拡大していないときの、映す大きさ (端末の画素)。
  notUpscaled: { width: number; height: number } | null;
  hdr: boolean;
};

// DecodeLagStats は、映すフレームが時計から遅れた様子。lag は最後に計測した遅れ (秒)、maxLag はこの読み込みでの最大、
// jumps は、最新の I フレームまで飛んでデコードし直した回数。
export type DecodeLagStats = { lag: number | null; maxLag: number; jumps: number };

// FromDecodeWorker は、worker からメインスレッドへのメッセージ。
export type FromDecodeWorker =
  // ready は、デコーダと描画の用意ができた。
  | { type: 'ready' }
  // help は、デコードを手伝う worker を立ててほしい。
  | { type: 'help'; help: DecodeHelp }
  // audioTracks は、番組の音声の ES と、鳴らしている ES (current) とデュアルモノの振り分け (#2165)。
  // 番組の構成が変わったとき、ES がデュアルモノと分かったとき、選び直したときに送る。
  | {
      type: 'audioTracks';
      load: number;
      streams: DecodeAudioStream[];
      current: number | null;
      dualMono: DualMonoChannel;
    }
  // audioCut は、鳴らす音声を選び直したので、少し先から後に予約した音を破棄させる (#2165)。
  // どこから破棄したかは、メインスレッドが audioFrom で返す。予約を持つメインスレッドでないと、間に合う位置を決められない。
  | { type: 'audioCut'; load: number; cut: number }
  // origin は、最初に映すフレームの PTS。画面の時刻 0 に当たる (currentTime = (時計 − origin) / 90000)。
  | { type: 'origin'; load: number; pts: number }
  // picture は、映す大きさ (画素の縦横比を掛けた後) と走査の方式が変わった。
  | { type: 'picture'; load: number; width: number; height: number; interlaced: boolean }
  // audio は、デコードした音 (前の左右の 2ch)。pts は、最初のサンプルの時刻。rate は、伸び縮みさせた再生の速さで、
  // 元の音の長さは、サンプル数 × rate になる (#2884)。
  | {
      type: 'audio';
      load: number;
      pts: number;
      sampleRate: number;
      rate: number;
      left: Float32Array;
      right: Float32Array;
    }
  // received は、鳴らす音声の、届いた音の終わりの PTS (#2884)。届くたびに (間を空けて) 送る。
  | { type: 'received'; load: number; pts: number }
  // caption は、字幕か文字スーパーの PES のペイロード。
  | {
      type: 'caption';
      load: number;
      kind: 'captions' | 'superimpose';
      pts: number;
      data: ArrayBuffer;
    }
  // presented は、最初のフレームを描いた (読み込み中の表示を外せる)。
  | { type: 'presented'; load: number }
  // ended は、TS を読み終えた (ライブでは、配信が切れた)。
  | { type: 'ended'; load: number }
  | { type: 'stats'; load: number; stats: DecodeStats }
  // rates は、読んだ TS から数えた放送の内訳と放送の時計 (#2665)。読んでいる間、1 秒ごとに送る。
  | { type: 'rates'; load: number; rates: BroadcastRatesSnapshot }
  // fallback は、この端末では間に合わない (slow) か、音が届かないかデコードできない (audio)。ほかの経路へ移してほしい。
  | { type: 'fallback'; load: number; reason: FallbackReason }
  // error は、読み込みかデコードか描画が続けられなくなった。load がなければ、worker の用意で失敗した。
  | { type: 'error'; load: number | null; message: string };
