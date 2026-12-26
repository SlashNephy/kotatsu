import { cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createDemoEnvironment, renderWithRouter } from '../test/route';
import { LiveServiceGuide } from './LiveServiceGuide';
import { LiveServiceList } from './LiveServiceList';
import { NowPlayingCard } from './NowPlayingCard';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('ライブ視聴の右のカラムの一覧', () => {
  test.each([
    { name: '局の一覧', list: <LiveServiceList serviceId="Service:1024" /> },
    {
      name: '見ている局の番組表',
      list: <LiveServiceGuide serviceId="Service:1024" height={400} />,
    },
  ])('$nameを読み込めなくても、外の映像を残し、再試行で読み直せる (#2814)', async ({ list }) => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    let failing = true;
    const environment = createDemoEnvironment((root) => {
      const guide = root.guide as (args: unknown) => unknown;

      return {
        guide: (args: unknown) => {
          if (failing) {
            throw new Error('internal error');
          }

          return guide(args);
        },
      };
    });
    await renderWithRouter(
      <>
        <p>映像</p>
        {list}
      </>,
      environment,
    );

    const retry = await screen.findByRole('button', { name: '再試行' });
    expect(screen.getByText('映像')).toBeTruthy();

    failing = false;
    fireEvent.click(retry);

    await vi.waitFor(() => expect(screen.queryByRole('alert')).toBeNull(), { timeout: 5000 });
    expect(screen.getByText('映像')).toBeTruthy();
  });
});

describe('終わりが未定の放送中の番組', () => {
  const startAt = '2026-10-10T12:00:00Z';

  test('局の一覧では、終わりの時刻の代わりに未定と書く', async () => {
    const environment = createDemoEnvironment((root) => {
      const guide = root.guide as (args: unknown) => { programs: object[] }[];

      return {
        guide: (args: unknown) =>
          guide(args).map((row) => ({
            ...row,
            // 終わりが未定の番組は、終わりが始まりと同じ時刻になっている。
            programs: row.programs
              .slice(0, 1)
              .map((program) => ({ ...program, startAt, endAt: startAt, endUndecided: true })),
          })),
      };
    });
    await renderWithRouter(<LiveServiceList serviceId="Service:1024" />, environment);

    expect((await screen.findAllByText(/21:00 〜 終了時刻未定/)).length).toBeGreaterThan(0);
    expect(screen.queryByText(/21:00 〜 21:00/)).toBeNull();
  });

  test('カードでは、終わりの時刻の代わりに未定と書き、長さを書かない', async () => {
    await renderWithRouter(
      <NowPlayingCard
        serviceId="Service:1024"
        serviceName="こたつ"
        serviceLogoUrl={null}
        program={{ name: '臨時ニュース', startAt, endAt: startAt, endUndecided: true }}
      />,
      createDemoEnvironment(),
    );

    expect(await screen.findByText('21:00 〜 終了時刻未定')).toBeTruthy();
  });
});
