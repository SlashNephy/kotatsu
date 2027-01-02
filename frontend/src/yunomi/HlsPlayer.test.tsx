import { act, cleanup, render } from '@testing-library/react';
import { createRef, type RefObject } from 'react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { HlsPlayer } from './HlsPlayer';
import type { PlayerCover } from './playerCover';
import type { PlayerMedia } from './playerMedia';

// FakeHls は、hls.js の代わり。作られたものを instances に残し、読み込みを止めたか、読み直したかを数える。
const fake = vi.hoisted(() => {
  class FakeHls {
    static Events = {
      FRAG_PARSING_METADATA: 'meta',
      MANIFEST_LOADED: 'loaded',
      MANIFEST_PARSED: 'parsed',
      ERROR: 'error',
      LEVEL_LOADED: 'levelLoaded',
      LEVEL_UPDATED: 'levelUpdated',
      FRAG_LOADING: 'fragLoading',
      FRAG_LOADED: 'fragLoaded',
    };
    static ErrorTypes = { NETWORK_ERROR: 'networkError', MEDIA_ERROR: 'mediaError' };
    static instances: FakeHls[] = [];
    // unavailable は、hls.js のコードを読み込めないときと同じく、作れなくする。
    static unavailable: Error | null = null;
    config = {};
    levels: unknown[] = [];
    bandwidthEstimate = Number.NaN;
    stopLoad = vi.fn();
    startLoad = vi.fn();
    destroy = vi.fn();
    handlers = new Map<string, (event: string, data?: unknown) => void>();
    on = vi.fn((event: string, handler: (event: string, data?: unknown) => void) => {
      this.handlers.set(event, handler);
    });
    // emit は、hls.js がイベントを出したことにする。
    emit(event: string, data?: unknown) {
      this.handlers.get(event)?.(event, data);
    }
    loadSource = vi.fn();
    attachMedia = vi.fn();
    constructor() {
      if (FakeHls.unavailable !== null) {
        throw FakeHls.unavailable;
      }
      FakeHls.instances.push(this);
    }
  }

  return { FakeHls };
});

vi.mock('hls.js', () => ({ default: fake.FakeHls }));
vi.mock('./captions', () => ({
  createCaptions: () => ({
    setVisible: () => {},
    setSuperimposeVisible: () => {},
    setStyle: () => {},
    destroy: () => {},
    reset: () => {},
    feedID3: () => {},
  }),
}));

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] });
  fake.FakeHls.instances = [];
  fake.FakeHls.unavailable = null;
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

function player(url: string | null, mediaRef: RefObject<PlayerMedia | null>, live: boolean) {
  return <HlsPlayer url={url} mediaRef={mediaRef} live={live} captions={false} />;
}

async function renderPlayer(live: boolean) {
  const mediaRef = createRef<PlayerMedia | null>() as { current: PlayerMedia | null };
  const { rerender } = render(player('/playlist.m3u8', mediaRef, live));
  await vi.waitFor(() => expect(fake.FakeHls.instances).toHaveLength(1));
  const video = mediaRef.current?.video ?? null;
  if (video === null) {
    throw new Error('no video');
  }
  // jsdom は再生しないので、play は呼ばれた回数だけを数える。
  const play = vi.fn(() => Promise.resolve());
  video.play = play;
  act(() => fake.FakeHls.instances[0]?.emit('parsed'));
  // reload は、URL を変えて読み直させる。parse が false なら、プレイリストを読み終えないままにする。
  // next で、読み直すときにライブかどうかを変えられる。
  const reload = async (url: string, parse = true, next = live) => {
    const count = fake.FakeHls.instances.length;
    rerender(player(url, mediaRef, next));
    await vi.waitFor(() => expect(fake.FakeHls.instances).toHaveLength(count + 1));
    if (parse) {
      act(() => fake.FakeHls.instances.at(-1)?.emit('parsed'));
    }
  };

  // unload は、URL を null にして、読むのをやめさせる。
  const unload = () => rerender(player(null, mediaRef, live));

  return { video, play, reload, unload };
}

// setPaused は、video が止まっているか、終わりまで再生したかを決める。jsdom の video は、いつも止まっている。
function setPaused(video: HTMLVideoElement, paused: boolean, ended = false) {
  Object.defineProperty(video, 'paused', { configurable: true, get: () => paused });
  Object.defineProperty(video, 'ended', { configurable: true, get: () => ended });
}

const renderLive = () => renderPlayer(true);

describe('HlsPlayer', () => {
  test('hls.js を読み込めなければ onError で通知し、URL を変えたら読み込み直す', async () => {
    const error = new TypeError('Failed to fetch dynamically imported module');
    fake.FakeHls.unavailable = error;
    const mediaRef = createRef<PlayerMedia | null>() as { current: PlayerMedia | null };
    const onError = vi.fn();
    const element = (url: string) => (
      <HlsPlayer url={url} mediaRef={mediaRef} live captions={false} onError={onError} />
    );
    const { rerender } = render(element('/1.m3u8'));
    await vi.waitFor(() => expect(onError).toHaveBeenCalledWith(error));

    fake.FakeHls.unavailable = null;
    rerender(element('/2.m3u8'));

    await vi.waitFor(() =>
      expect(fake.FakeHls.instances[0]?.loadSource).toHaveBeenCalledWith('/2.m3u8'),
    );
    expect(onError).toHaveBeenCalledTimes(1);
  });

  test('ライブを一時停止したら、読み込みを止め、すぐに再開したら続きから読む', async () => {
    // 読み続けると、kyusu はセグメントを要求されないのでセッションを止め、プレイリストの要求でまた起動する (#534)。
    const { video } = await renderLive();
    const hls = fake.FakeHls.instances[0];

    act(() => {
      video.dispatchEvent(new Event('pause'));
    });
    expect(hls?.stopLoad).toHaveBeenCalledTimes(1);

    vi.setSystemTime(Date.now() + 3_000);
    act(() => {
      video.dispatchEvent(new Event('play'));
    });
    expect(hls?.startLoad).toHaveBeenCalledTimes(1);
    expect(fake.FakeHls.instances).toHaveLength(1);
  });

  test('ライブを長く一時停止してから再開したら、最新の位置から読み直す', async () => {
    // kyusu はセッションを止めているので、続きのセグメントはもうない。
    const { video } = await renderLive();
    const first = fake.FakeHls.instances[0];

    act(() => {
      video.dispatchEvent(new Event('pause'));
    });
    vi.setSystemTime(Date.now() + 60_000);
    act(() => {
      video.dispatchEvent(new Event('play'));
    });

    await vi.waitFor(() => expect(fake.FakeHls.instances).toHaveLength(2));
    expect(first?.destroy).toHaveBeenCalled();
    expect(first?.startLoad).not.toHaveBeenCalled();

    // 作り直すと、前の hls.js が video から外れるので、ブラウザは pause を出す。これで新しい hls.js の読み込みを止めない。
    const second = fake.FakeHls.instances[1];
    act(() => {
      video.dispatchEvent(new Event('pause'));
    });
    act(() => second?.emit('parsed'));
    expect(second?.stopLoad).not.toHaveBeenCalled();
  });

  test.each([
    { name: 'バッファや録画は、残った先頭から読む', live: false, want: [[40]] },
    { name: 'ライブは、端から読むので何もしない', live: true, want: [] },
  ])('読み始める位置のセグメントが消えていたとき、$name', async ({ live, want }) => {
    const mediaRef = createRef<PlayerMedia | null>() as { current: PlayerMedia | null };
    render(
      <HlsPlayer
        url="/playlist.m3u8"
        mediaRef={mediaRef}
        live={live}
        captions={false}
        startPosition={15}
      />,
    );
    await vi.waitFor(() => expect(fake.FakeHls.instances).toHaveLength(1));
    const hls = fake.FakeHls.instances[0];

    act(() => hls?.emit('loaded', { levels: [{ details: { startSN: 20, fragments: [] } }] }));

    expect(hls?.startLoad.mock.calls).toEqual(want);
  });

  test('録画は、一時停止しても読み込みを止めない', async () => {
    // 録画の仮想 HLS は、kyusu がプレイリストを要求されても起動しないので、読み続けてよい。
    const { video } = await renderPlayer(false);
    const hls = fake.FakeHls.instances[0];

    act(() => {
      video.dispatchEvent(new Event('pause'));
    });
    vi.setSystemTime(Date.now() + 60_000);
    act(() => {
      video.dispatchEvent(new Event('play'));
    });

    expect(hls?.stopLoad).not.toHaveBeenCalled();
    expect(hls?.startLoad).not.toHaveBeenCalled();
    expect(fake.FakeHls.instances).toHaveLength(1);
  });

  test.each([
    {
      name: '一時停止していたら、一時停止のまま待つ',
      paused: true,
      ended: false,
      playing: 0,
      autoplay: false,
    },
    {
      name: '再生していたら、再生を続ける',
      paused: false,
      ended: false,
      playing: 1,
      autoplay: true,
    },
    {
      name: '終わりまで再生して止まっていたら、再生する',
      paused: true,
      ended: true,
      playing: 1,
      autoplay: true,
    },
  ])('録画を読み直したとき、$name', async ({ paused, ended, playing, autoplay }) => {
    // 一時停止している間に配信が切れて今の位置から読み直しても、勝手に再生を始めない (#1969)。
    const { video, play, reload } = await renderPlayer(false);
    play.mockClear();
    setPaused(video, paused, ended);

    await reload('/playlist.m3u8#1');

    expect(play).toHaveBeenCalledTimes(playing);
    expect(video.autoplay).toBe(autoplay);
  });

  test('録画を一時停止したまま、読み終える前にもう一度読み直しても、一時停止のまま待つ', async () => {
    const { video, play, reload } = await renderPlayer(false);
    play.mockClear();
    setPaused(video, true);

    await reload('/playlist.m3u8#1', false);
    await reload('/playlist.m3u8#2');

    expect(play).not.toHaveBeenCalled();
    expect(video.autoplay).toBe(false);
  });

  test('録画を一時停止したまま読むのをやめたら、次に読むときは再生する', async () => {
    // 読まない間に、別の録画やライブへ移ることがある。前の一時停止を引き継がない。
    const { video, play, reload, unload } = await renderPlayer(false);
    play.mockClear();
    setPaused(video, true);

    unload();
    await reload('/other.m3u8');

    expect(play).toHaveBeenCalledTimes(1);
    expect(video.autoplay).toBe(true);
  });

  test('録画を一時停止したままライブに変えたら、再生する', async () => {
    // ライブ視聴で、バッファの再生からライブの端に戻ると、live が false から true に変わる。
    const { video, play, reload } = await renderPlayer(false);
    play.mockClear();
    setPaused(video, true);

    await reload('/live.m3u8', true, true);

    expect(play).toHaveBeenCalledTimes(1);
    expect(video.autoplay).toBe(true);
  });

  test('ライブは、止めたまま読み直したら再生する', async () => {
    // ライブで止めたまま読み直すのは、チャンネルか画質を変えたときだけ。
    const { video, play, reload } = await renderLive();
    play.mockClear();
    setPaused(video, true);

    await reload('/live.m3u8');

    expect(play).toHaveBeenCalledTimes(1);
    expect(video.autoplay).toBe(true);
  });

  test('ライブを一時停止している間は、kyusu にセッションを残すよう求め、一定の時間で求めるのをやめる (#2524)', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });
    const fetchMock = vi.fn(() => Promise.resolve({ ok: true } as Response));
    vi.stubGlobal('fetch', fetchMock);
    try {
      const { video } = await renderLive();
      act(() => {
        video.dispatchEvent(new Event('pause'));
      });
      act(() => {
        vi.advanceTimersByTime(4_000);
      });
      expect(fetchMock).toHaveBeenCalledTimes(1);
      expect(fetchMock).toHaveBeenLastCalledWith(
        new URL('/hold', window.location.href).toString(),
        {
          cache: 'no-store',
        },
      );

      // 残すよう求め続けるのは、止めてから 60 秒まで。
      act(() => {
        vi.advanceTimersByTime(60_000);
      });
      const calls = fetchMock.mock.calls.length;
      expect(calls).toBe(14);
      act(() => {
        vi.advanceTimersByTime(20_000);
      });
      expect(fetchMock).toHaveBeenCalledTimes(calls);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  test('ライブを再開したら、セッションを残すよう求めるのをやめる (#2524)', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });
    const fetchMock = vi.fn(() => Promise.resolve({ ok: true } as Response));
    vi.stubGlobal('fetch', fetchMock);
    try {
      const { video } = await renderLive();
      act(() => {
        video.dispatchEvent(new Event('pause'));
      });
      act(() => {
        vi.advanceTimersByTime(9_000);
      });
      expect(fetchMock).toHaveBeenCalledTimes(2);
      act(() => {
        video.dispatchEvent(new Event('play'));
      });
      act(() => {
        vi.advanceTimersByTime(20_000);
      });
      expect(fetchMock).toHaveBeenCalledTimes(2);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  test('kyusu にセッションがもう無ければ (404)、残すよう求めるのをやめる', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });
    const fetchMock = vi.fn(() => Promise.resolve({ ok: false, status: 404 } as Response));
    vi.stubGlobal('fetch', fetchMock);
    try {
      const { video } = await renderLive();
      act(() => {
        video.dispatchEvent(new Event('pause'));
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(4_000);
      });
      expect(fetchMock).toHaveBeenCalledTimes(1);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(20_000);
      });
      expect(fetchMock).toHaveBeenCalledTimes(1);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  test('録画は、一時停止してもセッションを残すよう求めない', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });
    const fetchMock = vi.fn(() => Promise.resolve({ ok: true } as Response));
    vi.stubGlobal('fetch', fetchMock);
    try {
      const { video } = await renderPlayer(false);
      act(() => {
        video.dispatchEvent(new Event('pause'));
      });
      act(() => {
        vi.advanceTimersByTime(20_000);
      });
      expect(fetchMock).not.toHaveBeenCalled();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  // 読み終えたかは、kyusu がプレイリストに載せた最後のセグメントと、読み終えたセグメントの番号の比較で決める (#2524)。
  const level = (endSN: number, live = true) => ({ details: { live, endSN } });
  const frag = (sn: number) => ({ frag: { type: 'main', sn, level: 0, duration: 2 } });
  test.each([
    {
      name: '載っている最後のセグメントを読み終えたら、読み終えたとみなす',
      events: [
        ['levelLoaded', level(5)],
        ['fragLoading', frag(5)],
        ['fragLoaded', frag(5)],
      ],
      want: [true],
    },
    {
      name: '次のセグメントが載ったら、読み終えていないとみなす',
      events: [
        ['levelLoaded', level(5)],
        ['fragLoaded', frag(5)],
        ['levelLoaded', level(6)],
      ],
      want: [true, false],
    },
    {
      name: '最後のセグメントを読んでいる最中は、読み終えていない',
      events: [
        ['levelLoaded', level(5)],
        ['fragLoading', frag(5)],
      ],
      want: [],
    },
    {
      name: 'セッションを起こし直して番号が戻ったら、読み終えていないとみなす',
      events: [
        ['levelLoaded', level(30)],
        ['fragLoaded', frag(30)],
        ['levelLoaded', level(0)],
      ],
      want: [true, false],
    },
    {
      name: 'プレイリストを読めなくなったら、読み終えていないとみなす',
      events: [
        ['levelLoaded', level(5)],
        ['fragLoaded', frag(5)],
        ['error', { type: 'networkError', details: 'levelLoadError', fatal: false }],
      ],
      want: [true, false],
    },
    {
      name: 'セグメントを読めなかっただけなら、プレイリストに載った番号は残す',
      events: [
        ['levelLoaded', level(5)],
        ['fragLoaded', frag(5)],
        ['levelLoaded', level(6)],
        ['fragLoading', frag(6)],
        ['error', { type: 'networkError', details: 'fragLoadError', fatal: false, ...frag(6) }],
        ['fragLoaded', frag(6)],
      ],
      want: [true, false, true],
    },
    {
      name: 'ライブでないプレイリストでは、読み終えたとみなさない',
      events: [
        ['levelLoaded', level(5, false)],
        ['fragLoaded', frag(5)],
      ],
      want: [],
    },
  ] as const)('$name', async ({ events, want }) => {
    const mediaRef = createRef<PlayerMedia | null>() as { current: PlayerMedia | null };
    const onCaughtUp = vi.fn();
    render(
      <HlsPlayer
        url="/playlist.m3u8"
        mediaRef={mediaRef}
        live
        captions={false}
        onCaughtUp={onCaughtUp}
      />,
    );
    await vi.waitFor(() => expect(fake.FakeHls.instances).toHaveLength(1));
    const hls = fake.FakeHls.instances[0];
    onCaughtUp.mockClear();
    for (const [event, data] of events) {
      act(() => hls?.emit(event, data));
    }
    expect(onCaughtUp.mock.calls.map(([value]) => value)).toEqual(want);
  });

  test.each([
    {
      name: 'ライブで番号が戻ったら、1 回だけ切れたと通知する',
      live: true,
      endSNs: [17, 18, 2, 3, 0],
      want: 1,
    },
    { name: 'ライブで番号が進む間は、通知しない', live: true, endSNs: [17, 17, 18], want: 0 },
    {
      name: '読めなかった間に番号が戻っても、通知する',
      live: true,
      endSNs: [17, null, 2],
      want: 1,
    },
    { name: 'ライブでなければ、通知しない', live: false, endSNs: [17, 2], want: 0 },
  ])('$name (#2814)', async ({ live, endSNs, want }) => {
    const mediaRef = createRef<PlayerMedia | null>() as { current: PlayerMedia | null };
    const onError = vi.fn();
    render(
      <HlsPlayer
        url="/playlist.m3u8"
        mediaRef={mediaRef}
        live={live}
        captions={false}
        onError={onError}
      />,
    );
    await vi.waitFor(() => expect(fake.FakeHls.instances).toHaveLength(1));
    const hls = fake.FakeHls.instances[0];
    for (const endSN of endSNs) {
      // null は、プレイリストを読めなかったこと。
      act(() =>
        endSN === null
          ? hls?.emit('error', { type: 'networkError', details: 'levelLoadError', fatal: false })
          : hls?.emit('levelLoaded', level(endSN)),
      );
    }
    expect(onError).toHaveBeenCalledTimes(want);
  });

  test.each([
    {
      name: '変換できない解像度なら、切れたとは扱わずに通知する',
      details: 'manifestLoadError',
      fatal: true,
      code: 415,
      want: [1, 0],
    },
    {
      name: '録画のセグメントが変換できない解像度なら、致命的なエラーになるのを待たずに通知する',
      details: 'fragLoadError',
      fatal: false,
      code: 415,
      want: [1, 0],
    },
    {
      name: 'ほかの状態コードは、切れたと通知する',
      details: 'manifestLoadError',
      fatal: true,
      code: 404,
      want: [0, 1],
    },
  ])('$name', async ({ details, fatal, code, want }) => {
    const mediaRef = createRef<PlayerMedia | null>() as { current: PlayerMedia | null };
    const onError = vi.fn();
    const onTooLarge = vi.fn();
    render(
      <HlsPlayer
        url="/playlist.m3u8"
        mediaRef={mediaRef}
        live
        captions={false}
        onError={onError}
        onTooLarge={onTooLarge}
      />,
    );
    await vi.waitFor(() => expect(fake.FakeHls.instances).toHaveLength(1));
    act(() =>
      fake.FakeHls.instances[0]?.emit('error', {
        type: 'networkError',
        details,
        fatal,
        response: { code },
      }),
    );
    expect([onTooLarge.mock.calls.length, onError.mock.calls.length]).toEqual(want);
  });

  // 追いつかない設定に変えても、hls.js は速めていた再生を等速に戻さない。
  test.each([
    ['低遅延モードを切る', { live: true, lowLatency: false }],
    ['バッファの再生へ移る', { live: false, lowLatency: false }],
  ])('速めて追いつく途中で%sと、等速に戻す', async (_name, next) => {
    const mediaRef = createRef<PlayerMedia | null>() as { current: PlayerMedia | null };
    const element = (props: { live: boolean; lowLatency: boolean }) => (
      <HlsPlayer url="/playlist.m3u8" mediaRef={mediaRef} captions={false} {...props} />
    );
    const { rerender } = render(element({ live: true, lowLatency: true }));
    await vi.waitFor(() => expect(fake.FakeHls.instances).toHaveLength(1));
    const video = mediaRef.current?.video;
    if (video == null) {
      throw new Error('no video');
    }
    // hls.js が遅れを詰めるために速めたことにする。
    video.playbackRate = 1.1;

    rerender(element(next));
    expect(video.playbackRate).toBe(1);
  });

  test('録画とバッファの再生では、低遅延モードを切り替えても読み直しても、選んだ速さを変えない', async () => {
    const mediaRef = createRef<PlayerMedia | null>() as { current: PlayerMedia | null };
    const element = (url: string, lowLatency: boolean) => (
      <HlsPlayer
        url={url}
        mediaRef={mediaRef}
        live={false}
        lowLatency={lowLatency}
        captions={false}
      />
    );
    const { rerender } = render(element('/playlist.m3u8', false));
    await vi.waitFor(() => expect(fake.FakeHls.instances).toHaveLength(1));
    const video = mediaRef.current?.video;
    if (video == null) {
      throw new Error('no video');
    }
    video.playbackRate = 1.5;

    rerender(element('/playlist.m3u8', true));
    rerender(element('/playlist.m3u8', false));
    expect(video.playbackRate).toBe(1.5);

    rerender(element('/playlist.m3u8#1', false));
    await vi.waitFor(() => expect(fake.FakeHls.instances).toHaveLength(2));
    expect(video.playbackRate).toBe(1.5);
  });

  // データ放送を出すと、映像はデータ放送の層の中へ移る。蓋がその層より下にあると、CM のフレームを隠せない。
  test('CM を飛ぶ間の蓋は、データ放送の層より上、実況のコメントより下に重ねる', () => {
    const coverRef = createRef<PlayerCover | null>();
    render(
      <HlsPlayer
        url={null}
        mediaRef={createRef<PlayerMedia | null>()}
        live={false}
        captions={false}
        underlay={<p>データ放送</p>}
        overlay={<p>コメント</p>}
        coverRef={coverRef}
      />,
    );
    act(() => coverRef.current?.show('black'));

    expect(
      Array.from(document.querySelectorAll('p, [data-cm-cover]'), (element) => element.textContent),
    ).toEqual(['データ放送', '', 'コメント']);
  });
});
