import { describe, expect, test } from 'vitest';

import { HevcRemuxer, type RemuxInit, type RemuxTrack } from './hevcRemuxer';

const second = 90_000;
// frame は、フレームの間隔 (59.94p、90 kHz の単位)。
const frame = 1_502;
const audioPid = 0x110;

function hex(text: string): number[] {
  return (text.match(/../g) ?? []).map((byte) => Number.parseInt(byte, 16));
}

// parameterSets は、FFmpeg の合成の映像を libx265 で変換したものの VPS、SPS、PPS。
const uhdSets = [
  '40010c01ffff222000000300900000030000030099959809',
  '420101222000000300900000030000030099a001e020021c4d96566924caf016a0202020800001f48000753004',
  '4401c172b46240',
];
const smallSets = [
  '40010c01ffff01600000030090000003000003005a959809',
  '42010101600000030090000003000003005aa005020169dd65959a49395e02d01000003e90000ea60080',
  '4401c172b46240',
];

const nalType = {
  trailN: 0,
  trailR: 1,
  raslN: 8,
  raslR: 9,
  blaWRADL: 17,
  idr: 19,
  cra: 21,
  eos: 36,
};

type Picture = {
  type: number;
  // at は、映す時刻 (フレームの数)。dts は、デコードの時刻 (フレームの数)。
  at: number;
  dts: number;
  sets?: string[];
  lost?: boolean;
  eos?: boolean;
};

// payload は、フレームを見分けられるよう、内容に種類と映す時刻を入れたスライス。
function payload({ type, at }: Picture): number[] {
  return [type << 1, 0x01, 0x80, 0x40 + (Math.abs(at) % 0x80)];
}

function accessUnit(picture: Picture): Uint8Array {
  const sets = picture.sets ?? (picture.type >= 16 ? uhdSets : []);
  const nals = [[0x46, 0x01, 0x50], ...sets.map(hex), payload(picture)];
  if (picture.eos === true) {
    nals.push([nalType.eos << 1, 0x01]);
  }

  return Uint8Array.from(nals.flatMap((nal) => [0, 0, 0, 1, ...nal]));
}

// adts は、2ch の AAC LC、48 kHz の ADTS のフレーム。
function adts(fill: number, channels = 2): number[] {
  const length = 7 + 4;

  const layout = [0x4c | (channels >> 2), (channels & 3) << 6];

  return [0xff, 0xf1, ...layout, length >> 3, ((length & 7) << 5) | 0x1f, 0xfc, 1, 2, 3, fill];
}

type Sample = { time: number; duration: number; pts: number; keyframe: boolean; data: number[] };

// samplesOf は、メディアセグメントから、サンプルを読む。
function samplesOf(data: Uint8Array): Sample[] {
  const view = new DataView(data.buffer, data.byteOffset, data.byteLength);
  const find = (type: string, from: number, to: number): number => {
    for (let at = from; at < to; at += view.getUint32(at)) {
      if (String.fromCharCode(...data.subarray(at + 4, at + 8)) === type) {
        return at;
      }
    }
    throw new Error(`no ${type}`);
  };
  const traf = find('traf', 8 + 16, view.getUint32(0));
  const end = traf + view.getUint32(traf);
  const tfdt = find('tfdt', traf + 8, end);
  const trun = find('trun', traf + 8, end);
  let time = view.getUint32(tfdt + 12) * 2 ** 32 + view.getUint32(tfdt + 16);
  let offset = view.getUint32(trun + 16);

  return Array.from({ length: view.getUint32(trun + 12) }, (_, index) => {
    const at = trun + 20 + index * 16;
    const duration = view.getUint32(at);
    const size = view.getUint32(at + 4);
    const sample = {
      time,
      duration,
      pts: time + view.getUint32(at + 12),
      keyframe: (view.getUint32(at + 8) & 0x1_0000) === 0,
      data: [...data.subarray(offset, offset + size)],
    };
    time += duration;
    offset += size;

    return sample;
  });
}

function setup({ audio = false, base = 1_000 * second } = {}) {
  const log: string[] = [];
  const samples: Record<RemuxTrack, Sample[]> = { video: [], audio: [] };
  const origins: number[] = [];
  const inits: { track: RemuxTrack; init: RemuxInit }[] = [];
  const remuxer = new HevcRemuxer({
    onOpen: (video, sound) => {
      log.push(`open:${sound === null ? 'video' : 'both'}`);
      inits.push({ track: 'video', init: video });
      if (sound !== null) {
        inits.push({ track: 'audio', init: sound });
      }
    },
    onInit: (track, init) => {
      log.push(`init:${track}`);
      inits.push({ track, init });
    },
    onSegment: (track, data) => {
      log.push(`segment:${track}`);
      samples[track].push(...samplesOf(data));
    },
    onOrigin: (ticks) => origins.push(ticks),
    onPicture: () => {},
    onUnsupportedAudio: () => log.push('unsupportedAudio'),
  });
  remuxer.selectAudio(audio ? audioPid : null);
  const pts = (at: number) => (base + Math.round(at * frame)) % 2 ** 33;

  return {
    remuxer,
    log,
    samples,
    origins,
    inits,
    push: (...pictures: Picture[]) => {
      for (const picture of pictures) {
        remuxer.pushVideo({
          pts: pts(picture.at),
          dts: pts(picture.dts),
          data: accessUnit(picture),
          discontinuous: picture.lost ?? false,
        });
      }
    },
    // sound は、seconds 秒 (base から) に始まる音声を count フレーム渡す。
    sound: (seconds: number, count: number, channels = 2) => {
      for (let i = 0; i < count; i++) {
        remuxer.pushAudio(audioPid, {
          pts: (base + Math.round((seconds + (i * 1024) / 48_000) * second)) % 2 ** 33,
          data: Uint8Array.from(adts(i & 0xff, channels)),
        });
      }
    },
  };
}

// run は、from から count 枚の、並べ替えのない P フレーム。
function run(from: number, count: number, type = nalType.trailR): Picture[] {
  return Array.from({ length: count }, (_, i) => ({ type, at: from + i, dts: from + i }));
}

// shown は、映像のサンプルを、映す時刻 (フレームの数) に直す。
function shown(samples: Sample[]): number[] {
  return samples.map(({ pts }) => Math.round((pts / frame) * 100) / 100);
}

describe('HevcRemuxer の映像', () => {
  test('最初の IRAP から始め、その時刻を 0 にする', () => {
    const { push, remuxer, samples, origins, inits } = setup();
    push(...run(-2, 2), { type: nalType.idr, at: 0, dts: 0 }, ...run(1, 3));
    remuxer.flush();
    expect(shown(samples.video)).toEqual([0, 1, 2, 3]);
    expect(samples.video.map(({ keyframe }) => keyframe)).toEqual([true, false, false, false]);
    expect(origins).toEqual([1_000 * second]);
    expect(inits.map(({ init }) => init.mimeType)).toEqual([
      'video/mp4; codecs="hvc1.2.4.H153.90"',
    ]);
  });

  test('パラメーターセットと AUD は、サンプルに入れない', () => {
    const { push, remuxer, samples } = setup();
    const picture = { type: nalType.idr, at: 0, dts: 0 };
    push(picture);
    remuxer.flush();
    expect(samples.video[0]!.data).toEqual([0, 0, 0, 4, ...payload(picture)]);
  });

  test('CRA から始めたら RASL を破棄し、次の CRA の RASL は残す', () => {
    const { push, remuxer, samples } = setup();
    push(
      { type: nalType.cra, at: 2, dts: 0 },
      { type: nalType.raslN, at: 1, dts: 1 },
      { type: nalType.trailR, at: 3, dts: 2 },
      { type: nalType.cra, at: 5, dts: 3 },
      { type: nalType.raslR, at: 4, dts: 4 },
      { type: nalType.trailR, at: 6, dts: 5 },
    );
    remuxer.flush();
    expect(shown(samples.video)).toEqual([2, 3, 5, 4, 6]);
    // 破棄したフレームの分は、直前のフレームの長さに足し、デコードの時刻をずらさない。
    expect(samples.video.map(({ time }) => time / frame)).toEqual([0, 2, 3, 4, 5]);
  });

  test('参照されないフレームが欠けたら、そのフレームだけを破棄する', () => {
    const { push, remuxer, samples } = setup();
    push(
      { type: nalType.idr, at: 0, dts: 0 },
      { type: nalType.trailN, at: 1, dts: 1, lost: true },
      ...run(2, 2),
    );
    remuxer.flush();
    expect(shown(samples.video)).toEqual([0, 2, 3]);
  });

  test('参照されるフレームが欠けたら、次の IRAP まで破棄し、空いた所から IRAP を映す', () => {
    const { push, remuxer, samples } = setup();
    push(
      { type: nalType.idr, at: 0, dts: 0 },
      ...run(1, 2),
      { type: nalType.trailR, at: 3, dts: 3, lost: true },
      ...run(4, 6),
      { type: nalType.cra, at: 11, dts: 10 },
      { type: nalType.raslN, at: 10, dts: 11 },
      ...run(12, 2),
    );
    remuxer.flush();
    expect(shown(samples.video)).toEqual([0, 1, 2, 3, 12, 13]);
  });

  test('参照されないフレームが欠けた後で、続くフレームも丸ごと欠けていたら、次の IRAP まで破棄する', () => {
    const { push, remuxer, samples } = setup();
    push(
      { type: nalType.idr, at: 0, dts: 0 },
      { type: nalType.trailN, at: 1, dts: 1, lost: true },
      ...run(4, 2),
      { type: nalType.idr, at: 6, dts: 6 },
    );
    remuxer.flush();
    expect(samples.video.map(({ keyframe }) => keyframe)).toEqual([true, true]);
  });

  test('長く空いたら、埋めずに空けたままにする', () => {
    const { push, remuxer, samples } = setup();
    push(
      { type: nalType.idr, at: 0, dts: 0 },
      ...run(1, 2),
      { type: nalType.idr, at: 600, dts: 600 },
      ...run(601, 2),
    );
    remuxer.flush();
    expect(shown(samples.video)).toEqual([0, 1, 2, 600, 601, 602]);
    expect(samples.video[2]!.duration).toBeLessThan(2 * frame);
  });

  test('時刻が戻ったら、前の映像の続きに置き直し、起点を通知する', () => {
    const { push, remuxer, samples, origins } = setup();
    push(
      { type: nalType.idr, at: 0, dts: 0 },
      ...run(1, 2),
      { type: nalType.idr, at: -1000, dts: -1000 },
      ...run(-999, 2),
    );
    remuxer.flush();
    expect(shown(samples.video)).toEqual([0, 1, 2, 3, 4, 5]);
    expect(origins).toHaveLength(2);
    // 起点からの差が、映す時刻になる。
    expect((1_000 * second - 1000 * frame - origins[1]!) / frame).toBeCloseTo(3);
  });

  test('並べ替えのある映像の時刻が戻っても、起点を 1 度だけずらし、デコードの時刻を進め続ける', () => {
    const { push, remuxer, samples, origins } = setup();
    // 映す時刻がデコードの時刻より 5 フレーム遅れる映像。
    const delayed = (from: number, count: number): Picture[] => [
      { type: nalType.cra, at: from + 5, dts: from },
      ...run(from + 1, count - 1).map((picture) => ({ ...picture, at: picture.dts + 5 })),
    ];
    push(...delayed(0, 10), ...delayed(-1000, 10));
    remuxer.flush();
    expect(origins).toHaveLength(2);
    expect(samples.video).toHaveLength(20);
    const times = samples.video.map(({ time }) => time);
    expect(times.every((time, i) => i === 0 || time > times[i - 1]!)).toBe(true);
  });

  test('途切れた後の CRA は、前の続きでないことが分かるよう BLA にし、始まりと続きの CRA はそのまま渡す', () => {
    const { push, remuxer, samples } = setup();
    const cra = (at: number): Picture => ({ type: nalType.cra, at, dts: at });
    push(cra(0), ...run(1, 9), cra(10), ...run(11, 9));
    push(cra(-1000), ...run(-999, 9), cra(-990));
    remuxer.flush();
    const types = samples.video.filter(({ keyframe }) => keyframe).map(({ data }) => data[4]! >> 1);
    expect(types).toEqual([nalType.cra, nalType.cra, nalType.blaWRADL, nalType.cra]);
  });

  test('33 ビットの PTS が一周しても、続きとして扱う', () => {
    const { push, remuxer, samples } = setup({ base: 2 ** 33 - 2 * frame });
    push({ type: nalType.idr, at: 0, dts: 0 }, ...run(1, 4));
    remuxer.flush();
    expect(shown(samples.video)).toEqual([0, 1, 2, 3, 4]);
  });

  test('映像の並びの終わりの後の CRA では、RASL を破棄する', () => {
    const { push, remuxer, samples } = setup();
    push(
      { type: nalType.idr, at: 0, dts: 0 },
      { type: nalType.trailR, at: 1, dts: 1, eos: true },
      { type: nalType.cra, at: 3, dts: 2 },
      { type: nalType.raslN, at: 2, dts: 3 },
      { type: nalType.trailR, at: 4, dts: 4 },
    );
    remuxer.flush();
    expect(samples.video).toHaveLength(4);
  });

  test('形式が変わったら、前の形式のフレームをすべて渡してから、新しい初期化セグメントを渡す', () => {
    const { push, remuxer, log, inits } = setup();
    push(
      { type: nalType.idr, at: 0, dts: 0 },
      ...run(1, 149),
      { type: nalType.idr, at: 150, dts: 150, sets: smallSets },
      ...run(151, 2),
    );
    remuxer.flush();
    expect(log.filter((entry) => entry !== 'segment:video')).toEqual(['open:video', 'init:video']);
    expect(log.at(-1)).toBe('segment:video');
    expect(inits[1]!.init.mimeType).toBe('video/mp4; codecs="hvc1.1.6.L90.90"');
  });

  test('パラメーターセットのない IRAP からは始めない', () => {
    const { push, remuxer, log } = setup();
    push({ type: nalType.idr, at: 0, dts: 0, sets: [] }, ...run(1, 2));
    remuxer.flush();
    expect(log).toEqual([]);
  });

  test('何も届かずに読み終えても、何も渡さない', () => {
    const { remuxer, log } = setup();
    remuxer.flush();
    expect(log).toEqual([]);
  });
});

describe('HevcRemuxer の音声', () => {
  // audioHoles は、音声のサンプルの間の空いた所の数。
  const audioHoles = (samples: Sample[]) =>
    samples.filter((sample, i) => i > 0 && sample.time !== samples[i - 1]!.time + 1024).length;

  test('音声が届いてから、映像と音声をまとめて開く', () => {
    const { push, sound, remuxer, log, samples } = setup({ audio: true });
    push({ type: nalType.idr, at: 0, dts: 0 }, ...run(1, 30));
    expect(log).toEqual([]);
    sound(0, 4);
    remuxer.flush();
    expect(log[0]).toBe('open:both');
    expect(samples.video).toHaveLength(31);
    // ADTS のヘッダーは外す。
    expect(samples.audio.map(({ data }) => data)).toEqual([
      [1, 2, 3, 0],
      [1, 2, 3, 1],
      [1, 2, 3, 2],
      [1, 2, 3, 3],
    ]);
  });

  test('最初の映像より前の音声は渡さない', () => {
    const { push, sound, remuxer, samples } = setup({ audio: true });
    push({ type: nalType.idr, at: 0, dts: 0 });
    sound(-0.1, 10);
    remuxer.flush();
    expect(samples.audio[0]!.time).toBeGreaterThanOrEqual(0);
    expect(samples.audio[0]!.time).toBeLessThan(1024);
  });

  test('音声が届いていても、映像をバッファし終えるまでは開かない', () => {
    const { push, sound, log } = setup({ audio: true });
    push({ type: nalType.idr, at: 0, dts: 0 }, ...run(1, 60));
    sound(0, 40);
    expect(log).toEqual([]);
    push(...run(61, 80));
    expect(log[0]).toBe('open:both');
  });

  test('音声が待つ長さを超えても届かなければ、音声なしで開く', () => {
    const { push, log } = setup({ audio: true });
    push({ type: nalType.idr, at: 0, dts: 0 }, ...run(1, 125));
    expect(log[0]).toBe('open:video');
  });

  test('チャンネルの構成が書かれていない音声が続いたら、1 度だけ通知する', () => {
    const { push, sound, log } = setup({ audio: true });
    push({ type: nalType.idr, at: 0, dts: 0 }, ...run(1, 3));
    sound(0, 40, 0);
    expect(log).toEqual(['unsupportedAudio']);
  });

  test('チャンネルの構成が書かれていないフレームが紛れただけなら、通知しない', () => {
    const { push, sound, log } = setup({ audio: true });
    push({ type: nalType.idr, at: 0, dts: 0 }, ...run(1, 3));
    for (let i = 0; i < 20; i++) {
      sound(i * 0.1, 2, 0);
      sound(i * 0.1 + 0.05, 2);
    }
    expect(log).not.toContain('unsupportedAudio');
  });

  test('音声なしで開いた後に音声が届いたら、読み直せるよう投げる', () => {
    const { push, sound, remuxer } = setup({ audio: true });
    push({ type: nalType.idr, at: 0, dts: 0 }, ...run(1, 125));
    sound(2, 2);
    expect(() => remuxer.flush()).toThrow('without it');
  });

  test('欠けた音声は、無音で埋める', () => {
    const { push, sound, remuxer, samples } = setup({ audio: true });
    push({ type: nalType.idr, at: 0, dts: 0 }, ...run(1, 60));
    sound(0, 10);
    sound((20 * 1024) / 48_000, 5);
    remuxer.flush();
    expect(samples.audio).toHaveLength(25);
    expect(audioHoles(samples.audio)).toBe(0);
  });

  test('音声が途絶えたら、映像に遅れないよう無音で埋める', () => {
    const { push, sound, remuxer, samples } = setup({ audio: true });
    push({ type: nalType.idr, at: 0, dts: 0 });
    sound(0, 5);
    push(...run(1, 600));
    remuxer.flush();
    const last = samples.audio.at(-1)!;
    expect(last.time / 48_000).toBeGreaterThan(600 / 59.94 - 3.5);
    expect(audioHoles(samples.audio)).toBe(0);
  });
});

describe('HevcRemuxer.timeOf', () => {
  test('映像が始まるまでは null を返し、始まったら起点からの秒を返す', () => {
    const { push, remuxer } = setup();
    expect(remuxer.timeOf(1_000 * second)).toBeNull();
    push({ type: nalType.idr, at: 0, dts: 0 });
    expect(remuxer.timeOf(1_001 * second)).toBeCloseTo(1);
  });

  test('起点をずらした直後に届いた前の並びの時刻は、前の起点で数える', () => {
    const { push, remuxer } = setup();
    push({ type: nalType.idr, at: 0, dts: 0 }, ...run(1, 59), {
      type: nalType.idr,
      at: -30_000,
      dts: -30_000,
    });
    expect(remuxer.timeOf(1_001 * second)).toBeCloseTo(1);
    expect(remuxer.timeOf(1_000 * second - 30_000 * frame + second)).toBeCloseTo(2, 1);
  });
});
