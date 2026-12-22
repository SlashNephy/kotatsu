import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { GraphQLResponse } from 'relay-runtime';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderRoute } from '../../test/route';
import { Route } from './notifications';

afterEach(cleanup);

// serve は、録画の開始の通知だけを持つ設定を返す環境を作る。保存の応答は、answers の関数を呼ぶまで待たせる。
// sent は、サーバーに送った変更。
function serve() {
  const sent: unknown[] = [];
  const answers: ((response: GraphQLResponse | Error) => void)[] = [];
  const environment = createTestEnvironment((request, variables) => {
    if (request.name === 'notificationsPreferenceMutation') {
      sent.push(variables.input);

      return new Promise<GraphQLResponse | Error>((resolve) => {
        answers.push(resolve);
      });
    }

    return {
      data: {
        viewer: { id: 'User:1', role: 'MEMBER' },
        webPushPublicKey: 'key',
        webPushSubscriptions: [],
        notificationPreferences: [
          { kind: 'RECORDING_STARTED', inApp: true, webPush: false, ruleReservations: true },
        ],
        watchReminderSettings: { minutesBefore: 5 },
      },
    };
  });

  return { environment, sent, answers };
}

describe('NotificationSettingsPage', () => {
  test('パンくずは、設定の一覧が左に出る広い画面では隠す', async () => {
    const { environment } = serve();
    await renderRoute(Route, '/settings/notifications', '/settings/notifications', environment);

    // jsdom の画面の幅は「広い画面」に入り、隠れているものは役割の名前では探せないので、ラベルで探す。
    const nav = screen.getByLabelText('パンくずリスト');
    expect(within(nav).getByRole('link', { name: '通知', hidden: true })).toBeTruthy();
    expect(nav.className).toContain('mantine-hidden-from-md');
  });

  test('続けて変えたら、前の保存が終わるのを待ち、前に変えた値も含めて送る', async () => {
    const { environment, sent, answers } = serve();
    await renderRoute(Route, '/settings/notifications', '/settings/notifications', environment);
    const inApp = await screen.findByRole<HTMLInputElement>('switch', {
      name: '録画を始めた 画面内',
    });
    const webPush = screen.getByRole<HTMLInputElement>('switch', { name: '録画を始めた Web Push' });

    await act(async () => fireEvent.click(inApp));
    await act(async () => fireEvent.click(webPush));

    // 前の保存を待つ間は送らないが、変えた値はすぐに出す。
    const first = {
      kind: 'RECORDING_STARTED',
      inApp: false,
      webPush: false,
      ruleReservations: true,
    };
    expect(sent).toEqual([first]);
    expect(inApp.checked).toBe(false);
    expect(webPush.checked).toBe(true);

    await act(async () => answers[0]?.({ data: { updateNotificationPreference: first } }));

    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]).toEqual({ ...first, webPush: true });
    expect(inApp.checked).toBe(false);
    expect(webPush.checked).toBe(true);
  });

  test('保存できなかったら、変える前の値に戻して通知する', async () => {
    const { environment, answers } = serve();
    await renderRoute(Route, '/settings/notifications', '/settings/notifications', environment);
    const inApp = await screen.findByRole<HTMLInputElement>('switch', {
      name: '録画を始めた 画面内',
    });
    await act(async () => fireEvent.click(inApp));

    await act(async () => answers[0]?.(new Error('failed')));

    expect((await screen.findByRole('alert')).textContent).toContain('保存できませんでした');
    await waitFor(() => expect(inApp.checked).toBe(true));
  });
});
