import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { RemuxPlayer } from './remuxPlayer';
import type { FromRemuxWorker, ToRemuxWorker } from './remuxProtocol';
import type { RemuxSinkEvents } from './remuxSink';

// sinks は、作られた sink の代わり。
const sinks = vi.hoisted(
  () =>
    [] as {
      events: RemuxSinkEvents;
      open: ReturnType<typeof vi.fn>;
      append: ReturnType<typeof vi.fn>;
      close: ReturnType<typeof vi.fn>;
    }[],
);
vi.mock('./remuxSink', () => ({
  RemuxSink: class {
    open = vi.fn();
    init = vi.fn();
    append = vi.fn();
    finish = vi.fn();
    close = vi.fn();
    events: RemuxSinkEvents;
    constructor(_video: HTMLVideoElement, _managed: boolean, events: RemuxSinkEvents) {
      this.events = events;
      sinks.push(this);
    }
  },
}));

class FakeWorker extends EventTarget {
  sent: ToRemuxWorker[] = [];
  terminate = vi.fn();
  postMessage(message: ToRemuxWorker) {
    this.sent.push(message);
  }
  receive(message: FromRemuxWorker) {
    this.dispatchEvent(new MessageEvent('message', { data: message }));
  }
}

const init = { mimeType: 'video/mp4', data: new Uint8Array() };

function setup() {
  const worker = new FakeWorker();
  const onUnsupportedAudio = vi.fn();
  const player = new RemuxPlayer(document.createElement('video'), {
    onUnsupportedAudio,
    preferManagedMediaSource: false,
    createWorker: () => worker as unknown as Worker,
  });
  const states: string[] = [];
  player.addEventListener('statechange', (event) => states.push(event.detail.state));

  return { worker, player, states, onUnsupportedAudio };
}

beforeEach(() => {
  sinks.length = 0;
});
afterEach(() => {
  vi.restoreAllMocks();
});

describe('RemuxPlayer', () => {
  test('トラックの構成が届いたら、読み込みを終え、すべて入れ終えたら completed にする', async () => {
    const { worker, player, states } = setup();
    const loading = player.load('/stream');
    worker.receive({ load: 1, type: 'open', video: init, audio: null });
    await loading;
    worker.receive({ load: 1, type: 'finish' });
    expect(states).toEqual(['loading', 'converting']);
    sinks[0]!.events.onEnded();
    expect(states).toEqual(['loading', 'converting', 'completed']);
  });

  test('映像を渡し始める前に配信が終わったら、失敗で終える', async () => {
    const { worker, player, states } = setup();
    const onError = vi.fn();
    player.addEventListener('error', onError);
    const loading = player.load('/stream');
    worker.receive({ load: 1, type: 'finish' });
    await expect(loading).rejects.toThrow('ended before');
    expect(onError).toHaveBeenCalledTimes(1);
    expect(states).toEqual(['loading', 'error']);
  });

  test('読み直したら、前の読み込みを失敗で終え、遅れて届いたものを破棄する', async () => {
    const { worker, player } = setup();
    const first = player.load('/first');
    const second = player.load('/second');
    await expect(first).rejects.toThrow('superseded');
    expect(sinks[0]!.close).toHaveBeenCalled();
    worker.receive({ load: 1, type: 'open', video: init, audio: null });
    expect(sinks[1]!.open).not.toHaveBeenCalled();
    worker.receive({ load: 2, type: 'open', video: init, audio: null });
    await second;
    expect(sinks[1]!.open).toHaveBeenCalled();
  });

  test.each([
    {
      name: 'worker の失敗',
      fail: (worker: FakeWorker) => worker.receive({ load: 1, type: 'error', message: 'broken' }),
    },
    {
      name: 'MSE の失敗',
      fail: () => sinks[0]!.events.onError(new Error('broken')),
    },
  ])('$name は、error で 1 回通知し、読むのを止める', async ({ fail }) => {
    const { worker, player, states } = setup();
    const onError = vi.fn();
    player.addEventListener('error', (event) => onError(event.detail.error.message));
    const loading = player.load('/stream');
    fail(worker);
    fail(worker);
    await expect(loading).rejects.toThrow('broken');
    expect(onError.mock.calls).toEqual([['broken']]);
    expect(states).toEqual(['loading', 'error']);
    expect(worker.sent.at(-1)).toEqual({ type: 'stop' });
  });

  test('選んだ音声は、読み直しても保つ', () => {
    const { worker, player } = setup();
    player.load('/first').catch(() => {});
    player.selectAudio(0x111);
    player.load('/second').catch(() => {});
    expect(worker.sent.at(-1)).toEqual({
      type: 'load',
      load: 2,
      url: '/second',
      audioPid: 0x111,
    });
  });

  test('鳴らせない音声を、今の読み込みから届いたときだけ通知する', () => {
    const { worker, player, onUnsupportedAudio } = setup();
    player.load('/first').catch(() => {});
    player.load('/second').catch(() => {});
    worker.receive({ load: 1, type: 'unsupportedAudio' });
    expect(onUnsupportedAudio).not.toHaveBeenCalled();
    worker.receive({ load: 2, type: 'unsupportedAudio' });
    expect(onUnsupportedAudio).toHaveBeenCalledTimes(1);
  });

  test('バッファの量に応じて、worker に読むのを待たせる', () => {
    const { worker, player } = setup();
    player.load('/stream').catch(() => {});
    sinks[0]!.events.onReady(false);
    expect(worker.sent.at(-1)).toEqual({ type: 'flow', load: 1, ready: false });
  });

  test('字幕と文字スーパーを、変換のプレイヤーと同じ名前のイベントで渡す', () => {
    const { worker, player } = setup();
    const received: unknown[] = [];
    player.addEventListener('private_stream_1', (event) => received.push(['1', event.detail]));
    player.addEventListener('private_stream_2', (event) => received.push(['2', event.detail]));
    player.load('/stream').catch(() => {});
    const data = new ArrayBuffer(1);
    for (const kind of ['captions', 'superimpose'] as const) {
      worker.receive({ load: 1, type: 'private', stream: { kind, pid: 0x130, data, pts: 1.5 } });
    }
    expect(received).toEqual([
      ['1', { pid: 0x130, data, pts: 1.5 }],
      ['2', { pid: 0x130, data, pts: 1.5 }],
    ]);
  });
});
