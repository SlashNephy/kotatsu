import { act, cleanup, render } from '@testing-library/react';
import { useRef } from 'react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import classes from './TsPlayer.module.css';
import { settleMs } from './settleDelay';
import { mediaOf, type PlayerMedia } from './playerMedia';
import { RemoteKey, useDataBroadcast } from './useDataBroadcast';

// FakeBrowser は、BMLBrowser の代わり。イベントを外から送り、映像の位置の有無を決められる。
const fake = vi.hoisted(() => {
  class FakeBrowser extends EventTarget {
    static instances: FakeBrowser[] = [];
    readonly mediaElement: HTMLElement;
    // videoPlane は、いまのページの映像の位置。null なら、映像の位置がないページ。
    videoPlane: HTMLElement | null = document.createElement('object');
    // pressed は、押したリモコンのボタン (keydown) の順。
    readonly pressed: number[] = [];
    readonly content = {
      processKeyDown: (key: number) => {
        this.pressed.push(key);
      },
      processKeyUp: () => {},
      // bmlDocument は、今の文書。node に、web-bml が描いた要素の根を入れる。null なら、待機文書とみなさない。
      bmlDocument: { documentElement: { node: null as Element | null } },
    };

    // options は、作るときに渡された設定。文書から呼ばれる API (選局など) を、テストから呼ぶのに使う。
    readonly options: {
      mediaElement: HTMLElement;
      epg?: { tune?: (networkId: number, transportStreamId: number, serviceId: number) => boolean };
      setMainAudioStreamCallback?: (componentId: number, channelId?: number) => boolean;
      ip?: { isIPConnected?: () => number; transmitTextDataOverIP?: unknown };
    };

    constructor(options: FakeBrowser['options']) {
      super();
      this.options = options;
      this.mediaElement = options.mediaElement;
      FakeBrowser.instances.push(this);
    }

    getVideoElement() {
      return this.videoPlane;
    }

    emitMessage() {}

    destroy() {}
  }

  return { FakeBrowser };
});

vi.mock('web-bml', () => ({ BMLBrowser: fake.FakeBrowser }));

// FakeWorker は、Web Worker の代わり。読み終えたことを、外から通知できる。
class FakeWorker extends EventTarget {
  static last: FakeWorker | null = null;

  constructor() {
    super();
    FakeWorker.last = this;
  }

  postMessage() {}

  terminate() {}

  send(data: unknown) {
    this.dispatchEvent(new MessageEvent('message', { data }));
  }
}

beforeEach(() => {
  fake.FakeBrowser.instances = [];
  players.length = 0;
  vi.stubGlobal('Worker', FakeWorker);
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

// players は、Harness が作った video。データ放送の中へ移ると、文書から探せなくなるので、ここで持つ。
const players: HTMLVideoElement[] = [];

// Harness は、TsPlayer と同じく、映像の要素 (.media) の中に video を置き、データ放送の層を重ねる。
// url は、データ放送を受け取る先。変えると、録画をシークしたときと同じく、文書を作り直す。
function Harness({
  shown = true,
  receive = true,
  url = '/internal/streams/services/3273601024/data-broadcast',
}: {
  shown?: boolean;
  receive?: boolean;
  url?: string;
}) {
  const mediaRef = useRef<PlayerMedia | null>(null);
  const { layer, state, receiving, press } = useDataBroadcast(
    receive ? { url, serviceId: 1024 } : null,
    mediaRef,
    shown,
    false,
  );

  return (
    <div>
      <div
        className={classes.media}
        data-testid="media"
        ref={(element) => {
          if (element !== null && mediaRef.current === null) {
            const video = document.createElement('video');
            element.append(video);
            mediaRef.current = mediaOf(video);
            players.push(video);
          }
        }}
      />
      {layer}
      <span data-testid="state">{state}</span>
      <span data-testid="receiving">{String(receiving)}</span>
      <button type="button" data-testid="up" aria-label="上" onClick={() => press(RemoteKey.up)} />
    </div>
  );
}

// standbyRoot は、映像だけを描き、d ボタンを待つ待機文書の根を返す。
function standbyRoot(): Element {
  const root = document.createElement('bml');
  const head = document.createElement('head');
  head.innerHTML =
    '<bevent><beitem type="DataButtonPressed" subscribe="subscribe"></beitem></bevent>';
  const body = document.createElement('body');
  body.innerHTML = '<object arib-type="video/X-arib-mpeg2"></object>';
  root.append(head, body);
  document.body.append(root);

  return root;
}

const load = new CustomEvent('load', { detail: { resolution: { width: 960, height: 540 } } });

describe('useDataBroadcast', () => {
  test('受け取るのをやめたあとは、出したり消したりしても、片付けた文書を操作しない', () => {
    vi.useFakeTimers();
    try {
      const { rerender } = render(<Harness shown={false} />);
      const browser = fake.FakeBrowser.instances[0];
      act(() => {
        browser?.dispatchEvent(load);
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: false }));
      });
      // 視聴が切れたときなど、受け取るのをやめる。
      rerender(<Harness shown={false} receive={false} />);
      rerender(<Harness shown receive={false} />);
      rerender(<Harness shown={false} receive={false} />);
      act(() => {
        vi.advanceTimersByTime(5000);
      });

      expect(browser?.pressed).toEqual([]);
    } finally {
      vi.useRealTimers();
    }
  });

  test('受け取る先が変わって片付けた文書が、後から読み込みを終えても、映像を取らせない (#3057)', () => {
    vi.useFakeTimers();
    try {
      const { getByTestId, rerender } = render(<Harness url="/recordings/1?start=0" />);
      const old = fake.FakeBrowser.instances[0];
      act(() => {
        old?.dispatchEvent(load);
      });
      // 録画をシークすると、受け取る先が変わる。
      rerender(<Harness url="/recordings/1?start=60" />);
      const current = fake.FakeBrowser.instances[1];
      expect(current).toBeDefined();
      act(() => {
        old?.dispatchEvent(load);
        old?.dispatchEvent(new CustomEvent('invisible', { detail: true }));
        old?.dispatchEvent(new CustomEvent('invisible', { detail: false }));
        vi.advanceTimersByTime(5000);
      });

      const video = players.at(-1) ?? null;
      expect(getByTestId('media').contains(video)).toBe(true);
      expect(old?.pressed).toEqual([]);

      // 新しい文書を読んだら、映像はその中へ移る。
      act(() => {
        current?.dispatchEvent(load);
      });
      expect(current?.mediaElement.contains(video)).toBe(true);
    } finally {
      vi.useRealTimers();
    }
  });

  test('出してから、データ放送の画面を出せるまでを、受信中とする', () => {
    vi.useFakeTimers();
    try {
      const { getByTestId } = render(<Harness shown />);
      const browser = fake.FakeBrowser.instances[0];
      expect(getByTestId('receiving').textContent).toBe('true');
      act(() => {
        browser?.dispatchEvent(load);
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: true }));
        vi.advanceTimersByTime(0);
      });
      expect(getByTestId('receiving').textContent).toBe('true');
      act(() => {
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: false }));
      });
      // 受信中の通知は、消すのを少し遅らせる (#445)。
      expect(getByTestId('receiving').textContent).toBe('true');
      act(() => {
        vi.advanceTimersByTime(settleMs);
      });
      expect(getByTestId('receiving').textContent).toBe('false');
    } finally {
      vi.useRealTimers();
    }
  });

  test('データ放送を閉じたら、受信中の通知をすぐに消す', () => {
    const { getByTestId, rerender } = render(<Harness shown />);
    expect(getByTestId('receiving').textContent).toBe('true');

    rerender(<Harness shown={false} />);
    expect(getByTestId('receiving').textContent).toBe('false');
  });

  test('出していない間は、裏で受け取っていても受信中としない', () => {
    const { getByTestId } = render(<Harness shown={false} />);

    expect(getByTestId('receiving').textContent).toBe('false');
  });

  test('出していない間も裏で受け取り、出したら d ボタンで入る', () => {
    vi.useFakeTimers();
    try {
      const { rerender } = render(<Harness shown={false} />);
      const browser = fake.FakeBrowser.instances[0];
      expect(browser).toBeDefined();
      act(() => {
        browser?.dispatchEvent(load);
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: true }));
        vi.advanceTimersByTime(5000);
      });
      // 出していない間は、押さず、映像もプレイヤーに残す。
      expect(browser?.pressed).toEqual([]);
      expect(players[0]?.isConnected && browser?.mediaElement.contains(players[0])).toBe(false);

      rerender(<Harness shown />);
      act(() => {
        vi.advanceTimersByTime(0);
      });
      expect(browser?.pressed).toEqual([RemoteKey.d]);
    } finally {
      vi.useRealTimers();
    }
  });

  test('見えても、待機文書なら押し続け、中身のある文書に移ったら止める (#717)', () => {
    vi.useFakeTimers();
    try {
      render(<Harness shown />);
      const browser = fake.FakeBrowser.instances[0];
      act(() => {
        browser?.dispatchEvent(load);
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: false }));
      });
      if (browser !== undefined) {
        browser.content.bmlDocument.documentElement.node = standbyRoot();
      }
      // 読んで 1 秒たったら確認し、待機文書なら押す。
      act(() => {
        vi.advanceTimersByTime(1100);
      });
      expect(browser?.pressed).toEqual([RemoteKey.d]);
      // 待機文書のままなら、間を空けて押し直す。
      act(() => {
        vi.advanceTimersByTime(3000);
      });
      expect(browser?.pressed).toEqual([RemoteKey.d, RemoteKey.d]);

      // 内容のある文書へ移ったら、もう押さない。
      if (browser !== undefined) {
        browser.content.bmlDocument.documentElement.node = document.createElement('bml');
      }
      act(() => {
        browser?.dispatchEvent(load);
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: false }));
        vi.advanceTimersByTime(10_000);
      });
      expect(browser?.pressed).toEqual([RemoteKey.d, RemoteKey.d]);
    } finally {
      vi.useRealTimers();
    }
  });

  test('裏で受け取っている間に読んだ待機文書は、出したときに押す', () => {
    vi.useFakeTimers();
    try {
      const { rerender } = render(<Harness shown={false} />);
      const browser = fake.FakeBrowser.instances[0];
      if (browser !== undefined) {
        browser.content.bmlDocument.documentElement.node = standbyRoot();
      }
      act(() => {
        browser?.dispatchEvent(load);
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: false }));
        vi.advanceTimersByTime(5000);
      });
      expect(browser?.pressed).toEqual([]);

      rerender(<Harness shown />);
      act(() => {
        vi.advanceTimersByTime(1);
      });
      expect(browser?.pressed).toEqual([RemoteKey.d]);
    } finally {
      vi.useRealTimers();
    }
  });

  test('利用者がリモコンを使ったら、待機文書でも押さない', () => {
    vi.useFakeTimers();
    try {
      const { getByTestId } = render(<Harness shown />);
      const browser = fake.FakeBrowser.instances[0];
      act(() => {
        browser?.dispatchEvent(load);
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: false }));
      });
      act(() => {
        getByTestId('up').click();
      });
      if (browser !== undefined) {
        browser.content.bmlDocument.documentElement.node = standbyRoot();
      }
      act(() => {
        browser?.dispatchEvent(load);
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: false }));
        vi.advanceTimersByTime(10_000);
      });
      expect(browser?.pressed).toEqual([RemoteKey.up]);
    } finally {
      vi.useRealTimers();
    }
  });

  test('押し直しを回数で諦めた後に、次の文書を読んだら、また押し直す (#718)', () => {
    vi.useFakeTimers();
    try {
      render(<Harness shown />);
      const browser = fake.FakeBrowser.instances[0];
      act(() => {
        browser?.dispatchEvent(load);
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: true }));
        vi.advanceTimersByTime(60_000);
      });
      // 共通の起動文書が、1 分ほど待っている間に、押し直しを諦める。
      const gaveUpAt = browser?.pressed.length ?? 0;
      expect(gaveUpAt).toBeGreaterThan(0);
      act(() => {
        vi.advanceTimersByTime(10_000);
      });
      expect(browser?.pressed.length).toBe(gaveUpAt);

      // 局の文書を読んだら、また押し、見えたら止める。
      act(() => {
        browser?.dispatchEvent(load);
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: true }));
        vi.advanceTimersByTime(0);
      });
      expect(browser?.pressed.length).toBe(gaveUpAt + 1);
      act(() => {
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: false }));
        vi.advanceTimersByTime(10_000);
      });
      expect(browser?.pressed.length).toBe(gaveUpAt + 1);
    } finally {
      vi.useRealTimers();
    }
  });

  test('文書が見えて押すのを止めた後は、次の文書を読んでも押さない', () => {
    vi.useFakeTimers();
    try {
      render(<Harness shown />);
      const browser = fake.FakeBrowser.instances[0];
      act(() => {
        browser?.dispatchEvent(load);
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: false }));
        vi.advanceTimersByTime(5000);
      });
      expect(browser?.pressed).toEqual([]);
      // 見えている文書から、文書の中の操作で、隠れた文書へ移っても、勝手に押さない。
      act(() => {
        browser?.dispatchEvent(load);
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: true }));
        vi.advanceTimersByTime(5000);
      });
      expect(browser?.pressed).toEqual([]);
    } finally {
      vi.useRealTimers();
    }
  });

  test('出すのをやめても受け取りは続け、見えている文書なら d ボタンで最初の文書へ戻す', () => {
    vi.useFakeTimers();
    try {
      const { rerender } = render(<Harness shown />);
      const browser = fake.FakeBrowser.instances[0];
      act(() => {
        browser?.dispatchEvent(load);
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: true }));
        vi.advanceTimersByTime(0);
        browser?.dispatchEvent(load);
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: false }));
      });
      expect(browser?.pressed).toEqual([RemoteKey.d]);

      rerender(<Harness shown={false} />);
      expect(fake.FakeBrowser.instances).toHaveLength(1);
      expect(browser?.pressed).toEqual([RemoteKey.d, RemoteKey.d]);

      // 戻った見えない文書から、次に出すときも d ボタンで入る。
      act(() => {
        browser?.dispatchEvent(load);
        browser?.dispatchEvent(new CustomEvent('invisible', { detail: true }));
      });
      rerender(<Harness shown />);
      act(() => {
        vi.advanceTimersByTime(0);
      });
      expect(browser?.pressed).toEqual([RemoteKey.d, RemoteKey.d, RemoteKey.d]);
    } finally {
      vi.useRealTimers();
    }
  });

  test.each([
    {
      name: '見えない文書を読んだら、文書が見えるようになるまで d ボタンを押し直す',
      steps: (browser: InstanceType<typeof fake.FakeBrowser>) => {
        browser.dispatchEvent(load);
        browser.dispatchEvent(new CustomEvent('invisible', { detail: true }));
        vi.advanceTimersByTime(600);
        browser.dispatchEvent(new CustomEvent('invisible', { detail: false }));
        vi.advanceTimersByTime(5000);
      },
      wantPresses: 4,
    },
    {
      name: '同じ見えない文書を読み直しても、待たずに押し直しを続ける',
      steps: (browser: InstanceType<typeof fake.FakeBrowser>) => {
        browser.dispatchEvent(load);
        browser.dispatchEvent(new CustomEvent('invisible', { detail: true }));
        vi.advanceTimersByTime(400);
        browser.dispatchEvent(load);
        browser.dispatchEvent(new CustomEvent('invisible', { detail: true }));
        vi.advanceTimersByTime(200);
      },
      wantPresses: 4,
    },
    {
      name: '最初から見える文書なら、押さない',
      steps: (browser: InstanceType<typeof fake.FakeBrowser>) => {
        browser.dispatchEvent(load);
        browser.dispatchEvent(new CustomEvent('invisible', { detail: false }));
        vi.advanceTimersByTime(5000);
      },
      wantPresses: 0,
    },
    {
      name: '見えるようにならなくても、押し直すのは決まった回数まで',
      steps: (browser: InstanceType<typeof fake.FakeBrowser>) => {
        browser.dispatchEvent(load);
        browser.dispatchEvent(new CustomEvent('invisible', { detail: true }));
        vi.advanceTimersByTime(60_000);
      },
      wantPresses: 100,
    },
  ])('$name', ({ steps, wantPresses }) => {
    vi.useFakeTimers();
    try {
      render(<Harness />);
      const browser = fake.FakeBrowser.instances[0];
      expect(browser).toBeDefined();
      act(() => {
        if (browser !== undefined) {
          steps(browser);
        }
      });

      expect(browser?.pressed).toEqual(Array.from({ length: wantPresses }, () => RemoteKey.d));
    } finally {
      vi.useRealTimers();
    }
  });

  test.each([
    {
      name: '文書を表示したら、映像をデータ放送の中へ移す',
      steps: (browser: InstanceType<typeof fake.FakeBrowser>) => {
        browser.dispatchEvent(load);
      },
      wantInBroadcast: true,
      wantState: 'shown',
    },
    {
      // web-bml は、読んだ文書が見えるかを load の直後に通知する。隠れた文書なら、待たずに映像をプレイヤーへ戻す (#445)。
      name: '読んだ直後に隠れた文書と分かったら、待たずに映像をプレイヤーへ戻す',
      steps: (browser: InstanceType<typeof fake.FakeBrowser>) => {
        browser.dispatchEvent(load);
        browser.dispatchEvent(new CustomEvent('invisible', { detail: true }));
      },
      wantInBroadcast: false,
      wantState: 'shown',
    },
    {
      name: '文書が隠れている間に読み込んでも、映像はプレイヤーに残す',
      steps: (browser: InstanceType<typeof fake.FakeBrowser>) => {
        browser.dispatchEvent(new CustomEvent('invisible', { detail: true }));
        browser.dispatchEvent(load);
      },
      wantInBroadcast: false,
      wantState: 'shown',
    },
    {
      name: '映像の位置がないページを表示し直しても、映像はプレイヤーに残す',
      steps: (browser: InstanceType<typeof fake.FakeBrowser>) => {
        browser.videoPlane = null;
        browser.dispatchEvent(load);
        browser.dispatchEvent(new CustomEvent('invisible', { detail: true }));
        browser.dispatchEvent(new CustomEvent('invisible', { detail: false }));
      },
      wantInBroadcast: false,
      wantState: 'shown',
    },
    {
      name: '文書がまた表示されたら、映像をデータ放送の中へ戻す',
      steps: (browser: InstanceType<typeof fake.FakeBrowser>) => {
        browser.dispatchEvent(load);
        browser.dispatchEvent(new CustomEvent('invisible', { detail: true }));
        browser.dispatchEvent(new CustomEvent('invisible', { detail: false }));
      },
      wantInBroadcast: true,
      wantState: 'shown',
    },
    {
      name: 'TS を読めなくなったら、映像をプレイヤーへ戻す',
      steps: (browser: InstanceType<typeof fake.FakeBrowser>) => {
        browser.dispatchEvent(load);
        FakeWorker.last?.send({ type: 'kotatsu:end', error: true });
      },
      wantInBroadcast: false,
      wantState: 'ended',
    },
  ])('$name', ({ steps, wantInBroadcast, wantState }) => {
    vi.useFakeTimers();
    try {
      const { getByTestId } = render(<Harness />);
      const [browser] = fake.FakeBrowser.instances;
      if (browser === undefined) {
        throw new Error('BMLBrowser is not created');
      }

      // 見えるか隠れるかの変化は、落ち着いてから反映するので、その分を進める (#445)。
      act(() => {
        steps(browser);
        vi.advanceTimersByTime(settleMs);
      });

      const video = players.at(-1) ?? null;
      expect(browser.mediaElement.contains(video)).toBe(wantInBroadcast);
      expect(getByTestId('media').contains(video)).toBe(!wantInBroadcast);
      expect(getByTestId('state').textContent).toBe(wantState);
    } finally {
      vi.useRealTimers();
    }
  });

  describe('データ放送の接続だけが切れたら', () => {
    test.each([
      {
        name: '理由が分からなければ、5 秒後につなぎ直す',
        end: { error: true },
        after: 5000,
        browsers: 2,
      },
      { name: '5 秒たつまでは、つなぎ直さない', end: { error: true }, after: 4999, browsers: 1 },
      { name: '読み終えただけでも、つなぎ直す', end: { error: false }, after: 5000, browsers: 2 },
      { name: '5xx なら、つなぎ直す', end: { error: true, status: 503 }, after: 5000, browsers: 2 },
      {
        name: '4xx なら、つなぎ直さない',
        end: { error: true, status: 404 },
        after: 120_000,
        browsers: 1,
      },
    ])('$name', ({ end, after, browsers }) => {
      vi.useFakeTimers();
      try {
        render(<Harness shown />);
        act(() => {
          fake.FakeBrowser.instances[0]?.dispatchEvent(load);
          FakeWorker.last?.send({ type: 'kotatsu:end', ...end });
        });
        act(() => {
          vi.advanceTimersByTime(after);
        });

        expect(fake.FakeBrowser.instances).toHaveLength(browsers);
      } finally {
        vi.useRealTimers();
      }
    });

    test('つなぎ直せないうちは間隔を延ばし、文書を読めたら最初の間隔に戻す', () => {
      vi.useFakeTimers();
      try {
        render(<Harness shown />);
        const fail = () =>
          act(() => {
            FakeWorker.last?.send({ type: 'kotatsu:end', error: true });
          });
        const wait = (ms: number) =>
          act(() => {
            vi.advanceTimersByTime(ms);
          });

        fail();
        wait(5000);
        expect(fake.FakeBrowser.instances).toHaveLength(2);
        // 文書を読めないまま、また切れたら、10 秒待つ。
        fail();
        wait(9999);
        expect(fake.FakeBrowser.instances).toHaveLength(2);
        wait(1);
        expect(fake.FakeBrowser.instances).toHaveLength(3);
        // 文書を読めてから切れたら、また 5 秒で試す。
        act(() => {
          fake.FakeBrowser.instances[2]?.dispatchEvent(load);
        });
        fail();
        wait(5000);
        expect(fake.FakeBrowser.instances).toHaveLength(4);
      } finally {
        vi.useRealTimers();
      }
    });

    test('つなぎ直したら、出していれば、また d ボタンでデータ放送の画面に入る', () => {
      vi.useFakeTimers();
      try {
        render(<Harness shown />);
        act(() => {
          FakeWorker.last?.send({ type: 'kotatsu:end', error: true });
        });
        act(() => {
          vi.advanceTimersByTime(5000);
        });
        const browser = fake.FakeBrowser.instances[1];
        act(() => {
          browser?.dispatchEvent(load);
          vi.advanceTimersByTime(0);
        });

        expect(browser?.pressed).toContain(RemoteKey.d);
      } finally {
        vi.useRealTimers();
      }
    });

    test('出していなければ、つなぎ直しても d ボタンを押さない', () => {
      vi.useFakeTimers();
      try {
        render(<Harness shown={false} />);
        act(() => {
          FakeWorker.last?.send({ type: 'kotatsu:end', error: true });
        });
        act(() => {
          vi.advanceTimersByTime(5000);
        });
        const browser = fake.FakeBrowser.instances[1];
        act(() => {
          browser?.dispatchEvent(load);
          vi.advanceTimersByTime(1000);
        });

        expect(browser?.pressed).toEqual([]);
      } finally {
        vi.useRealTimers();
      }
    });

    test('切れたら、d ボタンを押し直すのをやめる', () => {
      vi.useFakeTimers();
      try {
        render(<Harness shown />);
        const browser = fake.FakeBrowser.instances[0];
        act(() => {
          browser?.dispatchEvent(load);
          vi.advanceTimersByTime(0);
        });
        act(() => {
          FakeWorker.last?.send({ type: 'kotatsu:end', error: true, status: 404 });
        });
        const pressed = browser?.pressed.length;
        act(() => {
          vi.advanceTimersByTime(3000);
        });

        expect(browser?.pressed).toHaveLength(pressed ?? 0);
      } finally {
        vi.useRealTimers();
      }
    });
  });
});

// TuneHarness は、データ放送の文書からの選局と音声の切り替えを受け取る。
function TuneHarness({
  onTune,
  onSelectAudio,
}: {
  onTune: (networkId: number, serviceId: number) => boolean;
  onSelectAudio: (componentTag: number, channelId?: number) => boolean;
}) {
  const mediaRef = useRef<PlayerMedia | null>(null);
  const { layer } = useDataBroadcast(
    { url: '/internal/streams/services/3273601024/data-broadcast', serviceId: 1024 },
    mediaRef,
    true,
    false,
    { onTune, onSelectAudio },
  );

  return (
    <div className={classes.media}>
      <video
        ref={(video) => {
          mediaRef.current = video === null ? null : mediaOf(video);
        }}
      >
        {/* 字幕のトラックを持たない映像は、jsx-a11y の media-has-caption に当たるので、空のトラックを置く。 */}
        <track kind="captions" />
      </video>
      {layer}
    </div>
  );
}

describe('データ放送の文書からの選局と音声の切り替え', () => {
  test('今の視聴の画面の処理に渡す。BMLBrowser を作り直さずに、新しい処理に切り替える', () => {
    const first = vi.fn(() => true);
    const second = vi.fn(() => false);
    const selectAudio = vi.fn(() => true);
    const { rerender } = render(<TuneHarness onTune={first} onSelectAudio={selectAudio} />);
    const [browser] = fake.FakeBrowser.instances;
    if (browser === undefined) {
      throw new Error('BMLBrowser is not created');
    }

    expect(browser.options.epg?.tune?.(32736, 32736, 1025)).toBe(true);
    expect(first).toHaveBeenCalledWith(32736, 1025);
    expect(browser.options.setMainAudioStreamCallback?.(0x11, 2)).toBe(true);
    expect(selectAudio).toHaveBeenCalledWith(0x11, 2);

    rerender(<TuneHarness onTune={second} onSelectAudio={selectAudio} />);
    expect(fake.FakeBrowser.instances).toHaveLength(1);
    expect(browser.options.epg?.tune?.(32736, 32736, 1024)).toBe(false);
    expect(second).toHaveBeenCalledWith(32736, 1024);
  });

  test('片付けた文書からの選局と音声の切り替えは、受け付けない (#3057)', () => {
    const tune = vi.fn(() => true);
    const selectAudio = vi.fn(() => true);
    const { unmount } = render(<TuneHarness onTune={tune} onSelectAudio={selectAudio} />);
    const [browser] = fake.FakeBrowser.instances;
    if (browser === undefined) {
      throw new Error('BMLBrowser is not created');
    }
    unmount();

    expect(browser.options.epg?.tune?.(32736, 32736, 1025)).toBe(false);
    expect(browser.options.setMainAudioStreamCallback?.(0x11, 2)).toBe(false);
    expect(tune).not.toHaveBeenCalled();
    expect(selectAudio).not.toHaveBeenCalled();
  });
});

// IPHarness は、データ放送の文書の通信を中継させるかを切り替える (#501)。
function IPHarness({ ipEnabled }: { ipEnabled: boolean }) {
  const mediaRef = useRef<PlayerMedia | null>(null);
  const { layer } = useDataBroadcast(
    { url: '/internal/streams/services/3273601024/data-broadcast', serviceId: 1024 },
    mediaRef,
    true,
    ipEnabled,
  );

  return (
    <div className={classes.media}>
      <video
        ref={(video) => {
          mediaRef.current = video === null ? null : mediaOf(video);
        }}
      >
        {/* 字幕のトラックを持たない映像は、jsx-a11y の media-has-caption に当たるので、空のトラックを置く。 */}
        <track kind="captions" />
      </video>
      {layer}
    </div>
  );
}

describe('データ放送の文書の通信', () => {
  test('中継させないなら通信の機能を渡さず、中継させるなら渡す。切り替えたら作り直す', () => {
    const { rerender } = render(<IPHarness ipEnabled={false} />);
    expect(fake.FakeBrowser.instances).toHaveLength(1);
    expect(fake.FakeBrowser.instances[0]?.options.ip).toBeUndefined();

    rerender(<IPHarness ipEnabled />);
    expect(fake.FakeBrowser.instances).toHaveLength(2);
    const ip = fake.FakeBrowser.instances[1]?.options.ip;
    expect(ip?.isIPConnected?.()).toBe(1);
    expect(ip?.transmitTextDataOverIP).toBeTypeOf('function');
  });
});
