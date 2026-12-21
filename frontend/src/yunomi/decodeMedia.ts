import { AudioTimeline } from './audioTimeline';
import type { DecodeStats, FromDecodeWorker, ToDecodeWorker } from './decodeProtocol';
import type {
  AudioPort,
  PlayerMedia,
  PlayerMediaError,
  PlayerMediaEventType,
  PlayerMediaQuality,
  PlayerMediaRanges,
} from './playerMedia';
import { ptsTicksPerSecond } from './ptsTimeline';
import { sharedAudioContext } from './sharedAudioContext';

// ブラウザ内でデコードする経路 (#1516、設計書 7.2) の PlayerMedia。
// 映像は worker が canvas (OffscreenCanvas) に描き、音はここで Web Audio に予約して鳴らす。時計は、鳴っている音の PTS で、
// それを worker へ送り、worker が映すフレームを選ぶ。
//
// <video> と違う所:
// - シークできない (seekMode は none)。速さは、worker が音程を保って音を伸び縮みさせて変える (#2884)。
// - ライブで止めてから再開すると、放送の今から読み直す (止めている間の音と映像を貯めないため)。読み直すと、
//   <video> と同じく emptied と loadstart を送る。
// - 音ありの自動再生を拒否されたら、<video> と同じく止まったままにし、play() を NotAllowedError で拒否する。

// readyStates は、HTMLMediaElement の readyState の段階。
const readyStates = { nothing: 0, currentData: 2, enoughData: 4 } as const;

// minPlaybackRate と maxPlaybackRate は、受け付ける再生の速さの範囲。伸び縮みの処理 (vendor/time-stretch) が扱える範囲。
const minPlaybackRate = 0.25;
const maxPlaybackRate = 4;

// startBuffer は、鳴らし始めるまでに貯める音の長さ (PTS の単位)。
const startBuffer = 0.3 * ptsTicksPerSecond;
// firstFrameWait は、音を鳴らし始めの量まで貯めた後、最初のフレームを映すのを待つ上限 (ミリ秒)。映像のない番組で待ち続けない。
// 最初のフレームは、映像の PES が 5 つほどそろうとデコードでき、手元の計測では音が貯まるより数ミリ秒から数十ミリ秒先に映った。
const firstFrameWait = 1_000;
// cutLead は、音声を選び直したときに、予約した音を今からこれだけ先 (秒) で切り替える量 (#2165)。
// 予約から実際に鳴るまでの処理の時間 (audioTimeline の lead) より長くし、選び直した音の予約が間に合うようにする。
const cutLead = 0.15;
// timeupdateInterval は、timeupdate を送る間隔 (ミリ秒)。<video> と同じく、4 回/秒ほどにする。
const timeupdateInterval = 250;
// staleStart は、鳴らし始める前にバッファした音が、これより古くなったら (ミリ秒)、鳴らし始めるときに放送の今から読み直す。
// 音ありの自動再生を拒否されたまま待っていた間の音を、遅れて鳴らさないため。
const staleStart = 3_000;
// resumeTimeout は、AudioContext を動かすのを待つ上限 (ミリ秒)。ユーザーの操作の前は、返らないブラウザがある。
const resumeTimeout = 300;
// visibilityInterval は、映像が見えているかを確認する間隔 (ミリ秒)。別のウィンドウへ移ると文書が替わるので、
// イベントではなく、映している文書をその都度確認する。
const visibilityInterval = 500;

class MediaFailure implements PlayerMediaError {
  constructor(
    readonly code: number,
    readonly message: string,
  ) {}
}

// DecodeMediaOptions は、DecodeMedia を作るのに要るもの。
export type DecodeMediaOptions = {
  canvas: HTMLCanvasElement;
  worker: Worker;
  // resume は、止めた後に再開するときに、読み直しを呼んだ側に任せる。任せたら true を返し、呼んだ側が open で
  // 読み直させる。録画の再生は、止めた位置から読み直す (#2166)。渡さないか false なら、同じ URL を読み直す。
  resume?: () => boolean;
};

export class DecodeMedia extends EventTarget implements PlayerMedia {
  readonly video = null;
  readonly seekMode = 'none';
  readonly duration = Number.POSITIVE_INFINITY;
  readonly element: HTMLCanvasElement;
  private readonly worker: Worker;
  private readonly context: AudioContext;
  // volumeNode は、音量とミュートを当てる。音の口 (audioPort) の source でもある。
  private readonly volumeNode: GainNode;
  private readonly timeline = new AudioTimeline();
  // pending は、鳴らし始める前に貯めている音。
  private pending: {
    pts: number;
    sampleRate: number;
    rate: number;
    left: Float32Array;
    right: Float32Array;
  }[] = [];
  // sources は、予約した音と、その PTS。選び直したときに、ある PTS より後の音だけを止めるのに使う (#2165)。
  private sources = new Map<AudioBufferSourceNode, number>();
  private load = 0;
  // loaded は、今の読み込みで最初のフレームを映し、loadeddata を送ったか。
  private loaded = false;
  // audioBuffered は、今の読み込みで、鳴らし始める前に貯めた音が鳴らし始めの量に届いたか。
  private audioBuffered = false;
  // frameWait は、音が貯まった後に最初のフレームを待つ状態。gaveUp は、待つ上限を過ぎ、フレームを待たずに鳴らし始めること。
  private frameWait: { timer: ReturnType<typeof setTimeout> } | 'gaveUp' | null = null;
  private origin: number | null = null;
  private width = 0;
  private height = 0;
  private stats: DecodeStats | null = null;
  // animation は、requestAnimationFrame の番号。animationView は、それを予約したウィンドウ。
  private animation: number | null = null;
  private animationView: Window | null = null;
  private disposed = false;
  private lastTimeupdate = 0;
  // lastSync は、最後に時計を worker へ送った時刻。
  private lastSync = 0;
  // stopped は、止めたときに読み込みも止めたか。再開したら、放送の今から読み直す。
  private stopped = false;
  private readonly resume: () => boolean;
  // pendingSince は、鳴らし始める前に、最初の音が届いた時刻。
  private pendingSince: number | null = null;
  private visible: boolean | null = null;
  private visibilityTimer: ReturnType<typeof setInterval> | null = null;
  private stateValue = {
    paused: true,
    ended: false,
    readyState: readyStates.nothing as number,
    error: null as PlayerMediaError | null,
    volume: 1,
    muted: false,
    waiting: false,
    playbackRate: 1,
    defaultPlaybackRate: 1,
  };
  // receivedUntil は、worker が通知した、届いた音の終わりの PTS。読み込み直したら破棄する。
  private receivedUntil: number | null = null;
  private url: string | null = null;
  private serviceId: number | null = null;

  constructor({ canvas, worker, resume = () => false }: DecodeMediaOptions) {
    super();
    this.element = canvas;
    this.worker = worker;
    this.resume = resume;
    this.context = sharedAudioContext();
    this.volumeNode = this.context.createGain();
    // 音量のステップ (volumeBoost) がステップを挟むまでは、そのまま鳴らす。
    this.volumeNode.connect(this.context.destination);
    worker.addEventListener('message', this.onMessage);
    this.context.addEventListener('statechange', this.onContextState);
  }

  get currentTime(): number {
    const pts = this.clockPts();
    if (pts === null || this.origin === null) {
      return 0;
    }

    return Math.max(0, (pts - this.origin) / ptsTicksPerSecond);
  }

  get paused(): boolean {
    return this.stateValue.paused;
  }

  get seeking(): boolean {
    return false;
  }

  get ended(): boolean {
    return this.stateValue.ended;
  }

  get readyState(): number {
    return this.stateValue.readyState;
  }

  get error(): PlayerMediaError | null {
    return this.stateValue.error;
  }

  // buffered は、今の位置から、届いた音の終わりまで。予約した音は鳴っている位置の少し先までなので、worker が通知する、
  // 届いた音の終わりも見る (低遅延モードが、届いた量を数える。#2884)。
  get buffered(): PlayerMediaRanges {
    const scheduled = this.timeline.bufferedUntil;
    const end =
      scheduled === null
        ? null
        : this.receivedUntil === null
          ? scheduled
          : Math.max(scheduled, this.receivedUntil);
    if (end === null || this.origin === null) {
      return ranges([]);
    }

    return ranges([
      [this.currentTime, Math.max(this.currentTime, (end - this.origin) / ptsTicksPerSecond)],
    ]);
  }

  get videoWidth(): number {
    return this.width;
  }

  get videoHeight(): number {
    return this.height;
  }

  get volume(): number {
    return this.stateValue.volume;
  }

  set volume(value: number) {
    const next = Math.min(Math.max(value, 0), 1);
    if (next === this.stateValue.volume) {
      return;
    }
    this.stateValue.volume = next;
    this.applyVolume();
    this.fire('volumechange');
  }

  get muted(): boolean {
    return this.stateValue.muted;
  }

  set muted(value: boolean) {
    if (value === this.stateValue.muted) {
      return;
    }
    this.stateValue.muted = value;
    this.applyVolume();
    this.fire('volumechange');
  }

  // playbackRate は、再生の速さ (#2884)。worker が、音程を保ったまま音を伸び縮みさせ、映像を音の時計に合わせて進める。
  // 予約した音はもとの速さなので、少し先から後を予約し直す。<video> と同じく、受け付けない速さは例外にする。
  get playbackRate(): number {
    return this.stateValue.playbackRate;
  }

  set playbackRate(value: number) {
    if (!Number.isFinite(value) || value < minPlaybackRate || value > maxPlaybackRate) {
      throw new DOMException(`playbackRate ${value} is not supported`, 'NotSupportedError');
    }
    if (value === this.stateValue.playbackRate) {
      return;
    }
    this.stateValue.playbackRate = value;
    this.worker.postMessage({ type: 'rate', rate: value } satisfies ToDecodeWorker);
  }

  get defaultPlaybackRate(): number {
    return this.stateValue.defaultPlaybackRate;
  }

  set defaultPlaybackRate(value: number) {
    this.stateValue.defaultPlaybackRate = value;
  }

  // frame は、worker が描いた canvas。drawImage で、描いた最後のフレームを写せる (#1516 で確認した)。
  get frame(): CanvasImageSource {
    return this.element;
  }

  getVideoPlaybackQuality = (): PlayerMediaQuality => ({
    totalVideoFrames: (this.stats?.presented ?? 0) + (this.stats?.dropped ?? 0),
    droppedVideoFrames: this.stats?.dropped ?? 0,
  });

  // decodeStats は、worker が最後に通知した様子。読み込み直したら、次に届くまで null。
  get decodeStats(): DecodeStats | null {
    return this.stats;
  }

  // mediaOrigin は、画面の時刻 0 に当たる放送の PTS。まだ映していなければ null。
  get mediaOrigin(): number | null {
    return this.origin;
  }

  // receivedEnd は、届いた音の終わりを、画面の時刻 (秒) で返す。分からなければ null。
  get receivedEnd(): number | null {
    return this.receivedUntil === null ? null : this.timeOf(this.receivedUntil);
  }

  // currentLoad は、今の読み込みの番号。古い読み込みのメッセージ (字幕など) を見分けるのに使う。
  get currentLoad(): number {
    return this.load;
  }

  // timeOf は、伸ばした PTS を、画面の時刻 (秒、currentTime と同じ物差し) にする。起点がまだなければ null。
  // 字幕の PES の時刻を、字幕のレンダラーに渡すのに使う。
  timeOf(pts: number): number | null {
    return this.origin === null ? null : (pts - this.origin) / ptsTicksPerSecond;
  }

  // open は、url の TS を読み始める。serviceId は、選ぶ番組。
  open(url: string, serviceId: number | null): void {
    this.url = url;
    this.serviceId = serviceId;
    this.restart();
  }

  async play(): Promise<void> {
    if (this.context.state !== 'running') {
      try {
        // ユーザーの操作の直後なら、動き出すまで待つ。操作の前は、返らないブラウザがあるので、待つ時間に上限を付ける。
        await (navigator.userActivation?.isActive === true
          ? this.context.resume()
          : Promise.race([
              this.context.resume(),
              new Promise((resolve) => setTimeout(resolve, resumeTimeout)),
            ]));
      } catch {
        // 下で拒否する。
      }
    }
    if (this.disposed) {
      return;
    }
    if (this.context.state !== 'running') {
      // ユーザーが操作するまで、音ありで鳴らせない。<video> と同じく拒否する。
      throw new DOMException('the user has not interacted with the page yet', 'NotAllowedError');
    }
    if (!this.stateValue.paused) {
      return;
    }
    this.stateValue.paused = false;
    this.fire('play');
    const stale = this.pendingSince !== null && performance.now() - this.pendingSince > staleStart;
    if (this.stopped || stale) {
      // 止めている間に破棄したか、鳴らし始める前にバッファした音が古い。放送の今から読み直す。
      // 止めた後の再開を呼んだ側が引き受けたら、呼んだ側が open で読み直させる。
      if (!(this.stopped && this.resume())) {
        this.restart();
      }

      return;
    }
    this.startAudio();
  }

  pause(): void {
    if (this.stateValue.paused) {
      return;
    }
    this.stateValue.paused = true;
    // 止めている間の音と映像は貯めない。再開したら、放送の今から読み直す。
    this.stopAudio();
    this.worker.postMessage({ type: 'stop' } satisfies ToDecodeWorker);
    this.stopped = true;
    this.fire('pause');
  }

  seek(_seconds: number): void {
    // seekMode が none なので、呼ばれない。
  }

  audioPort(): AudioPort {
    return { context: this.context, source: this.volumeNode, sink: this.context.destination };
  }

  // dispose は、音を止め、worker から外れる。worker は、作った側が止める。
  dispose(): void {
    this.disposed = true;
    this.stopAudio();
    this.worker.removeEventListener('message', this.onMessage);
    this.context.removeEventListener('statechange', this.onContextState);
    this.volumeNode.disconnect();
    if (this.visibilityTimer !== null) {
      clearInterval(this.visibilityTimer);
      this.visibilityTimer = null;
    }
    this.cancelLoop();
  }

  // restart は、新しい読み込みを始める。
  private restart(): void {
    if (this.url === null || this.disposed) {
      return;
    }
    this.load += 1;
    this.loaded = false;
    this.stopped = false;
    this.pendingSince = null;
    this.watchVisibility();
    this.stopAudio();
    this.origin = null;
    this.receivedUntil = null;
    this.stats = null;
    this.stateValue.ended = false;
    this.stateValue.error = null;
    this.stateValue.readyState = readyStates.nothing;
    this.fire('emptied');
    this.fire('loadstart');
    this.worker.postMessage({
      type: 'load',
      load: this.load,
      url: this.url,
      serviceId: this.serviceId,
    } satisfies ToDecodeWorker);
    this.loop();
  }

  private readonly onMessage = (event: MessageEvent<FromDecodeWorker>) => {
    const message = event.data;
    if ('load' in message && message.load !== null && message.load !== this.load) {
      // 古い読み込みのメッセージ。
      return;
    }
    switch (message.type) {
      case 'origin':
        this.origin = message.pts;
        this.becomeReady();
        break;
      case 'picture':
        this.width = message.width;
        this.height = message.height;
        this.fire('resize');
        break;
      case 'presented':
        // 最初のフレームを映したら、readyState によらず loadeddata を送る。映像が遅れると、音が鳴らし始めの量に届いて
        // readyState が先に enoughData になる。そのときも送らないと、呼んだ側が位置の基準を決められず、位置が止まる。
        if (!this.loaded) {
          this.loaded = true;
          this.stateValue.readyState = Math.max(
            this.stateValue.readyState,
            readyStates.currentData,
          );
          this.fire('loadeddata');
          this.becomeReady();
        }
        break;
      case 'audio':
        this.onAudio(message);
        break;
      case 'audioCut':
        this.cutAudio(message.cut);
        break;
      case 'received':
        this.receivedUntil = message.pts;
        break;
      case 'stats':
        this.stats = message.stats;
        break;
      case 'ended':
        this.stateValue.ended = true;
        this.fire('ended');
        break;
      case 'error':
        this.stateValue.error = new MediaFailure(4, message.message);
        this.fire('error');
        break;
      default:
        break;
    }
  };

  private onAudio(message: Extract<FromDecodeWorker, { type: 'audio' }>): void {
    if (this.timeline.ptsAt(this.context.currentTime) === null) {
      this.pendingSince ??= performance.now();
      this.pending.push(message);
      const first = this.pending[0]!.pts;
      const last =
        message.pts + (message.left.length * ptsTicksPerSecond * message.rate) / message.sampleRate;
      if (last - first >= startBuffer) {
        this.audioBuffered = true;
        this.becomeReady();
      }

      return;
    }
    this.scheduleChunk(message);
  }

  // becomeReady は、鳴らし始めの量の音が貯まり、最初のフレームを映したら、鳴らし始められるようにする。
  // 音を先に鳴らし始めると、時計が最初のフレームより先に進む。どちらが先に届くかは、放送の多重化の具合と端末の速さで決まる。
  // 映像をデコードしない間 (ページが見えていない) と、待つ上限を過ぎたときは、フレームを待たない。
  private becomeReady(): void {
    if (!this.audioBuffered) {
      return;
    }
    this.loadHidden();
    if (!this.loaded && this.visible !== false && this.frameWait !== 'gaveUp') {
      this.frameWait ??= {
        timer: setTimeout(() => {
          this.frameWait = 'gaveUp';
          this.becomeReady();
        }, firstFrameWait),
      };

      return;
    }
    // 待つ上限を過ぎたことは、読み直すまで保持する。鳴らし始める前に音を貯め直しても、もう待たない。
    if (this.frameWait !== 'gaveUp') {
      this.clearFrameWait();
    }
    if (this.stateValue.readyState < readyStates.enoughData) {
      this.stateValue.readyState = readyStates.enoughData;
      this.fire('canplay');
    }
    // 鳴らし始める前に貯めた音を破棄して貯め直したとき (速さを変えた、音声を選び直した) は、canplay を送った後でも、
    // 貯め直した音が鳴らし始めの量に届いたところで鳴らし始める (#2884)。
    if (!this.stateValue.paused) {
      this.startAudio();
    }
  }

  // loadHidden は、見えていない間に読み始めたとき、最初のフレームの代わりに、音が貯まって起点が決まったところで loadeddata を送る。
  // 送らないと、呼んだ側が位置を数え始められず、終わりまで再生しても、途中で切れたとみなして読み直す。
  // 続けて timeupdate を送り、鳴らし始める前の時刻を、位置の基準にさせる。
  private loadHidden(): void {
    if (this.visible !== false || this.loaded || this.origin === null) {
      return;
    }
    this.loaded = true;
    this.stateValue.readyState = Math.max(this.stateValue.readyState, readyStates.currentData);
    this.fire('loadeddata');
    this.fire('timeupdate');
  }

  // clearFrameWait は、最初のフレームを待つのをやめる。
  private clearFrameWait(): void {
    if (this.frameWait !== null && this.frameWait !== 'gaveUp') {
      clearTimeout(this.frameWait.timer);
    }
    this.frameWait = null;
  }

  // onContextState は、OS やブラウザが止めた AudioContext が動き出したら、貯めた音を鳴らし始める。
  private readonly onContextState = () => {
    if (this.context.state === 'running' && this.pending.length > 0) {
      this.startAudio();
    }
  };

  // startAudio は、貯めた音を鳴らし始める。
  private startAudio(): void {
    // 貯めた音が鳴らし始めの量に届くまでは、onAudio が始める。
    if (
      this.stateValue.paused ||
      this.context.state !== 'running' ||
      this.stateValue.readyState < readyStates.enoughData
    ) {
      return;
    }
    const pending = this.pending;
    this.pending = [];
    for (const chunk of pending) {
      this.scheduleChunk(chunk);
    }
    if (pending.length > 0) {
      this.pendingSince = null;
      this.fire('playing');
    }
  }

  private scheduleChunk(chunk: {
    pts: number;
    sampleRate: number;
    rate: number;
    left: Float32Array;
    right: Float32Array;
  }): void {
    if (this.stateValue.paused) {
      this.pending.push(chunk);

      return;
    }
    // 伸び縮みさせた音は、元の音の長さ (サンプル数 × 速さ) を、サンプル数の時間で鳴らす。
    const duration = (chunk.left.length * ptsTicksPerSecond * chunk.rate) / chunk.sampleRate;
    const restartsBefore = this.timeline.restarts;
    const scheduled = this.timeline.schedule(
      chunk.pts,
      duration,
      this.context.currentTime,
      chunk.rate,
    );
    if (scheduled === null) {
      return;
    }
    if (this.timeline.restarts !== restartsBefore) {
      // 途切れた。鳴らし直すまで待ったことにする。
      this.fire('waiting');
      this.fire('playing');
    }
    const buffer = this.context.createBuffer(2, chunk.left.length, chunk.sampleRate);
    buffer.copyToChannel(chunk.left as Float32Array<ArrayBuffer>, 0);
    buffer.copyToChannel(chunk.right as Float32Array<ArrayBuffer>, 1);
    const source = this.context.createBufferSource();
    source.buffer = buffer;
    source.connect(this.volumeNode);
    source.onended = () => this.sources.delete(source);
    source.start(scheduled.when, scheduled.offset);
    this.sources.set(source, chunk.pts);
  }

  // cutAudio は、鳴らす音声を選び直したので、少し先から後に予約した音を破棄し、どこから破棄したかを worker に返す (#2165)。
  // worker は、その位置から選び直した音声を渡し直すので、音は途切れずに替わる。鳴らし始める前なら、貯めた音をすべて破棄する。
  private cutAudio(cut: number): void {
    const playing = this.timeline.ptsAt(this.context.currentTime + cutLead);
    const end = this.timeline.bufferedUntil;
    const pts = playing === null || end === null ? null : Math.min(playing, end);
    if (pts === null) {
      // 貯めた音を破棄して、貯め直す。貯め直した音は古くないので、貯め始めた時刻も忘れる (#2884)。
      this.pending = [];
      this.pendingSince = null;
      this.audioBuffered = false;
    } else {
      this.pending = this.pending.filter((chunk) => chunk.pts < pts);
      const cutAt = this.timeline.timeAt(pts);
      for (const [source, start] of this.sources) {
        if (start < pts) {
          // 切り替える位置をまたぐ音は、その位置で止め、選び直した音と重ならないようにする。
          if (cutAt !== null && cutAt > this.context.currentTime) {
            try {
              source.stop(cutAt);
            } catch {
              // 鳴り終えた音は止められないが、重ならないので構わない。
            }
          }
          continue;
        }
        source.onended = null;
        try {
          source.stop();
        } catch {
          // 鳴らし始める前でも止められるが、念のため。
        }
        source.disconnect();
        this.sources.delete(source);
      }
      this.timeline.truncate(pts);
    }
    this.worker.postMessage({
      type: 'audioFrom',
      load: this.load,
      cut,
      pts,
    } satisfies ToDecodeWorker);
  }

  private stopAudio(): void {
    for (const source of this.sources.keys()) {
      source.onended = null;
      try {
        source.stop();
      } catch {
        // 鳴らし始める前でも止められるが、念のため。
      }
      source.disconnect();
    }
    this.sources.clear();
    this.pending = [];
    this.pendingSince = null;
    this.audioBuffered = false;
    this.clearFrameWait();
    this.timeline.reset();
  }

  private applyVolume(): void {
    this.volumeNode.gain.value = this.stateValue.muted ? 0 : this.stateValue.volume;
  }

  // clockPts は、いま耳に届いている音の PTS。鳴らしていなければ null。
  private clockPts(): number | null {
    const stamp = this.context.getOutputTimestamp();
    // 動き出した直後は、まだ鳴らした位置がなく、0 を返すブラウザがある。そのときは currentTime を使う。
    const time =
      stamp.contextTime !== undefined && stamp.contextTime > 0
        ? stamp.contextTime
        : this.context.currentTime;

    return this.timeline.ptsAt(time);
  }

  // loop は、画面の切り替わりごとに、時計と切り替わりの時刻を worker へ送る。映しているウィンドウの requestAnimationFrame を使う
  // (別のウィンドウ (PiP) に移したときも、そのウィンドウの切り替わりに合わせる)。ウィンドウが替わったら、watchVisibility が予約し直す。
  private loop(): void {
    if (this.animation !== null || this.disposed) {
      return;
    }
    const view = this.element.ownerDocument.defaultView ?? window;
    const tick = (frameTime: number) => {
      this.animation = null;
      this.animationView = null;
      // 別のウィンドウの requestAnimationFrame の時刻は、そのウィンドウの timeOrigin から数える。worker と同じ、このウィンドウの物差しに直す。
      const time = frameTime + view.performance.timeOrigin - performance.timeOrigin;
      this.syncClock();
      this.worker.postMessage({ type: 'vsync', time } satisfies ToDecodeWorker);
      this.loop();
    };
    this.animation = view.requestAnimationFrame(tick);
    this.animationView = view;
  }

  // syncClock は、いま耳に届いている音の PTS を worker へ送り、間隔が空いていれば timeupdate を送る。
  private syncClock(): void {
    const now = performance.now();
    this.lastSync = now;
    const stamp = this.context.getOutputTimestamp();
    // 動き出した直後は、まだ鳴らした位置がなく、0 を返すブラウザがある。そのときは時計を送らない。
    const stamped =
      stamp.contextTime !== undefined &&
      stamp.contextTime > 0 &&
      stamp.performanceTime !== undefined &&
      stamp.performanceTime > 0;
    const pts = stamped ? this.timeline.ptsAt(stamp.contextTime!) : null;
    if (pts !== null && !this.stateValue.paused) {
      this.worker.postMessage({
        type: 'clock',
        load: this.load,
        pts,
        perf: stamp.performanceTime!,
        rate: this.timeline.rateAt(stamp.contextTime!),
        finished: this.timeline.finishedAt(stamp.contextTime!),
      } satisfies ToDecodeWorker);
    }
    if (!this.stateValue.paused && now - this.lastTimeupdate >= timeupdateInterval) {
      this.lastTimeupdate = now;
      this.fire('timeupdate');
    }
  }

  // cancelLoop は、予約したウィンドウで requestAnimationFrame を取り消す。
  private cancelLoop(): void {
    if (this.animation !== null && this.animationView !== null) {
      try {
        this.animationView.cancelAnimationFrame(this.animation);
      } catch {
        // 閉じたウィンドウでは、もう走らない。
      }
    }
    this.animation = null;
    this.animationView = null;
  }

  // watchVisibility は、映像が見えているかを、変わったときに worker へ通知する。見えていない間、worker は映像をデコードしない。
  // ピクチャーインピクチャーの別のウィンドウに移していれば、そのウィンドウの文書で見る。
  private watchVisibility(): void {
    if (this.visibilityTimer !== null) {
      return;
    }
    const check = () => {
      // 映しているウィンドウが替わった (PiP を開いた、閉じた) ら、新しいウィンドウで切り替わりを待ち直す。
      // 古いウィンドウは、隠れていたり閉じたりして、requestAnimationFrame が走らないことがある。
      const view = this.element.ownerDocument.defaultView ?? window;
      if (this.animationView !== null && this.animationView !== view) {
        this.cancelLoop();
        this.loop();
      }
      const visible = this.element.ownerDocument.visibilityState !== 'hidden';
      if (visible !== this.visible) {
        this.visible = visible;
        this.worker.postMessage({ type: 'visible', visible } satisfies ToDecodeWorker);
        // 見えていない間、worker は映像をデコードしないので、最初のフレームを待たずに鳴らし始める。
        if (!visible) {
          this.becomeReady();
        }
      }
    };
    check();
    this.visibilityTimer = setInterval(() => {
      check();
      // 見えていない間は requestAnimationFrame が走らないので、代わりにここで時計を送り、再生の位置を進める。
      // タイマーは少し早く来ることがあるので、間隔の半分より空いていれば送る。
      if (performance.now() - this.lastSync >= visibilityInterval / 2) {
        this.syncClock();
      }
    }, visibilityInterval);
  }

  // fire は、<video> と同じく、イベントをタスクとして送る (呼んだ処理の中では送らない)。
  private fire(type: PlayerMediaEventType): void {
    setTimeout(() => this.dispatchEvent(new Event(type)), 0);
  }
}

function ranges(list: [number, number][]): PlayerMediaRanges {
  return {
    length: list.length,
    start: (index) => list[index]![0],
    end: (index) => list[index]![1],
  };
}
