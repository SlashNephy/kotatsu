import { sharedAudioContext } from './sharedAudioContext';

// PlayerMedia は、再生している映像と音を、プレイヤーの部品から扱うための面 (#1516)。
// 今の経路 (ブラウザ内での変換と kyusu) は <video> で鳴らすが、MPEG-2 を WASM でデコードして canvas に描く経路は
// <video> を持たない。部品が <video> に直に触ると、その経路で動かせないので、部品はこの面を使う。
//
// 面の形は <video> に合わせてあるが、<video> の経路と canvas の経路で違うものは、次のように分けている。
// - シーク: currentTime は読むだけにし、動かすときは seek を呼ぶ。どこまで動けるかは、読み込みごとに seekMode で確認する。
// - 音: <video> の音を WebAudio に繋ぐ (createMediaElementSource) 代わりに、audioPort で、音のソースと行き先を受け取る。
// - 画面: キャプチャ (drawImage) に渡すものと、DOM に置く要素は、<video> とは限らない。frame と element で受け取る。
// - 作れない型: MediaError、TimeRanges、VideoPlaybackQuality は JS で作れないので、同じ形の型で受け取る。
//
// ライブの追いつき (liveCatchUp)、映像だけの遅れの検出 (useVideoLag)、handover の前送り (handoverAdvance) は、
// <video> の経路のための処理で、canvas の経路では経路の中で行う。そのため、この面を通さず、video で <video> を受け取る
// (<video> を持たない経路では null になり、これらの処理は動かない)。

// PlayerMediaEventType は、PlayerMedia が送るイベント。<video> の同じ名前のイベントと同じ時に送る。
export type PlayerMediaEventType =
  | 'canplay'
  | 'durationchange'
  | 'emptied'
  | 'ended'
  | 'error'
  | 'loadeddata'
  | 'loadstart'
  | 'pause'
  | 'play'
  | 'playing'
  | 'resize'
  | 'seeked'
  | 'seeking'
  | 'timeupdate'
  | 'volumechange'
  | 'waiting';

// PlayerMediaSeekMode は、seek でどこまで正確に動けるか。
// - exact: 指定した位置へ動く。
// - keyframe: 指定した位置以降の、最初に映せる I フレームへ動く。前へは戻らない。
// - none: 動けない (ライブなど)。
export type PlayerMediaSeekMode = 'exact' | 'keyframe' | 'none';

// PlayerMediaError は、再生のエラー。MediaError と同じ形。
export type PlayerMediaError = {
  readonly code: number;
  readonly message: string;
};

// PlayerMediaRanges は、時刻の範囲の並び。TimeRanges と同じ形。
export type PlayerMediaRanges = {
  readonly length: number;
  start(index: number): number;
  end(index: number): number;
};

// PlayerMediaQuality は、出したフレームと落としたフレームの数。VideoPlaybackQuality のうち、部品が読むもの。
export type PlayerMediaQuality = {
  readonly totalVideoFrames: number;
  readonly droppedVideoFrames: number;
};

// PlayerFrameMetadata は、フレームを出したときに受け取るもの。VideoFrameCallbackMetadata のうち、部品が読むもの。
export type PlayerFrameMetadata = {
  // mediaTime は、出したフレームの位置 (秒)。
  readonly mediaTime: number;
};

export type PlayerFrameCallback = (now: DOMHighResTimeStamp, metadata: PlayerFrameMetadata) => void;

// AudioPort は、経路の音を WebAudio に通すための口。source から sink までの間に、音量や補正のステップを挟む。
export type AudioPort = {
  // context は、source と sink のある AudioContext。sharedAudioContext と同じもの。
  readonly context: AudioContext;
  // source は、経路の音。
  readonly source: AudioNode;
  // sink は、ステップを挟んだ後の音を繋ぐ先。
  readonly sink: AudioNode;
};

type Listener = EventListenerOrEventListenerObject;

export interface PlayerMedia {
  // video は、<video> で鳴らす経路の <video>。<video> の経路のための処理 (先頭の説明) だけが使う。
  // <video> を持たない経路では null で、それらの処理は動かない。
  readonly video: HTMLVideoElement | null;
  // currentTime は、再生している位置 (秒)。
  readonly currentTime: number;
  // duration は、長さ (秒)。終わりの決まっていないライブでは Infinity か NaN。
  readonly duration: number;
  readonly paused: boolean;
  readonly seeking: boolean;
  readonly ended: boolean;
  // readyState は、HTMLMediaElement の readyState と同じ段階を返す。
  readonly readyState: number;
  readonly error: PlayerMediaError | null;
  readonly buffered: PlayerMediaRanges;
  // videoWidth と videoHeight は、画素の縦横比を掛けた後の、映す大きさ (1440x1080 なら 1920x1080)。
  readonly videoWidth: number;
  readonly videoHeight: number;
  // volume は、0 から 1。100% を超える分は、audioPort の先のステップで上げる (volumeBoost)。
  volume: number;
  muted: boolean;
  playbackRate: number;
  defaultPlaybackRate: number;
  // seekMode は、今読み込んでいるものを、seek でどこまで正確に動けるか。読み込むたびに変わることがある。
  readonly seekMode: PlayerMediaSeekMode;
  play(): Promise<void>;
  pause(): void;
  // seek は、再生の位置を seconds 秒へ動かす。seekMode が none のときは呼ばない。
  seek(seconds: number): void;
  // requestVideoFrameCallback と cancelVideoFrameCallback は、フレームを出すたびに呼び返す。
  // 経路が対応していなければ無い (有無で、requestAnimationFrame などに切り替える)。
  readonly requestVideoFrameCallback?: (callback: PlayerFrameCallback) => number;
  readonly cancelVideoFrameCallback?: (handle: number) => void;
  // getVideoPlaybackQuality は、出したフレームと落としたフレームの数を返す。経路が対応していなければ無い。
  readonly getVideoPlaybackQuality?: () => PlayerMediaQuality;
  // audioPort は、音を WebAudio に通すための口を返す。初めて呼ぶと、経路の音は WebAudio を通るようになり、
  // sink に繋ぐまで聞こえなくなる。音量のステップ (volumeBoost) だけが呼ぶ。ほかから呼ぶと、volumeBoost が
  // 繋いでいないと知らないまま、音が出なくなる。
  audioPort(): AudioPort;
  // frame は、今のフレームを描いたもの。drawImage に渡す。すぐに描けない経路では null。
  readonly frame: CanvasImageSource | null;
  // canvasPictures は、<video> が音と時計だけを受け持ち、フレームを別の canvas に描いているときの、そのフレームの取り方 (#2287)。
  // このとき <video> はフレームを出さないので、requestVideoFrameCallback は呼ばれず、frame の <video> には絵がない。
  // フレームを <video> が出しているなら、null か無い。
  readonly canvasPictures?: CanvasPictures | null;
  // element は、映像を映している DOM の要素。
  readonly element: HTMLElement;
  addEventListener(
    type: PlayerMediaEventType,
    listener: Listener,
    options?: AddEventListenerOptions | boolean,
  ): void;
  removeEventListener(
    type: PlayerMediaEventType,
    listener: Listener,
    options?: EventListenerOptions | boolean,
  ): void;
}

// CanvasPictures は、canvas に描いているフレームの取り方。
export type CanvasPictures = {
  // capture は、今映しているフレームを描き直して返す。
  capture(): Promise<CanvasImageSource>;
};

// VideoElementMedia は、<video> で鳴らす経路の PlayerMedia。<video> の同じ名前のものに、そのまま渡す。
// イベントも <video> に付けるので、受け取るイベントの target は <video> になる (部品は target を読まない)。
// 同じ <video> に 2 つ作ると、音の口 (createMediaElementSource は 1 つの <video> に 1 度だけ) が分かれるので、
// mediaOf からだけ作る。
class VideoElementMedia implements PlayerMedia {
  readonly seekMode = 'exact';
  // declare を付け、宣言だけではプロパティを作らない。付けないと、対応していないときも値が undefined の
  // プロパティができ、'requestVideoFrameCallback' in media のような判定が通ってしまう。
  declare readonly requestVideoFrameCallback?: (callback: PlayerFrameCallback) => number;
  declare readonly cancelVideoFrameCallback?: (handle: number) => void;
  declare readonly getVideoPlaybackQuality?: () => PlayerMediaQuality;
  private port: AudioPort | null = null;
  // pictures は、canvasPictures の値。読み込みごとに、<video> を渡したプレイヤーが決める (#2287)。
  private pictures: CanvasPictures | null = null;

  // frameRequests は、requestVideoFrameCallback で渡した番号ごとの、待っている呼び返し。<video> のものか、
  // canvas に描いている間 (#2287) の requestAnimationFrame のもの。どちらで待っていても、同じ番号で取り消せるようにする。
  // 描く先が替わったときに待ち方を移せるよう、呼び返しも持つ。
  private readonly frameRequests = new Map<
    number,
    ({ video: number } | { animation: number }) & { callback: PlayerFrameCallback }
  >();
  private lastFrameRequest = 0;

  constructor(readonly video: HTMLVideoElement) {
    // 対応していないブラウザでは、メソッドを持たせない。部品は有無を見て、別の方法に切り替えるため。
    if (typeof video.requestVideoFrameCallback === 'function') {
      this.requestVideoFrameCallback = (callback) => this.requestFrame(callback);
      this.cancelVideoFrameCallback = (handle) => this.cancelFrame(handle);
    }
    if (typeof video.getVideoPlaybackQuality === 'function') {
      this.getVideoPlaybackQuality = () => video.getVideoPlaybackQuality();
    }
  }

  get currentTime(): number {
    return this.video.currentTime;
  }

  get duration(): number {
    return this.video.duration;
  }

  get paused(): boolean {
    return this.video.paused;
  }

  get seeking(): boolean {
    return this.video.seeking;
  }

  get ended(): boolean {
    return this.video.ended;
  }

  get readyState(): number {
    return this.video.readyState;
  }

  get error(): PlayerMediaError | null {
    return this.video.error;
  }

  get buffered(): PlayerMediaRanges {
    return this.video.buffered;
  }

  get videoWidth(): number {
    return this.video.videoWidth;
  }

  get videoHeight(): number {
    return this.video.videoHeight;
  }

  get volume(): number {
    return this.video.volume;
  }

  set volume(value: number) {
    this.video.volume = value;
  }

  get muted(): boolean {
    return this.video.muted;
  }

  set muted(value: boolean) {
    this.video.muted = value;
  }

  get playbackRate(): number {
    return this.video.playbackRate;
  }

  set playbackRate(value: number) {
    this.video.playbackRate = value;
  }

  get defaultPlaybackRate(): number {
    return this.video.defaultPlaybackRate;
  }

  set defaultPlaybackRate(value: number) {
    this.video.defaultPlaybackRate = value;
  }

  // canvas に描いている間 (#2287) は、<video> に絵がない。すぐに描けるものはないので null を返し、
  // キャプチャは canvasPictures から取る。
  get frame(): CanvasImageSource | null {
    return this.canvasPictures === null ? this.video : null;
  }

  // requestFrame は、次のフレームで callback を呼ぶ。canvas に描いている間 (#2287) は <video> がフレームを出さず、
  // requestVideoFrameCallback が呼ばれないので、画面の書き換えごとに、今の位置を mediaTime として呼ぶ。
  private requestFrame(callback: PlayerFrameCallback): number {
    const id = ++this.lastFrameRequest;
    this.waitFrame(id, callback);

    return id;
  }

  // waitFrame は、番号 id の呼び返しを、今の描く先で待つ。
  private waitFrame(id: number, callback: PlayerFrameCallback): void {
    const done = () => this.frameRequests.delete(id);
    if (this.pictures === null) {
      const video = this.video.requestVideoFrameCallback((now, metadata) => {
        done();
        callback(now, metadata);
      });
      this.frameRequests.set(id, { video, callback });
    } else {
      const animation = requestAnimationFrame((now) => {
        done();
        callback(now, { mediaTime: this.video.currentTime });
      });
      this.frameRequests.set(id, { animation, callback });
    }
  }

  private cancelFrame(id: number): void {
    const request = this.frameRequests.get(id);
    if (request === undefined) {
      return;
    }
    this.frameRequests.delete(id);
    this.stopWaiting(request);
  }

  private stopWaiting(request: { video: number } | { animation: number }): void {
    if ('video' in request) {
      this.video.cancelVideoFrameCallback(request.video);
    } else {
      cancelAnimationFrame(request.animation);
    }
  }

  get canvasPictures(): CanvasPictures | null {
    return this.pictures;
  }

  // canvasPictures を変えて、<video> と canvas の間で描く先が替わったら、待っている呼び返しを、新しい描く先で待ち直す。
  // 部品は、映像の要素ができたときに待ち始め、呼び返しの中で次を待つ。読み込みが描く先を決めるのはその後なので、
  // 待ち直さないと、<video> がフレームを出さない間 (フォークのデコード、#2287) は、呼び返しが来ないまま途切れる。
  set canvasPictures(pictures: CanvasPictures | null) {
    const moved = (this.pictures === null) !== (pictures === null);
    this.pictures = pictures;
    if (!moved) {
      return;
    }
    // 待ち直しは同じ番号の値を書き換えるだけなので、回している途中に要素は増えない。
    for (const [id, request] of this.frameRequests) {
      this.stopWaiting(request);
      this.waitFrame(id, request.callback);
    }
  }

  get element(): HTMLElement {
    return this.video;
  }

  play(): Promise<void> {
    return this.video.play();
  }

  pause(): void {
    this.video.pause();
  }

  seek(seconds: number): void {
    this.video.currentTime = seconds;
  }

  audioPort(): AudioPort {
    if (this.port === null) {
      const context = sharedAudioContext();
      this.port = {
        context,
        source: context.createMediaElementSource(this.video),
        sink: context.destination,
      };
    }

    return this.port;
  }

  addEventListener(
    type: PlayerMediaEventType,
    listener: Listener,
    options?: AddEventListenerOptions | boolean,
  ): void {
    this.video.addEventListener(type, listener, options);
  }

  removeEventListener(
    type: PlayerMediaEventType,
    listener: Listener,
    options?: EventListenerOptions | boolean,
  ): void {
    this.video.removeEventListener(type, listener, options);
  }
}

// medias は、<video> ごとの PlayerMedia。同じ <video> には、同じものを返す (WeakMap のキーや、React の依存で比較するため)。
const medias = new WeakMap<HTMLVideoElement, PlayerMedia>();

// setCanvasPictures は、video の PlayerMedia に、canvas に描いているフレームの取り方を設定する (#2287)。
// <video> がフレームを出しているなら null を渡す。
export function setCanvasPictures(video: HTMLVideoElement, pictures: CanvasPictures | null): void {
  (mediaOf(video) as VideoElementMedia).canvasPictures = pictures;
}

// mediaOf は、video の PlayerMedia を返す。
export function mediaOf(video: HTMLVideoElement): PlayerMedia {
  let media = medias.get(video);
  if (media === undefined) {
    media = new VideoElementMedia(video);
    medias.set(video, media);
  }

  return media;
}
