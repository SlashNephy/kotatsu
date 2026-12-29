import { cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { defaultTimeZone, setTimeZone, timeZone } from '../../futon/timeZone';
import type { OfflineMeta } from '../../offline/offline';
import { useOfflineRecordings } from '../../offline/store';
import { createDemoEnvironment, renderRoute } from '../../test/route';
import { Route } from './index';

vi.mock('../../offline/store', () => ({
  useOfflineRecordings: vi.fn(),
  cancelSave: vi.fn(),
  removeOfflineRecording: vi.fn(),
}));

afterEach(() => {
  cleanup();
  setTimeZone(defaultTimeZone);
});

// saved は、保存したときのタイムゾーン timeZone と、放送の始まり startAt を持つ、保存した録画。
function saved(id: string, name: string, startAt: string, timeZone: string): OfflineMeta {
  return {
    version: 1,
    id,
    name,
    serviceName: 'こたつテレビ',
    startAt,
    endAt: startAt,
    recordedFrom: startAt,
    recordedUntil: startAt,
    gaps: [],
    size: 1024,
    jikkyo: false,
    timeZone,
    savedAt: startAt,
  };
}

describe('OfflinePage', () => {
  test('録画ごとに保存したときのタイムゾーンで日時を書き、オンラインの画面のタイムゾーンは変えない (#2331)', async () => {
    // サーバーの今のタイムゾーン。保存した後に変えたものとする。
    setTimeZone('America/New_York');
    vi.mocked(useOfflineRecordings).mockReturnValue({
      saved: [
        saved('Recording:1', 'みかんの時間', '2026-11-28T12:00:00Z', 'Asia/Tokyo'),
        saved('Recording:2', 'こたつの時間', '2026-11-27T12:00:00Z', 'Europe/London'),
      ],
      states: new Map(),
      persisted: true,
    });

    await renderRoute(Route, '/offline/', '/offline', createDemoEnvironment());

    expect(screen.getByText(/2026\/11\/28\(土\) 21:00/)).toBeTruthy();
    expect(screen.getByText(/2026\/11\/27\(金\) 12:00/)).toBeTruthy();
    expect(timeZone()).toBe('America/New_York');
  });

  test('録画ごとに「オフライン再生」を置き、「端末から削除」はメニューに入れる', async () => {
    vi.mocked(useOfflineRecordings).mockReturnValue({
      saved: [saved('Recording:1', 'みかんの時間', '2026-11-28T12:00:00Z', 'Asia/Tokyo')],
      states: new Map(),
      persisted: true,
    });

    await renderRoute(Route, '/offline/', '/offline', createDemoEnvironment());

    expect(screen.getByRole('link', { name: 'オフライン再生' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'みかんの時間の操作' }));
    expect(await screen.findByRole('menuitem', { name: '端末から削除' })).toBeTruthy();
  });
});
