import { act, cleanup, render, screen } from '@testing-library/react';
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { MantineProvider } from '@mantine/core';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { saveMiniPlayer } from './miniPlayer';
import { mediaOf } from './playerMedia';

// 小さなプレイヤーを押したときの移り先を記録する。ルーターは立てない。
const navigated: unknown[] = [];
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => (options: unknown) => {
    navigated.push(options);
  },
}));
import { useFullscreen } from './useFullscreen';
import { browserStorage } from './volume';
import {
  useHostedWatch,
  useWatchFullscreenTarget,
  useWatchMedia,
  useWatchMini,
  WatchHost,
  WatchHostProvider,
} from './WatchHost';

afterEach(() => {
  cleanup();
  saveMiniPlayer(browserStorage(), true);
  replaceVideo = () => {};
});

// Counter は、押した回数を保持する。ホストで描き直しても状態が残るかを確認する。
function Counter({ label }: { label: string }) {
  const [count, setCount] = useState(0);

  return (
    <button type="button" onClick={() => setCount(count + 1)}>
      {label}:{count}
    </button>
  );
}

// Route は、ルートの代わり。useHostedWatch に渡した要素を、ルートの位置に返す。
function Route({ label }: { label: string }) {
  return <div data-testid="route">{useHostedWatch(<Counter label={label} />)}</div>;
}

// App は、アプリの根元の代わり。ルートとホストを並べる。
function App({ route }: { route: ReactNode }) {
  return (
    <MantineProvider env="test">
      <WatchHostProvider>
        {route}
        <div data-testid="host">
          <WatchHost />
        </div>
      </WatchHostProvider>
    </MantineProvider>
  );
}

// replaceVideo は、描いている Player の映像を、プレイヤーがつなぎ直したときのように替える。
let replaceVideo: (video: HTMLVideoElement) => void = () => {};

// Player は、視聴の画面の代わり。再生中かを playing で決める映像と、小さく描いているかを出す。
// 視聴の画面と同じく、映している映像の経路をホストに保持させる。
function Player({ playing }: { playing: boolean }) {
  const mini = useWatchMini();
  const [video, setVideo] = useState<HTMLVideoElement | null>(null);
  // テストから替えられるよう、描いた後に外へ渡す。描く間に外の変数を書き換えない。
  useEffect(() => {
    replaceVideo = setVideo;
  }, []);
  useWatchMedia(video === null ? null : mediaOf(video));

  return (
    <div>
      <video
        ref={(element) => {
          if (element !== null) {
            // jsdom の映像は再生できないので、再生中かだけを決める。
            Object.defineProperty(element, 'paused', { configurable: true, value: !playing });
            setVideo((current) => current ?? element);
          }
        }}
      >
        {/* 字幕のトラックを持たない映像は、jsx-a11y の media-has-caption に当たるので、空のトラックを置く。 */}
        <track kind="captions" />
      </video>
      <span data-testid="mode">{mini ? 'mini' : 'page'}</span>
    </div>
  );
}

function PlayerRoute({ playing }: { playing: boolean }) {
  return <>{useHostedWatch(<Player playing={playing} />)}</>;
}

describe('小さなプレイヤー', () => {
  test('再生中にルートを離れたら、閉じずに小さく描き、閉じる操作で閉じる', () => {
    const { rerender } = render(<App route={<PlayerRoute playing />} />);
    expect(screen.getByTestId('mode').textContent).toBe('page');

    rerender(<App route={null} />);
    expect(screen.getByTestId('mode').textContent).toBe('mini');

    // 押すと、視聴の画面へ戻る。
    act(() => {
      screen.getAllByRole('button', { name: 'player.mini.open' })[0]?.click();
    });
    expect(navigated).toEqual([{ href: window.location.pathname }]);

    act(() => {
      screen.getByRole('button', { name: 'player.mini.close' }).click();
    });
    expect(screen.getByTestId('host').textContent).toBe('');
  });

  test('全画面のまま小さく描いたら、全画面を抜ける (#2812)', () => {
    const { rerender } = render(<App route={<PlayerRoute playing />} />);
    // 全画面にしているのは、視聴の画面の外枠。
    const frame = screen.getByTestId('host').firstElementChild;
    Object.defineProperty(document, 'fullscreenElement', { configurable: true, value: frame });
    const exitFullscreen = vi.fn(() => Promise.resolve());
    Object.defineProperty(document, 'exitFullscreen', {
      configurable: true,
      value: exitFullscreen,
    });
    try {
      rerender(<App route={null} />);
      expect(screen.getByTestId('mode').textContent).toBe('mini');
      expect(exitFullscreen).toHaveBeenCalledOnce();
    } finally {
      Reflect.deleteProperty(document, 'fullscreenElement');
      Reflect.deleteProperty(document, 'exitFullscreen');
    }
  });

  test('小さなプレイヤーの一時停止のボタンで、映像を止める', () => {
    const { rerender } = render(<App route={<PlayerRoute playing />} />);
    const video = screen.getByTestId('host').querySelector('video');
    const pause = vi.fn();
    if (video !== null) {
      Object.defineProperty(video, 'pause', { configurable: true, value: pause });
    }
    rerender(<App route={null} />);

    act(() => {
      screen.getByRole('button', { name: 'player.mini.pause' }).click();
    });
    expect(pause).toHaveBeenCalledOnce();
  });

  test('小さく描いている間に映像が作り直されたら、新しい映像を止める (#1730)', () => {
    const { rerender } = render(<App route={<PlayerRoute playing />} />);
    rerender(<App route={null} />);
    const old = screen.getByTestId('host').querySelector('video');
    const oldPause = vi.fn();
    if (old !== null) {
      Object.defineProperty(old, 'pause', { configurable: true, value: oldPause });
    }
    act(() => {
      screen.getByRole('button', { name: 'player.mini.pause' }).click();
    });
    expect(oldPause).toHaveBeenCalledOnce();

    // プレイヤーがつなぎ直すと、裏で読み込んだ組の映像に替え、視聴の画面は新しい映像の経路を保持させ直す。
    // 裏で読み込んでいる間は、プレイヤーは古い映像のまま通知する (TsPlayer の onMedia)。
    const next = document.createElement('video');
    Object.defineProperty(next, 'paused', { configurable: true, value: false });
    const pause = vi.fn();
    Object.defineProperty(next, 'pause', { configurable: true, value: pause });
    act(() => replaceVideo(next));

    act(() => {
      screen.getByRole('button', { name: 'player.mini.pause' }).click();
    });
    expect(pause).toHaveBeenCalledOnce();
    expect(oldPause).toHaveBeenCalledOnce();
  });

  test('止めていたら、ルートを離れたときに閉じる', () => {
    const { rerender } = render(<App route={<PlayerRoute playing={false} />} />);
    rerender(<App route={null} />);

    expect(screen.getByTestId('host').textContent).toBe('');
  });

  test('小さなプレイヤーを切っていたら、再生中でも閉じる', () => {
    saveMiniPlayer(browserStorage(), false);
    const { rerender } = render(<App route={<PlayerRoute playing />} />);
    rerender(<App route={null} />);

    expect(screen.getByTestId('host').textContent).toBe('');
  });

  test('視聴の画面に戻ったら、作り直さずに大きく描く', () => {
    const { rerender } = render(<App route={<PlayerRoute playing />} />);
    const video = screen.getByTestId('host').querySelector('video');
    rerender(<App route={null} />);
    rerender(<App route={<PlayerRoute playing />} />);

    expect(screen.getByTestId('mode').textContent).toBe('page');
    expect(screen.getByTestId('host').querySelector('video')).toBe(video);
  });
});

// FullscreenPlayer は、全画面にできるプレイヤーの代わり。視聴の画面と同じく、外枠を全画面にする。
function FullscreenPlayer({ service }: { service: string }) {
  const box = useRef<HTMLDivElement>(null);
  const { active, toggle } = useFullscreen(box, useWatchFullscreenTarget());

  return (
    <div ref={box}>
      <button type="button" onClick={toggle}>
        {service}:{active ? '全画面' : '通常'}
      </button>
    </div>
  );
}

// LiveRoute は、ライブ視聴のルートの代わり。局を替えるとプレイヤーを作り直す。service が null なら、局を読めなかったことにする。
function LiveRoute({ service }: { service: string | null }) {
  return (
    <>
      {useHostedWatch(
        service === null ? (
          <p>読めませんでした</p>
        ) : (
          <FullscreenPlayer key={service} service={service} />
        ),
      )}
    </>
  );
}

describe('全画面のまま局を替えたとき', () => {
  // settle は、プレイヤーを外した後の、少し待ってからの後始末を済ませる。
  const settle = () => act(() => new Promise((resolve) => setTimeout(resolve, 0)));
  const frameOf = () => screen.getByTestId('host').firstElementChild as HTMLElement;

  afterEach(() => {
    vi.unstubAllGlobals();
    for (const name of ['fullscreenEnabled', 'fullscreenElement']) {
      Reflect.deleteProperty(document, name);
    }
  });

  test('ウィンドウいっぱいに広げたまま局を替えたら、読めない局を挟んでも広げたままにする', async () => {
    Object.defineProperty(document, 'fullscreenEnabled', { configurable: true, value: false });
    const { rerender } = render(<App route={<LiveRoute service="1" />} />);
    act(() => screen.getByRole('button', { name: '1:通常' }).click());

    for (const service of ['2', null, '3']) {
      rerender(<App route={<LiveRoute service={service} />} />);
      await settle();
      expect(frameOf().style.position).toBe('fixed');
    }
    act(() => screen.getByRole('button', { name: '3:全画面' }).click());

    expect(frameOf().style.position).toBe('');
    expect(screen.getByRole('button', { name: '3:通常' })).toBeTruthy();
  });

  test('ウィンドウいっぱいに広げたまま替えた局を読めず、視聴の画面を離れたら、次に開く画面に広げた状態を残さない', async () => {
    Object.defineProperty(document, 'fullscreenEnabled', { configurable: true, value: false });
    const { rerender } = render(<App route={<LiveRoute service="1" />} />);
    act(() => screen.getByRole('button', { name: '1:通常' }).click());
    rerender(<App route={<LiveRoute service={null} />} />);
    await settle();
    rerender(<App route={null} />);
    await settle();
    rerender(<App route={<LiveRoute service="2" />} />);

    expect(screen.getByRole('button', { name: '2:通常' })).toBeTruthy();
    expect(frameOf().style.position).toBe('');
  });

  test('全画面のまま替えた局を読めなくても横向きの固定を残し、視聴の画面を離れたら外す', async () => {
    const unlock = vi.fn();
    vi.stubGlobal('screen', { orientation: { lock: () => Promise.resolve(), unlock } });
    let fullscreen: Element | null = null;
    // ブラウザは、全画面の要素が文書から外れると、全画面を解く。
    Object.defineProperty(document, 'fullscreenElement', {
      configurable: true,
      get: () => (fullscreen?.isConnected === true ? fullscreen : null),
    });
    const { rerender } = render(<App route={<LiveRoute service="1" />} />);
    fullscreen = frameOf();
    act(() => void document.dispatchEvent(new Event('fullscreenchange')));
    rerender(<App route={<LiveRoute service="2" />} />);
    rerender(<App route={<LiveRoute service={null} />} />);
    await settle();
    expect(unlock).not.toHaveBeenCalled();

    rerender(<App route={null} />);
    await settle();
    expect(unlock).toHaveBeenCalled();
  });
});

describe('useHostedWatch', () => {
  test('ルートの位置ではなく、置き場で描く', () => {
    render(<App route={<Route label="live" />} />);

    expect(screen.getByTestId('host').textContent).toBe('live:0');
    expect(screen.getByTestId('route').textContent).toBe('');
  });

  test('ルートが描き直しても、置き場の要素は作り直さず、状態を保つ', () => {
    const { rerender } = render(<App route={<Route label="live" />} />);
    act(() => {
      screen.getByRole('button').click();
    });
    expect(screen.getByRole('button').textContent).toBe('live:1');

    rerender(<App route={<Route label="other" />} />);
    expect(screen.getByRole('button').textContent).toBe('other:1');
  });

  test('ルートを離れたら、置き場から下ろす', () => {
    const { rerender } = render(<App route={<Route label="live" />} />);
    rerender(<App route={null} />);

    expect(screen.getByTestId('host').textContent).toBe('');
  });

  test('置き場がなければ、その場で描く', () => {
    render(<Route label="live" />);

    expect(screen.getByTestId('route').textContent).toBe('live:0');
  });
});
