import { MantineProvider } from '@mantine/core';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import '../i18n';
import { JikkyoPanel, JikkyoStatusBar } from './JikkyoPanel';

afterEach(cleanup);

describe('JikkyoPanel', () => {
  test.each([
    { name: '待つ間に打った次のコメントは残す', typed: '2 つ目の途中', want: '2 つ目の途中' },
    { name: '何も打っていなければ、欄を空にする', typed: null, want: '' },
  ])('投稿の返事が来たとき、$name', async ({ typed, want }) => {
    let finish = () => {};
    render(
      <MantineProvider env="test">
        <JikkyoPanel
          channelName="こたつテレビ"
          status={{ kind: 'connected' }}
          onPost={() =>
            new Promise<void>((resolve) => {
              finish = resolve;
            })
          }
        />
      </MantineProvider>,
    );
    const input = screen.getByRole<HTMLInputElement>('textbox');
    fireEvent.change(input, { target: { value: ' 1 つ目 ' } });
    fireEvent.click(screen.getByRole('button'));
    if (typed !== null) {
      fireEvent.change(input, { target: { value: typed } });
    }

    await act(async () => finish());

    expect(input.value).toBe(want);
  });
});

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
