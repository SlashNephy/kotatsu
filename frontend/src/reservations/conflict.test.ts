import { describe, expect, test } from 'vitest';

import {
  axisOf,
  cutParts,
  hasUnsaved,
  position,
  stackRows,
  ticksOf,
  toChanges,
  unsavedPriority,
  withDisabled,
  withPriority,
  withSaved,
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

  test('保存した優先度を元の値にし、保存する前の優先度に戻す変更は残す', () => {
    const drafts = withPriority(withPriority({}, 'a', 3, 0), 'b', 5, 1);
    const saved = withSaved(drafts, ['a']);
    expect(toChanges(saved)).toEqual(toChanges(drafts));
    expect(unsavedPriority(saved['a'])).toBeUndefined();
    expect(unsavedPriority(saved['b'])).toBe(5);

    const back = withPriority(saved, 'a', 0, 3);
    expect(unsavedPriority(back['a'])).toBe(0);
    expect(withPriority(back, 'a', 3, 3)).toEqual({ b: { priority: 5, saved: 1 } });
  });

  test('保存済みの優先度だけなら、保存していない変更はない', () => {
    const drafts = withPriority({}, 'a', 3, 0);
    expect(hasUnsaved({})).toBe(false);
    expect(hasUnsaved(drafts)).toBe(true);
    expect(hasUnsaved(withSaved(drafts, ['a']))).toBe(false);
    expect(hasUnsaved(withDisabled(withSaved(drafts, ['a']), 'a', true))).toBe(true);
  });

  test('無効にする予約の優先度は、保存しない', () => {
    const drafts = withDisabled(withPriority({}, 'a', 3, 0), 'a', true);
    expect(unsavedPriority(drafts['a'])).toBeUndefined();
    expect(unsavedPriority(undefined)).toBeUndefined();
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

  test('重なる区間は縦にずらし、空いた位置を使い回す', () => {
    expect(
      stackRows([
        { start: 0, end: 50 },
        { start: 40, end: 90 },
        { start: 50, end: 80 },
      ]),
    ).toEqual({ rows: [0, 1, 0], count: 2 });
    expect(stackRows([])).toEqual({ rows: [], count: 1 });
  });
});
