import { describe, expect, test } from 'vitest';

import {
  continues,
  createDrawPacer,
  framePeriod,
  mediaTimeAt,
  pickFrames,
} from './interpolationTiming';

describe('pickFrames', () => {
  const frames = [{ mediaTime: 1 }, { mediaTime: 1.04 }, { mediaTime: 1.08 }];

  test.each([
    { name: 'フレームがなければ選ばない', frames: [], shown: 1, want: null },
    {
      name: '最初のフレームより前なら最初のフレーム',
      frames,
      shown: 0.5,
      want: { from: 0, to: 0, t: 0 },
    },
    {
      name: 'フレームの時刻ちょうどなら、そのフレームから始める',
      frames,
      shown: 1.04,
      want: { from: 1, to: 2, t: 0 },
    },
    {
      name: '2 フレームの間なら、その間の位置',
      frames,
      shown: 1.01,
      want: { from: 0, to: 1, t: 0.25 },
    },
    {
      name: '最後のフレームより後なら最後のフレーム',
      frames,
      shown: 2,
      want: { from: 2, to: 2, t: 0 },
    },
    {
      name: '1 フレームしかなければ、そのフレーム',
      frames: [{ mediaTime: 1 }],
      shown: 1.5,
      want: { from: 0, to: 0, t: 0 },
    },
  ])('$name', ({ frames, shown, want }) => {
    const got = pickFrames(frames, shown);
    if (want === null) {
      expect(got).toBeNull();
    } else {
      expect(got?.from).toBe(want.from);
      expect(got?.to).toBe(want.to);
      expect(got?.t).toBeCloseTo(want.t);
    }
  });
});

describe('framePeriod', () => {
  test.each([
    { name: '2 フレームなければ求めない', times: [1], want: null },
    { name: '等しい間隔なら、その間隔', times: [0, 1 / 30, 2 / 30, 3 / 30], want: 1 / 30 },
    // 取りこぼして間隔が倍になったところに引きずられない。
    {
      name: '取りこぼしがあっても、多い方の間隔',
      times: [0, 0.04, 0.08, 0.16, 0.2, 0.24],
      want: 0.04,
    },
    { name: '時刻が戻ったところは数えない', times: [0, 0.04, 0.02, 0.06, 0.1], want: 0.04 },
  ])('$name', ({ times, want }) => {
    const got = framePeriod(times);
    if (want === null) {
      expect(got).toBeNull();
    } else {
      expect(got).toBeCloseTo(want);
    }
  });
});

describe('mediaTimeAt', () => {
  test.each([
    { name: '等速なら、経った時間だけ進める', rate: 1, displayTime: 1_100, want: 10.1 },
    { name: '倍速なら、倍だけ進める', rate: 2, displayTime: 1_100, want: 10.2 },
    { name: '止まっていれば進めない', rate: 0, displayTime: 1_100, want: 10 },
  ])('$name', ({ rate, displayTime, want }) => {
    expect(mediaTimeAt({ mediaTime: 10, displayTime: 1_000, rate }, displayTime)).toBeCloseTo(want);
  });
});

describe('continues', () => {
  test.each([
    { name: '次のフレームなら続き', previous: 1, next: 1.04, want: true },
    { name: '時刻が戻れば続きでない', previous: 1, next: 0.9, want: false },
    { name: '同じ時刻なら続きでない', previous: 1, next: 1, want: false },
    { name: '大きく飛べば続きでない', previous: 1, next: 2, want: false },
  ])('$name', ({ previous, next, want }) => {
    expect(continues(previous, next)).toBe(want);
  });
});

describe('createDrawPacer', () => {
  // count は、refreshHz の画面で 1 秒間書き換えたときに、描いた回数を数える。
  const count = (refreshHz: number, maxRate: number | null) => {
    const pacer = createDrawPacer();
    const refreshMs = 1_000 / refreshHz;
    let drawn = 0;
    for (let i = 0; i < refreshHz; i++) {
      if (pacer.shouldDraw(i * refreshMs, maxRate, refreshMs)) {
        drawn++;
      }
    }

    return drawn;
  };

  test.each([
    { name: '上限がなければ、書き換えごとに描く', refreshHz: 144, maxRate: null, want: 144 },
    { name: '144 Hz で 120 なら、120 回描く', refreshHz: 144, maxRate: 120, want: 120 },
    { name: '144 Hz で 60 なら、60 回描く', refreshHz: 144, maxRate: 60, want: 60 },
    { name: '120 Hz で 60 なら、1 回おきに描く', refreshHz: 120, maxRate: 60, want: 60 },
    { name: '上限が画面より速ければ、書き換えごとに描く', refreshHz: 60, maxRate: 120, want: 60 },
  ])('$name', ({ refreshHz, maxRate, want }) => {
    // 境目の丸めで、1 回ずれることは許す。
    expect(Math.abs(count(refreshHz, maxRate) - want)).toBeLessThanOrEqual(1);
  });

  // 別のウィンドウ (Document Picture-in-Picture) へ移ると、requestAnimationFrame の時刻は、後から開いたそのウィンドウの
  // timeOrigin から数え直すので、小さくなる (#2334)。
  test('時刻が戻ったら、今から数え直して描く', () => {
    const pacer = createDrawPacer();
    const refreshMs = 1_000 / 60;
    expect(pacer.shouldDraw(60_000, 60, refreshMs)).toBe(true);

    expect(pacer.shouldDraw(16, 60, refreshMs)).toBe(true);
  });
});
