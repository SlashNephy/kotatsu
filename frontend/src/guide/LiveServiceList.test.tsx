import { cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createDemoEnvironment, renderWithRouter } from '../test/route';
import { LiveServiceGuide } from './LiveServiceGuide';
import { LiveServiceList } from './LiveServiceList';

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
