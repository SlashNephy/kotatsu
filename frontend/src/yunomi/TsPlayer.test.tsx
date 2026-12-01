import { act, cleanup, render } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import type { PlayerMedia } from './playerMedia';
import { TsPlayer } from './TsPlayer';

// FakePlayer は、変換のプレイヤーの代わり。作られたものを instances に残す。
// fail は、プレイヤーの中でエラーが起きたときと同じく、statechange (error) と error を続けて同期的に出す。
const fake = vi.hoisted(() => {
  class FakePlayer extends EventTarget {
    static instances: FakePlayer[] = [];
    state = 'idle';
    audio = null;
    load = vi.fn(() => new Promise<void>(() => {}));
    stop = vi.fn();
    destroy = vi.fn();
    selectAudio = vi.fn();
    selectDualMono = vi.fn();
    constructor() {
      super();
      FakePlayer.instances.push(this);
    }
    setState(state: string) {
      this.state = state;
      this.dispatchEvent(new CustomEvent('statechange', { detail: { state } }));
    }
    fail(error: Error) {
      this.setState('error');
      this.dispatchEvent(new CustomEvent('error', { detail: { error } }));
    }
  }

  return { FakePlayer };
});

vi.mock('@mpeg2toh264/player', () => ({ Mpeg2TsPlayer: fake.FakePlayer }));
vi.mock('@mpeg2toh264/yadif', () => ({ Deinterlacer: class {} }));
vi.mock('./captions', () => ({
  createCaptions: () => ({
    setVisible: () => {},
    setSuperimposeVisible: () => {},
    setStyle: () => {},
    destroy: () => {},
    reset: () => {},
    feedB24: () => {},
  }),
}));
vi.mock('./yadifInterpolation', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./yadifInterpolation')>()),
  createYadifInterpolation: () => ({ destroy: () => {} }),
}));
vi.mock('./pictureUpscaler', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./pictureUpscaler')>()),
  createPictureUpscaler: () => ({ destroy: () => {}, hdr: () => false }),
}));

beforeEach(() => {
  fake.FakePlayer.instances = [];
});
afterEach(() => {
  cleanup();
});

async function renderPlayer() {
  const mediaRef = createRef<PlayerMedia | null>();
  const onState = vi.fn();
  const onError = vi.fn();
  render(
    <TsPlayer
      url="/stream.ts"
      mediaRef={mediaRef}
      captions={false}
      onState={onState}
      onError={onError}
    />,
  );
  await vi.waitFor(() => {
    expect(fake.FakePlayer.instances).toHaveLength(1);
    expect(fake.FakePlayer.instances[0]?.load).toHaveBeenCalled();
  });
  const player = fake.FakePlayer.instances[0];
  if (player === undefined) {
    throw new Error('no player');
  }

  return { player, onState, onError };
}

describe('TsPlayer', () => {
  // 画面は onState の error と onError のどちらでもつなぎ直す。両方で受けると、1 回のエラーで 2 回つなぎ直しに進み、
  // すぐのつなぎ直しを飛ばして切断を通知してしまう (#2333)。
  test('プレイヤーの中のエラーは、onError だけで 1 回通知する', async () => {
    const { player, onState, onError } = await renderPlayer();

    const error = new Error('the worker failed');
    act(() => player.fail(error));

    expect(onError).toHaveBeenCalledTimes(1);
    expect(onError).toHaveBeenCalledWith(error);
    expect(onState).not.toHaveBeenCalledWith('error');
  });

  test.each(['converting', 'completed'])('状態 %s は、onState で通知する', async (state) => {
    const { player, onState, onError } = await renderPlayer();

    act(() => player.setState(state));

    expect(onState).toHaveBeenCalledWith(state);
    expect(onError).not.toHaveBeenCalled();
  });
});
