import { describe, expect, test } from 'vitest';

import { emptyConditions, type ConditionsForm } from '../conditions/form';
import { relaxationsOf } from './relaxations';

const keyword = (text: string) => ({
  text,
  regexp: false,
  caseSensitive: false,
  fields: ['NAME' as const],
});

const form = (patch: Partial<ConditionsForm>): ConditionsForm => ({
  ...emptyConditions(),
  ...patch,
});

const kinds = (patch: Partial<ConditionsForm>, title: string | null = null) =>
  relaxationsOf(form(patch), title).map(({ kind }) => kind);

const saturdays = [{ weekdays: [6], startMinute: 1080, durationMinutes: 90 }];

describe('relaxationsOf', () => {
  test('付いている条件だけを、1 つずつゆるめる', () => {
    expect(kinds({ keywords: [keyword('こたつ')], timeRanges: saturdays })).toEqual(['time']);
    expect(kinds({ keywords: [keyword('こたつ')], channelTypes: ['GR'] })).toEqual(['service']);
    expect(
      kinds(
        { keywords: [keyword('こたつ')], services: ['Service:1'], timeRanges: saturdays },
        '別',
      ),
    ).toEqual(['time', 'service', 'title']);
  });

  test('キーワードのないルールには、候補を返さない', () => {
    expect(kinds({ services: ['Service:1'], timeRanges: saturdays })).toEqual([]);
    expect(kinds({ services: ['Service:1'], timeRanges: saturdays }, 'こたつ探偵')).toEqual([]);
  });

  test('作品名が今のキーワードと同じなら、候補にしない', () => {
    expect(kinds({ keywords: [keyword('こたつ探偵')] }, 'こたつ探偵')).toEqual([]);
    expect(kinds({ keywords: [keyword('こたつ探偵')], keywordMatch: 'ANY' }, 'こたつ探偵')).toEqual(
      [],
    );
    expect(
      kinds(
        { keywords: [{ ...keyword('こたつ探偵'), fields: ['NAME', 'DESCRIPTION'] }] },
        'こたつ探偵',
      ),
    ).toEqual([]);
  });

  test('局を外しても、除外するサービスは残す', () => {
    const [relaxed] = relaxationsOf(
      form({ keywords: [keyword('こたつ')], channelTypes: ['GR'], excludeServices: ['Service:2'] }),
      null,
    );
    expect(relaxed?.patch).not.toHaveProperty('excludeServices');
  });
});
