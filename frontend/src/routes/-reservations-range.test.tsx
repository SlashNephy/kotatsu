import { cleanup, screen } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';

import { createDemoEnvironment, renderRoute } from '../test/route';
import { Route } from './reservations';

// 予約の一覧は、問い合わせる時間帯を履歴の項目に残す (#2146)。ほかのテストで実際の時計から決めた時間帯を引き継がないよう、
// 時計を止めるこのテストは別のファイル (別のモジュール) にする。

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

test('開いた時刻から 8 日間の、出している期間を示す (#2558)', async () => {
  // 2026-11-11 12:00 (日本時間)。
  const now = Date.UTC(2026, 10, 11, 3, 0);
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(now);
  await renderRoute(Route, '/reservations', '/reservations', createDemoEnvironment({}, { now }));

  expect(
    await screen.findByText('11/11(水) 12:00から11/19(木) 12:00までの予約を出しています'),
  ).toBeTruthy();
});
