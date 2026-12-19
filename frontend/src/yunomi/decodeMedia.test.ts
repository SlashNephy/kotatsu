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

// FakeWorker は、worker の代わり。送ったメッセージは捨て、届けるメッセージは deliver で流す。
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
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.resetModules();
});

describe('DecodeMedia の loadeddata', () => {
  // 映像の最初のフレームが、音が鳴らし始めの量に届くより遅れても、loadeddata を送る。送らないと、録画の再生の位置が
  // シークした先で止まり、止めて再開するとその位置へ戻る。
  test.each([
    { name: '映像が先に映る', order: ['presented', 'audio'] as const },
    { name: '音が先に鳴らし始めの量に届く', order: ['audio', 'presented'] as const },
  ])('$name', async ({ order }) => {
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
    for (const step of order) {
      if (step === 'presented') {
        worker.deliver({ type: 'presented', load: media.currentLoad });
      } else {
        worker.deliver({
          type: 'audio',
          load: media.currentLoad,
          pts: 0,
          sampleRate,
          rate: 1,
          left: new Float32Array(startSamples),
          right: new Float32Array(startSamples),
        });
      }
    }
    await vi.runOnlyPendingTimersAsync();

    expect(events.filter((type) => type === 'loadeddata')).toHaveLength(1);
    expect(media.readyState).toBe(HTMLMediaElement.HAVE_ENOUGH_DATA);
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
