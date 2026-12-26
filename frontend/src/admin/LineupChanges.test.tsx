import { cleanup, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { isLineupAlertDismissed } from '../notifications/lineupAlerts';
import { createTestEnvironment, renderWithRouter } from '../test/route';
import { LineupChanges } from './LineupChanges';

afterEach(cleanup);

// serve は、チャンネルの変更の通知 alerts を、新しい順に持つサーバーの代わりをする。既読にするよう求められたら、alerts を既読にする。
// marks が false なら、求められても未読のまま残し、fails が true なら、失敗を返す。sent は、既読にするよう求められた通知。
function serve(alerts: { id: string; readAt: string | null }[], { marks = true, fails = false }) {
  const sent: string[][] = [];
  const environment = createTestEnvironment((request, variables) => {
    if (request.name === 'LineupChangesMarkReadMutation') {
      const ids = variables.ids as string[];
      sent.push(ids);
      if (fails) {
        return new Error('failed');
      }
      for (const alert of alerts) {
        if (marks && ids.includes(alert.id)) {
          alert.readAt = '2026-12-22T00:00:00Z';
        }
      }

      return { data: { markNotificationsRead: ids.length } };
    }
    // お知らせの query は未読を 5 件まで、一覧の query は既読も含めて 10 件まで返す。
    const banner = request.name === 'LineupBannerQuery';
    const nodes = alerts
      .filter((alert) => !banner || alert.readAt === null)
      .slice(0, banner ? 5 : 10);

    return {
      data: {
        notifications: {
          edges: nodes.map((alert) => ({
            node: {
              id: alert.id,
              message: `局のラインナップの変更 ${alert.id}`,
              occurredAt: '2026-12-21T00:00:00Z',
              readAt: alert.readAt,
            },
          })),
        },
      },
    };
  });

  return { environment, sent };
}

// alertsOf は、prefix で始まる ID の通知を、新しい順に count 件作る。新しいほうから read 件は既読にする。
const alertsOf = (prefix: string, count: number, read = 0) =>
  Array.from({ length: count }, (_, index) => ({
    id: `${prefix}-${index + 1}`,
    readAt: index < read ? '2026-12-20T00:00:00Z' : null,
  }));

describe('LineupChanges', () => {
  test('一覧に並ばない古い未読の通知も、開いたら既読にし、お知らせを消す', async () => {
    const alerts = alertsOf('many', 17);
    const { environment } = serve(alerts, {});
    await renderWithRouter(<LineupChanges />, environment);

    expect(await screen.findAllByText(/局のラインナップの変更/)).toHaveLength(10);
    await waitFor(() => expect(alerts.filter((alert) => alert.readAt === null)).toEqual([]));
    expect(alerts.every((alert) => isLineupAlertDismissed(alert.id))).toBe(true);
  });

  test('一覧の通知がどれも既読でも、残っている古い未読の通知を既読にする', async () => {
    const alerts = alertsOf('older', 12, 10);
    const { environment, sent } = serve(alerts, {});
    await renderWithRouter(<LineupChanges />, environment);

    await waitFor(() => expect(sent).toEqual([['older-11', 'older-12']]));
  });

  test('既読にした通知がまた返ったら、繰り返さない', async () => {
    const { environment, sent } = serve(alertsOf('stuck', 3), { marks: false });
    await renderWithRouter(<LineupChanges />, environment);

    expect(await screen.findAllByText(/局のラインナップの変更/)).toHaveLength(3);
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent).toEqual([['stuck-1', 'stuck-2', 'stuck-3']]);
  });

  test('既読にできなかったら、伝える', async () => {
    const { environment } = serve(alertsOf('failed', 1), { fails: true });
    await renderWithRouter(<LineupChanges />, environment);

    expect((await screen.findByRole('alert')).textContent).toBe(
      '既読にできませんでした。時間をおいてやり直してください。',
    );
  });
});
