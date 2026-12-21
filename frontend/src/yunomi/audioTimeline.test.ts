import { describe, expect, test } from 'vitest';

import { AudioTimeline } from './audioTimeline';

// 48kHz の 1024 サンプルは、PTS で 1920、秒で 0.021333…。
const chunk = 1920;
const chunkSeconds = 1024 / 48_000;

describe('AudioTimeline', () => {
  test('最初の音は「今 + 余裕」に、続く音は隙間なく予約し、鳴っている PTS を出す', () => {
    const timeline = new AudioTimeline({ lead: 0.1 });

    expect(timeline.ptsAt(1)).toBeNull();
    expect(timeline.schedule(9_000, chunk, 1)).toEqual({ when: 1.1, offset: 0 });
    const next = timeline.schedule(9_000 + chunk, chunk, 1.01);

    expect(next?.when).toBeCloseTo(1.1 + chunkSeconds);
    expect(timeline.ptsAt(1.1 + chunkSeconds)).toBeCloseTo(9_000 + chunk);
    expect(timeline.bufferedUntil).toBe(9_000 + 2 * chunk);
  });

  test('隙間があれば、時刻の対応を保って、隙間の分だけ空けて鳴らす', () => {
    const timeline = new AudioTimeline({ lead: 0.1 });
    timeline.schedule(0, chunk, 0);
    const after = timeline.schedule(9_000, chunk, 0.01);

    expect(after?.when).toBeCloseTo(0.1 + 0.1);
  });

  test('前より古い音は捨て、重なる音は頭を切り落とす', () => {
    const timeline = new AudioTimeline({ lead: 0.1 });
    timeline.schedule(0, chunk, 0);

    expect(timeline.schedule(0, chunk, 0.01)).toBeNull();
    const overlap = timeline.schedule(chunk - 900, chunk, 0.01);
    expect(overlap?.offset).toBeCloseTo(0.01);
    expect(overlap?.when).toBeCloseTo(0.1 + chunkSeconds);
  });

  test('番を過ぎた音は、今から鳴らし直し、鳴らし直した回数を数える', () => {
    const timeline = new AudioTimeline({ lead: 0.1 });
    timeline.schedule(0, chunk, 0);
    // 次の音が届く前に、予約した音を鳴らし終えた (途切れた)。
    const late = timeline.schedule(chunk, chunk, 1);

    expect(late).toEqual({ when: 1.1, offset: 0 });
    expect(timeline.restarts).toBe(1);
    expect(timeline.ptsAt(1.1)).toBe(chunk);
  });

  test('予約した音を鳴らし終えたら、鳴っている PTS は音の終わりで止まり、続く音が届けばそこから進む', () => {
    const timeline = new AudioTimeline({ lead: 0.1 });
    timeline.schedule(0, chunk, 0);
    timeline.schedule(chunk, chunk, 0.01);

    // 録画の終わりに着いて、次の音が届かないまま時間がたった。
    expect(timeline.ptsAt(30)).toBe(2 * chunk);
    // 続く音は今から鳴らし直すので、止まった位置から進む。鳴らし直すまでの間も止まった位置より前へ戻らない。
    timeline.schedule(2 * chunk, chunk, 30);
    expect(timeline.ptsAt(30.05)).toBe(2 * chunk);
    expect(timeline.ptsAt(30.1)).toBe(2 * chunk);
    expect(timeline.ptsAt(30.1 + chunkSeconds / 2)).toBeCloseTo(2 * chunk + chunk / 2);
  });

  test('鳴らし始める前と、鳴らし終えた後は、速さを 0 にし、続く音が鳴り始めたら戻す', () => {
    const timeline = new AudioTimeline({ lead: 0.1 });
    timeline.schedule(0, chunk, 0);

    expect(timeline.rateAt(0.05)).toBe(0);
    expect(timeline.finishedAt(0.05)).toBe(false);
    expect(timeline.rateAt(0.1 + chunkSeconds / 2)).toBe(1);
    expect(timeline.rateAt(30)).toBe(0);
    expect(timeline.finishedAt(30)).toBe(true);
    timeline.schedule(chunk, chunk, 30);
    expect(timeline.rateAt(30.05)).toBe(0);
    expect(timeline.finishedAt(30.05)).toBe(false);
    expect(timeline.rateAt(30.1 + chunkSeconds / 2)).toBe(1);
  });

  test('reset したら、次の音から鳴らし始め直す', () => {
    const timeline = new AudioTimeline({ lead: 0.1 });
    timeline.schedule(0, chunk, 0);
    timeline.reset();

    expect(timeline.ptsAt(0.2)).toBeNull();
    expect(timeline.schedule(90_000, chunk, 5)).toEqual({ when: 5.1, offset: 0 });
  });

  test('終わりを縮めると、縮めた位置から続けて予約する', () => {
    const timeline = new AudioTimeline({ lead: 0.1 });
    timeline.schedule(0, chunk, 0);
    timeline.schedule(chunk, chunk, 0);
    timeline.schedule(2 * chunk, chunk, 0);
    timeline.truncate(chunk);

    expect(timeline.bufferedUntil).toBe(chunk);
    // 縮めた位置をまたぐ音は、頭を切り落として、縮めた位置の時刻に鳴らす。
    const next = timeline.schedule(chunk / 2, chunk, 0.01);
    expect(next?.when).toBeCloseTo(0.1 + chunkSeconds);
    expect(next?.offset).toBeCloseTo(chunkSeconds / 2);
    // 縮めた位置より後へは、伸ばさない。
    timeline.truncate(10 * chunk);
    expect(timeline.bufferedUntil).toBe(chunk / 2 + chunk);
  });
  test('速さを変えた音は、その位置から新しい区間で、速さの分だけ短く鳴らす (#2884)', () => {
    const timeline = new AudioTimeline({ lead: 0.1 });
    timeline.schedule(0, chunk, 0);
    // 2 倍の音は、PTS で chunk の長さを、半分の時間で鳴らす。
    const fast = timeline.schedule(chunk, chunk, 0.01, 2);

    expect(fast).toEqual({ when: 0.1 + chunkSeconds, offset: 0 });
    expect(timeline.rateAt(0.1 + chunkSeconds + 0.001)).toBe(2);
    expect(timeline.ptsAt(0.1 + chunkSeconds + chunkSeconds / 2)).toBeCloseTo(2 * chunk);
    const next = timeline.schedule(2 * chunk, chunk, 0.02, 2);
    expect(next?.when).toBeCloseTo(0.1 + chunkSeconds + chunkSeconds / 2);
    // 速さを変える前の区間も、そのまま答える。
    expect(timeline.ptsAt(0.1 + chunkSeconds / 2)).toBeCloseTo(chunk / 2);
    expect(timeline.rateAt(0.1)).toBe(1);
  });

  test('速さを変えるために縮めたら、縮めた位置から新しい速さで続ける', () => {
    const timeline = new AudioTimeline({ lead: 0.1 });
    timeline.schedule(0, chunk, 0);
    timeline.schedule(chunk, chunk, 0);
    timeline.truncate(chunk);
    const slow = timeline.schedule(chunk, chunk, 0.01, 0.5);

    expect(slow?.when).toBeCloseTo(0.1 + chunkSeconds);
    expect(timeline.timeAt(2 * chunk)).toBeCloseTo(0.1 + chunkSeconds + 2 * chunkSeconds);
    expect(timeline.bufferedUntil).toBe(2 * chunk);
  });

  test('重なる音を切り落とす量は、鳴らす音の秒数で返す', () => {
    const timeline = new AudioTimeline({ lead: 0.1 });
    timeline.schedule(0, chunk, 0, 2);
    const overlap = timeline.schedule(chunk - 900, chunk, 0.01, 2);

    expect(overlap?.offset).toBeCloseTo(0.01 / 2);
  });
});
