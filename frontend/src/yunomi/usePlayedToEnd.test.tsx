import { act, renderHook } from '@testing-library/react';
import { describe, expect, test } from 'vitest';

import type { PlayerMedia } from './playerMedia';
import { usePlayedToEnd } from './usePlayedToEnd';

// renderPlayedToEnd は、長さ 1800 秒の録画を、位置 position で再生しているプレイヤーを描く。
function renderPlayedToEnd(position: number, growing = false) {
  const newMedia = () => new EventTarget() as unknown as PlayerMedia;
  const media = newMedia();
  const view = renderHook(
    ({ current, growing }: { current: PlayerMedia; growing: boolean }) =>
      usePlayedToEnd(current, () => position, 1800, growing),
    { initialProps: { current: media, growing } },
  );
  const fire = (type: string) =>
    act(() => void (media as unknown as EventTarget).dispatchEvent(new Event(type)));

  return { ...view, media, fire, newMedia };
}

describe('usePlayedToEnd (#3273)', () => {
  test.each([
    { name: '終わりで止まったら、終わりまで再生したとみなす', position: 1799, want: true },
    { name: '途中で配信が切れて止まったら、みなさない', position: 600, want: false },
  ])('$name', ({ position, want }) => {
    const { result, fire } = renderPlayedToEnd(position);
    expect(result.current).toBe(false);

    fire('ended');
    expect(result.current).toBe(want);
  });

  test.each(['play', 'seeking', 'loadstart'])('止まった後に %s が届いたら、戻す', (type) => {
    const { result, fire } = renderPlayedToEnd(1799);
    fire('ended');

    fire(type);
    expect(result.current).toBe(false);
  });

  test('録画中に、録り終えた所まで追いついて止まったら、録画が終わってもみなさない', () => {
    const { result, media, fire, rerender } = renderPlayedToEnd(1799, true);
    fire('ended');

    rerender({ current: media, growing: false });
    expect(result.current).toBe(false);
  });

  test('画質を変えて要素が作り直されたら、戻す', () => {
    const { result, fire, newMedia, rerender } = renderPlayedToEnd(1799);
    fire('ended');

    rerender({ current: newMedia(), growing: false });
    expect(result.current).toBe(false);
  });
});
