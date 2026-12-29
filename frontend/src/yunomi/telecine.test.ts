import { describe, expect, test } from 'vitest';

import { assembleFilm, type FieldFrame, FieldSampler, TelecineDetector } from './telecine';

// diffsOf は、位相 phase の 2:3 プルダウンで、通し番号 from から count 枚のフィールドの差を返す。
// 繰り返すフィールドは repeated、ほかは moving にする。
function diffsOf(phase: number, from: number, count: number, moving = 10, repeated = 0.5) {
  return Array.from({ length: count }, (_, index) => {
    const q = (((from + index - phase) % 10) + 10) % 10;

    return q === 2 || q === 7 ? repeated : moving;
  });
}

function feed(detector: TelecineDetector, from: number, diffs: number[]): number | null {
  let phase: number | null = null;
  diffs.forEach((diff, index) => {
    phase = detector.push(from + index, diff);
  });

  return phase;
}

describe('TelecineDetector', () => {
  test.each([0, 1, 2, 3, 4])('位相 %i の 2:3 プルダウンを見つける', (phase) => {
    const detector = new TelecineDetector();

    expect(feed(detector, 0, diffsOf(phase, 0, 40))).toBe(phase);
  });

  test('位相は 5 通りで、周の後半から数えても同じ位相に決まる', () => {
    const detector = new TelecineDetector();

    expect(feed(detector, 0, diffsOf(7, 0, 40))).toBe(2);
  });

  test('直近の 40 フィールドがそろうまでは決めない', () => {
    const detector = new TelecineDetector();

    expect(feed(detector, 0, diffsOf(1, 0, 39))).toBeNull();
  });

  test('どのフィールドも同じくらい動いていれば (60i)、プルダウンとみなさない', () => {
    const detector = new TelecineDetector();

    expect(
      feed(
        detector,
        0,
        Array.from({ length: 40 }, () => 10),
      ),
    ).toBeNull();
  });

  test('止まった絵では、決めた位相を保つ', () => {
    const detector = new TelecineDetector();
    feed(detector, 0, diffsOf(3, 0, 40));

    expect(
      feed(
        detector,
        40,
        Array.from({ length: 40 }, () => 0.2),
      ),
    ).toBe(3);
  });

  test('繰り返しがなくなれば (60i の CM に替わった)、位相を破棄する', () => {
    const detector = new TelecineDetector();
    feed(detector, 0, diffsOf(3, 0, 40));

    expect(
      feed(
        detector,
        40,
        Array.from({ length: 40 }, () => 10),
      ),
    ).toBeNull();
  });

  test('位相がずれたら (編集の継ぎ目)、新しい位相に決め直す', () => {
    const detector = new TelecineDetector();
    feed(detector, 0, diffsOf(3, 0, 40));

    expect(feed(detector, 40, diffsOf(1, 40, 40))).toBe(1);
  });

  test('動く 60i から止まった絵に替わっても、プルダウンとみなさない', () => {
    // 動いたフィールドと止まったフィールドが混ざる割合によって、繰り返しの中央値だけが小さくなることがある。
    const locked = Array.from({ length: 41 }, (_, moving) => moving).filter((moving) => {
      const detector = new TelecineDetector();
      const diffs = [
        ...Array.from({ length: moving }, () => 5),
        ...Array.from({ length: 80 }, () => 0.1),
      ];

      return diffs.some((diff, field) => detector.push(field, diff) !== null);
    });

    expect(locked).toEqual([]);
  });

  test('場面の切り替わりで 1 枚だけ差が大きくなっても、プルダウンを見つける', () => {
    const detector = new TelecineDetector();
    const diffs = diffsOf(0, 0, 40);
    diffs[13] = 70;

    expect(feed(detector, 0, diffs)).toBe(0);
  });

  test('通し番号が飛んだら、数え直す', () => {
    const detector = new TelecineDetector();
    feed(detector, 0, diffsOf(3, 0, 40));

    expect(detector.push(50, 10)).toBeNull();
  });
});

describe('assembleFilm', () => {
  const duration = 3003;
  const frame = (index: number, topFieldFirst = true): FieldFrame<string> => ({
    index,
    pts: 90000 + index * duration,
    topFieldFirst,
    source: `f${index}`,
  });

  test('5 フレームから、上と下のフィールドを組み合わせた 4 フレームを、等しい間隔で出す', () => {
    const films = [0, 1, 2, 3, 4].flatMap((index) =>
      assembleFilm(0, frame(index), index === 0 ? null : frame(index - 1), duration),
    );

    expect(films).toEqual([
      { pts: 90000, top: 'f0', bottom: 'f0' },
      { pts: 90000 + 1.25 * duration, top: 'f2', bottom: 'f1' },
      { pts: 90000 + 2.5 * duration, top: 'f3', bottom: 'f2' },
      { pts: 90000 + 3.75 * duration, top: 'f4', bottom: 'f4' },
    ]);
  });

  test('下のフィールドが先のフレームでは、先のフィールドを下として組み合わせる', () => {
    const films = [0, 1, 2, 3, 4].flatMap((index) =>
      assembleFilm(0, frame(index, false), index === 0 ? null : frame(index - 1, false), duration),
    );

    expect(films.map(({ top, bottom }) => [top, bottom])).toEqual([
      ['f0', 'f0'],
      ['f1', 'f2'],
      ['f2', 'f3'],
      ['f4', 'f4'],
    ]);
  });

  test('組み合わせる前のフレームがなければ、そのフレームは出さない', () => {
    expect(assembleFilm(0, frame(2), null, duration)).toEqual([]);
  });
});

describe('FieldSampler', () => {
  // picture は、width × height の輝度の面を返す。上のフィールドの行は top、下のフィールドの行は bottom で埋める。
  function picture(width: number, height: number, top: number, bottom: number): Uint8Array {
    const heap = new Uint8Array(width * height);
    for (let y = 0; y < height; y += 1) {
      heap.fill(y % 2 === 0 ? top : bottom, y * width, (y + 1) * width);
    }

    return heap;
  }

  test('1 つ前のフレームの、同じ向きのフィールドとの差を出す', () => {
    const sampler = new FieldSampler();

    expect(sampler.sample(picture(16, 16, 10, 20), 0, 16, 16, 16)).toBeNull();
    expect(sampler.sample(picture(16, 16, 10, 50), 0, 16, 16, 16)).toEqual({ top: 0, bottom: 30 });
    expect(sampler.sample(picture(16, 16, 40, 50), 0, 16, 16, 16)).toEqual({ top: 30, bottom: 0 });
  });

  test('大きさが変われば比較しない', () => {
    const sampler = new FieldSampler();
    sampler.sample(picture(16, 16, 10, 20), 0, 16, 16, 16);

    expect(sampler.sample(picture(32, 16, 10, 20), 0, 32, 32, 16)).toBeNull();
  });

  // edge は、横の位置 x より左が明るい、縦の縁を持つ面を返す。上のフィールドは top、下のフィールドは bottom の位置に縁を置く。
  function edge(width: number, height: number, top: number, bottom: number): Uint8Array {
    const heap = new Uint8Array(width * height);
    for (let y = 0; y < height; y += 1) {
      heap.fill(200, y * width, y * width + (y % 2 === 0 ? top : bottom));
    }

    return heap;
  }

  test('同じ絵のフィールドを組み合わせれば、くしは出ない', () => {
    const sampler = new FieldSampler();
    sampler.sample(edge(64, 64, 16, 16), 0, 64, 64, 64);

    expect(sampler.combing('current', 'current')).toBe(0);
  });

  test('縁の位置がずれたフィールドを組み合わせると、ずれた幅の割合だけくしが出る', () => {
    const sampler = new FieldSampler();
    sampler.sample(edge(64, 64, 16, 32), 0, 64, 64, 64);

    expect(sampler.combing('current', 'current')).toBe(0.25);
  });

  test('1 つ前のフレームのフィールドとの組み合わせでも、くしを数える', () => {
    const sampler = new FieldSampler();
    sampler.sample(edge(64, 64, 0, 16), 0, 64, 64, 64);
    sampler.sample(edge(64, 64, 16, 48), 0, 64, 64, 64);

    expect(sampler.combing('current', 'previous')).toBe(0);
    expect(sampler.combing('previous', 'current')).toBe(0.75);
    expect(sampler.combing('current', 'current')).toBe(0.5);
  });

  test('面の始まりと行の詰め物を飛ばして、くしを数える', () => {
    const sampler = new FieldSampler();
    const [offset, stride] = [100, 80];
    const heap = new Uint8Array(offset + stride * 64).fill(255);
    const source = edge(64, 64, 16, 32);
    for (let y = 0; y < 64; y += 1) {
      heap.set(source.subarray(y * 64, (y + 1) * 64), offset + y * stride);
    }
    sampler.sample(heap, offset, stride, 64, 64);

    expect(sampler.combing('current', 'current')).toBe(0.25);
  });

  test('なめらかに明るさが変わる絵では、くしは出ない', () => {
    const sampler = new FieldSampler();
    const heap = Uint8Array.from({ length: 64 * 64 }, (_, index) => Math.floor(index / 64) * 3);
    sampler.sample(heap, 0, 64, 64, 64);

    expect(sampler.combing('current', 'current')).toBe(0);
  });
});
