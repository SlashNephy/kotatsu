import { cleanup, screen } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createDemoEnvironment, renderWithRouter } from '../test/route';
import { RecordingCard } from './RecordingCard';

afterEach(cleanup);

const minute = 60_000;

// barOf は、30 分前に始まった 60 分の番組を 3 分の位置まで見たときに、サムネイルの下端のバーが示す割合 (%)。
async function barOf(state: string, recordedMinutes: number | null) {
  const start = Date.now() - 30 * minute;
  const iso = (minutes: number) => new Date(start + minutes * minute).toISOString();
  await renderWithRouter(
    <RecordingCard
      recording={{
        id: 'Recording:1',
        name: 'こたつの番組',
        startAt: iso(0),
        endAt: iso(60),
        state,
        recordedFrom: iso(0),
        recordedUntil: recordedMinutes === null ? null : iso(recordedMinutes),
        watchPositionMs: 3 * minute,
        service: { name: 'こたつテレビ' },
      }}
    />,
    createDemoEnvironment(),
  );
  // バーは見た目の手がかりで、読み上げから隠している。
  const bar = await screen.findByRole('progressbar', { hidden: true });

  return Math.round(Number(bar.getAttribute('aria-valuenow')));
}

describe('RecordingCard のサムネイルのバー', () => {
  test('録画中は、途中まで見ていても、録った割合を示す', async () => {
    expect(await barOf('RECORDING', null)).toBe(50);
  });

  test('録画を終えていれば、見た割合を示す', async () => {
    expect(await barOf('COMPLETED', 30)).toBe(10);
  });
});
