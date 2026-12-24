// ブラウザの中で詰め替える経路 (設計書 7.2) の、TS の PES を fMP4 に詰め替える部分。
// HEVC の映像と AAC の音声を、デコードも変換もせずに、映像と音声で別々の fMP4 にする。
// 読み込みにも MSE にも触れず、PES を渡されて、できたものをイベントで返すだけにする。
//
// 時刻は、最初に渡した映像のフレームのデコードの時刻を 0 とする (origin)。放送の映像と音声は、次のように直す。
// - デコードできないフレームを渡さない。読み始めと欠けた後は IRAP まで破棄し、続く RASL も破棄する。
// - 欠けて空いた所は、maxFill までは埋める。映像は続く IRAP を早めに出し、音声は無音を入れる。MSE は、空いた所で再生が止まるため。
//   それより長く空いたら (録画の途切れた区間)、空けたままにし、画面の側が飛び越える。
// - 時刻が戻ったら (録画の継ぎ目など)、続きになるよう origin をずらす。
import { type AdtsFrame, AdtsSplitter } from './adtsFrames';
import {
  type AacConfig,
  aacInitSegment,
  hevcInitSegment,
  mediaSegment,
  type Mp4Sample,
} from './fmp4';
import {
  hevcCodec,
  isIRAP,
  isRASL,
  isSubLayerNonReference,
  isVCL,
  nalType,
  nalTypes,
  parseSps,
  splitNals,
} from './hevcBitstream';
import { PtsTimeline, ptsTicksPerSecond, ptsWrap } from './ptsTimeline';

// remuxParams は、詰め替えの値 (PTS の単位)。
export const remuxParams = {
  // segment は、メディアセグメントの長さの目安。短いほど早く映せるが、渡す回数が増える。
  segment: 0.25 * ptsTicksPerSecond,
  // maxFill は、空いた所を埋める長さの上限。再生位置の計算が途切れた区間とみなす長さ (position.ts の maxVideoJump) とそろえる。
  maxFill: 5 * ptsTicksPerSecond,
  // startBuffer は、最初に渡し始めるまでにバッファする映像の長さ。放送のデータがまとまって届くときに、
  // 届いた分をすぐに映し始めると、次が届く前にバッファが空になって止まる。
  startBuffer: 2 * ptsTicksPerSecond,
  // unsupportedAudioFrames は、渡せない音声とみなすまでに続くフレームの数。パケットが欠けて読み違えた 1 フレームでは決めない。
  unsupportedAudioFrames: 10,
  // audioWait は、最初の音声を待つ、映像の長さの上限。超えたら、音声なしで始める。
  audioWait: 2 * ptsTicksPerSecond,
  // audioMissing は、音声が途絶えたとみなす、映像より遅れた長さ。超えたら、audioMargin 手前まで無音で埋める。
  audioMissing: 3 * ptsTicksPerSecond,
  audioMargin: 2 * ptsTicksPerSecond,
  // jump は、映像が途切れたとみなす、デコードの時刻の飛び。超えたら、IRAP から始め直す。
  jump: 1 * ptsTicksPerSecond,
};

// samplesPerFrame は、AAC の 1 フレームのサンプル数。
const samplesPerFrame = 1024;

// silentFrames は、チャンネル数ごとの、AAC LC の無音のフレーム。無音を FFmpeg の AAC のエンコーダで変換したもの。
const silentFrames: Partial<Record<number, Uint8Array>> = {
  1: Uint8Array.of(0x00, 0x00, 0x20, 0x07),
  2: Uint8Array.of(0x21, 0x10, 0x00, 0x00, 0x00, 0x1c),
  6: Uint8Array.of(
    0x00,
    0x00,
    0x20,
    0x01,
    0x08,
    0x80,
    0x00,
    0x00,
    0x00,
    0x23,
    0x10,
    0x00,
    0x00,
    0x00,
    0x0c,
    0x00,
    0x00,
    0x00,
    0xe0,
  ),
};

export type RemuxTrack = 'video' | 'audio';

// RemuxInit は、トラックの初期化セグメントと、MSE に渡す MIME タイプ。
export type RemuxInit = { mimeType: string; data: Uint8Array };

export type RemuxPicture = { width: number; height: number };

// RemuxerEvents は、できたものを渡す先。時刻は、origin を 0 とする秒。
export type RemuxerEvents = {
  // onOpen は、トラックの構成が決まったときに、最初に 1 度だけ呼ぶ。audio が null なら、音声のない番組。
  onOpen: (video: RemuxInit, audio: RemuxInit | null) => void;
  // onInit は、映像か音声の形式が変わったときに、続くメディアセグメントより先に呼ぶ。
  onInit: (track: RemuxTrack, init: RemuxInit) => void;
  onSegment: (track: RemuxTrack, data: Uint8Array) => void;
  // onOrigin は、時刻 0 に当たる PTS (33 ビット) が決まったときと、変わったときに呼ぶ。
  onOrigin: (ticks: number) => void;
  onPicture: (picture: RemuxPicture) => void;
  // onUnsupportedAudio は、選んだ音声を渡せないと分かったときに、音声を選ぶごとに 1 度だけ呼ぶ。
  onUnsupportedAudio: () => void;
};

// VideoPes と AudioPes は、TsDemuxer が渡す PES のうち、使うもの。
type VideoPes = {
  pts: number | null;
  dts: number | null;
  data: Uint8Array;
  discontinuous: boolean;
};
type AudioPes = { pts: number | null; data: Uint8Array };

// HeldSample は、長さが決まる (次のフレームが届く) のを待っている映像のフレーム。
type HeldSample = Omit<Mp4Sample, 'duration' | 'offset'> & {
  dts: number;
  pts: number;
  // fill は、空いた所を埋めるために、このフレームを出し始める時刻 (from) と、デコードの時刻の下限 (after)。埋めなければ null。
  fill: { from: number; after: number } | null;
};

type VideoState = {
  init: RemuxInit | null;
  // signature は、init を作ったパラメーターセットの内容。
  signature: string;
  // waiting は、IRAP を待っているか (読み始めと、欠けた後)。
  waiting: boolean;
  // dropLeading は、続く RASL を破棄するか。
  dropLeading: boolean;
  // suspect は、直前のフレームが欠けていて、続くフレームも丸ごと欠けているかもしれないか。
  suspect: boolean;
  held: HeldSample | null;
  samples: Mp4Sample[];
  // early は、トラックの構成が決まる前に作ったセグメント。決まったら渡す。
  early: Uint8Array[];
  // segmentStart は、samples の最初のデコードの時刻。
  segmentStart: number;
  segmentDuration: number;
  sequence: number;
  // start は、最初のフレームを映す時刻。lastDts は、最後のフレームのデコードの時刻、end は、映す時刻の終わり。
  // seenDts は、破棄したものも含めた、最後に届いたフレームのデコードの時刻。runStart は、途切れずに続いている映像の始まり。
  start: number | null;
  lastDts: number;
  seenDts: number;
  runStart: number;
  end: number;
  frameDuration: number;
};

type AudioState = {
  pid: number | null;
  adts: AdtsSplitter;
  config: AacConfig | null;
  init: RemuxInit | null;
  // next は、次のフレームの時刻 (サンプル数)。まだ始めていなければ null。
  next: number | null;
  samples: Mp4Sample[];
  segmentStart: number;
  sequence: number;
};

// defaultFrameDuration は、フレームの間隔が分かるまで使う値 (59.94p)。minFrameDuration は、下限 (120p)。
const defaultFrameDuration = 1_502;
const minFrameDuration = 750;

// asBLA は、CRA のスライスを、前の映像の続きでない BLA にする。CRA のまま渡すと、デコーダは続きとみなして
// フレームの順番 (POC) を数え続ける。時刻が戻った所では、前のフレームが出力を待ったまま残り、後の映像の順番が乱れる。
// RASL は破棄しているので、RASL の付かない BLA にする。スライスヘッダーの形は CRA と同じなので、種類だけを書き換える。
function asBLA(nal: Uint8Array): Uint8Array {
  const slice = nal.slice();
  slice[0] = (slice[0]! & 0x81) | (nalTypes.blaWRADL << 1);

  return slice;
}

export class HevcRemuxer {
  private readonly events: RemuxerEvents;
  private readonly timeline = new PtsTimeline();
  // origin は、時刻 0 に当たる伸ばした PTS。previousOrigin は、最後にずらす前のもの。
  private origin: number | null = null;
  private previousOrigin: number | null = null;
  private opened: { audio: boolean } | null = null;
  // unsupportedAudio は、選んだ音声で、渡せないフレームが続いた数。
  private unsupportedAudio = 0;
  private readonly video: VideoState = {
    init: null,
    signature: '',
    waiting: true,
    dropLeading: true,
    suspect: false,
    held: null,
    samples: [],
    early: [],
    segmentStart: 0,
    segmentDuration: 0,
    sequence: 0,
    start: null,
    lastDts: Number.NEGATIVE_INFINITY,
    seenDts: Number.NEGATIVE_INFINITY,
    runStart: 0,
    end: 0,
    frameDuration: defaultFrameDuration,
  };
  private readonly audio: AudioState = {
    pid: null,
    adts: new AdtsSplitter(),
    config: null,
    init: null,
    next: null,
    samples: [],
    segmentStart: 0,
    sequence: 0,
  };

  constructor(events: RemuxerEvents) {
    this.events = events;
  }

  // selectAudio は、詰め替える音声の ES を選ぶ。null なら、音声のない番組とみなす。切り替えは、これから届く分から効く。
  selectAudio(pid: number | null): void {
    if (this.audio.pid !== pid) {
      this.audio.pid = pid;
      this.unsupportedAudio = 0;
      this.audio.adts.reset();
    }
  }

  // videoTime は、最後に届いた映像のフレームのデコードの時刻 (秒)。まだなければ null。
  videoTime(): number | null {
    return this.video.start === null ? null : this.video.lastDts / ptsTicksPerSecond;
  }

  // timeOf は、33 ビットの PTS に当たる時刻 (秒)。origin が決まっていなければ null。
  timeOf(pts: number): number | null {
    const time = this.place(this.timeline.extend(pts), this.video.lastDts);

    return time === null ? null : time / ptsTicksPerSecond;
  }

  pushVideo(pes: VideoPes): void {
    const { video } = this;
    const nals = splitNals(pes.data);
    const type = nals.map(nalType).find(isVCL);
    if (pes.pts === null || pes.dts === null || type === undefined) {
      video.waiting = true;

      return;
    }
    const extended = { pts: this.timeline.extend(pes.pts), dts: this.timeline.extend(pes.dts) };
    const step = this.origin === null ? 0 : extended.dts - this.origin - video.seenDts;
    // 欠けたフレームの後で時刻が 1 フレームより飛んだら、参照されるフレームも欠けているとみなす。
    video.waiting ||=
      this.origin !== null &&
      (step <= 0 ||
        step > (video.suspect || pes.discontinuous ? video.frameDuration * 1.5 : remuxParams.jump));
    video.suspect = pes.discontinuous;
    // 欠けたフレームをデコーダに渡すと、エラーで再生が止まることがあるので、渡さない。
    // ほかのフレームから参照されないものなら、そのフレームだけを破棄する。
    if (pes.discontinuous) {
      video.waiting ||= !isSubLayerNonReference(type);
      if (step > 0) {
        video.seenDts += step;
      }

      return;
    }
    const irap = isIRAP(type);
    if (video.waiting && !irap) {
      return;
    }
    const resumed = video.waiting;
    if (irap) {
      // 前の映像とつながっていなければ、続く RASL はデコードできない。
      video.dropLeading = resumed || (type >= nalTypes.blaWLP && type <= nalTypes.blaNLP);
      if (!this.configure(nals)) {
        video.waiting = true;

        return;
      }
    }
    if (this.origin === null) {
      this.moveOrigin(extended.dts);
    } else if (extended.dts - this.origin <= video.lastDts) {
      // 時刻が戻ったら、前の映像の続きに置き直す。映す時刻もデコードの時刻も、前のフレームより後にする。
      this.moveOrigin(Math.min(extended.pts - video.end, extended.dts - video.lastDts - 1));
    }
    video.seenDts = extended.dts - this.origin!;
    if (!irap && video.dropLeading && isRASL(type)) {
      return;
    }
    const pts = extended.pts - this.origin!;
    const dts = extended.dts - this.origin!;
    // デコードの時刻は、映す時刻より後にならない。なっていたら、映す時刻の方を合わせる。
    this.addVideo(nals, { pts: Math.max(pts, dts), dts, irap, resumed });
    // 映像の並びがここで終わるなら、続く IRAP の RASL はデコードできない。
    video.waiting = nals.some((nal) => nalType(nal) === nalTypes.eos);
  }

  pushAudio(pid: number, pes: AudioPes): void {
    const { audio } = this;
    if (pid !== audio.pid) {
      return;
    }
    const pts = pes.pts === null ? null : this.timeline.extend(pes.pts);
    for (const frame of audio.adts.push(pes.data, pts)) {
      this.addAudio(frame);
    }
    this.openIfReady();
  }

  // flush は、まだ渡していない分をすべて渡す。読み終えたときに呼ぶ。
  flush(): void {
    this.finishHeld(null);
    if (this.opened === null && this.video.init !== null) {
      this.open();
    }
    this.flushVideo();
    this.flushAudio();
  }

  private moveOrigin(origin: number): void {
    this.previousOrigin = this.origin;
    this.origin = origin;
    this.events.onOrigin(((Math.round(origin) % ptsWrap) + ptsWrap) % ptsWrap);
  }

  // place は、伸ばした PTS を、origin からの時刻にする。origin をずらした前後では、映像と音声が違う時刻の並びで届くので、
  // near に近い方を選ぶ。
  private place(pts: number, near: number): number | null {
    if (this.origin === null) {
      return null;
    }
    const time = pts - this.origin;
    if (this.previousOrigin === null) {
      return time;
    }
    const previous = pts - this.previousOrigin;

    return Math.abs(previous - near) < Math.abs(time - near) ? previous : time;
  }

  // configure は、IRAP のフレームと一緒に届いたパラメーターセットから、映像の初期化セグメントを用意する。
  // 使えるものがなければ false を返す。
  private configure(nals: readonly Uint8Array[]): boolean {
    const { video } = this;
    const [vpsNals = [], spsNals = [], ppsNals = []] = [
      nalTypes.vps,
      nalTypes.sps,
      nalTypes.pps,
    ].map((type) => nals.filter((nal) => nalType(nal) === type));
    const [sps] = spsNals;
    if (vpsNals.length === 0 || sps === undefined || ppsNals.length === 0) {
      // 付いていなければ、前のものを使い続ける。
      return video.init !== null;
    }
    const signature = [...vpsNals, ...spsNals, ...ppsNals].map((nal) => nal.join(',')).join('/');
    if (signature === video.signature) {
      return true;
    }
    let parsed;
    try {
      parsed = parseSps(sps);
    } catch {
      return false;
    }
    // 前の形式のフレームは、新しい初期化セグメントより先に渡す。
    this.finishHeld(null);
    this.flushVideo();
    // 開く前に形式が変わったら、前の形式の分は渡せないので破棄する。
    video.early = [];
    video.signature = signature;
    video.init = {
      mimeType: `video/mp4; codecs="${hevcCodec(parsed)}"`,
      data: hevcInitSegment({ sps: parsed, vpsNals, spsNals, ppsNals }, ptsTicksPerSecond),
    };
    this.events.onPicture({ width: parsed.width, height: parsed.height });
    if (this.opened !== null) {
      this.events.onInit('video', video.init);
    }

    return true;
  }

  private addVideo(
    nals: readonly Uint8Array[],
    { pts, dts, irap, resumed }: { pts: number; dts: number; irap: boolean; resumed: boolean },
  ): void {
    const { video } = this;
    const spliced = resumed && video.start !== null;
    const gap = pts - video.end;
    // 欠けた後の IRAP は、映像が途切れた所から出し始める。
    const fill =
      video.start !== null &&
      resumed &&
      gap > video.frameDuration / 2 &&
      gap <= remuxParams.maxFill;
    // 続いていない所では、前のフレームの長さを、次のフレームまでに延ばさない。
    const continuous = !resumed;
    this.finishHeld(continuous ? dts : null);
    if (continuous) {
      // フレームの間隔は、飛んだフレームの分を数えないよう、短い方を取る。
      video.frameDuration = Math.max(
        Math.min(video.frameDuration * 1.01, dts - video.lastDts),
        minFrameDuration,
      );
    } else {
      this.flushVideo();
      video.runStart = dts;
    }
    const data: Uint8Array[] = [];
    let size = 0;
    for (const nal of nals) {
      const type = nalType(nal);
      // パラメーターセットは初期化セグメントに入れるので、サンプルには入れない (hvc1)。
      if (type >= nalTypes.vps && type <= nalTypes.filler) {
        continue;
      }
      const length = new Uint8Array(4);
      new DataView(length.buffer).setUint32(0, nal.length);
      data.push(length, spliced && type === nalTypes.cra ? asBLA(nal) : nal);
      size += length.length + nal.length;
    }
    video.held = {
      dts,
      pts,
      keyframe: irap,
      data,
      size,
      fill: fill ? { from: video.end, after: video.lastDts } : null,
    };
    video.start ??= pts;
    video.lastDts = dts;
    video.end = Math.max(video.end, pts + video.frameDuration);
    this.fillMissingAudio();
    this.openIfReady();
    if (video.segmentDuration >= remuxParams.segment) {
      this.flushVideo();
    }
  }

  // finishHeld は、待っていたフレームの長さを決める。next は、続くフレームのデコードの時刻で、なければ null。
  private finishHeld(next: number | null): void {
    const { video } = this;
    const { held } = video;
    if (held === null) {
      return;
    }
    video.held = null;
    const frame = Math.round(video.frameDuration);
    let { dts, pts } = held;
    let duration = next === null ? frame : next - dts;
    if (held.fill !== null) {
      // 空いた所の始まりから、このフレームを映すはずだった時刻の終わりまで出す。続くフレームのデコードの時刻は動かせないので、
      // このフレームのデコードの時刻を早める。直前のセグメントは渡し終えているので、時刻が空いてもよい。
      const end = next ?? dts + frame;
      const lead = Math.max(pts + frame - end, 0);
      pts = Math.round(held.fill.from);
      dts = Math.max(Math.min(pts - lead, dts), held.fill.after + 1);
      duration = end - dts;
    }
    if (video.samples.length === 0) {
      video.segmentStart = dts;
      video.segmentDuration = 0;
    }
    video.samples.push({
      duration,
      offset: pts - dts,
      keyframe: held.keyframe,
      data: held.data,
      size: held.size,
    });
    video.segmentDuration += duration;
  }

  private flushVideo(): void {
    const { video } = this;
    if (video.samples.length === 0) {
      return;
    }
    video.sequence += 1;
    const segment = mediaSegment(video.sequence, video.segmentStart, video.samples);
    video.samples = [];
    video.segmentDuration = 0;
    if (this.opened === null) {
      video.early.push(segment);

      return;
    }
    this.events.onSegment('video', segment);
    // 音声も、映像と同じ間隔で渡す。
    this.flushAudio();
  }

  private addAudio(frame: AdtsFrame): void {
    const { audio, video } = this;
    // channel_configuration が 0 の音声 (デュアルモノと 22.2ch) は、構成を書けないので渡さない。
    if (frame.channels === 0) {
      this.unsupportedAudio += 1;
      if (this.unsupportedAudio === remuxParams.unsupportedAudioFrames) {
        this.events.onUnsupportedAudio();
      }

      return;
    }
    // 1 度通知したら、同じ音声では通知し直さない。
    if (this.unsupportedAudio < remuxParams.unsupportedAudioFrames) {
      this.unsupportedAudio = 0;
    }
    if (video.start === null) {
      return;
    }
    const near = audio.next === null ? video.lastDts : this.audioEnd()!;
    const time = this.place(frame.pts, near);
    // 最初の映像より前の音声は、映像がないので渡さない。
    if (time === null || time < video.start) {
      return;
    }
    const samples = Math.round((frame.duration * frame.sampleRate) / ptsTicksPerSecond);
    if (samples !== samplesPerFrame) {
      return;
    }
    this.configureAudio(frame);
    const at = Math.round((time * frame.sampleRate) / ptsTicksPerSecond);
    if (audio.next !== null) {
      const gap = at - audio.next;
      if (gap < -samplesPerFrame / 2) {
        return;
      }
      if (gap > (remuxParams.maxFill * frame.sampleRate) / ptsTicksPerSecond) {
        this.flushAudio();
        audio.next = at;
      } else if (gap > samplesPerFrame / 2) {
        this.pushSilence(Math.round(gap / samplesPerFrame), at);
      }
    }
    const headerLength = (frame.data[1]! & 0x01) === 1 ? 7 : 9;
    this.pushAudioSample(frame.data.subarray(headerLength), audio.next ?? at);
  }

  private configureAudio(frame: AdtsFrame): void {
    const { audio } = this;
    const config: AacConfig = {
      objectType: (frame.data[2]! >> 6) + 1,
      sampleRate: frame.sampleRate,
      sampleRateIndex: (frame.data[2]! >> 2) & 0x0f,
      channels: frame.channels,
    };
    const previous = audio.config;
    if (
      previous !== null &&
      previous.objectType === config.objectType &&
      previous.sampleRateIndex === config.sampleRateIndex &&
      previous.channels === config.channels
    ) {
      return;
    }
    this.flushAudio();
    // 開く前に形式が変わったら、前の形式の分は渡せないので破棄する。
    if (this.opened === null) {
      audio.samples = [];
      audio.next = null;
    } else if (audio.next !== null && previous !== null) {
      audio.next = Math.round((audio.next * config.sampleRate) / previous.sampleRate);
    }
    audio.config = config;
    audio.init = {
      mimeType: `audio/mp4; codecs="mp4a.40.${config.objectType}"`,
      data: aacInitSegment(config),
    };
    if (this.opened !== null) {
      this.events.onInit('audio', audio.init);
    }
  }

  private pushAudioSample(data: Uint8Array, at: number): void {
    const { audio } = this;
    if (audio.samples.length === 0) {
      audio.segmentStart = at;
    }
    audio.samples.push({
      duration: samplesPerFrame,
      offset: 0,
      keyframe: true,
      data: [data],
      size: data.length,
    });
    audio.next = at + samplesPerFrame;
  }

  // pushSilence は、無音のフレームを count 個入れる。無音のフレームを作れない構成なら、続きを at から始める。
  private pushSilence(count: number, at: number): void {
    const { audio } = this;
    const silent = audio.config?.objectType === 2 ? silentFrames[audio.config.channels] : undefined;
    if (silent === undefined || audio.next === null) {
      this.flushAudio();
      audio.next = at;

      return;
    }
    for (let i = 0; i < count; i++) {
      this.pushAudioSample(silent, audio.next);
    }
  }

  private audioEnd(): number | null {
    const { next, config } = this.audio;

    return next === null || config === null ? null : (next * ptsTicksPerSecond) / config.sampleRate;
  }

  // fillMissingAudio は、音声が途絶えている間、無音で埋める。埋めないと、映像があっても再生が止まる。
  private fillMissingAudio(): void {
    const { audio, video } = this;
    const end = this.audioEnd();
    if (
      end === null ||
      audio.config === null ||
      video.lastDts - Math.max(end, video.runStart) <= remuxParams.audioMissing
    ) {
      return;
    }
    const { sampleRate } = audio.config;
    const samplesOf = (ticks: number) => Math.round((ticks * sampleRate) / ptsTicksPerSecond);
    // 映像も長く空いていたら、空いた所は埋めずに、映像が続きを始めた所から埋める。
    if (video.runStart - end > remuxParams.maxFill) {
      this.flushAudio();
      audio.next = samplesOf(video.runStart);
    }
    const target = samplesOf(video.lastDts - remuxParams.audioMargin);
    this.pushSilence(Math.floor((target - audio.next!) / samplesPerFrame), target);
  }

  private flushAudio(): void {
    const { audio } = this;
    if (this.opened === null || audio.samples.length === 0) {
      return;
    }
    if (!this.opened.audio) {
      // 音声なしで始めた後に音声が届いても、MSE にはトラックを足せない。読み直して、音声のある番組として始める。
      throw new Error('the audio started after the stream was opened without it');
    }
    audio.sequence += 1;
    this.events.onSegment('audio', mediaSegment(audio.sequence, audio.segmentStart, audio.samples));
    audio.samples = [];
  }

  // openIfReady は、映像と音声の形式がそろい、映像を startBuffer までバッファしたら、トラックの構成を渡す。
  private openIfReady(): void {
    const { audio, video } = this;
    if (
      this.opened !== null ||
      video.init === null ||
      video.start === null ||
      video.lastDts < remuxParams.startBuffer
    ) {
      return;
    }
    const waited = video.lastDts > remuxParams.audioWait;
    if (audio.pid === null || audio.init !== null || waited) {
      this.open();
    }
  }

  private open(): void {
    const { audio, video } = this;
    this.opened = { audio: audio.init !== null };
    this.events.onOpen(video.init!, audio.init);
    for (const segment of video.early) {
      this.events.onSegment('video', segment);
    }
    video.early = [];
  }
}
