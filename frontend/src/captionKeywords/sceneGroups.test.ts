import { describe, expect, test } from 'vitest';

import { groupScenes, scenesLimited } from './sceneGroups';

const recorded = (id: string, recording: string, keyword = 'k1', source = 'ARIB') => ({
  id,
  source,
  keyword: { id: keyword },
  recording: { id: recording },
  timeshiftProgram: null,
});

const buffered = (id: string, service: string, startAt: string) => ({
  id,
  source: 'ARIB',
  keyword: { id: 'k1' },
  recording: null,
  timeshiftProgram: { startAt, service: { id: service } },
});

const shape = (
  scenes: Parameters<
    typeof groupScenes<ReturnType<typeof buffered> | ReturnType<typeof recorded>>
  >[0],
) => groupScenes(scenes).map((group) => group.scenes.map((scene) => scene.id));

describe('groupScenes', () => {
  test('場面がなければ、まとまりもない', () => {
    expect(shape([])).toEqual([]);
  });

  test('交互に並んだ場面も、録画ごとに、渡した順のまままとめる', () => {
    expect(
      shape([recorded('4', 'a'), recorded('3', 'b'), recorded('2', 'a'), recorded('1', 'b')]),
    ).toEqual([
      ['4', '2'],
      ['3', '1'],
    ]);
  });

  test('タイムシフトは、放送局と番組の始まりの両方が同じ場面だけをまとめる', () => {
    expect(
      shape([
        buffered('4', 's1', '2026-01-01T10:00:00Z'),
        buffered('3', 's2', '2026-01-01T10:00:00Z'),
        buffered('2', 's1', '2026-01-01T10:00:00Z'),
        buffered('1', 's1', '2026-01-01T09:00:00Z'),
      ]),
    ).toEqual([['4', '2'], ['3'], ['1']]);
  });

  test('録画も番組もない場面は除く', () => {
    expect(
      groupScenes([
        { source: 'ARIB', keyword: { id: 'k1' }, recording: null, timeshiftProgram: null },
      ]),
    ).toEqual([]);
  });
});

describe('scenesLimited', () => {
  const many = (count: number, keyword = 'k1', source = 'ARIB') =>
    Array.from({ length: count }, (_, index) => recorded(`${index}`, 'a', keyword, source));

  test('1 つの字幕キーワードの場面が 20 件あれば、上限に達している', () => {
    expect(scenesLimited(many(19))).toBe(false);
    expect(scenesLimited(many(20))).toBe(true);
  });

  test('字幕キーワードと字幕の種類を分けて数える', () => {
    expect(scenesLimited([...many(19), ...many(19, 'k2'), ...many(19, 'k1', 'AUTO')])).toBe(false);
  });

  test('タイムシフトの場面は数えない', () => {
    expect(
      scenesLimited(
        Array.from({ length: 30 }, (_, index) =>
          buffered(`${index}`, 's1', '2026-01-01T10:00:00Z'),
        ),
      ),
    ).toBe(false);
  });
});
