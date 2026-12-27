import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { commitLocalUpdate, type Environment } from 'relay-runtime';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createTestEnvironment, renderRoute } from '../../test/route';
import { Route } from './retention';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function settingsResponse(role = 'ADMIN') {
  return {
    data: {
      viewer: { id: 'User:1', role },
      systemSettings: {
        archiveRetentionDays: 30,
        notificationRetentionDays: 90,
        watchProgressRetentionDays: 365,
        networkActivityRetentionDays: 7,
        auditRetentionDays: 365,
        auditClientInfoRetentionDays: 90,
        updatedAt: '2026-11-11T00:00:00Z',
      },
    },
  };
}

// readAgain は、ほかの管理者が保存した値を読み直したことにして、ストアの過去の番組を残す日数を days にする。
function readAgain(environment: Environment, days: number) {
  act(() =>
    commitLocalUpdate(environment, (store) => {
      store.getRoot().getLinkedRecord('systemSettings')?.setValue(days, 'archiveRetentionDays');
    }),
  );
}

// field は、保持期間の入力のうち、画面の順 (過去の番組、通知、再生位置、ネットワークの記録、監査ログ) で index 番目を返す。
function field(index: number): HTMLElement {
  const input = screen.getAllByRole('textbox', { name: '保持期間（日）' })[index];
  if (input === undefined) {
    throw new Error(`retention field ${index} not found`);
  }

  return input;
}

// 保持期間は全員が読めるので、サーバーは画面の問い合わせを拒否しない。変えられるのは管理者だけ。
describe('管理者でないユーザー', () => {
  test.each(['MEMBER', 'VIEWER'])(
    '%s が URL を直接開くと、入力欄を出さずに、管理者だけが使えることを示す',
    async (role) => {
      const environment = createTestEnvironment(() => settingsResponse(role));
      await renderRoute(Route, '/admin/retention', '/admin/retention', environment);

      expect(await screen.findByText('この画面は管理者だけが使えます')).toBeDefined();
      expect(screen.queryByRole('textbox')).toBeNull();
    },
  );
});

describe('保持期間 (#1452)', () => {
  test('触っていない欄は、読み直した値に合わせる', async () => {
    const environment = createTestEnvironment(() => settingsResponse());
    await renderRoute(Route, '/admin/retention', '/admin/retention', environment);
    await screen.findAllByRole('textbox', { name: '保持期間（日）' });
    expect(field(0)).toHaveProperty('value', '30');

    readAgain(environment, 60);

    expect(field(0)).toHaveProperty('value', '60');
  });

  test('書きかけの欄は、読み直しても捨てない', async () => {
    const environment = createTestEnvironment(() => settingsResponse());
    await renderRoute(Route, '/admin/retention', '/admin/retention', environment);
    await screen.findAllByRole('textbox', { name: '保持期間（日）' });
    fireEvent.change(field(1), { target: { value: '120' } });

    readAgain(environment, 60);

    expect(field(1)).toHaveProperty('value', '120');
    expect(field(0)).toHaveProperty('value', '60');
  });

  test('欄を離れたら、その欄だけを保存し、通知する (#1740)', async () => {
    const sent: unknown[] = [];
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'retentionMutation') {
        sent.push(variables.input);

        return { data: { updateSystemSettings: { updatedAt: '2026-11-11T00:00:01Z' } } };
      }

      return settingsResponse();
    });
    await renderRoute(Route, '/admin/retention', '/admin/retention', environment);
    await screen.findAllByRole('textbox', { name: '保持期間（日）' });
    fireEvent.change(field(1), { target: { value: '120' } });
    expect(sent).toEqual([]);

    await act(async () => fireEvent.blur(field(1)));

    expect((await screen.findByRole('status')).textContent).toContain('保存しました');
    expect(sent).toEqual([{ notificationRetentionDays: 120 }]);
  });

  test('値を変えずに欄を離れても、保存も通知もしない (#1740)', async () => {
    const sent: unknown[] = [];
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'retentionMutation') {
        sent.push(variables.input);
      }

      return settingsResponse();
    });
    await renderRoute(Route, '/admin/retention', '/admin/retention', environment);
    await screen.findAllByRole('textbox', { name: '保持期間（日）' });

    await act(async () => fireEvent.blur(field(0)));

    expect(sent).toEqual([]);
    expect(screen.queryByRole('status')).toBeNull();
  });

  test('空にした欄は、理由を出して保存しない (#1740)', async () => {
    const sent: unknown[] = [];
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'retentionMutation') {
        sent.push(variables.input);
      }

      return settingsResponse();
    });
    await renderRoute(Route, '/admin/retention', '/admin/retention', environment);
    await screen.findAllByRole('textbox', { name: '保持期間（日）' });
    fireEvent.change(field(3), { target: { value: '' } });

    await act(async () => fireEvent.keyDown(field(3), { key: 'Enter' }));

    expect(screen.getByText('空のままでは保存できません。値を入力してください')).toBeDefined();
    expect(sent).toEqual([]);
  });
});

// 監査ログの保持期間は、設定ファイルから画面に移した (#1869)。
describe('監査ログの保持期間 (#1869)', () => {
  test.each([
    {
      name: '監査ログの保持期間',
      label: '保持期間（日）',
      index: 4,
      value: '30',
      want: { auditRetentionDays: 30 },
    },
    {
      name: 'IP アドレスと User-Agent の保持期間',
      label: 'IPアドレスとUser-Agentの保持期間（日）',
      index: 0,
      value: '7',
      want: { auditClientInfoRetentionDays: 7 },
    },
  ])('$name を入れて欄を離れると、その日数だけを送る', async ({ label, index, value, want }) => {
    const sent: unknown[] = [];
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'retentionMutation') {
        sent.push(variables.input);

        return { data: { updateSystemSettings: { updatedAt: '2026-11-11T00:00:01Z' } } };
      }

      return settingsResponse();
    });
    await renderRoute(Route, '/admin/retention', '/admin/retention', environment);
    const input = (await screen.findAllByRole('textbox', { name: label }))[index];
    if (input === undefined) {
      throw new Error(`${label} not found`);
    }
    fireEvent.change(input, { target: { value } });

    await act(async () => fireEvent.blur(input));
    await screen.findByRole('status');

    expect(sent).toEqual([want]);
  });

  test('監査ログは無期限にできないので、0 は理由を出して保存しない', async () => {
    const sent: unknown[] = [];
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'retentionMutation') {
        sent.push(variables.input);
      }

      return settingsResponse();
    });
    await renderRoute(Route, '/admin/retention', '/admin/retention', environment);
    const input = await screen.findByRole('textbox', {
      name: 'IPアドレスとUser-Agentの保持期間（日）',
    });
    fireEvent.change(input, { target: { value: '0' } });

    await act(async () => fireEvent.blur(input));

    expect(screen.getByText('値が小さすぎます。1〜3650 の整数を入力してください')).toBeDefined();
    expect(sent).toEqual([]);
  });
});
