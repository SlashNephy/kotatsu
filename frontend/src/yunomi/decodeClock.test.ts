import { describe, expect, test } from 'vitest';

import { DecodeClock } from './decodeClock';

describe('DecodeClock', () => {
  test('組が届くまでは時刻を出さず、届いたら performance の時刻から PTS を出す', () => {
    const clock = new DecodeClock();

    expect(clock.at(100)).toBeNull();
    clock.observe(90_000, 1_000);
    expect(clock.at(1_500)).toBe(90_000 + 500 * 90);
  });

  test('少しの揺れは均し、大きくずれたら合わせ直す', () => {
    const clock = new DecodeClock({ resync: 1_800, blend: 0.1 });
    clock.observe(90_000, 1_000);
    // 10ms (900) 進んだ組が届いた。1 割だけ寄せる。
    clock.observe(90_000 + 900, 1_000);
    expect(clock.at(1_000)).toBeCloseTo(90_090);
    expect(clock.resyncs).toBe(0);

    // 1 秒飛んだ。合わせ直す。
    clock.observe(180_000, 1_000);
    expect(clock.at(1_000)).toBe(180_000);
    expect(clock.resyncs).toBe(1);
  });

  test('速さの分だけ、PTS を performance の時刻より速く進める (#2884)', () => {
    const clock = new DecodeClock();
    clock.observe(90_000, 1_000, 2);

    expect(clock.at(1_500)).toBe(90_000 + 500 * 90 * 2);
    expect(clock.rate).toBe(2);
  });

  test('速さが変わったら、揺れの範囲でも、届いた組に合わせ直す', () => {
    const clock = new DecodeClock({ resync: 1_800, blend: 0.1 });
    clock.observe(90_000, 1_000);
    clock.observe(90_000 + 900, 1_000, 1.5);

    expect(clock.at(1_000)).toBe(90_900);
    expect(clock.at(2_000)).toBe(90_900 + 1_000 * 90 * 1.5);
  });

  test.each([
    { name: '鳴っている間の組が届かないまま鳴らし終えた', observed: null },
    { name: '音の終わりで止まっていた', observed: 0 },
    { name: '再生していた', observed: 1 },
  ])('$nameときも、音の終わりより先へ進め続ける', ({ observed }) => {
    const clock = new DecodeClock();
    if (observed !== null) {
      clock.observe(90_000, 1_000, observed);
    }
    // 音の終わりで止まった同じ PTS が、画面の切り替わりごとに届く。
    for (let perf = 1_000; perf <= 1_500; perf += 100) {
      clock.continuePast(90_000, perf, 1);
    }

    expect(clock.at(1_500)).toBe(90_000 + 500 * 90);
  });

  test('音の終わりより先で速さを変えたら、進めた位置から新しい速さで進める', () => {
    const clock = new DecodeClock();
    clock.continuePast(90_000, 1_000, 1);
    clock.continuePast(90_000, 1_500, 2);

    expect(clock.at(2_000)).toBe(90_000 + 500 * 90 + 500 * 90 * 2);
  });

  test('reset したら、次の組まで時刻を出さない', () => {
    const clock = new DecodeClock();
    clock.observe(90_000, 1_000);
    clock.reset();

    expect(clock.at(1_000)).toBeNull();
  });
});
