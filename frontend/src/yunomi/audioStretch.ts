import { Stretcher } from '@kotatsu/time-stretch';
import type { FrameSource } from '@kotatsu/time-stretch/resample';

import { ptsTicksPerSecond } from './ptsTimeline';

// ブラウザ内でデコードする経路 (#1516) の、音を再生の速さに合わせて伸び縮みさせる部分 (#2884)。
// デコードした音を受け取り、音程を保ったまま (WSOLA、vendor/time-stretch)、速さの分だけ短く (長く) した音を返す。
// 速さは、作ったときに決める。速さを変えるときは、メインスレッドが予約した音を切り、切った位置から作り直す。
// 等速なら、伸び縮みさせずにそのまま返す。

// StretchedAudio は、伸び縮みさせた音。pts は先頭の音の元の PTS で、元の音の長さは、サンプル数 × rate になる。
export type StretchedAudio = { pts: number; left: Float32Array; right: Float32Array };

// gapTolerance は、届いた音の PTS が、続きの位置からこれ以上離れたら、途切れたとみなして作り直す量 (PTS の単位)。
// AAC の 1 フレーム (1024 サンプル) より十分小さくする。
const gapTolerance = 0.005 * ptsTicksPerSecond;

// PcmQueue は、届いた音を貯め、伸び縮みの処理が先頭から順に読む。
class PcmQueue implements FrameSource {
  private chunks: { left: Float32Array; right: Float32Array }[] = [];
  // offset は、先頭のチャンクで読み終えたサンプル数。
  private offset = 0;
  // available は、貯めてまだ読んでいないサンプル数。
  available = 0;

  push(left: Float32Array, right: Float32Array): void {
    this.chunks.push({ left, right });
    this.available += left.length;
  }

  pull(left: Float32Array, right: Float32Array, at: number, count: number): void {
    let done = 0;
    while (done < count) {
      const head = this.chunks[0];
      if (head === undefined) {
        // 貯めた分を超えて読まれた。読む量は need で決めるので起きないが、起きたら無音で埋める。
        left.fill(0, at + done, at + count);
        right.fill(0, at + done, at + count);
        this.available = 0;

        return;
      }
      const n = Math.min(count - done, head.left.length - this.offset);
      left.set(head.left.subarray(this.offset, this.offset + n), at + done);
      right.set(head.right.subarray(this.offset, this.offset + n), at + done);
      this.offset += n;
      done += n;
      this.available -= n;
      if (this.offset === head.left.length) {
        this.chunks.shift();
        this.offset = 0;
      }
    }
  }
}

// AudioStretch は、1 つの速さで音を伸び縮みさせる。
export class AudioStretch {
  private readonly queue = new PcmQueue();
  private readonly stretcher = new Stretcher(this.queue);
  // origin は、元の音のサンプルの番号 0 の PTS。最初の音が届いたときに決める。
  private origin: number | null = null;
  private sampleRate = 0;
  // next は、次に届くはずの音の PTS。
  private next: number | null = null;
  // produced は、返したサンプル数の累計。
  private produced = 0;

  constructor(readonly rate: number) {}

  // push は、デコードした音を受け取り、返せるだけの伸び縮みさせた音を返す。返せる量がなければ null。
  push(
    pts: number,
    sampleRate: number,
    left: Float32Array,
    right: Float32Array,
  ): StretchedAudio | null {
    if (this.rate === 1) {
      return { pts, left, right };
    }
    if (
      this.origin === null ||
      sampleRate !== this.sampleRate ||
      this.next === null ||
      Math.abs(pts - this.next) > gapTolerance
    ) {
      // 最初の音か、途切れた。この音から作り直す。
      this.restart(pts, sampleRate);
    }
    this.next = pts + (left.length * ptsTicksPerSecond) / sampleRate;
    this.queue.push(left, right);

    return this.drain();
  }

  private restart(pts: number, sampleRate: number): void {
    if (sampleRate !== this.sampleRate) {
      this.stretcher.configure(sampleRate);
      this.sampleRate = sampleRate;
    }
    this.origin = pts;
    this.produced = 0;
    // 貯めた音は、途切れる前のものなので破棄する。
    this.queue.pull(
      new Float32Array(this.queue.available),
      new Float32Array(this.queue.available),
      0,
      this.queue.available,
    );
    this.stretcher.reset(0);
    this.stretcher.rate = this.rate;
  }

  // drain は、貯めた音で作れるだけ、伸び縮みさせた音を作る。
  private drain(): StretchedAudio | null {
    // 作れる量は、貯めた音を速さで割った量より少し少ない。need で確認して、作れる量まで減らす。
    let count = Math.floor(this.queue.available / this.rate);
    while (count > 0 && this.stretcher.need(count) > this.queue.available) {
      count = Math.floor(count * 0.9);
    }
    if (count <= 0) {
      return null;
    }
    const left = new Float32Array(count);
    const right = new Float32Array(count);
    const source = this.stretcher.sourceOf(this.produced);
    this.stretcher.pull(left, right, 0, count);
    this.produced += count;
    this.stretcher.forgetBefore(this.produced);

    return { pts: this.origin! + (source * ptsTicksPerSecond) / this.sampleRate, left, right };
  }
}
