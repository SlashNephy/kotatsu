import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import type { FromDecodeWorker } from './decodeProtocol';

// FakeAudioContext は、jsdom にない AudioContext の代わり。DecodeMedia が作るときと、鳴らし始める前に使うものだけを持つ。
class FakeAudioContext extends EventTarget {
  readonly state = 'running';
  readonly currentTime = 0;
  readonly destination = {};
  createGain() {
    return { gain: { value: 1 }, connect: () => {}, disconnect: () => {} };
  }
  getOutputTimestamp() {
    return { contextTime: 0, performanceTime: 0 };
  }
}

// FakeWorker は、worker の代わり。送ったメッセージは破棄し、届けるメッセージは deliver で流す。
class FakeWorker extends EventTarget {
  postMessage() {}
  deliver(data: FromDecodeWorker) {
    this.dispatchEvent(new MessageEvent('message', { data }));
  }
}

// sampleRate と startSamples は、鳴らし始めの量 (0.3 秒) に届く音の長さ。
const sampleRate = 48_000;
const startSamples = 0.3 * sampleRate;

beforeEach(() => {
  vi.useFakeTimers();
  vi.stubGlobal('AudioContext', FakeAudioContext);
  vi.stubGlobal('requestAnimationFrame', () => 0);
  vi.stubGlobal('cancelAnimationFrame', () => {});
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.resetModules();
});

// open は、DecodeMedia を作って読み始め、loadeddata と canplay を届いた順に記録する。
async function open() {
  const { DecodeMedia } = await import('./decodeMedia');
  const worker = new FakeWorker();
  const media = new DecodeMedia({
    canvas: document.createElement('canvas'),
    worker: worker as unknown as Worker,
  });
  const events: string[] = [];
  for (const type of ['loadeddata', 'canplay'] as const) {
    media.addEventListener(type, () => events.push(type));
  }
  media.open('https://example.test/stream', null);
  const presented = () => worker.deliver({ type: 'presented', load: media.currentLoad });
  // audio は、鳴らし始めの量 (0.3 秒) の音を届ける。
  const audio = () =>
    worker.deliver({
      type: 'audio',
      load: media.currentLoad,
      pts: 0,
      sampleRate,
      rate: 1,
      left: new Float32Array(startSamples),
      right: new Float32Array(startSamples),
    });

  return { media, events, presented, audio };
}

describe('DecodeMedia の鳴らし始め', () => {
  // 音と最初のフレームのどちらが先に届くかは、放送の多重化の具合で決まる。どちらが先でも、最初のフレームを映してから
  // 鳴らし始める (canplay)。loadeddata を送らないと、録画の再生の位置がシークした先で止まり、止めて再開するとその位置へ戻る。
  test.each([
    { name: '映像が先に映る', order: ['presented', 'audio'] as const },
    { name: '音が先に鳴らし始めの量に届く', order: ['audio', 'presented'] as const },
  ])('$name', async ({ order }) => {
    const { media, events, presented, audio } = await open();

    for (const step of order) {
      if (step === 'presented') {
        presented();
      } else {
        audio();
      }
    }
    await vi.advanceTimersByTimeAsync(1);

    expect(events).toEqual(['loadeddata', 'canplay']);
    expect(media.readyState).toBe(HTMLMediaElement.HAVE_ENOUGH_DATA);
    media.dispose();
  });

  test('最初のフレームが映らなければ、1 秒待ってから鳴らし始める', async () => {
    const { media, events, audio } = await open();

    audio();
    await vi.advanceTimersByTimeAsync(999);
    expect(events).toEqual([]);
    await vi.advanceTimersByTimeAsync(2);

    expect(events).toEqual(['canplay']);
    media.dispose();
  });

  test('待つ上限の後に最初のフレームが映っても、loadeddata を 1 回だけ送り、canplay は繰り返さない', async () => {
    const { media, events, presented, audio } = await open();

    audio();
    await vi.advanceTimersByTimeAsync(1_001);
    presented();
    presented();
    audio();
    await vi.advanceTimersByTimeAsync(1);

    expect(events).toEqual(['canplay', 'loadeddata']);
    expect(media.readyState).toBe(HTMLMediaElement.HAVE_ENOUGH_DATA);
    media.dispose();
  });

  test('最初のフレームを待つ間に止めたら、待つ上限を過ぎても鳴らし始めない', async () => {
    const { media, events, audio } = await open();
    await media.play();

    audio();
    media.pause();
    await vi.advanceTimersByTimeAsync(2_000);

    expect(events).toEqual([]);
    media.dispose();
  });

  test('最初のフレームを待つ間にページが隠れたら、待つ上限を待たずに鳴らし始める', async () => {
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    const { media, events, audio } = await open();

    audio();
    visibility.mockReturnValue('hidden');
    // 見えているかは 0.5 秒ごとに確認する。
    await vi.advanceTimersByTimeAsync(501);

    expect(events).toEqual(['canplay']);
    media.dispose();
  });

  test('ページが見えていなければ、最初のフレームを待たない', async () => {
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
    const { media, events, audio } = await open();

    audio();
    await vi.advanceTimersByTimeAsync(1);

    expect(events).toEqual(['canplay']);
    media.dispose();
  });

  test('読み直したら、次の読み込みの最初のフレームでも送る', async () => {
    const { DecodeMedia } = await import('./decodeMedia');
    const worker = new FakeWorker();
    const media = new DecodeMedia({
      canvas: document.createElement('canvas'),
      worker: worker as unknown as Worker,
    });
    let loaded = 0;
    media.addEventListener('loadeddata', () => {
      loaded += 1;
    });

    media.open('https://example.test/stream?start=0', null);
    worker.deliver({ type: 'presented', load: media.currentLoad });
    worker.deliver({ type: 'presented', load: media.currentLoad });
    media.open('https://example.test/stream?start=60', null);
    worker.deliver({ type: 'presented', load: media.currentLoad });
    await vi.runOnlyPendingTimersAsync();

    expect(loaded).toBe(2);
    media.dispose();
  });
});
