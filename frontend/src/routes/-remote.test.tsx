import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createDemoEnvironment, renderRoute } from '../test/route';
import { Route } from './remote';

afterEach(cleanup);

// openRemote は、ほかの端末が録画を 600 秒の位置で止めているときの、リモコンの画面を開き、送った操作を返す。
async function openRemote() {
  const sent: { type: string; position?: number | null }[] = [];
  const at = new Date().toISOString();
  await renderRoute(
    Route,
    '/remote',
    '/remote',
    createDemoEnvironment({
      players: () => [
        {
          id: 'Player:1',
          current: false,
          userAgent: 'test',
          startedAt: at,
          lastSeenAt: at,
          state: {
            kind: 'RECORDING',
            target: 'x',
            title: null,
            paused: true,
            position: 600,
            duration: 3600,
            volume: 1,
            muted: false,
            audios: [],
            audio: null,
            dataBroadcast: false,
            keyGroups: [],
          },
        },
      ],
      sendPlayerCommand: ({ command }: { command: (typeof sent)[number] }) => {
        sent.push(command);

        return true;
      },
    }),
  );

  return sent;
}

describe('RemotePage', () => {
  test('30 秒進むを続けて 2 回押したら、60 秒進む', async () => {
    const sent = await openRemote();
    const forward = await screen.findByRole('button', { name: /30 ?秒進/ });
    await act(async () => void fireEvent.click(forward));
    expect(sent.map(({ position }) => position)).toEqual([630]);

    await act(async () => void fireEvent.click(forward));

    expect(sent.map(({ position }) => position)).toEqual([630, 660]);
  });

  test('シークバーで移った後に 30 秒進むを押したら、移った先から 30 秒進む', async () => {
    const sent = await openRemote();
    const slider = await screen.findByRole('slider', { name: '再生位置' });
    // Home キーで、先頭 (0 秒) へ移る。
    await act(async () => void fireEvent.keyDown(slider, { key: 'Home', code: 'Home' }));
    await act(async () => void fireEvent.keyUp(slider, { key: 'Home', code: 'Home' }));
    expect(sent.at(-1)?.position).toBe(0);
    expect(slider.getAttribute('aria-valuenow')).toBe('0');

    await act(async () => void fireEvent.click(screen.getByRole('button', { name: /30 ?秒進/ })));

    expect(sent.at(-1)?.position).toBe(30);
  });
});
