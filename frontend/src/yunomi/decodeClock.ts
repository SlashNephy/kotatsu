import { ptsTicksPerSecond } from './ptsTimeline';

// ブラウザ内でデコードする経路 (#1516) の、worker の時計。
// メインスレッドは、いま耳に届いている音の PTS (伸ばしたもの) と、その時の performance の時刻の組を送る。
// worker は、届いた組 (少し揺れる) を均して、performance の時刻から PTS を出す。

// ticksPerMs は、PTS の 1 ミリ秒。
const ticksPerMs = ptsTicksPerSecond / 1000;

export type DecodeClockParams = {
  // resync は、予測との差がこれを超えたら合わせ直す差 (PTS の単位)。届く組の揺れより大きく、1 フレームの長さより小さくする。
  resync: number;
  // blend は、差がそれ以下のときに寄せる割合。1 より十分小さくし、揺れを均す。
  blend: number;
};

// defaultDecodeClockParams は、計測した揺れから決めた既定 (#1516 の測定)。
export const defaultDecodeClockParams: DecodeClockParams = {
  resync: 0.02 * ptsTicksPerSecond,
  blend: 0.1,
};

// DecodeClock は、届いた組で合わせた時計。再生の速さ (rate) の分だけ、PTS を performance の時刻より速く進める (#2884)。
export class DecodeClock {
  // anchor は、合わせた時計の起点 (PTS と performance の時刻) と速さ。まだ組が届いていなければ null。
  private anchor: { pts: number; perf: number; rate: number } | null = null;
  // resyncs は、合わせ直した回数。
  resyncs = 0;

  constructor(private readonly params: DecodeClockParams = defaultDecodeClockParams) {}

  // observe は、メインスレッドから届いた組で合わせる。rate は、その組を送ったときの再生の速さ。速さが変わったら、合わせ直す。
  // 音が止まっている間は 0 で、時計も止める。
  observe(pts: number, perf: number, rate = 1): void {
    if (this.anchor === null || this.anchor.rate !== rate) {
      this.anchor = { pts, perf, rate };

      return;
    }
    const predicted = this.ptsOf(this.anchor, perf);
    const diff = pts - predicted;
    if (Math.abs(diff) > this.params.resync) {
      this.anchor = { pts, perf, rate };
      this.resyncs += 1;

      return;
    }
    this.anchor = { pts: predicted + diff * this.params.blend, perf, rate };
  }

  // continuePast は、鳴らし終えた音の終わり pts より先へ、rate の速さで時計を進める。もう進めていれば、そのまま続ける。
  continuePast(pts: number, perf: number, rate: number): void {
    if (this.anchor?.rate === rate) {
      return;
    }
    this.anchor = { pts: Math.max(pts, this.at(perf) ?? pts), perf, rate };
  }

  // at は、performance の時刻 perf の PTS を返す。まだ組が届いていなければ null。
  at(perf: number): number | null {
    return this.anchor === null ? null : this.ptsOf(this.anchor, perf);
  }

  // rate は、今の再生の速さ。音が止まっている間は 0。まだ組が届いていなければ 1。
  get rate(): number {
    return this.anchor?.rate ?? 1;
  }

  // reset は、合わせた時計を忘れる。選局したときと、止めたときに呼ぶ。
  reset(): void {
    this.anchor = null;
  }

  private ptsOf(anchor: { pts: number; perf: number; rate: number }, perf: number): number {
    return anchor.pts + (perf - anchor.perf) * ticksPerMs * anchor.rate;
  }
}
