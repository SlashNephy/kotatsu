import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import type { Variables } from 'relay-runtime';
import { useSyncExternalStore } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createTestEnvironment, renderRoute } from '../../test/route';
import { Route } from './audit';

// changes は、変更の通知を受けて画面が読み直した回数を、テストから増やすためのもの。
const changes = vi.hoisted(() => {
  const listeners = new Set<() => void>();

  return {
    count: 0,
    subscribe: (listener: () => void) => {
      listeners.add(listener);

      return () => listeners.delete(listener);
    },
    add() {
      this.count++;
      for (const listener of listeners) {
        listener();
      }
    },
  };
});
vi.mock('../../changes/DataChanges', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../changes/DataChanges')>()),
  useDataChanges: () => useSyncExternalStore(changes.subscribe, () => changes.count),
}));

afterEach(() => {
  cleanup();
});

// serve は、記録のない監査ログを返し、読んだときの絞り込みを filters に残す環境を作る。
function serve() {
  const filters: Variables[] = [];
  const environment = createTestEnvironment((request, variables) => {
    if (request.name === 'auditQuery') {
      filters.push(variables.filter as Variables);

      return {
        data: {
          auditEvents: { edges: [], pageInfo: { hasNextPage: false, endCursor: null } },
          users: [],
        },
      };
    }

    return { data: {} };
  });

  return { environment, filters };
}

// actionInput は、操作の種類で絞る欄。
function actionInput(): HTMLInputElement {
  return screen.getByRole('textbox', { name: '操作の種類' });
}

describe('AuditPage (#2146)', () => {
  test('URL の絞り込みで読み、入力にも出す', async () => {
    const { environment, filters } = serve();
    await renderRoute(Route, '/admin/audit', '/admin/audit?action=rule.', environment);

    expect(actionInput().value).toBe('rule.');
    expect(filters.at(-1)).toEqual({ actionPrefix: 'rule.', actorUserId: null });
  });

  test('絞り込むボタンで、URL を置き換える', async () => {
    const { environment, filters } = serve();
    const { router } = await renderRoute(Route, '/admin/audit', '/admin/audit', environment);
    const historyLength = router.history.length;

    fireEvent.change(actionInput(), { target: { value: ' user. ' } });
    // 入力の途中では、絞り込みを変えない。
    expect(router.state.location.search).toEqual({});

    fireEvent.click(screen.getByRole('button', { name: '絞り込む' }));

    await waitFor(() => expect(router.state.location.search).toEqual({ action: 'user.' }));
    await waitFor(() =>
      expect(filters.at(-1)).toEqual({ actionPrefix: 'user.', actorUserId: null }),
    );
    expect(router.history.length).toBe(historyLength);
  });

  test('入力の外で URL の絞り込みが変わったら、入力を合わせる', async () => {
    const { environment } = serve();
    const { router } = await renderRoute(
      Route,
      '/admin/audit',
      '/admin/audit?action=rule.',
      environment,
    );

    await act(() => router.navigate({ to: '/admin/audit', search: {} }));

    expect(actionInput().value).toBe('');
  });

  test('続きの読み込みに失敗した後、絞り込みを変えて読めたら、失敗の表示を消す', async () => {
    const event = (id: string, action: string) => ({
      node: {
        __typename: 'AuditEvent',
        id,
        occurredAt: '2026-12-01T12:00:00Z',
        action,
        targetType: 'rule',
        targetId: null,
        summary: '{}',
        sourceIp: null,
        userAgent: null,
        actor: { type: 'system', role: 'neko', user: null },
      },
      cursor: id,
    });
    const environment = createTestEnvironment((_, variables) => {
      if (variables.after != null) {
        return new Error('failed');
      }
      const filtered = (variables.filter as { actionPrefix: string | null }).actionPrefix !== null;

      return {
        data: {
          auditEvents: {
            edges: [
              filtered
                ? event('AuditEvent:2', 'user.create')
                : event('AuditEvent:1', 'rule.create'),
            ],
            pageInfo: { hasNextPage: !filtered, endCursor: filtered ? null : 'AuditEvent:1' },
          },
          users: [],
        },
      };
    });
    await renderRoute(Route, '/admin/audit', '/admin/audit', environment);
    await screen.findByText('rule.create');
    fireEvent.click(screen.getByRole('button', { name: 'さらに読み込む' }));
    await screen.findByRole('alert');

    fireEvent.change(actionInput(), { target: { value: 'user.' } });
    fireEvent.click(screen.getByRole('button', { name: '絞り込む' }));

    await screen.findByText('user.create');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  test('続きの読み込みに失敗した後、記録が増えて最初のページを読み直したら、失敗の表示を消す', async () => {
    let reads = 0;
    const environment = createTestEnvironment((_, variables) => {
      if (variables.after != null) {
        return new Error('failed');
      }
      reads++;

      return {
        data: {
          auditEvents: { edges: [], pageInfo: { hasNextPage: true, endCursor: 'AuditEvent:1' } },
          users: [],
        },
      };
    });
    await renderRoute(Route, '/admin/audit', '/admin/audit', environment);
    fireEvent.click(await screen.findByRole('button', { name: 'さらに読み込む' }));
    const failure = '続きを読み込めませんでした。時間をおいてやり直してください。';
    await screen.findByText(failure);

    const before = reads;
    act(() => changes.add());

    await waitFor(() => expect(reads).toBe(before + 1));
    expect(screen.queryByText(failure)).toBeNull();
  });
});
