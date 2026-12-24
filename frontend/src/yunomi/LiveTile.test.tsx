import { act, cleanup, fireEvent, screen, within } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { Route } from '../routes/live/multi';
import { createDemoEnvironment, renderRoute } from '../test/route';

vi.mock('./capabilities', () => ({
  detectCapabilities: () => ({
    convert: true,
    hls: false,
    hevc: false,
    hevcUhd: false,
    decode: false,
  }),
}));

// 映像のプレイヤーは、読んでいるかどうかと、映像に重ねるものだけを描き、押すと接続が切れたことを通知するものに替える。
vi.mock('./TsPlayer', () => ({
  TsPlayer: ({
    url,
    onError,
    overlay,
  }: {
    url: string | null;
    onError: () => void;
    overlay: ReactNode;
  }) => (
    <>
      <button type="button" onClick={onError}>
        {url === null ? '読んでいない' : '読んでいる'}
      </button>
      {overlay}
    </>
  ),
}));

const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

// openTiles は、2 局を並べた画面を開き、枚を並び順に返す。初めにアクティブなのは 1 枚目。
async function openTiles() {
  await renderRoute(
    Route,
    '/live/multi',
    '/live/multi?services=Service:1024,Service:1032',
    createDemoEnvironment(),
  );
  const players = await screen.findAllByRole('button', { name: '読んでいる' });
  expect(players).toHaveLength(2);
  vi.useFakeTimers({ shouldAdvanceTime: true });

  return screen
    .getAllByRole('button', { name: 'この枚を外す' })
    .map((button) => button.closest<HTMLElement>('[data-testid="live-tile"]')!);
}

// disconnect は枚の視聴を切る。1 回目は、通知を出さずにすぐつなぎ直すので、もう一度切る。
async function disconnect(tile: HTMLElement) {
  for (let i = 0; i < 2; i++) {
    fireEvent.click(within(tile).getByRole('button', { name: '読んでいる' }));
    await advance(0);
  }
  expect(within(tile).getByRole('button', { name: '読んでいない' })).toBeTruthy();
}

// press は、マウスで押したときと同じ順にイベントを送る。
function press(element: HTMLElement) {
  fireEvent.pointerDown(element);
  fireEvent.click(element);
}

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  localStorage.clear();
});

describe('並べた画面の枚 (#2925)', () => {
  test.each([
    { name: 'アクティブな枚', index: 0 },
    { name: 'アクティブでない枚', index: 1 },
  ])('$name の視聴が切れたら、映像に重ねて知らせ、1 回押せばつなぎ直す', async ({ index }) => {
    const tiles = await openTiles();
    const tile = tiles[index]!;
    await disconnect(tile);

    const alert = within(tile).getByRole('alert');
    expect(alert.textContent).toContain('視聴が止まりました');
    expect(within(tiles[1 - index]!).queryByRole('alert')).toBeNull();

    press(within(alert).getByRole('button', { name: '今すぐつなぎ直す' }));
    await advance(10);

    expect(within(tile).getByRole('button', { name: '読んでいる' })).toBeTruthy();
    expect(within(tile).queryByRole('alert')).toBeNull();
  });
});
