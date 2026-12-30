import { MantineProvider } from '@mantine/core';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { Suspense } from 'react';
import { RelayEnvironmentProvider } from 'react-relay';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import { createTestEnvironment } from '../test/route';
import { TunerServerDowntimes } from './TunerServerDowntimes';

const now = Date.parse('2026-12-30T03:00:20Z');

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'], now });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

type Downtime = { id: string; startAt: string; endAt: string };

// renderDowntimes は、サーバーの代わりに予定を持つ画面を出す。日時は、日本時間で入れる。
async function renderDowntimes(downtimes: Downtime[]) {
  const environment = createTestEnvironment((request, variables) => {
    if (request.name === 'TunerServerDowntimesAddMutation') {
      const { startAt, endAt } = variables as { startAt: string; endAt: string };
      const added = { id: `downtime-${downtimes.length}`, startAt, endAt };
      downtimes.push(added);

      return { data: { addTunerServerDowntime: { id: added.id } } };
    }
    if (request.name === 'TunerServerDowntimesRemoveMutation') {
      const id = variables['id'] as string;
      downtimes.splice(
        downtimes.findIndex((downtime) => downtime.id === id),
        1,
      );

      return { data: { removeTunerServerDowntime: id } };
    }

    return { data: { tunerServerDowntimes: [...downtimes] } };
  });
  render(
    <MantineProvider env="test">
      <RelayEnvironmentProvider environment={environment}>
        <Suspense fallback={null}>
          <TunerServerDowntimes />
        </Suspense>
      </RelayEnvironmentProvider>
    </MantineProvider>,
  );

  return { start: await screen.findByLabelText('開始'), end: screen.getByLabelText('終了') };
}

const addButton = () => screen.getByRole('button', { name: '追加' });

describe('TunerServerDowntimes', () => {
  test('今から 1 時間を初めの値にし、追加した予定を一覧に出し、削除できる', async () => {
    const downtimes: Downtime[] = [];
    const { end } = await renderDowntimes(downtimes);
    fireEvent.change(end, { target: { value: '2026-12-30T14:30' } });
    fireEvent.click(addButton());

    expect(await screen.findByText('12/30 12:00から12/30 14:30まで')).toBeDefined();
    expect(downtimes).toEqual([
      {
        id: 'downtime-0',
        startAt: '2026-12-30T03:00:00.000Z',
        endAt: '2026-12-30T05:30:00.000Z',
      },
    ]);

    fireEvent.click(
      screen.getByRole('button', {
        name: '12/30 12:00から12/30 14:30までのメンテナンスを削除',
      }),
    );
    await waitFor(() => expect(screen.queryByText('12/30 12:00から12/30 14:30まで')).toBeNull());
    expect(downtimes).toEqual([]);
  });

  test.each([
    {
      name: '終了が開始以前',
      start: '2026-12-30T12:00',
      end: '2026-12-30T12:00',
      error: /開始以前/,
    },
    {
      name: '24 時間を超える',
      start: '2026-12-30T12:00',
      end: '2026-12-31T12:01',
      error: /24 時間を/,
    },
    {
      name: '終了が過ぎた時刻',
      start: '2026-12-30T10:00',
      end: '2026-12-30T11:00',
      error: /過ぎた時刻/,
    },
  ])('$nameなら、理由を出して追加しない', async ({ start, end, error }) => {
    const downtimes: Downtime[] = [];
    const inputs = await renderDowntimes(downtimes);
    fireEvent.change(inputs.start, { target: { value: start } });
    fireEvent.change(inputs.end, { target: { value: end } });
    fireEvent.click(addButton());

    expect(await screen.findByText(error)).toBeDefined();
    expect(downtimes).toEqual([]);
  });
});
