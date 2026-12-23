import { act, cleanup, render } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { DecodePlayer } from './DecodePlayer';
import type { PlayerCover } from './playerCover';
import type { PlayerMedia } from './playerMedia';

// captions は、字幕を出しているかどうか。まだ決めていなければ null。
const captions = vi.hoisted(() => ({ visible: null as boolean | null }));

vi.mock('./captions', () => ({
  createCaptions: () => ({
    setVisible: (visible: boolean) => {
      captions.visible = visible;
    },
    setSuperimposeVisible: () => {},
    setStyle: () => {},
    destroy: () => {},
    reset: () => {},
    feedB24: () => {},
  }),
}));
// 音と映像は jsdom で動かないので、何も再生しないものに替える。
vi.mock('./decodeMedia', () => ({
  DecodeMedia: class extends EventTarget {
    readonly element: HTMLCanvasElement;
    readonly frame = null;
    readonly currentLoad = 0;
    readonly paused = true;
    readonly videoWidth = 0;
    readonly videoHeight = 0;

    constructor({ canvas }: { canvas: HTMLCanvasElement }) {
      super();
      this.element = canvas;
    }

    open() {}

    play() {
      return Promise.resolve();
    }

    pause() {}

    dispose() {}
  },
}));

// FakeWorker は、デコードする worker の代わり。何も返さない。
class FakeWorker extends EventTarget {
  postMessage() {}

  terminate() {}
}

beforeEach(() => {
  captions.visible = null;
  vi.stubGlobal('Worker', FakeWorker);
  // jsdom の canvas には、worker へ渡すメソッドがない。
  HTMLCanvasElement.prototype.transferControlToOffscreen = () => ({}) as OffscreenCanvas;
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  Reflect.deleteProperty(HTMLCanvasElement.prototype, 'transferControlToOffscreen');
});

function renderPlayer() {
  const mediaRef = createRef<PlayerMedia | null>();
  const coverRef = createRef<PlayerCover | null>();
  const player = (captionsShown: boolean) => (
    <DecodePlayer
      url="/internal/streams/recordings/01a21890-0175-7738-9d6d-a5327f94612c?start=0.0"
      mediaRef={mediaRef}
      captions={captionsShown}
      underlay={<p>データ放送</p>}
      overlay={<p>コメント</p>}
      coverRef={coverRef}
    />
  );
  const { rerender, unmount } = render(player(true));

  return {
    coverRef,
    // showCaptions は、字幕を出すかどうかを変えて、描き直す。
    showCaptions: (shown: boolean) => rerender(player(shown)),
    unmount,
  };
}

// covers は、出している蓋の要素。
const covers = () => document.querySelectorAll('[data-cm-cover]:not([hidden])');

// CM を自動で飛ばすときは、この経路でも、CM のフレームを蓋で隠す (#1512)。
describe('DecodePlayer の、CM を飛ぶ間の蓋', () => {
  test('蓋を出している間は字幕を消し、外したら戻す', () => {
    const { coverRef } = renderPlayer();
    expect(covers()).toHaveLength(0);
    expect(captions.visible).toBe(true);

    act(() => coverRef.current?.show('black'));
    expect(covers()).toHaveLength(1);
    expect(captions.visible).toBe(false);

    act(() => coverRef.current?.hide());
    expect(covers()).toHaveLength(0);
    expect(captions.visible).toBe(true);
  });

  test('蓋を出している間に字幕を出す設定にしても、蓋を外すまで字幕を出さない', () => {
    const { coverRef, showCaptions } = renderPlayer();
    showCaptions(false);
    act(() => coverRef.current?.show('black'));

    showCaptions(true);
    expect(captions.visible).toBe(false);

    act(() => coverRef.current?.hide());
    expect(captions.visible).toBe(true);
  });

  // データ放送を出すと、映像はデータ放送の層の中へ移る。蓋がその層より下にあると、CM のフレームを隠せない。
  test('蓋は、データ放送の層より上、実況のコメントより下に重ねる', () => {
    const { coverRef } = renderPlayer();
    act(() => coverRef.current?.show('black'));

    expect(
      Array.from(document.querySelectorAll('p, [data-cm-cover]'), (element) => element.textContent),
    ).toEqual(['データ放送', '', 'コメント']);
  });

  test('プレイヤーを取り除いたら、蓋の操作も取り除く', () => {
    const { coverRef, unmount } = renderPlayer();
    expect(coverRef.current).not.toBeNull();

    unmount();

    expect(coverRef.current).toBeNull();
  });
});
