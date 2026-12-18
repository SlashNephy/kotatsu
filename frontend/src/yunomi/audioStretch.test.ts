import { describe, expect, test } from 'vitest';

import { AudioStretch, type StretchedAudio } from './audioStretch';

const sampleRate = 48_000;
// AAC の 1 フレームの長さ。
const frame = 1024;
// ticksPerSample は、1 サンプルの PTS。
const ticksPerSample = 90_000 / sampleRate;

// sine は、frequency Hz の正弦波を、index のサンプルから length だけ作る。
function sine(frequency: number, index: number, length: number): Float32Array {
  return Float32Array.from(
    { length },
    (_, i) => 0.5 * Math.sin((2 * Math.PI * frequency * (index + i)) / sampleRate),
  );
}

// feed は、seconds 秒の正弦波を、AAC のフレームの長さずつ渡し、返った音を集める。
function feed(
  stretch: AudioStretch,
  frequency: number,
  seconds: number,
  start = 0,
): StretchedAudio[] {
  const out: StretchedAudio[] = [];
  for (let index = 0; index < seconds * sampleRate; index += frame) {
    const wave = sine(frequency, index, frame);
    const got = stretch.push(start + index * ticksPerSample, sampleRate, wave, wave.slice());
    if (got !== null) {
      out.push(got);
    }
  }

  return out;
}

// frequencyOf は、音の中ほどの、上向きに 0 をまたいだ回数から、周波数を出す。
function frequencyOf(samples: Float32Array): number {
  const from = Math.floor(samples.length / 4);
  const to = Math.floor((samples.length * 3) / 4);
  let crossings = 0;
  for (let i = from + 1; i < to; i++) {
    if (samples[i - 1]! < 0 && samples[i]! >= 0) {
      crossings += 1;
    }
  }

  return (crossings * sampleRate) / (to - from);
}

function joined(chunks: StretchedAudio[]): Float32Array {
  const out = new Float32Array(chunks.reduce((sum, chunk) => sum + chunk.left.length, 0));
  let at = 0;
  for (const chunk of chunks) {
    out.set(chunk.left, at);
    at += chunk.left.length;
  }

  return out;
}

describe('AudioStretch', () => {
  test('等速なら、受け取った音をそのまま返す', () => {
    const stretch = new AudioStretch(1);
    const wave = sine(1_000, 0, frame);

    expect(stretch.push(9_000, sampleRate, wave, wave)).toEqual({
      pts: 9_000,
      left: wave,
      right: wave,
    });
  });

  test.each([
    { rate: 2, name: '2 倍' },
    { rate: 1.5, name: '1.5 倍' },
    { rate: 0.75, name: '0.75 倍' },
    { rate: 1.1, name: '低遅延モードの 1.1 倍' },
  ])('$name では、音程を保ったまま、長さを速さで割った長さにする (#2884)', ({ rate }) => {
    const stretch = new AudioStretch(rate);
    const out = joined(feed(stretch, 1_000, 2));

    // 伸び縮みの処理が抱える分 (数十ミリ秒) だけ短くなる。
    expect(out.length).toBeLessThanOrEqual((2 * sampleRate) / rate);
    expect(out.length).toBeGreaterThan((2 * sampleRate) / rate - 0.1 * sampleRate);
    expect(frequencyOf(out)).toBeCloseTo(1_000, -1);
  });

  test('返した音の PTS は、元の音の位置を速さの分だけ進める', () => {
    const stretch = new AudioStretch(2);
    const out = feed(stretch, 1_000, 2, 90_000);

    for (let i = 1; i < out.length; i++) {
      const previous = out[i - 1]!;
      const expected = previous.pts + previous.left.length * 2 * ticksPerSample;
      expect(out[i]!.pts).toBeCloseTo(expected, 0);
    }
    expect(out[0]!.pts).toBe(90_000);
  });

  test('途切れたら、届いた音の PTS から作り直す', () => {
    const stretch = new AudioStretch(2);
    feed(stretch, 1_000, 0.5);
    const after = feed(stretch, 1_000, 0.5, 900_000);

    expect(after[0]!.pts).toBe(900_000);
  });
});
