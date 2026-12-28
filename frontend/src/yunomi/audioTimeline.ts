import { ptsTicksPerSecond } from './ptsTimeline';

// ブラウザ内でデコードする経路 (#1516) の、音を Web Audio の時間の上に並べる部分。
// 届いた順に、隙間なく予約する。鳴らし始めは「今 + 鳴らし始めの余裕」にする (今すぐにすると先頭が欠けるため)。
// 予約した区間から、Web Audio の時刻と PTS を対応させ、いま鳴っている PTS を出す (これが再生の時計になる)。
// 前より古い時刻の音は破棄する。番を過ぎた音 (途切れた後の音) は、その音から今の後ろに鳴らし直す (遅れたまま並べると、そこから先が全部ずれるため)。

export type AudioTimelineParams = {
  // lead は、鳴らし始めを「今」から遅らせる量 (秒)。予約から実際に鳴るまでの処理の時間より長くする。
  lead: number;
};

export const defaultAudioTimelineParams: AudioTimelineParams = {
  lead: 0.1,
};

// Scheduled は、予約した音。when は Web Audio の時刻 (秒)、offset は、音の先頭から切り落とす秒数 (鳴らす音の秒数)。
export type Scheduled = { when: number; offset: number };

// Segment は、PTS と Web Audio の時刻の対応の 1 区間。time から後は、rate の速さで PTS が進む (#2884)。
type Segment = { pts: number; time: number; rate: number };

// keptSegments は、鳴り終えた区間を破棄せずに残す数。鳴っている位置より前を問われても答えられるよう、少しだけ残す。
const keptSegments = 4;

// AudioTimeline は、PTS と Web Audio の時刻の対応を持つ。再生の速さを変えると、その位置から新しい区間で対応させる。
export class AudioTimeline {
  // segments は、対応の区間を時刻の順に並べたもの。鳴らし始めと、途切れて鳴らし直したときに、1 つから決め直す。
  private segments: Segment[] = [];
  // end は、予約した音の終わりの PTS。
  private end: number | null = null;
  // restarts は、途切れて鳴らし直した回数。
  restarts = 0;

  constructor(private readonly params: AudioTimelineParams = defaultAudioTimelineParams) {}

  // schedule は、pts から duration (PTS の単位) の音を、Web Audio の時刻 now に予約する時刻を返す。rate は、その音の速さで、
  // 伸び縮みさせた音は duration / rate の長さで鳴る。破棄する音なら null を返す。
  schedule(pts: number, duration: number, now: number, rate = 1): Scheduled | null {
    if (this.end !== null && pts + duration <= this.end) {
      // 前より古い音。
      return null;
    }
    // 隙間があっても、時刻の対応は保ち、隙間の分だけ空けて鳴らす (音と映像の時刻をずらさない)。
    if (this.segments.length === 0) {
      this.start(pts, now + this.params.lead, rate);
    }
    // 前の音と重なる分は、頭を切り落とす。
    const from = this.end !== null && pts < this.end ? this.end : pts;
    const offset = (from - pts) / ptsTicksPerSecond / rate;
    if (this.last().rate !== rate) {
      // 速さが変わった。この音から新しい区間にする。
      this.segments.push({ pts: from, time: this.timeOf(from), rate });
    }
    let when = this.timeOf(from);
    if (when < now) {
      // 番を過ぎた (途切れた)。今から鳴らし直す。
      this.start(from, now + this.params.lead, rate);
      this.restarts += 1;
      when = this.timeOf(from);
    }
    this.end = pts + duration;
    this.forget(now);

    return { when, offset };
  }

  // ptsAt は、Web Audio の時刻 time に鳴っている PTS を返す。まだ鳴らし始めていなければ null。
  // 予約した音を鳴らし終えた後は、返す PTS を音の終わりで止める。録画の終わりに着いて音が届かなくなっても、再生の位置を進めない。
  // 鳴らし始める前 (鳴らし直すまでの余裕の間) は、鳴らし始める PTS で止め、止めた位置より前へ戻さない。
  ptsAt(time: number): number | null {
    const segment = this.segmentAt(time);
    if (segment === null) {
      return null;
    }
    const elapsed = Math.max(time - segment.time, 0);
    const pts = segment.pts + elapsed * ptsTicksPerSecond * segment.rate;

    return this.end === null ? pts : Math.min(pts, this.end);
  }

  // rateAt は、Web Audio の時刻 time に、ptsAt の返す PTS が進む速さを返す。まだ鳴らし始めていなければ 1。
  // ptsAt が PTS を止めている間 (予約した音を鳴らし終えた後と、鳴らし始める前) は 0。止まった PTS を音の速さで進めると、
  // 受け取った側の時計が、進んでは戻るのを繰り返す。
  rateAt(time: number): number {
    const segment = this.segmentAt(time);
    if (segment === null) {
      return 1;
    }

    return time < segment.time || this.finishedAt(time) ? 0 : segment.rate;
  }

  // finishedAt は、Web Audio の時刻 time に、予約した音を鳴らし終えているかを返す。鳴らし始める前は false。
  finishedAt(time: number): boolean {
    return this.segments.length > 0 && this.end !== null && time >= this.timeOf(this.end);
  }

  // timeAt は、pts を鳴らす Web Audio の時刻を返す。まだ鳴らし始めていなければ null。
  timeAt(pts: number): number | null {
    return this.segments.length === 0 ? null : this.timeOf(pts);
  }

  // bufferedUntil は、予約した音の終わりの PTS。
  get bufferedUntil(): number | null {
    return this.end;
  }

  // truncate は、予約した音の終わりを pts までに縮める。pts より後に予約した音を破棄して、pts から予約し直すときに呼ぶ (#2165)。
  // 時刻の対応は保つので、続けて届く pts からの音は、隙間なく続けて鳴る。pts より後に始まる区間は破棄する。
  truncate(pts: number): void {
    if (this.end !== null && pts < this.end) {
      this.end = pts;
    }
    while (this.segments.length > 1 && this.last().pts > pts) {
      this.segments.pop();
    }
  }

  // reset は、対応を忘れる。止めたときと、選局したときに呼ぶ。
  reset(): void {
    this.segments = [];
    this.end = null;
  }

  private start(pts: number, time: number, rate: number): void {
    this.segments = [{ pts, time, rate }];
  }

  private last(): Segment {
    return this.segments[this.segments.length - 1]!;
  }

  // segmentAt は、時刻 time を含む区間。最初の区間より前なら、最初の区間で延ばして答える。
  private segmentAt(time: number): Segment | null {
    let found: Segment | null = null;
    for (const segment of this.segments) {
      if (found !== null && segment.time > time) {
        break;
      }
      found = segment;
    }

    return found;
  }

  private timeOf(pts: number): number {
    let found = this.segments[0]!;
    for (const segment of this.segments) {
      if (segment.pts > pts) {
        break;
      }
      found = segment;
    }

    return found.time + (pts - found.pts) / ptsTicksPerSecond / found.rate;
  }

  // forget は、鳴り終えた区間を、少しだけ残して破棄する。
  private forget(now: number): void {
    while (this.segments.length > keptSegments && this.segments[1]!.time <= now) {
      this.segments.shift();
    }
  }
}
