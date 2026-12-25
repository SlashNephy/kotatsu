import { act, cleanup, render } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import type { PlayerCover } from './playerCover';
import type { PlayerMedia } from './playerMedia';
import { TsPlayer } from './TsPlayer';

// FakePlayer は、変換のプレイヤーの代わり。作られたものを instances に残す。
// fail は、プレイヤーの中でエラーが起きたときと同じく、statechange (error) と error を続けて同期的に出す。
const fake = vi.hoisted(() => {
  class FakePlayer extends EventTarget {
    static instances: FakePlayer[] = [];
    // onLoad は、読み込みが終わるまでの待ちを返す。既定では終わらない。
    static onLoad = (): Promise<void> => new Promise<void>(() => {});
    // unavailable は、プレイヤーのコードを読み込めないときと同じく、プレイヤーを作れなくする。
    static unavailable: Error | null = null;
    state = 'idle';
    audio = null;
    load = vi.fn(() => FakePlayer.onLoad());
    stop = vi.fn();
    destroy = vi.fn();
    selectAudio = vi.fn();
    selectDualMono = vi.fn();
    constructor() {
      super();
      if (FakePlayer.unavailable !== null) {
        throw FakePlayer.unavailable;
      }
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
vi.mock('./remuxPlayer', () => ({
  RemuxPlayer: class extends fake.FakePlayer {
    picture = { width: 3840, height: 2160 };
  },
}));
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
  fake.FakePlayer.onLoad = () => new Promise<void>(() => {});
  fake.FakePlayer.unavailable = null;
});
afterEach(() => {
  vi.useRealTimers();
  cleanup();
});

// playing は、映像の要素を、currentTime の位置で再生している状態にする。readyState は、今映せる映像があるかを表す。
function playing(video: HTMLVideoElement, currentTime: number, readyState: number) {
  Object.defineProperties(video, {
    paused: { configurable: true, value: false },
    seeking: { configurable: true, value: false },
    ended: { configurable: true, value: false },
    currentTime: { configurable: true, value: currentTime },
    readyState: { configurable: true, value: readyState },
  });
}

async function renderPlayer(engine?: 'convert' | 'remux') {
  const mediaRef = createRef<PlayerMedia | null>();
  const onState = vi.fn();
  const onError = vi.fn();
  const onReading = vi.fn();
  render(
    <TsPlayer
      url="/stream.ts"
      {...(engine === undefined ? {} : { engine })}
      mediaRef={mediaRef}
      captions={false}
      onState={onState}
      onError={onError}
      onReading={onReading}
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

  return { player, onReading, onState, onError };
}

describe('TsPlayer', () => {
  test('詰め替えのプレイヤーでは、放送の映像の大きさを、プログレッシブとして通知する', async () => {
    const { player, onReading } = await renderPlayer('remux');

    act(() => {
      player.dispatchEvent(new CustomEvent('progress', { detail: { bytesRead: 1 } }));
    });

    expect(onReading.mock.lastCall?.[0]).toMatchObject({
      source: { width: 3840, height: 2160, interlaced: false, unfiltered: false },
    });
  });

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

  test('プレイヤーを読み込めなければ onError で通知し、つなぎ直したら読み込みからやり直す', async () => {
    const error = new TypeError('Failed to fetch dynamically imported module');
    fake.FakePlayer.unavailable = error;
    const mediaRef = createRef<PlayerMedia | null>();
    const onError = vi.fn();
    const element = (url: string | null) => (
      <TsPlayer url={url} mediaRef={mediaRef} captions={false} onError={onError} />
    );
    const { rerender } = render(element('/1.ts'));
    await vi.waitFor(() => expect(onError).toHaveBeenCalledWith(error));

    // ライブは、切れたことを受けて、いったん URL を外してからつなぎ直す。
    rerender(element(null));
    fake.FakePlayer.unavailable = null;
    rerender(element('/2.ts'));

    await vi.waitFor(() =>
      expect(fake.FakePlayer.instances[0]?.load).toHaveBeenCalledWith('/2.ts'),
    );
    expect(onError).toHaveBeenCalledTimes(1);
  });

  test.each(['converting', 'completed'])('状態 %s は、onState で通知する', async (state) => {
    const { player, onState, onError } = await renderPlayer();

    act(() => player.setState(state));

    expect(onState).toHaveBeenCalledWith(state);
    expect(onError).not.toHaveBeenCalled();
  });

  // 映像を出した後なら、readyState が HAVE_METADATA に下がったまま進まないときも、止まったと通知する。
  test('映像を出した後に、映せる映像がないまま進まなければ、止まったと通知する', async () => {
    // 見張りは、読み込みを始めたときに setInterval を置くので、描く前に時計を差し替える。
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] });
    const { player, onError } = await renderPlayer();
    const video = document.querySelector('video');
    if (video === null) {
      throw new Error('no video');
    }
    act(() => player.setState('converting'));

    playing(video, 10, HTMLMediaElement.HAVE_ENOUGH_DATA);
    act(() => {
      vi.advanceTimersByTime(2_000);
    });
    playing(video, 11, HTMLMediaElement.HAVE_METADATA);
    act(() => {
      vi.advanceTimersByTime(7_000);
    });

    expect(onError).toHaveBeenCalledTimes(1);
    expect(onError).toHaveBeenCalledWith(new Error('the stream stalled'));
  });

  test('映像を出す前は、進まなくても通知しない', async () => {
    // 見張りは、読み込みを始めたときに setInterval を置くので、描く前に時計を差し替える。
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] });
    const { player, onError } = await renderPlayer();
    const video = document.querySelector('video');
    if (video === null) {
      throw new Error('no video');
    }
    act(() => player.setState('converting'));

    playing(video, 0, HTMLMediaElement.HAVE_METADATA);
    act(() => {
      vi.advanceTimersByTime(10_000);
    });

    expect(onError).not.toHaveBeenCalled();
  });

  // 見張りは 1 秒ごとにしか見ないので、その間に映像が出て、映せる映像がなくなることがある。
  test('見張りが見る前に映像が出て、映せる映像がなくなっても、進まなければ止まったと通知する', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] });
    const { player, onError } = await renderPlayer();
    const video = document.querySelector('video');
    if (video === null) {
      throw new Error('no video');
    }
    act(() => player.setState('converting'));

    act(() => {
      video.dispatchEvent(new Event('loadeddata'));
    });
    playing(video, 11, HTMLMediaElement.HAVE_METADATA);
    act(() => {
      vi.advanceTimersByTime(7_000);
    });

    expect(onError).toHaveBeenCalledTimes(1);
    expect(onError).toHaveBeenCalledWith(new Error('the stream stalled'));
  });

  // データ放送を出すと、映像はデータ放送の層の中へ移る。蓋がその層より下にあると、CM のフレームを隠せない。
  test('CM を飛ぶ間の蓋は、データ放送の層より上、実況のコメントより下に重ねる', async () => {
    const coverRef = createRef<PlayerCover | null>();
    render(
      <TsPlayer
        url="/stream.ts"
        mediaRef={createRef<PlayerMedia | null>()}
        captions={false}
        underlay={<p>データ放送</p>}
        overlay={<p>コメント</p>}
        coverRef={coverRef}
      />,
    );
    await vi.waitFor(() => expect(fake.FakePlayer.instances).toHaveLength(1));
    act(() => coverRef.current?.show('black'));

    expect(
      Array.from(document.querySelectorAll('p, [data-cm-cover]'), (element) => element.textContent),
    ).toEqual(['データ放送', '', 'コメント']);
  });
});

// 録画の再生で、サーバーの更新などのために、流したまま裏で新しい URL を読み込んで切り替える。
describe('裏で読み込んでの切り替え', () => {
  // startHandover は、1 本目を映しているところで URL を変え、2 本目を読み込み始めたところまで進める。
  async function startHandover(keepPaused: boolean) {
    const mediaRef = createRef<PlayerMedia | null>();
    const element = (url: string, audio: string | null) => (
      <TsPlayer
        url={url}
        handover
        keepPaused={keepPaused}
        audio={audio}
        mediaRef={mediaRef}
        captions={false}
      />
    );
    const { rerender } = render(element('/1.ts', 'stream:0'));
    await vi.waitFor(() => expect(fake.FakePlayer.instances[0]?.load).toHaveBeenCalled());
    const [first] = document.querySelectorAll('video');
    if (first === undefined) {
      throw new Error('no video');
    }
    playing(first, 10, HTMLMediaElement.HAVE_ENOUGH_DATA);
    Object.defineProperty(first, 'played', { configurable: true, value: { length: 1 } });

    fake.FakePlayer.onLoad = () => Promise.resolve();
    rerender(element('/2.ts', 'stream:0'));
    await vi.waitFor(() => expect(fake.FakePlayer.instances[1]?.load).toHaveBeenCalled());
    const [, second] = document.querySelectorAll('video');
    if (second === undefined) {
      throw new Error('no second video');
    }
    const pause = vi.spyOn(second, 'pause').mockImplementation(() => {});
    // showPicture は、2 本目の映像を出し、切り替わるまで待つ。
    const showPicture = async () => {
      playing(second, 0, HTMLMediaElement.HAVE_ENOUGH_DATA);
      act(() => {
        second.dispatchEvent(new Event('loadeddata'));
      });
      await vi.waitFor(() => expect(mediaRef.current?.video).toBe(second));
    };

    return {
      first,
      second,
      pause,
      showPicture,
      chooseAudio: (audio: string) => rerender(element('/2.ts', audio)),
    };
  }

  test.each([
    {
      name: '録画で一時停止したら、切り替えた後も止めたままにする',
      keepPaused: true,
      paused: true,
      want: 1,
    },
    {
      name: '録画で再生していれば、切り替えた後も再生を続ける',
      keepPaused: true,
      paused: false,
      want: 0,
    },
    {
      name: 'ライブでは、一時停止していても、切り替えたら再生する',
      keepPaused: false,
      paused: true,
      want: 0,
    },
  ])('$name', async ({ keepPaused, paused, want }) => {
    const { first, second, pause, showPicture } = await startHandover(keepPaused);

    Object.defineProperty(first, 'paused', { configurable: true, value: paused });
    await showPicture();

    expect(pause).toHaveBeenCalledTimes(want);
    // 止めて引き継いだら、次の読み直しでも止めたままにできるように、自動再生も切る。
    expect(second.autoplay).toBe(want === 0);
  });

  test('切り替えを待つ間に音声を選び直したら、裏で読み込んでいるほうにも選ばせる', async () => {
    const { chooseAudio, showPicture } = await startHandover(true);

    chooseAudio('stream:1');
    await showPicture();

    expect(fake.FakePlayer.instances[1]?.selectAudio).toHaveBeenLastCalledWith(1);
  });
});
