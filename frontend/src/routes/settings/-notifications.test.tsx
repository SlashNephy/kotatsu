import { cleanup, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderRoute } from '../../test/route';
import { Route } from './notifications';

afterEach(cleanup);

describe('NotificationSettingsPage', () => {
  test('パンくずは、設定の一覧が左に出る広い画面では隠す', async () => {
    const environment = createTestEnvironment(() => undefined);
    await renderRoute(Route, '/settings/notifications', '/settings/notifications', environment);

    // jsdom の画面の幅は「広い画面」に入り、隠れているものは役割の名前では探せないので、ラベルで探す。
    const nav = screen.getByLabelText('パンくずリスト');
    expect(within(nav).getByRole('link', { name: '通知', hidden: true })).toBeTruthy();
    expect(nav.className).toContain('mantine-hidden-from-md');
  });
});
