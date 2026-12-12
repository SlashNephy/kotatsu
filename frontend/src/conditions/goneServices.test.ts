import { describe, expect, test } from 'vitest';

import type { ServiceOption } from './ConditionsFields';
import { withSelectedServices } from './goneServices';

function service(id: string, gone = false): ServiceOption {
  return { id, name: id, logoUrl: null, serviceId: 1, channelType: { displayName: 'BS' }, gone };
}

describe('withSelectedServices', () => {
  const listed = [service('listed')];

  test.each([
    { name: '上流から消えたサービス (#1973)', selected: service('gone', true) },
    // 非表示のサービスと、管理者が無効にした種別のサービスは、消えていなくても一覧に無い (設計書 3.1)。
    { name: '一覧に無い、消えていないサービス', selected: service('disabled') },
  ])('選んでいる$nameを、名前で出せるよう選択肢に足す', ({ selected }) => {
    const options = withSelectedServices(listed, { services: [selected], excludeServices: [] });

    expect(options.map((option) => option.id)).toEqual(['listed', selected.id]);
  });

  test('一覧にあるサービスは、二重に足さない', () => {
    const options = withSelectedServices(listed, {
      services: [service('listed')],
      excludeServices: [service('listed')],
    });

    expect(options).toBe(listed);
  });
});
