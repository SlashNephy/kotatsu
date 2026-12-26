import { cleanup, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderRoute } from '../test/route';
import { Route } from './network-activity';

afterEach(() => {
  cleanup();
});

describe('NetworkActivityPage', () => {
  test('通信の記録を読み込めなかったら、読み込めなかったと伝える', async () => {
    const environment = createTestEnvironment((request) =>
      request.name === 'networkActivityQuery' ? new Error('failed') : undefined,
    );
    await renderRoute(Route, '/network-activity', '/network-activity', environment);

    const alert = within(await screen.findByRole('alert'));
    expect(alert.getByText('読み込めませんでした。時間をおいてやり直してください。')).toBeTruthy();
    expect(alert.getByRole('button', { name: '再試行' })).toBeTruthy();
  });

  test('設定のメニューへ戻るパンくずを置き、設定の一覧が左に出る広い画面では隠す', async () => {
    const environment = createTestEnvironment(() => undefined);
    await renderRoute(Route, '/network-activity', '/network-activity', environment);

    // jsdom の画面の幅は「広い画面」に入り、隠れているものは役割の名前では探せないので、ラベルで探す。
    const nav = screen.getByLabelText('パンくずリスト');
    const link = within(nav).getByRole('link', { name: '設定', hidden: true });
    expect(link.getAttribute('href')).toBe('/settings');
    expect(nav.className).toContain('mantine-hidden-from-md');
  });
});
