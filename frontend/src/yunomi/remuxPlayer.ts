// ブラウザの中で詰め替える経路 (設計書 7.2) のプレイヤー。HEVC の TS を fMP4 に詰め替え、<video> で再生する。
// 映像の枠 (TsPlayer) が、変換のプレイヤー (Mpeg2TsPlayer) と同じように使えるよう、使う分の API をそろえる。
import type { Mpeg2TsPlayer, Mpeg2TsPlayerEventMap, PlayerState } from '@mpeg2toh264/player';

import type { FromRemuxWorker, ToRemuxWorker } from './remuxProtocol';
import { RemuxSink } from './remuxSink';

// StreamPlayer は、変換のプレイヤーのうち、映像の枠が使うもの。
export type StreamPlayer = Pick<
  Mpeg2TsPlayer,
  | 'addEventListener'
  | 'audio'
  | 'deinterlacer'
  | 'destroy'
  | 'load'
  | 'selectAudio'
  | 'selectDualMono'
  | 'state'
  | 'stop'
  | 'video'
> & {
  // picture は、放送の映像の大きさ。deinterlacer が持つので、詰め替えのプレイヤーだけが返す。
  readonly picture?: { width: number; height: number } | null;
};

export type RemuxPlayerOptions = {
  preferManagedMediaSource: boolean;
  // onUnsupportedAudio は、選んだ音声を、この経路では鳴らせないと分かったときに呼ぶ。
  onUnsupportedAudio?: () => void;
  // createWorker は、worker を作る。テストで差し替える。
  createWorker?: () => Worker;
};

// Loading は、今の読み込み。load の番号は、止めた読み込みから遅れて届いたものを見分けるのに使う。
type Loading = {
  load: number;
  sink: RemuxSink;
  resolve: () => void;
  reject: (error: Error) => void;
};

export class RemuxPlayer extends EventTarget implements StreamPlayer {
  readonly video: HTMLVideoElement;
  // 詰め替える映像はプログレッシブなので、インターレースの解除はしない。
  readonly deinterlacer = null;
  audio: Mpeg2TsPlayer['audio'] = null;
  picture: { width: number; height: number } | null = null;
  state: PlayerState = 'idle';
  private readonly worker: Worker;
  private readonly preferManaged: boolean;
  private readonly onUnsupportedAudio: (() => void) | undefined;
  private loading: Loading | null = null;
  private loads = 0;
  // audioPid は、利用者が選んだ音声の ES。読み直しても保つ。
  private audioPid: number | null = null;

  constructor(video: HTMLVideoElement, options: RemuxPlayerOptions) {
    super();
    this.video = video;
    this.preferManaged = options.preferManagedMediaSource;
    this.onUnsupportedAudio = options.onUnsupportedAudio;
    this.worker =
      options.createWorker?.() ??
      new Worker(new URL('./remuxWorker.ts', import.meta.url), { type: 'module' });
    this.worker.addEventListener('message', (event: MessageEvent<FromRemuxWorker>) =>
      this.receive(event.data),
    );
    this.worker.addEventListener('error', (event) =>
      this.fail(new Error(event.message || 'the remux worker failed')),
    );
  }

  // load は、読み込みを始める。最初の映像を渡し始めたら終わり、失敗するか、止めるか、別の読み込みを始めたら失敗で終わる。
  load(url: string | URL): Promise<void> {
    this.end();
    this.loads += 1;
    const load = this.loads;
    this.audio = null;
    this.picture = null;
    this.setState('loading');

    return new Promise((resolve, reject) => {
      const sink = new RemuxSink(this.video, this.preferManaged, {
        onReady: (ready) => this.post({ type: 'flow', load, ready }),
        onEnded: () => this.setState('completed'),
        onError: (error) => this.fail(error),
      });
      this.loading = { load, sink, resolve, reject };
      this.post({ type: 'load', load, url: String(url), audioPid: this.audioPid });
    });
  }

  stop(): void {
    this.end();
    this.setState('idle');
  }

  destroy(): void {
    this.end();
    this.worker.terminate();
  }

  selectAudio(pid: number): void {
    this.audioPid = pid;
    this.post({ type: 'selectAudio', pid });
  }

  // selectDualMono は、何もしない。4K の放送の音声はデュアルモノでなく、この経路ではデュアルモノの音声を渡せない。
  selectDualMono(): void {}

  // 型は、変換のプレイヤーのイベントにそろえる。
  declare addEventListener: Mpeg2TsPlayer['addEventListener'];
  declare removeEventListener: Mpeg2TsPlayer['removeEventListener'];

  private receive(message: FromRemuxWorker): void {
    const { loading } = this;
    if (loading === null || loading.load !== message.load) {
      return;
    }
    const { sink } = loading;
    switch (message.type) {
      case 'open':
        sink.open(message.video, message.audio);
        this.setState('converting');
        loading.resolve();
        break;
      case 'init':
        sink.init(message.track, message.init);
        break;
      case 'segment':
        sink.append(message.track, message.data);
        break;
      case 'finish':
        // 映像を渡し始める前に終わると、sink にはトラックがなく、終わりを通知できない。
        if (this.state === 'loading') {
          this.fail(new Error('the stream ended before the video started'));
          break;
        }
        sink.finish();
        break;
      case 'origin':
        this.emit('origin', { ticks: message.ticks });
        break;
      case 'picture':
        this.picture = { width: message.width, height: message.height };
        break;
      case 'private': {
        const { kind, ...stream } = message.stream;
        this.emit(kind === 'captions' ? 'private_stream_1' : 'private_stream_2', stream);
        break;
      }
      case 'audio':
        this.audio = {
          available: message.available.map((stream) => ({
            ...stream,
            dualMono: false,
            languages: [],
          })),
          current: message.current,
          dualMono: false,
          dualMonoSub: false,
        };
        this.emit('audio', this.audio);
        break;
      case 'unsupportedAudio':
        this.onUnsupportedAudio?.();
        break;
      case 'progress':
        this.emit('progress', { bytesRead: message.bytesRead, totalBytes: null });
        this.emit('rates', message.rates);
        // 変換の速さなど、詰め替えでは計測しないものは 0 にする。
        this.emit('stats', {
          dropped: message.rates.drops,
          errors: message.rates.errors,
          scrambled: message.rates.scrambled,
          instantFps: 0,
          totalFps: 0,
          videoFrames: 0,
          audioFrames: 0,
          convertingMs: 0,
          readingMs: 0,
          waitingMs: 0,
        });
        break;
      case 'error':
        this.fail(new Error(message.message));
        break;
    }
  }

  private post(message: ToRemuxWorker): void {
    this.worker.postMessage(message);
  }

  private emit<K extends keyof Mpeg2TsPlayerEventMap>(
    type: K,
    detail: Mpeg2TsPlayerEventMap[K]['detail'],
  ): void {
    this.dispatchEvent(new CustomEvent(type, { detail }));
  }

  private setState(state: PlayerState): void {
    if (this.state !== state) {
      this.state = state;
      this.emit('statechange', { state });
    }
  }

  // end は、今の読み込みを止める。続けて別の読み込みを始めるか、止めたままにする。
  private end(reason = new Error('the load was superseded')): void {
    const { loading } = this;
    if (loading === null) {
      return;
    }
    this.loading = null;
    this.post({ type: 'stop' });
    loading.sink.close();
    loading.reject(reason);
  }

  private fail(error: Error): void {
    if (this.loading === null) {
      return;
    }
    this.end(error);
    this.setState('error');
    this.emit('error', { error });
  }
}
