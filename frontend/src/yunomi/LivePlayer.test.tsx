import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { type ReactNode, type RefObject, useEffect, useSyncExternalStore } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import type { DemoRoot } from '../demo';
import { GraphQLRequestError } from '../relay/requestError';
import { Route } from '../routes/play/live/$serviceId';
import { createDemoEnvironment, createTestEnvironment, renderRoute } from '../test/route';
import { mediaOf, type PlayerMedia } from './playerMedia';
import { slideSeekHoldMs, slideSeekThreshold } from './slideSeek';

// device は、テストごとに変える状態。decode は、この端末でデコードする経路を使えるか。dataBroadcast は、データ放送を出しているか。
// paused は、この端末でデコードするプレイヤーを一時停止しているか。hevcUhd は、BS4K の映像をそのまま再生できるか。pip は、プレイヤーを出している別のウィンドウの中の要素。出していなければ null。
const device = vi.hoisted(() => ({
  decode: false,
  hevcUhd: false,
  hls: false,
  dataBroadcast: false,
  paused: false,
  pip: null as HTMLElement | null,
}));

// 端末の能力は、既定では、ブラウザの中で変換する経路だけを使えるものにする。
vi.mock('./capabilities', () => ({
  detectCapabilities: () => ({
    convert: true,
    hls: device.hls,
    hevc: false,
    hevcUhd: device.hevcUhd,
    decode: device.decode,
  }),
}));

// 映像のプレイヤーは、読んでいるかどうかだけを示し、押すと接続が切れたことを、続けて 2 回押すと鳴らせない音声だったことを通知する
// ものに替える。読む URL は data-url に出し、操作バーはそのまま描く。
vi.mock('./TsPlayer', () => ({
  TsPlayer: ({
    url,
    keepPaused = false,
    onError,
    onUnsupportedAudio,
    controls,
  }: {
    url: string | null;
    keepPaused?: boolean;
    onError: () => void;
    onUnsupportedAudio?: () => void;
    controls: ReactNode;
  }) => (
    <>
      <button
        type="button"
        data-url={url ?? ''}
        data-keep-paused={keepPaused}
        onClick={onError}
        onDoubleClick={onUnsupportedAudio}
      >
        {url === null ? '読んでいない' : '読んでいる'}
      </button>
      {controls}
    </>
  ),
}));
// サーバーで変換した映像のプレイヤーは、押すと、変換できない解像度だったことを通知するものに替える。
vi.mock('./HlsPlayer', () => ({
  HlsPlayer: ({
    url,
    onTooLarge,
    controls,
  }: {
    url: string | null;
    onTooLarge: () => void;
    controls: ReactNode;
  }) => (
    <>
      <button type="button" onClick={onTooLarge}>
        {url === null ? '変換した映像を読んでいない' : '変換した映像を読んでいる'}
      </button>
      {controls}
    </>
  ),
}));
// この端末でデコードするプレイヤーは、映像に重ねるものも描く。映像として、device.paused のとおりに止まっているか再生している video を渡す。
vi.mock('./DecodePlayer', () => ({
  DecodePlayer: ({
    url,
    keepPaused = false,
    mediaRef,
    onError,
    overlay,
  }: {
    url: string | null;
    keepPaused?: boolean;
    mediaRef: RefObject<PlayerMedia | null>;
    onError: () => void;
    overlay: ReactNode;
  }) => {
    useEffect(() => {
      const video = document.createElement('video');
      Object.defineProperty(video, 'paused', { value: device.paused });
      mediaRef.current = mediaOf(video);

      return () => {
        mediaRef.current = null;
      };
    }, [mediaRef]);

    return (
      <>
        <button type="button" data-url={url ?? ''} data-keep-paused={keepPaused} onClick={onError}>
          {url === null ? '読んでいない' : '読んでいる'}
        </button>
        {overlay}
      </>
    );
  },
}));

// drains は、tenban が止まる前に通知した回数。notify で 1 回通知する。
const drains = vi.hoisted(() => {
  const listeners = new Set<() => void>();

  return {
    count: 0,
    subscribe: (listener: () => void) => {
      listeners.add(listener);

      return () => listeners.delete(listener);
    },
    notify() {
      this.count += 1;
      listeners.forEach((listener) => listener());
    },
  };
});
vi.mock('../changes/DataChanges', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../changes/DataChanges')>()),
  useStreamsDrains: () => useSyncExternalStore(drains.subscribe, () => drains.count),
}));

// データ放送の文書は Worker で受け取るので、出しているかどうかだけを決めるものに替える。
vi.mock('./useDataBroadcastFeature', () => ({
  useDataBroadcastFeature: () => ({
    layer: null,
    state: device.dataBroadcast ? 'shown' : 'off',
    receiving: false,
    keyGroups: new Set(),
    press: () => undefined,
    enabled: device.dataBroadcast,
    commands: {},
  }),
}));

// jsdom には Document Picture-in-Picture がないので、このページに置いた要素を、別のウィンドウの中の要素の代わりにする。
vi.mock('./useDocumentPictureInPicture', () => ({
  useDocumentPictureInPicture: () => ({
    supported: false,
    container: device.pip,
    window: null,
    open: () => Promise.resolve(),
    close: () => undefined,
  }),
}));

// 番組の情報は、重ねているかどうかだけを示す。
vi.mock('./ProgramOverlay', () => ({
  ProgramOverlay: ({ visible }: { visible: boolean }) =>
    visible ? <p>番組の情報を重ねている</p> : null,
}));

const signedOut = 'ログインしていません。ログインしてから開いてください';
const streamEnded = 'チューナーサーバーとの接続が切れました';

// openedAt は、ライブ視聴の画面を開く時刻。デモの録画が始まる時刻の前後 3 分に開くと、録画にチューナーを使われて切れたとみなし、
// 理由の文が変わる。流す時刻で結果が変わらないよう、録画の途中の時刻に固定する。
const openedAt = Date.parse('2026-12-23T18:15:00+09:00');

// openLive は、ライブ視聴の画面を開く。failure を入れると、視聴が切れた理由の読み込みを、そのエラーで失敗させる。
// failed は失敗させた回数。
async function openLive(service = 'Service:1024') {
  const recordings: { failure: Error | null; failed: number } = { failure: null, failed: 0 };
  vi.useFakeTimers({ now: openedAt, toFake: ['Date'] });
  const demo = createDemoEnvironment();
  const environment = createTestEnvironment((request, variables) => {
    if (recordings.failure !== null && request.name === 'ServiceIdRecordingsQuery') {
      recordings.failed++;

      return recordings.failure;
    }

    return demo
      .getNetwork()
      .execute(request, variables, {})
      .toPromise()
      .then((result) => result!);
  });
  await renderRoute(Route, '/play/live/$serviceId', `/play/live/${service}`, environment);
  await screen.findByRole('button', { name: '読んでいる' });
  // つなぎ直すまでの秒を早送りする。画面を開き終えるまでは、本物のタイマーで待つ。
  vi.useFakeTimers({ now: openedAt, shouldAdvanceTime: true });

  return recordings;
}

// disconnect は、視聴を切る。1 回目は、通知を出さずにすぐつなぎ直すので、もう一度切る。
async function disconnect() {
  fireEvent.click(screen.getByRole('button', { name: '読んでいる' }));
  await advance(0);
  fireEvent.click(screen.getByRole('button', { name: '読んでいる' }));
  await advance(0);
  expect(screen.getByRole('button', { name: '読んでいない' })).toBeTruthy();
}

const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

// advanceSeconds は、1 秒ずつ進める。残りの秒は描くたびに次の 1 秒を待つので、まとめて進めると 1 秒しか減らない。
async function advanceSeconds(seconds: number) {
  for (let i = 0; i < seconds; i++) {
    await advance(1_000);
  }
}

// openBuffered は、30 分前から録っているタイムシフトのバッファがあるサービスの、ライブ視聴の画面を開く。
async function openBuffered() {
  const environment = createDemoEnvironment((root: DemoRoot) => ({
    node: (args: { id: string }) => {
      const service = (root['node'] as (args: { id: string }) => object | null)(args);

      return service === null
        ? null
        : {
            ...service,
            // 実況のコメントは canvas に描くので、出さない。
            jikkyoChannelId: null,
            timeshiftBuffer: {
              from: new Date(Date.now() - 30 * 60_000).toISOString(),
              gaps: [],
              streamUrl: '/internal/streams/timeshift/1?from=x',
              hlsUrl: '/internal/streams/timeshift/1-0',
            },
          };
    },
  }));
  await renderRoute(Route, '/play/live/$serviceId', '/play/live/Service:1024', environment);
  await screen.findByRole('button', { name: '読んでいる' });
  vi.useFakeTimers({ shouldAdvanceTime: true });
}

const player = () => screen.getByRole('button', { name: '読んでいる' });

// loadedBuffer は、読んでいるバッファの、読み始めた位置 (秒) と、読み直した回数。バッファを読んでいなければ null。
function loadedBuffer(): { start: number; loads: number } | null {
  const match = /\/timeshift\/1\?from=x&start=([\d.]+)#(\d+)$/.exec(player().dataset['url'] ?? '');

  return match === null ? null : { start: Number(match[1]), loads: Number(match[2]) };
}

// pointer は、映像を包む要素に、指のイベントを送る。jsdom の PointerEvent の有無によらないよう、MouseEvent に足す。
function pointer(box: HTMLElement, type: string, x: number) {
  const event = new MouseEvent(type, { bubbles: true, cancelable: true, clientX: x, clientY: 0 });
  Object.assign(event, { pointerId: 1, pointerType: 'touch', isPrimary: true });
  act(() => {
    box.dispatchEvent(event);
  });
}

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  localStorage.clear();
  device.decode = false;
  device.hevcUhd = false;
  device.hls = false;
  device.dataBroadcast = false;
  device.paused = false;
  device.pip?.remove();
  device.pip = null;
});

describe('LivePlayer のつなぎ直し', () => {
  test('ログインが切れていたら、つなぎ直しをやめて理由を出す (#3031)', async () => {
    const recordings = await openLive();
    recordings.failure = new GraphQLRequestError('login required', 401, 'UNAUTHENTICATED');
    await disconnect();
    expect(recordings.failed).toBe(1);

    await advanceSeconds(70);

    expect(screen.queryByRole('button', { name: '読んでいる' })).toBeNull();
    expect(screen.getByRole('link', { name: signedOut }).getAttribute('href')).toBe('/login');
    expect(screen.queryByText(streamEnded)).toBeNull();
  });

  test('ログインが切れて止まった後も、「今すぐ再接続」で再開できる (#3031)', async () => {
    const recordings = await openLive();
    recordings.failure = new GraphQLRequestError('login required', 401, 'UNAUTHENTICATED');
    await disconnect();
    expect(screen.getByRole('link', { name: signedOut })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: '今すぐ再接続' }));
    await advance(10);

    expect(screen.getByRole('button', { name: '読んでいる' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: signedOut })).toBeNull();
  });

  test.each([
    { name: '理由を読めたとき', failure: null },
    {
      name: 'ログイン以外の理由で読めなかったとき',
      failure: new GraphQLRequestError('bad gateway', 502, undefined),
    },
  ])('$name は、間隔をおいてつなぎ直す', async ({ failure }) => {
    const recordings = await openLive();
    recordings.failure = failure;
    await disconnect();
    expect(screen.getByText(streamEnded)).toBeTruthy();

    await advanceSeconds(6);

    expect(screen.getByRole('button', { name: '読んでいる' })).toBeTruthy();
  });
});

describe('LivePlayer の詰め替え', () => {
  test.each([
    { name: 'ブラウザの中で変換する経路', service: 'Service:1024', decode: false },
    { name: 'ブラウザの中で詰め替える経路', service: 'Service:4101', decode: false },
    { name: 'この端末でデコードする経路', service: 'Service:1024', decode: true },
  ])('$name では、tenban が止まる通知で、すぐに読み直す (#1085)', async ({ service, decode }) => {
    device.hevcUhd = true;
    device.decode = decode;
    await openLive(service);
    const before = player().dataset['url'];

    act(() => drains.notify());

    expect(player().dataset['url']).not.toBe(before);
    expect(screen.queryByText(streamEnded)).toBeNull();
  });

  test('この端末でデコードする経路のライブを一時停止していれば、tenban が止まる通知では読み直さない (#3071)', async () => {
    device.decode = true;
    device.paused = true;
    await openLive();
    const before = player().dataset['url'];

    act(() => drains.notify());

    expect(player().dataset['url']).toBe(before);
  });

  test('鳴らせない音声なら、kyusu の映像を変換しない画質に移す', async () => {
    device.hevcUhd = true;
    device.hls = true;
    await openLive('Service:4101');
    fireEvent.click(screen.getByRole('radio', { name: '情報' }));
    await advance(0);

    fireEvent.doubleClick(player());
    await advance(0);

    expect(screen.queryByRole('button', { name: '読んでいる' })).toBeNull();
    expect(screen.getByText('オリジナル（4K、HEVC、サーバー側で処理）')).toBeTruthy();
  });

  test('サーバーで変換できない解像度なら、つなぎ直さずに理由を出し、変換しない画質に変えたら読み直す', async () => {
    device.hevcUhd = true;
    device.hls = true;
    localStorage.setItem('kotatsu.player.quality', '720p');
    const environment = createDemoEnvironment(() => ({
      transcoding: () => ({
        available: true,
        presets: [
          { name: 'source', height: 2160, codec: 'HEVC', passthrough: true, videoBitrate: 24_000 },
          { name: '720p', height: 720, codec: 'H264', passthrough: false, videoBitrate: 3_500 },
        ],
      }),
    }));
    await renderRoute(Route, '/play/live/$serviceId', '/play/live/Service:4101', environment);
    fireEvent.click(await screen.findByRole('button', { name: '変換した映像を読んでいる' }));
    const message = '映像の解像度が高すぎるため、サーバーで変換できません';
    await screen.findByText(message);
    vi.useFakeTimers({ shouldAdvanceTime: true });
    await advanceSeconds(70);
    expect(screen.getByRole('button', { name: '変換した映像を読んでいない' })).toBeTruthy();
    expect(screen.getByText(message)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: '設定' }));
    fireEvent.click(await screen.findByRole('combobox', { name: '画質' }));
    fireEvent.click(await screen.findByRole('option', { name: /サーバー側で処理/ }));
    await advance(0);
    expect(screen.getByRole('button', { name: '変換した映像を読んでいる' })).toBeTruthy();
    expect(screen.queryByText(message)).toBeNull();
  });

  test('再生の情報の画質を、メニューと同じ名前で出す', async () => {
    device.hevcUhd = true;
    await openLive('Service:4101');

    fireEvent.click(screen.getByRole('radio', { name: '情報' }));
    await advance(0);

    expect(screen.getByText('オリジナル（4K、HEVC）')).toBeTruthy();
  });
});

// routes は、バッファの TS をブラウザが読む経路。
const routes = [
  { name: 'ブラウザの中で変換する経路', decode: false },
  { name: 'この端末でデコードする経路', decode: true },
];

describe('LivePlayer のバッファの再生', () => {
  test.each(routes)('$name で配信が切れたら、今の位置から読み直す', async ({ decode }) => {
    device.decode = decode;
    await openBuffered();
    fireEvent.keyDown(window, { key: 'ArrowLeft' });
    const before = loadedBuffer();
    expect(before?.loads).toBe(1);

    fireEvent.click(player());
    await advance(0);

    expect(loadedBuffer()?.loads).toBe(2);
    expect(loadedBuffer()?.start).toBeCloseTo(before!.start, 0);
    expect(screen.queryByText(streamEnded)).toBeNull();

    // 続けて切れたら、ライブに戻る。
    fireEvent.click(player());
    await advance(0);

    expect(loadedBuffer()).toBeNull();
    expect(player().dataset['url']).toContain('session=');
  });

  test.each([
    { name: 'ブラウザの中で変換する経路', decode: false, paused: false },
    { name: 'この端末でデコードする経路', decode: true, paused: false },
    { name: 'この端末でデコードする経路で一時停止しているとき', decode: true, paused: true },
  ])(
    '$name に tenban が止まる通知が届いたら、今の位置から読み直す (#3071)',
    async ({ decode, paused }) => {
      device.decode = decode;
      device.paused = paused;
      await openBuffered();
      fireEvent.keyDown(window, { key: 'ArrowLeft' });
      const before = loadedBuffer();
      expect(before?.loads).toBe(1);

      act(() => drains.notify());

      expect(loadedBuffer()?.loads).toBe(2);
      expect(loadedBuffer()?.start).toBeCloseTo(before!.start, 0);
    },
  );

  test.each(routes)('$name で r を押すと、今の位置から読み直す', async ({ decode }) => {
    device.decode = decode;
    await openBuffered();
    fireEvent.keyDown(window, { key: 'ArrowLeft' });
    const before = loadedBuffer();
    expect(before?.loads).toBe(1);

    fireEvent.keyDown(window, { key: 'r' });
    await advance(0);

    expect(loadedBuffer()?.loads).toBe(2);
    expect(loadedBuffer()?.start).toBeCloseTo(before!.start, 0);
  });
});

describe('LivePlayer のつなぎ直しを待っている間の、tenban が止まる通知', () => {
  test('ライブなら、つなぎ直しを早めない', async () => {
    await openLive();
    await disconnect();

    act(() => drains.notify());

    expect(screen.getByRole('button', { name: '読んでいない' })).toBeTruthy();
  });

  test('バッファを再生していれば、今の位置から読み直す', async () => {
    await openBuffered();
    await disconnect();
    fireEvent.keyDown(window, { key: 'ArrowLeft' });
    expect(loadedBuffer()?.loads).toBe(1);

    act(() => drains.notify());

    expect(loadedBuffer()?.loads).toBe(2);
  });
});

describe('LivePlayer の一時停止したままの読み直し', () => {
  test.each(routes)(
    '$name は、バッファの再生中だけ、読み直しても一時停止のままにする',
    async ({ decode }) => {
      device.decode = decode;
      await openBuffered();
      expect(player().dataset['keepPaused']).toBe('false');

      fireEvent.keyDown(window, { key: 'ArrowLeft' });

      expect(loadedBuffer()).not.toBeNull();
      expect(player().dataset['keepPaused']).toBe('true');
    },
  );
});

describe('LivePlayer のシーク', () => {
  test('データ放送を出していても、← でバッファへ戻る', async () => {
    device.dataBroadcast = true;
    await openBuffered();
    expect(loadedBuffer()).toBeNull();

    fireEvent.keyDown(window, { key: 'ArrowLeft' });

    expect(loadedBuffer()?.loads).toBe(1);
  });

  test('この端末でデコードする経路でも、長押しして滑らせている間は、行き先の放送時刻を映像の上に出す (#1601)', async () => {
    device.decode = true;
    await openBuffered();
    fireEvent.keyDown(window, { key: 'ArrowLeft' });
    const before = loadedBuffer();
    const box = player().parentElement!;
    vi.spyOn(box, 'getBoundingClientRect').mockReturnValue({ width: 1_000 } as DOMRect);
    const clock = /^\d{2}:\d{2}:\d{2}$/;
    expect(screen.queryByText(clock)).toBeNull();

    pointer(box, 'pointerdown', 500);
    await advance(slideSeekHoldMs);
    pointer(box, 'pointermove', 500 - slideSeekThreshold);
    // プレイヤーの幅の 5 分の 1 を滑らせると、24 秒戻る。
    pointer(box, 'pointermove', 300 - slideSeekThreshold);

    expect(screen.getByText(clock)).toBeTruthy();

    pointer(box, 'pointerup', 300 - slideSeekThreshold);

    expect(screen.queryByText(clock)).toBeNull();
    expect(loadedBuffer()?.start).toBeCloseTo(before!.start - 24, 0);
  });

  test('放送中の位置から長押しして滑らせると、ライブの端から数えた位置へ移る (#1601)', async () => {
    await openBuffered();
    const box = player().parentElement!;
    vi.spyOn(box, 'getBoundingClientRect').mockReturnValue({ width: 1_000 } as DOMRect);

    pointer(box, 'pointerdown', 500);
    await advance(slideSeekHoldMs);
    pointer(box, 'pointermove', 500 - slideSeekThreshold);
    pointer(box, 'pointermove', 300 - slideSeekThreshold);
    pointer(box, 'pointerup', 300 - slideSeekThreshold);

    // バッファは 30 分 (1,800 秒) あり、24 秒戻る。画面を開くまでにかかった時間の分だけ、ライブの端は進む。
    const start = loadedBuffer()?.start;
    expect(start).toBeGreaterThan(1_800 - 25);
    expect(start).toBeLessThan(1_800 - 24 + 60);
  });
});

describe('LivePlayer を別のウィンドウに出しているとき', () => {
  test('放送中の番組の情報を操作バーと一緒に重ね、バッファを再生している間は重ねない (#438)', async () => {
    device.decode = true;
    device.pip = document.createElement('div');
    document.body.append(device.pip);
    await openBuffered();
    expect(screen.getByText('番組の情報を重ねている')).toBeTruthy();

    fireEvent.keyDown(window, { key: 'ArrowLeft' });

    expect(loadedBuffer()?.loads).toBe(1);
    expect(screen.queryByText('番組の情報を重ねている')).toBeNull();
  });
});

describe('スリープタイマーの「この番組が終わったら止める」', () => {
  test.each([
    {
      name: '同じ番組の番組名だけが変わったら、止めない',
      next: { name: 'プロ野球中継 延長戦' },
      pathname: '/play/live/Service:1024',
    },
    {
      name: '次の番組に変わったら、止める',
      next: { id: 'Program:next', name: 'こたつのニュース' },
      pathname: '/live',
    },
    { name: '次の番組がないまま終わっても、止める', next: null, pathname: '/live' },
  ])('$name', async ({ next, pathname }) => {
    // 開いたときに決める読み直しの時刻も早送りできるよう、開く前から時計を差し替える。
    vi.useFakeTimers({ now: openedAt, shouldAdvanceTime: true });
    // onAir は、放送中の番組。終了時刻が未定の番組は、1 分ごとに読み直す。
    let onAir: Record<string, unknown> | null = {
      id: 'Program:onAir',
      name: 'プロ野球中継',
      startAt: new Date(openedAt - 60 * 60_000).toISOString(),
      endAt: new Date(openedAt + 60 * 60_000).toISOString(),
      endUndecided: true,
    };
    const environment = createDemoEnvironment((root: DemoRoot) => ({
      guide: (args: { services?: string[] | null }) => {
        const rows = (root['guide'] as (args: object) => { programs: object[] }[])(args);

        return args.services?.[0] === 'Service:1024'
          ? rows.map((row) => ({
              ...row,
              programs: onAir === null ? [] : [{ ...row.programs[0], ...onAir }],
            }))
          : rows;
      },
    }));
    const { router } = await renderRoute(
      Route,
      '/play/live/$serviceId',
      '/play/live/Service:1024',
      environment,
    );
    fireEvent.click(await screen.findByRole('button', { name: '設定' }));
    fireEvent.click(await screen.findByRole('combobox', { name: 'スリープタイマー' }));
    fireEvent.click(await screen.findByRole('option', { name: 'この番組が終わったら止める' }));

    onAir = next === null ? null : { ...onAir, ...next };
    await advance(70_000);

    expect(screen.queryByText(/プロ野球中継$/)).toBeNull();
    expect(router.state.location.pathname).toBe(pathname);
  });
});
