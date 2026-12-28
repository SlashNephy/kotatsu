import { describe, expect, test } from 'vitest';

import {
  axisOf,
  cutParts,
  hasDrafts,
  overlapPeak,
  position,
  ticksOf,
  toChanges,
  withDisabled,
  withoutPriorities,
  withPreferred,
  withPriority,
} from './conflict';

const at = (time: string) => Date.parse(time);

describe('下書き', () => {
  test('保存した値と同じ優先度に戻すと、その予約の下書きを消す', () => {
    const changed = withPriority({}, 'a', 3, 0);
    expect(changed).toEqual({ a: { priority: 3, saved: 0 } });
    // 2 度目は、画面の値 (3) ではなく、下書きに持たせた、保存してある値と比較する。
    expect(withPriority(changed, 'a', 5, 3)).toEqual({ a: { priority: 5, saved: 0 } });
    expect(withPriority(changed, 'a', 0, 3)).toEqual({});
  });

  test('優先度を戻しても、無効にする変更は残す', () => {
    const drafts = withDisabled(withPriority({}, 'a', 3, 0), 'a', true);
    expect(withPriority(drafts, 'a', 0, 3)).toEqual({ a: { disabled: true } });
    expect(withDisabled(drafts, 'a', false)).toEqual({ a: { priority: 3, saved: 0 } });
  });

  test('変更は、予約の ID の順に、変えた項目だけを渡す', () => {
    const drafts = withPriority(withDisabled({}, 'b', true), 'a', -2, 0);
    expect(toChanges(drafts)).toEqual([
      { reservation: 'a', priority: -2 },
      { reservation: 'b', enabled: false },
    ]);
  });

  test('保存できた優先度の変更だけを外し、ほかの変更は残す', () => {
    const drafts = withDisabled(withPriority(withPriority({}, 'a', 3, 0), 'b', 5, 1), 'c', true);
    expect(withoutPriorities(drafts, ['a'])).toEqual({
      b: { priority: 5, saved: 1 },
      c: { disabled: true },
    });
    expect(withoutPriorities(drafts, [])).toEqual(drafts);
    expect(withoutPriorities(withDisabled(drafts, 'a', true), ['a'])).toMatchObject({
      a: { disabled: true },
    });
    expect(hasDrafts(withoutPriorities(withPriority({}, 'a', 3, 0), ['a']))).toBe(false);
  });
});

describe('優先する予約', () => {
  const entry = (id: string, saved: number, recording = false) => ({ id, saved, recording });

  test('ほかの予約のうち最も高い優先度より、1 つ高くする', () => {
    const entries = [entry('a', 0), entry('b', 3), entry('c', 0)];
    expect(withPreferred({}, entries, 'c')).toEqual({ c: { priority: 4, saved: 0 } });
  });

  test('優先度が同じ予約があれば、1 つ高くする', () => {
    expect(withPreferred({}, [entry('a', 0), entry('b', 0)], 'b')).toEqual({
      b: { priority: 1, saved: 0 },
    });
  });

  test('既に最も高ければ、下書きを変えない', () => {
    const drafts = withPreferred({}, [entry('a', 0), entry('b', 0)], 'b');
    expect(withPreferred(drafts, [entry('a', 0), entry('b', 0)], 'b')).toBe(drafts);
    expect(withPreferred({}, [entry('a', 0)], 'a')).toEqual({});
  });

  test('保存してある値ではなく、下書きの優先度と比較する', () => {
    const entries = [entry('a', 0), entry('b', 0), entry('c', 0)];
    const drafts = withPreferred({}, entries, 'b');
    expect(withPreferred(drafts, entries, 'c')).toEqual({
      b: { priority: 1, saved: 0 },
      c: { priority: 2, saved: 0 },
    });
  });

  test('上限の予約があれば、ほかの予約の順を保ったまま、要る分だけ下げる', () => {
    const entries = [entry('a', 10), entry('b', 9), entry('c', 5), entry('d', 0)];
    expect(withPreferred({}, entries, 'd')).toEqual({
      a: { priority: 9, saved: 10 },
      b: { priority: 8, saved: 9 },
      d: { priority: 10, saved: 0 },
    });
  });

  test('上限で並んでいるときも、同じ優先度どうしは同じ値のまま下げる', () => {
    const entries = [entry('a', 10), entry('b', 10), entry('c', 10)];
    expect(withPreferred({}, entries, 'c')).toEqual({
      a: { priority: 9, saved: 10 },
      b: { priority: 9, saved: 10 },
    });
  });

  test('下限より下げない', () => {
    const entries = Array.from({ length: 21 }, (_, i) => entry(`e${i}`, 10 - i));
    const drafts = withPreferred({}, [...entries, entry('x', -10)], 'x');
    expect(drafts['x']).toEqual({ priority: 10, saved: -10 });
    expect(drafts['e19']).toEqual({ priority: -10, saved: -9 });
    expect(drafts['e20']).toBeUndefined();
  });

  test('録画中の予約と、無効にした予約とは比較せず、優先度も変えない', () => {
    const entries = [entry('a', 10, true), entry('b', 10), entry('c', 0), entry('d', 0)];
    expect(withPreferred({ b: { disabled: true } }, entries, 'd')).toEqual({
      b: { disabled: true },
      d: { priority: 1, saved: 0 },
    });
  });
});

describe('重なりの山', () => {
  test('対象の区間の中で、最も多く重なる時間帯と、重なる区間を返す', () => {
    const spans = [
      { start: 0, end: 90 },
      { start: 30, end: 90 },
      { start: 30, end: 60 },
    ];
    expect(overlapPeak({ start: 30, end: 60 }, spans)).toEqual({
      span: { start: 30, end: 60 },
      members: [0, 1, 2],
    });
    expect(overlapPeak({ start: 0, end: 90 }, spans)).toEqual({
      span: { start: 30, end: 60 },
      members: [0, 1, 2],
    });
  });

  test('続けて始まる区間は、重なりに数えない', () => {
    expect(
      overlapPeak({ start: 0, end: 60 }, [
        { start: 0, end: 60 },
        { start: 0, end: 30 },
        { start: 30, end: 60 },
      ]),
    ).toEqual({ span: { start: 0, end: 30 }, members: [0, 1] });
  });

  test('重なる区間がなければ、対象の区間をそのまま返す', () => {
    expect(overlapPeak({ start: 0, end: 60 }, [])).toEqual({
      span: { start: 0, end: 60 },
      members: [],
    });
  });
});

describe('帯の位置', () => {
  test('時間軸は、15 分の区切りまで広げる', () => {
    expect(
      axisOf([
        { start: at('2026-10-10T13:05:00Z'), end: at('2026-10-10T14:00:30Z') },
        { start: at('2026-10-10T13:20:00Z'), end: at('2026-10-10T13:50:00Z') },
      ]),
    ).toEqual({ start: at('2026-10-10T13:00:00Z'), end: at('2026-10-10T14:15:00Z') });
    expect(axisOf([])).toBeNull();
  });

  test('区切りの間隔は、時間軸の長さで変える', () => {
    expect(
      ticksOf({ start: at('2026-10-10T13:00:00Z'), end: at('2026-10-10T14:00:00Z') }),
    ).toHaveLength(5);
    expect(
      ticksOf({ start: at('2026-10-10T13:00:00Z'), end: at('2026-10-10T16:00:00Z') }),
    ).toHaveLength(7);
    expect(
      ticksOf({ start: at('2026-10-10T13:00:00Z'), end: at('2026-10-10T19:00:00Z') }),
    ).toHaveLength(7);
    // 長い時間軸でも、狭い画面で文字が重ならない数に抑える。
    expect(
      ticksOf({ start: at('2026-10-10T00:00:00Z'), end: at('2026-10-10T12:00:00Z') }),
    ).toHaveLength(5);
  });

  test('時間軸の外の部分は切る', () => {
    const axis = { start: 0, end: 100 };
    expect(position(axis, { start: 25, end: 50 })).toEqual({ left: 25, width: 25 });
    expect(position(axis, { start: -10, end: 10 })).toEqual({ left: 0, width: 10 });
  });

  test('削られる部分は、予定の前と後ろに分けて返す', () => {
    expect(cutParts({ start: 0, end: 100 }, { start: 10, end: 60 })).toEqual([
      { start: 0, end: 10 },
      { start: 60, end: 100 },
    ]);
    expect(cutParts({ start: 0, end: 100 }, { start: 0, end: 100 })).toEqual([]);
  });
});
