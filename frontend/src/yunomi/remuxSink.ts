// ブラウザの中で詰め替える経路 (設計書 7.2) の、fMP4 を MSE に入れる部分。
// 映像と音声を別の SourceBuffer に入れ、再生し終えた分を破棄し、先までバッファしたら読むのを待たせる。
import type { RemuxInit, RemuxTrack } from './hevcRemuxer';

// remuxSinkParams は、バッファする量。4K の映像はデータが大きく、SourceBuffer の上限が小さい端末もあるので、短めにする。
export const remuxSinkParams = {
  // maxAhead は、再生している位置より先にバッファする長さ (秒)。変換の経路と同じにする。
  maxAhead: 8,
  // keepBehind は、再生し終えた分を残す長さ (秒)。evictStep は、破棄する長さの目安で、少しずつ何度も破棄しない。
  keepBehind: 5,
  evictStep: 2,
  // minKeepBehind は、上限に当たったときに残す長さ (秒)。
  minKeepBehind: 0.5,
  // maxQueuedBytes は、SourceBuffer に入れるのを待たせる量の上限。
  maxQueuedBytes: 16 * 1024 * 1024,
  // tickMs は、位置とバッファの量を確認する間隔。
  tickMs: 250,
  // gapTolerance は、読み込んだ範囲の端とみなす長さ (秒)。
  gapTolerance: 0.1,
};

export type RemuxSinkEvents = {
  // onReady は、続きを読んでよいかが変わったときに呼ぶ。
  onReady: (ready: boolean) => void;
  // onEnded は、finish の後で、待っている分をすべて入れ終えたときに呼ぶ。
  onEnded: () => void;
  onError: (error: Error) => void;
};

type Ranges = Pick<TimeRanges, 'length' | 'start' | 'end'>;

// gapTarget は、読み込んだ範囲 ranges の外か端にある位置 time から移る、次の範囲の始まりを返す。移らなくてよければ null。
// 最初の映像の時刻は 0 でなく、録画の途切れた区間でも時刻が飛ぶので、自分で移らないと、映像の要素は待ち続ける。
export function gapTarget(ranges: Ranges, time: number, tolerance: number): number | null {
  for (let i = 0; i < ranges.length; i++) {
    const start = ranges.start(i);
    if (start > time) {
      return start;
    }
    if (time < ranges.end(i) - tolerance) {
      return null;
    }
  }

  return null;
}

// aheadOf は、位置 time から途切れずに読み込んである長さ (秒)。time が範囲の外なら、次の範囲の長さを返す。
export function aheadOf(ranges: Ranges, time: number): number {
  for (let i = 0; i < ranges.length; i++) {
    if (time < ranges.end(i)) {
      return ranges.end(i) - Math.max(time, ranges.start(i));
    }
  }

  return 0;
}

// evictEnd は、破棄してよい範囲の終わりを返す。破棄するものがなければ null。
export function evictEnd(ranges: Ranges, time: number, keep: number, step: number): number | null {
  if (ranges.length === 0) {
    return null;
  }
  const end = time - keep;

  return end - ranges.start(0) > step ? end : null;
}

type Entry = { kind: 'segment'; data: Uint8Array<ArrayBuffer> } | { kind: 'init'; init: RemuxInit };

// Track は、映像か音声。buffer は、MediaSource が開くまで null。
type Track = { buffer: SourceBuffer | null; mimeType: string; queue: Entry[] };

// mediaSourceClass は、使う MediaSource を選ぶ。managed なら、両方あるときに ManagedMediaSource を選ぶ。
function mediaSourceClass(managed: boolean): typeof MediaSource {
  const scope = globalThis as typeof globalThis & { ManagedMediaSource?: typeof MediaSource };
  const plain = scope.MediaSource as typeof MediaSource | undefined;
  const chosen = managed
    ? (scope.ManagedMediaSource ?? plain)
    : (plain ?? scope.ManagedMediaSource);
  if (chosen === undefined) {
    throw new Error('Media Source Extensions are unavailable');
  }

  return chosen;
}

export class RemuxSink {
  private readonly video: HTMLVideoElement;
  private readonly events: RemuxSinkEvents;
  private readonly mediaSource: MediaSource & { readonly streaming?: boolean };
  private readonly objectURL: string;
  private readonly timer: ReturnType<typeof setInterval>;
  private readonly tracks = new Map<RemuxTrack, Track>();
  private attached = false;
  private queuedBytes = 0;
  private ready = true;
  // full は、SourceBuffer が上限に当たり、空くのを待っているか。
  private full = false;
  private finishing = false;
  private closed = false;

  constructor(video: HTMLVideoElement, managed: boolean, events: RemuxSinkEvents) {
    this.video = video;
    this.events = events;
    const Source = mediaSourceClass(managed);
    this.mediaSource = new Source();
    this.objectURL = URL.createObjectURL(this.mediaSource);
    this.mediaSource.addEventListener('sourceopen', () => this.attach(), { once: true });
    // ManagedMediaSource は、リモート再生を切らないと開かない。
    video.disableRemotePlayback = true;
    video.src = this.objectURL;
    this.timer = setInterval(() => this.tick(), remuxSinkParams.tickMs);
  }

  // open は、トラックの構成を決める。init と append は、これより後に呼ぶ。
  open(video: RemuxInit, audio: RemuxInit | null): void {
    this.tracks.set('video', {
      buffer: null,
      mimeType: video.mimeType,
      queue: [{ kind: 'init', init: video }],
    });
    if (audio !== null) {
      this.tracks.set('audio', {
        buffer: null,
        mimeType: audio.mimeType,
        queue: [{ kind: 'init', init: audio }],
      });
    }
    this.attach();
  }

  init(track: RemuxTrack, init: RemuxInit): void {
    this.enqueue(track, { kind: 'init', init });
  }

  append(track: RemuxTrack, data: Uint8Array<ArrayBuffer>): void {
    this.enqueue(track, { kind: 'segment', data });
  }

  // finish は、待っている分を入れ終えたら、流れを終わらせる。
  finish(): void {
    this.finishing = true;
    this.pump();
  }

  close(): void {
    if (this.closed) {
      return;
    }
    this.closed = true;
    clearInterval(this.timer);
    this.tracks.clear();
    // 後から作った sink が映像の要素を使っていたら、外さない。
    if (this.video.src === this.objectURL) {
      this.video.removeAttribute('src');
      this.video.load();
    }
    URL.revokeObjectURL(this.objectURL);
  }

  // attach は、MediaSource が開き、トラックの構成も決まったら、SourceBuffer を作る。
  // 片方にデータを入れた後では足せないブラウザがあるので、映像と音声をまとめて作る。
  // readyState は sourceopen のイベントより先に open になるので、open とイベントの両方から呼ばれても、1 度だけ作る。
  private attach(): void {
    if (
      this.closed ||
      this.attached ||
      this.mediaSource.readyState !== 'open' ||
      this.tracks.size === 0
    ) {
      return;
    }
    this.attached = true;
    try {
      for (const [name, track] of this.tracks) {
        const buffer = this.mediaSource.addSourceBuffer(track.mimeType);
        buffer.addEventListener('updateend', () => this.pump());
        buffer.addEventListener('error', () =>
          this.fail(new Error(`failed to append the ${name}`)),
        );
        track.buffer = buffer;
      }
      // 終わりの分からない流れとして扱う。
      this.mediaSource.duration = Number.POSITIVE_INFINITY;
    } catch (error) {
      this.fail(error);

      return;
    }
    this.pump();
  }

  private enqueue(name: RemuxTrack, entry: Entry): void {
    const track = this.tracks.get(name);
    if (this.closed || track === undefined) {
      return;
    }
    track.queue.push(entry);
    if (entry.kind === 'segment') {
      this.queuedBytes += entry.data.length;
    }
    this.pump();
  }

  // pump は、空いている SourceBuffer に、待っている分を入れる。
  private pump(): void {
    // 映像の要素が復号に失敗したら、もう入れられない。失敗は、映像の要素の error のイベントで届く。
    if (this.closed || this.mediaSource.readyState !== 'open' || this.video.error !== null) {
      return;
    }
    try {
      for (const track of this.tracks.values()) {
        this.pumpTrack(track);
      }
      const idle = [...this.tracks.values()].every(
        ({ buffer, queue }) => buffer !== null && queue.length === 0 && !buffer.updating,
      );
      if (this.finishing && idle && this.tracks.size > 0) {
        this.finishing = false;
        this.mediaSource.endOfStream();
        this.events.onEnded();
      }
    } catch (error) {
      this.fail(error);

      return;
    }
    this.updateReady();
  }

  private pumpTrack(track: Track): void {
    const { buffer, queue } = track;
    if (buffer === null || buffer.updating) {
      return;
    }
    const time = this.video.currentTime;
    const evict = evictEnd(
      buffer.buffered,
      time,
      this.full ? remuxSinkParams.minKeepBehind : remuxSinkParams.keepBehind,
      this.full ? 0 : remuxSinkParams.evictStep,
    );
    if (evict !== null) {
      this.full = false;
      buffer.remove(0, evict);

      return;
    }
    const [entry] = queue;
    if (entry === undefined || this.full) {
      return;
    }
    try {
      if (entry.kind === 'init') {
        if (entry.init.mimeType !== track.mimeType) {
          buffer.changeType(entry.init.mimeType);
          track.mimeType = entry.init.mimeType;
        }
        buffer.appendBuffer(entry.init.data as Uint8Array<ArrayBuffer>);
      } else {
        buffer.appendBuffer(entry.data);
      }
    } catch (error) {
      if (error instanceof DOMException && error.name === 'QuotaExceededError') {
        // 再生が進んで、破棄できる分ができるまで待つ (tick)。
        this.full = true;

        return;
      }
      throw error;
    }
    queue.shift();
    if (entry.kind === 'segment') {
      this.queuedBytes -= entry.data.length;
    }
  }

  private tick(): void {
    const { video } = this;
    // 読み込んだ範囲の端で止まっていて、先に続きがあれば、そこへ移る。
    if (!video.seeking && video.readyState < HTMLMediaElement.HAVE_FUTURE_DATA) {
      const target = gapTarget(video.buffered, video.currentTime, remuxSinkParams.gapTolerance);
      if (target !== null) {
        video.currentTime = target;
      }
    }
    this.pump();
    this.updateReady();
  }

  private updateReady(): void {
    const ready =
      !this.full &&
      this.queuedBytes < remuxSinkParams.maxQueuedBytes &&
      aheadOf(this.video.buffered, this.video.currentTime) < remuxSinkParams.maxAhead &&
      // ManagedMediaSource は、読み込みを控えてほしい間、streaming を false にする。
      this.mediaSource.streaming !== false;
    if (ready !== this.ready && !this.closed) {
      this.ready = ready;
      this.events.onReady(ready);
    }
  }

  private fail(error: unknown): void {
    if (!this.closed) {
      this.events.onError(error instanceof Error ? error : new Error(String(error)));
    }
  }
}
