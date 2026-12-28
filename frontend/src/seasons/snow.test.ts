import { describe, expect, test } from 'vitest';

import {
  columnWidth,
  createLedge,
  createSnowField,
  ledgeDrop,
  maxLedgeHeight,
  maxPileHeight,
  maxPowder,
  resizeLedge,
  resizeSnowField,
  stepSnowField,
  sweepSnow,
  type Flake,
  type Ledge,
  type SnowField,
} from './snow';

// seeded は、毎回同じ並びの乱数を返す。
function seeded(seed: number): () => number {
  let state = seed;

  return () => {
    state = (state * 1664525 + 1013904223) % 4294967296;

    return state / 4294967296;
  };
}

function run(
  field: SnowField,
  seconds: number,
  random: () => number,
  ledges: readonly Ledge[] = [],
): void {
  for (let elapsed = 0; elapsed < seconds; elapsed += 0.05) {
    stepSnowField(field, 0.05, random, ledges);
  }
}

function total(pile: Float32Array): number {
  return pile.reduce((sum, height) => sum + height, 0);
}

describe('createSnowField', () => {
  test('大きさのない画面では、雪を作らない', () => {
    const field = createSnowField(0, 0, seeded(1));
    expect(field.flakes).toHaveLength(0);
    expect(field.pile).toHaveLength(0);
    expect(() => stepSnowField(field, 0.05, seeded(2))).not.toThrow();
  });

  test('雪を画面の中に作り、まだ積もっていない', () => {
    const field = createSnowField(800, 600, seeded(1));
    expect(field.flakes.length).toBeGreaterThan(0);
    expect(field.pile).toHaveLength(Math.ceil(800 / columnWidth));
    expect(total(field.pile)).toBe(0);
    for (const flake of field.flakes) {
      expect(flake.x).toBeGreaterThanOrEqual(0);
      expect(flake.x).toBeLessThan(800);
      expect(flake.y).toBeLessThanOrEqual(600);
    }
  });

  test('広い画面でも、雪の数に上限がある', () => {
    const small = createSnowField(360, 640, seeded(1));
    const huge = createSnowField(7680, 4320, seeded(1));
    expect(huge.flakes.length).toBeGreaterThanOrEqual(small.flakes.length);
    expect(huge.flakes.length).toBeLessThanOrEqual(200);
  });
});

describe('stepSnowField', () => {
  test('降り続けると積もり、積もった雪は減らない', () => {
    const random = seeded(3);
    const field = createSnowField(800, 600, random);
    let before = 0;
    for (let round = 0; round < 10; round++) {
      run(field, 30, random);
      const after = total(field.pile);
      expect(after).toBeGreaterThanOrEqual(before);
      before = after;
    }
    expect(before).toBeGreaterThan(0);
  });

  test('長く降っても、積もる高さは上限を超えない', () => {
    const random = seeded(4);
    const field = createSnowField(400, 300, random);
    run(field, 3600, random);
    for (const [column, height] of field.pile.entries()) {
      expect(height).toBeLessThanOrEqual((field.limit[column] ?? 0) + 1e-3);
      expect(height).toBeLessThanOrEqual(maxPileHeight);
    }
    // 上限まで積もった後も、雪は降り続ける。
    expect(field.flakes.length).toBeGreaterThan(0);
  });

  test('雪は画面の左右の外に出ず、積もった面より下に残らない', () => {
    const random = seeded(5);
    const field = createSnowField(400, 300, random);
    for (let round = 0; round < 200; round++) {
      run(field, 1, random);
      for (const flake of field.flakes) {
        expect(flake.x).toBeGreaterThanOrEqual(0);
        expect(flake.x).toBeLessThan(400);
        expect(flake.y).toBeLessThanOrEqual(300);
      }
    }
  });

  test('間の空いた 1 フレームでも、雪は画面の中にある', () => {
    const random = seeded(6);
    const field = createSnowField(400, 300, random);
    stepSnowField(field, 600, random);
    for (const flake of field.flakes) {
      expect(flake.x).toBeGreaterThanOrEqual(0);
      expect(flake.x).toBeLessThan(400);
      expect(flake.y).toBeLessThanOrEqual(300);
    }
  });
});

describe('resizeSnowField', () => {
  test('画面の幅を変えても、積もった雪を残す', () => {
    const random = seeded(7);
    const field = createSnowField(800, 600, random);
    run(field, 300, random);
    const average = total(field.pile) / field.pile.length;
    const resized = resizeSnowField(field, 400, 600, random);
    expect(resized.pile).toHaveLength(Math.ceil(400 / columnWidth));
    // 積もった高さの平均は、幅を変えてもほぼ同じ。
    expect(total(resized.pile) / resized.pile.length).toBeCloseTo(average, 0);
    for (const [column, height] of resized.pile.entries()) {
      expect(height).toBeLessThanOrEqual((resized.limit[column] ?? 0) + 1e-3);
    }
    for (const flake of resized.flakes) {
      expect(flake.x).toBeGreaterThanOrEqual(0);
      expect(flake.x).toBeLessThan(400);
    }
  });

  test('高さだけを変えても、積もった雪も降っている雪も動かない', () => {
    const random = seeded(10);
    const field = createSnowField(800, 600, random);
    run(field, 300, random);
    const pile = [...field.pile];
    const positions = field.flakes.map(({ x, y }) => ({ x, y }));
    // アドレスバーの出入りのように、高さが少し増える。
    const resized = resizeSnowField(field, 800, 660, random);
    expect([...resized.pile]).toEqual(pile);
    expect(resized.flakes.slice(0, positions.length).map(({ x, y }) => ({ x, y }))).toEqual(
      positions,
    );
  });

  test('大きさを繰り返し変えても、積もった雪は減らない', () => {
    const random = seeded(11);
    let field = createSnowField(800, 600, random);
    run(field, 300, random);
    const before = total(field.pile);
    for (let round = 0; round < 50; round++) {
      field = resizeSnowField(field, 800, round % 2 === 0 ? 540 : 600, random);
    }
    expect(total(field.pile)).toBe(before);
    // 幅を行き来しても、平均の高さは大きく減らない。
    const average = before / field.pile.length;
    for (let round = 0; round < 50; round++) {
      field = resizeSnowField(field, round % 2 === 0 ? 780 : 800, 600, random);
    }
    expect(total(field.pile) / field.pile.length).toBeGreaterThan(average * 0.9);
  });

  test('低くした画面の下に出た雪は、画面の中に戻す', () => {
    const random = seeded(12);
    const field = createSnowField(800, 600, random);
    const resized = resizeSnowField(field, 800, 200, random);
    for (const flake of resized.flakes) {
      expect(flake.y).toBeLessThanOrEqual(200);
    }
  });

  test('大きさが同じなら、同じ雪を返す', () => {
    const field = createSnowField(800, 600, seeded(8));
    expect(resizeSnowField(field, 800, 600, seeded(9))).toBe(field);
  });
});

// flakeAt は、(x, y) にある、まっすぐ落ちる雪を返す。
function flakeAt(x: number, y: number, lands: boolean, passes = 0): Flake {
  return { x, y, radius: 2, fall: 60, sway: 0, swayRate: 1, phase: 0, opacity: 1, lands, passes };
}

describe('createLedge', () => {
  test('幅に合わせた数のカラムを持ち、まだ積もっていない', () => {
    const ledge = createLedge(100, 200, 320, seeded(1));
    expect(ledge.pile).toHaveLength(Math.ceil(320 / columnWidth));
    expect(total(ledge.pile)).toBe(0);
    for (const limit of ledge.limit) {
      expect(limit).toBeLessThanOrEqual(maxLedgeHeight);
    }
  });

  test('高さを渡すと、その高さを上限にする', () => {
    const ledge = createLedge(0, 0, 400, seeded(5), 0, 4);
    expect(Math.max(...ledge.limit)).toBeLessThanOrEqual(4);
    expect(Math.max(...ledge.limit)).toBeGreaterThan(2);
  });

  test('両端は、角の丸みに合わせて低くする', () => {
    const ledge = createLedge(0, 0, 400, seeded(2));
    const middle = Math.max(...ledge.limit);
    expect(ledge.limit[0]).toBeLessThan(middle / 2);
    expect(ledge.limit.at(-1)).toBeLessThan(middle / 2);
  });
});

describe('ledgeDrop', () => {
  const ledge = { width: 400, radius: 16 };

  test.each([
    { name: '左端では、半径の分だけ下がる', offset: 0, want: 16 },
    { name: '右端では、半径の分だけ下がる', offset: 400, want: 16 },
    { name: '角の丸みが終わる位置では、下がらない', offset: 16, want: 0 },
    { name: '辺の中央では、下がらない', offset: 200, want: 0 },
  ])('$name', ({ offset, want }) => {
    expect(ledgeDrop(ledge, offset)).toBeCloseTo(want, 5);
  });

  test('端に近いほど、大きく下がる', () => {
    expect(ledgeDrop(ledge, 2)).toBeGreaterThan(ledgeDrop(ledge, 8));
    expect(ledgeDrop(ledge, 398)).toBeGreaterThan(ledgeDrop(ledge, 392));
  });

  test('左右は同じ形になる', () => {
    expect(ledgeDrop(ledge, 5)).toBeCloseTo(ledgeDrop(ledge, 395), 5);
  });

  test('丸みのない辺では、どこでも下がらない', () => {
    expect(ledgeDrop({ width: 400, radius: 0 }, 0)).toBe(0);
  });

  test('幅の半分より大きい半径は、幅の半分として扱う', () => {
    expect(ledgeDrop({ width: 20, radius: 100 }, 0)).toBeCloseTo(10, 5);
    expect(ledgeDrop({ width: 20, radius: 100 }, 10)).toBeCloseTo(0, 5);
  });
});

describe('resizeLedge', () => {
  test('幅を変えても、渡した高さの上限を保つ', () => {
    const ledge = createLedge(0, 0, 400, seeded(6), 0, 4);
    const wider = resizeLedge(ledge, 800);
    expect(wider.height).toBe(4);
    expect(Math.max(...wider.limit)).toBeLessThanOrEqual(4);
  });

  test('幅を変えても、積もった雪を残す', () => {
    const random = seeded(3);
    const ledge = createLedge(0, 100, 400, random);
    ledge.pile.fill(1);
    const resized = resizeLedge(ledge, 200);
    expect(resized.pile).toHaveLength(Math.ceil(200 / columnWidth));
    expect(total(resized.pile)).toBeGreaterThan(0);
  });

  test('幅を繰り返し変えても、積もった雪は大きく減らない', () => {
    const random = seeded(13);
    const field = createSnowField(800, 600, random);
    let ledge = createLedge(100, 300, 400, random);
    run(field, 600, random, [ledge]);
    const average = total(ledge.pile) / ledge.pile.length;
    expect(average).toBeGreaterThan(0);
    for (let round = 0; round < 50; round++) {
      ledge = resizeLedge(ledge, round % 2 === 0 ? 380 : 400);
    }
    expect(total(ledge.pile) / ledge.pile.length).toBeGreaterThan(average * 0.9);
    for (const [column, height] of ledge.pile.entries()) {
      expect(height).toBeLessThanOrEqual((ledge.limit[column] ?? 0) + 1e-3);
    }
  });

  test('幅が同じなら、同じものを返す', () => {
    const ledge = createLedge(0, 100, 400, seeded(4));
    expect(resizeLedge(ledge, 400)).toBe(ledge);
  });
});

describe('stepSnowField (カードの上)', () => {
  test('カードの上に落ちた雪は、そこに積もる', () => {
    const random = seeded(5);
    const field = createSnowField(800, 600, random);
    const ledge = createLedge(100, 300, 400, random);
    field.flakes = [flakeAt(300, 290, true)];
    run(field, 1, random, [ledge]);
    expect(total(ledge.pile)).toBeGreaterThan(0);
    expect(total(field.pile)).toBe(0);
    // 積もった雪は、上から降り直す。
    expect(field.flakes).toHaveLength(1);
    expect(field.flakes[0]?.y).toBeLessThan(300);
  });

  test('奥を降る雪は、カードを通り過ぎて画面の下に積もる', () => {
    const random = seeded(6);
    const field = createSnowField(800, 600, random);
    const ledge = createLedge(100, 300, 400, random);
    field.flakes = [flakeAt(300, 290, false)];
    run(field, 6, random, [ledge]);
    expect(total(ledge.pile)).toBe(0);
    expect(total(field.pile)).toBeGreaterThan(0);
  });

  test('辺を 1 つ通り過ぎる雪は、上の辺に積もらず、その下の辺に積もる', () => {
    const random = seeded(15);
    const field = createSnowField(800, 600, random);
    const upper = createLedge(100, 200, 400, random);
    const lower = createLedge(100, 300, 400, random);
    field.flakes = [flakeAt(300, 190, true, 1)];
    run(field, 1, random, [upper, lower]);
    expect(total(upper.pile)).toBe(0);
    expect(total(lower.pile)).toBe(0);
    run(field, 1.5, random, [upper, lower]);
    expect(total(upper.pile)).toBe(0);
    expect(total(lower.pile)).toBeGreaterThan(0);
  });

  test('丸い角の上に落ちた雪は、辺より下の、角の丸みの位置で積もる', () => {
    const random = seeded(14);
    const field = createSnowField(800, 600, random);
    const ledge = createLedge(100, 300, 400, random, 16);
    // 左端から 6px の位置では、土台が辺より 3.5px ほど下がる。辺の高さを過ぎても、まだ積もらない。
    const flake = flakeAt(106, 295, true);
    field.flakes = [flake];
    stepSnowField(field, 0.05, random, [ledge]);
    expect(flake.y).toBeGreaterThan(297);
    expect(total(ledge.pile)).toBe(0);
    run(field, 0.5, random, [ledge]);
    expect(total(ledge.pile)).toBeGreaterThan(0);
  });

  test('カードの左右の外に落ちた雪は、カードに積もらない', () => {
    const random = seeded(7);
    const field = createSnowField(800, 600, random);
    const ledge = createLedge(100, 300, 400, random);
    field.flakes = [flakeAt(50, 290, true), flakeAt(600, 290, true)];
    run(field, 1, random, [ledge]);
    expect(total(ledge.pile)).toBe(0);
  });

  test('カードより下にある雪は、そのカードに積もらない', () => {
    const random = seeded(8);
    const field = createSnowField(800, 600, random);
    const ledge = createLedge(100, 300, 400, random);
    field.flakes = [flakeAt(300, 320, true)];
    run(field, 1, random, [ledge]);
    expect(total(ledge.pile)).toBe(0);
  });

  test('長く降っても、カードの上の高さは上限を超えない', () => {
    const random = seeded(9);
    const field = createSnowField(800, 600, random);
    const ledge = createLedge(100, 300, 400, random);
    run(field, 3600, random, [ledge]);
    expect(total(ledge.pile)).toBeGreaterThan(0);
    for (const [column, height] of ledge.pile.entries()) {
      expect(height).toBeLessThanOrEqual((ledge.limit[column] ?? 0) + 1e-3);
    }
    // カードがあっても、画面の下にも積もる。
    expect(total(field.pile)).toBeGreaterThan(0);
  });
});

// slope は、隣り合うカラムの高さの差の最大を返す。
function slope(pile: Float32Array): number {
  let steepest = 0;
  for (let column = 1; column < pile.length; column++) {
    steepest = Math.max(steepest, Math.abs((pile[column] ?? 0) - (pile[column - 1] ?? 0)));
  }

  return steepest;
}

// snowyField は、画面の下とカードの上に、height の高さで一様に積もった雪を返す。降っている雪はない。
function snowyField(height: number): { field: SnowField; ledge: Ledge } {
  const field = createSnowField(800, 600, seeded(20));
  field.flakes = [];
  field.pile.fill(height);
  const ledge = createLedge(100, 300, 400, seeded(21));
  ledge.pile.fill(height);

  return { field, ledge };
}

describe('sweepSnow', () => {
  test('大きさのない画面では、何も起きない', () => {
    const field = createSnowField(0, 0, seeded(1));
    expect(() =>
      sweepSnow(field, [], { x: 0, y: 0 }, { x: 10, y: 0 }, 0.016, seeded(2)),
    ).not.toThrow();
    expect(field.powder).toHaveLength(0);
  });

  test('なでた範囲のカードの雪が減り、離れた所の雪は変わらない', () => {
    const { field, ledge } = snowyField(8);
    sweepSnow(field, [ledge], { x: 200, y: 296 }, { x: 300, y: 296 }, 0.1, seeded(3));
    // カードの左端は x = 100。なでた範囲の中央は、カードの左端から 150px の位置。
    expect(ledge.pile[Math.floor(150 / columnWidth)]).toBeLessThan(2);
    expect(ledge.pile[Math.floor(20 / columnWidth)]).toBe(8);
    expect(ledge.pile[Math.floor(300 / columnWidth)]).toBe(8);
    // 画面の下の雪には届かない。
    expect(total(field.pile)).toBe(8 * field.pile.length);
  });

  test('画面の下に積もった雪も掃ける', () => {
    const { field, ledge } = snowyField(8);
    sweepSnow(field, [ledge], { x: 300, y: 596 }, { x: 400, y: 596 }, 0.1, seeded(4));
    expect(field.pile[Math.floor(350 / columnWidth)]).toBeLessThan(2);
    expect(total(ledge.pile)).toBe(8 * ledge.pile.length);
  });

  test('雪から離れてなでても、雪は減らず、粉雪も舞わない', () => {
    const { field, ledge } = snowyField(8);
    sweepSnow(field, [ledge], { x: 100, y: 450 }, { x: 500, y: 450 }, 0.1, seeded(5));
    expect(total(ledge.pile)).toBe(8 * ledge.pile.length);
    expect(total(field.pile)).toBe(8 * field.pile.length);
    expect(field.powder).toHaveLength(0);
  });

  test('ポインタが動いていなければ、雪は減らない', () => {
    const { field, ledge } = snowyField(8);
    sweepSnow(field, [ledge], { x: 300, y: 296 }, { x: 300, y: 296 }, 0.1, seeded(6));
    expect(total(ledge.pile)).toBe(8 * ledge.pile.length);
  });

  test('時間が進まないまま動いても、粉雪の速さは有限になる', () => {
    const { field, ledge } = snowyField(8);
    sweepSnow(field, [ledge], { x: 200, y: 296 }, { x: 400, y: 296 }, 0, seeded(16));
    expect(field.powder.length).toBeGreaterThan(0);
    for (const grain of field.powder) {
      expect(Number.isFinite(grain.vx)).toBe(true);
      expect(Number.isFinite(grain.vy)).toBe(true);
    }
  });

  test('丸い角に積もった雪は、角の丸みの位置で掃ける', () => {
    const field = createSnowField(800, 600, seeded(17));
    // 左端から 2px の位置では、土台が辺より 40px 以上下がる。辺の高さからは届かない。
    const sweepAt = (y: number) => {
      const ledge = createLedge(100, 300, 400, seeded(18), 60);
      ledge.pile.fill(4);
      sweepSnow(field, [ledge], { x: 100, y }, { x: 103, y }, 0.1, seeded(19));

      return ledge.pile[0];
    };
    expect(sweepAt(300)).toBe(4);
    expect(sweepAt(343)).toBeLessThan(4);
  });

  test('1 回で遠くまで動かしても、間の雪を飛ばさずに掃く', () => {
    const { field, ledge } = snowyField(8);
    sweepSnow(field, [ledge], { x: 50, y: 296 }, { x: 550, y: 296 }, 0.016, seeded(7));
    expect(Math.max(...ledge.pile)).toBeLessThan(2);
  });

  test('掃いた跡の端は、段差にならず、なだらかに残る', () => {
    const { field, ledge } = snowyField(8);
    sweepSnow(field, [ledge], { x: 250, y: 296 }, { x: 350, y: 296 }, 0.1, seeded(8));
    // 跡の端は、高さの半分以上が 1 カラムで落ちる崖にならない。
    expect(slope(ledge.pile)).toBeLessThan(4);
  });

  test('何度なでても、高さは 0 を下回らず、増えない', () => {
    const { field, ledge } = snowyField(8);
    const random = seeded(9);
    for (let round = 0; round < 50; round++) {
      sweepSnow(field, [ledge], { x: 100, y: 296 }, { x: 500, y: 290 }, 0.05, random);
      sweepSnow(field, [ledge], { x: 500, y: 290 }, { x: 100, y: 296 }, 0.05, random);
    }
    for (const height of ledge.pile) {
      expect(height).toBeGreaterThanOrEqual(0);
      expect(height).toBeLessThanOrEqual(8);
    }
  });

  test('掃いた雪は粉雪になって舞い、やがて消える', () => {
    const { field, ledge } = snowyField(8);
    const random = seeded(10);
    sweepSnow(field, [ledge], { x: 200, y: 296 }, { x: 400, y: 296 }, 0.1, random);
    expect(field.powder.length).toBeGreaterThan(0);
    run(field, 5, random, [ledge]);
    expect(field.powder).toHaveLength(0);
  });

  test('右へ掃くと右へ、左へ掃くと左へ、粉雪が流れる', () => {
    const drift = (from: number, to: number) => {
      const { field, ledge } = snowyField(8);
      sweepSnow(field, [ledge], { x: from, y: 296 }, { x: to, y: 296 }, 0.1, seeded(11));

      return field.powder.reduce((sum, grain) => sum + grain.vx, 0) / field.powder.length;
    };
    expect(drift(200, 400)).toBeGreaterThan(0);
    expect(drift(400, 200)).toBeLessThan(0);
  });

  test('掃き続けても、粉雪の数に上限がある', () => {
    const random = seeded(12);
    const { field, ledge } = snowyField(8);
    for (let round = 0; round < 100; round++) {
      field.pile.fill(20);
      ledge.pile.fill(8);
      sweepSnow(field, [ledge], { x: 0, y: 590 }, { x: 800, y: 590 }, 0.016, random);
    }
    expect(field.powder.length).toBeLessThanOrEqual(maxPowder);
  });

  test('掃いた所にも、また雪が積もる', () => {
    const random = seeded(13);
    const field = createSnowField(800, 600, random);
    const ledge = createLedge(100, 300, 400, random);
    ledge.pile.fill(8);
    sweepSnow(field, [ledge], { x: 50, y: 296 }, { x: 550, y: 296 }, 0.1, random);
    const swept = total(ledge.pile);
    run(field, 600, random, [ledge]);
    expect(total(ledge.pile)).toBeGreaterThan(swept);
  });

  test('画面の大きさを変えても、舞っている粉雪を残す', () => {
    const { field, ledge } = snowyField(8);
    sweepSnow(field, [ledge], { x: 200, y: 296 }, { x: 400, y: 296 }, 0.1, seeded(14));
    const resized = resizeSnowField(field, 800, 660, seeded(15));
    expect(resized.powder).toEqual(field.powder);
  });
});
