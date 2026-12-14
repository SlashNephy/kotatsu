import { MantineProvider } from '@mantine/core';
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import '../i18n';
import { JikkyoStatusBar } from './JikkyoPanel';

afterEach(cleanup);

describe('JikkyoStatusBar', () => {
  test('つながっている間は、チャンネルとつながり具合に並べて勢いを出す', () => {
    render(
      <MantineProvider env="test">
        <JikkyoStatusBar channelId="jk4" status={{ kind: 'connected' }} force={123} />
      </MantineProvider>,
    );

    expect(screen.getByRole('status').textContent).toBe('NX-Jikkyo: jk4接続済み');
    expect(screen.getByText('勢い 123')).toBeTruthy();
  });

  test('切れている間は、つなぎ直すまでの秒を出し、勢いは出さない', () => {
    render(
      <MantineProvider env="test">
        <JikkyoStatusBar
          channelId="jk4"
          status={{ kind: 'disconnected', reason: 'closed', retryIn: 5 }}
          force={123}
        />
      </MantineProvider>,
    );

    expect(screen.getByRole('status').textContent).toBe('NX-Jikkyo: jk45秒後に再接続');
    expect(screen.queryByText('勢い 123')).toBeNull();
  });
});
