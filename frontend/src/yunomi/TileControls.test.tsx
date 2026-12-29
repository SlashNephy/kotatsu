import { MantineProvider } from '@mantine/core';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import type { ComponentProps } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import { type PlayerTile, PlayerTileContext } from './playerTile';
import { TileMenuItems } from './TileControls';

afterEach(() => {
  cleanup();
});

type Props = ComponentProps<typeof TileMenuItems>;

// activeTile は、並べた画面の枚の状態。メニューの項目は、枚の中かどうかだけを見る。
const activeTile: Partial<PlayerTile> = { active: true, tune: () => {} };

// renderItems は、並べた画面の枚 (tile が true) か、1 局だけの画面で、メニューの項目を描く。
function renderItems(props: Partial<Props> = {}, tile = true) {
  const capture = {
    overlays: true,
    setOverlays: vi.fn(),
    message: null,
    capture: vi.fn(() => Promise.resolve(null)),
  };
  render(
    <MantineProvider env="test">
      <PlayerTileContext.Provider value={tile ? (activeTile as PlayerTile) : null}>
        <TileMenuItems
          commands={{}}
          video={{ paused: false, muted: false, volume: 1 } as Props['video']}
          playButton={false}
          captions={false}
          jikkyo={false}
          capture={capture}
          onCatchUp={undefined}
          {...props}
        />
      </PlayerTileContext.Provider>
    </MantineProvider>,
  );

  return capture;
}

describe('TileMenuItems (#3287)', () => {
  test('操作バーから外した操作を呼ぶ', () => {
    const commands = {
      togglePlay: vi.fn(),
      toggleMute: vi.fn(),
      toggleCaptions: vi.fn(),
      toggleJikkyo: vi.fn(),
    };
    const onCatchUp = vi.fn();
    const capture = renderItems({ commands, onCatchUp, playButton: true });

    fireEvent.click(screen.getByRole('button', { name: '一時停止' }));
    fireEvent.click(screen.getByRole('switch', { name: 'ミュート' }));
    fireEvent.click(screen.getByRole('switch', { name: '字幕' }));
    fireEvent.click(screen.getByRole('switch', { name: '実況' }));
    fireEvent.click(screen.getByRole('button', { name: 'ライブに戻る' }));
    fireEvent.click(screen.getByRole('button', { name: '画像を保存' }));
    fireEvent.click(screen.getByRole('button', { name: '画像をコピー' }));
    fireEvent.click(screen.getByRole('checkbox', { name: '字幕とコメントを含める' }));

    for (const command of Object.values(commands)) {
      expect(command).toHaveBeenCalledOnce();
    }
    expect(onCatchUp).toHaveBeenCalledOnce();
    expect(capture.capture.mock.calls).toEqual([['save'], ['copy']]);
    expect(capture.setOverlays).toHaveBeenCalledExactlyOnceWith(false);
  });

  test('今使えない操作は出さない', () => {
    // 実況のない局を、放送に遅れずに見ているとき。
    renderItems({ commands: { toggleCaptions: () => {} } });

    expect(screen.getByRole('switch', { name: '字幕' })).not.toBeNull();
    expect(screen.queryByRole('switch', { name: '実況' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'ライブに戻る' })).toBeNull();
    expect(screen.queryByRole('button', { name: '一時停止' })).toBeNull();
  });

  test('1 局だけの画面では、何も足さない', () => {
    renderItems({}, false);

    expect(screen.queryByRole('switch')).toBeNull();
    expect(screen.queryByRole('button')).toBeNull();
  });
});
