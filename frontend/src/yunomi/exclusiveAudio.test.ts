import { renderHook, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { isNewer, loadMuteOtherTabs, useExclusiveAudio } from './exclusiveAudio';
import type { PlayerMedia } from './playerMedia';

// FakeMedia は、再生と消音の状態と、play と volumechange のイベントだけを持つ映像の要素。
class FakeMedia extends EventTarget {
  paused = true;
  #muted = false;

  get muted() {
    return this.#muted;
  }

  set muted(value: boolean) {
    this.#muted = value;
    this.dispatchEvent(new Event('volumechange'));
  }

  play() {
    this.paused = false;
    this.dispatchEvent(new Event('play'));
  }
}

// later は、次に音を出すことにした時刻が、前より後になるよう、少し待つ。
const later = () => new Promise((resolve) => setTimeout(resolve, 5));

// openPlayer は、別のタブのプレイヤーの代わりに、media に useExclusiveAudio を付ける。
function openPlayer(media: FakeMedia) {
  const onMuted = vi.fn();
  const view = renderHook(() =>
    useExclusiveAudio({
      media: media as unknown as PlayerMedia,
      enabled: true,
      setMutedQuietly: (muted) => {
        media.muted = muted;
      },
      onMuted,
    }),
  );

  return { onMuted, unmount: view.unmount };
}

describe('useExclusiveAudio', () => {
  const opened: (() => void)[] = [];
  afterEach(() => {
    opened.splice(0).forEach((unmount) => unmount());
  });

  test('ほかのプレイヤーが再生を始めたら消音し、消音したプレイヤーで再生を始め直すと音を取り戻す', async () => {
    const first = new FakeMedia();
    const second = new FakeMedia();
    const a = openPlayer(first);
    const b = openPlayer(second);
    opened.push(a.unmount, b.unmount);

    first.play();
    await later();
    second.play();
    await waitFor(() => expect(first.muted).toBe(true));
    expect(a.onMuted).toHaveBeenCalledOnce();
    expect(second.muted).toBe(false);

    first.paused = true;
    await later();
    first.play();
    await waitFor(() => expect(second.muted).toBe(true));
    expect(first.muted).toBe(false);
  });

  test('消音されたプレイヤーでミュートを外すと、そのプレイヤーが音を出す', async () => {
    const first = new FakeMedia();
    const second = new FakeMedia();
    const a = openPlayer(first);
    const b = openPlayer(second);
    opened.push(a.unmount, b.unmount);

    first.play();
    await later();
    second.play();
    await waitFor(() => expect(first.muted).toBe(true));
    await later();
    first.muted = false;
    await waitFor(() => expect(second.muted).toBe(true));
    expect(first.muted).toBe(false);
  });

  test('利用者が消音していたプレイヤーには、何もしない', async () => {
    const first = new FakeMedia();
    const second = new FakeMedia();
    first.muted = true;
    const a = openPlayer(first);
    const b = openPlayer(second);
    opened.push(a.unmount, b.unmount);

    first.play();
    await later();
    second.play();
    // 消音したプレイヤーは通知しないので、もう一方は鳴ったまま。
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(second.muted).toBe(false);
    expect(a.onMuted).not.toHaveBeenCalled();
  });
});

describe('useExclusiveAudio の止めているプレイヤー', () => {
  test('止めているプレイヤーは、音を出していないので消音しない', async () => {
    const first = new FakeMedia();
    const second = new FakeMedia();
    const a = openPlayer(first);
    const b = openPlayer(second);

    second.play();
    await later();
    expect(first.muted).toBe(false);
    expect(a.onMuted).not.toHaveBeenCalled();
    a.unmount();
    b.unmount();
  });

  test('止めている間にミュートを外してから自分で消音したら、再生を始めても消音のまま', async () => {
    const first = new FakeMedia();
    const second = new FakeMedia();
    const a = openPlayer(first);
    const b = openPlayer(second);

    first.play();
    await later();
    second.play();
    await waitFor(() => expect(first.muted).toBe(true));
    first.paused = true;
    first.muted = false;
    first.muted = true;
    first.play();
    await later();
    expect(first.muted).toBe(true);
    expect(second.muted).toBe(false);
    a.unmount();
    b.unmount();
  });
});

describe('isNewer', () => {
  test.each([
    { name: 'まだ音を出していなければ従う', own: null, want: true },
    {
      name: '後から音を出すことにした通知に従う',
      own: { at: 100, id: 'b' },
      want: true,
      at: 200,
    },
    {
      name: '先に音を出すことにした通知は、行き違いなので無視する',
      own: { at: 300, id: 'b' },
      want: false,
      at: 200,
    },
    { name: '同じ時刻なら、id で決める', own: { at: 200, id: 'b' }, want: false, at: 200 },
  ])('$name', ({ own, want, at = 200 }) => {
    expect(isNewer({ type: 'claim', id: 'a', at }, own)).toBe(want);
  });
});

describe('loadMuteOtherTabs', () => {
  test.each([
    { name: '既定では消音する', stored: null, want: true },
    { name: '切ったら消音しない', stored: 'false', want: false },
    { name: '入れたら消音する', stored: 'true', want: true },
  ])('$name', ({ stored, want }) => {
    expect(loadMuteOtherTabs({ getItem: () => stored })).toBe(want);
  });
});
