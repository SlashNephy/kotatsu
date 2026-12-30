import { Environment, Network, Observable, RecordSource, Store } from 'relay-runtime';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

// FakeChannel は、同じ名前のほかの BroadcastChannel に届ける。実際のブラウザと同じく、送ったものには届けない。
class FakeChannel extends EventTarget {
  static open = new Set<FakeChannel>();

  constructor(readonly name: string) {
    super();
    FakeChannel.open.add(this);
  }

  postMessage(data: unknown) {
    for (const other of FakeChannel.open) {
      if (other !== this && other.name === this.name) {
        other.dispatchEvent(new MessageEvent('message', { data }));
      }
    }
  }

  close() {
    FakeChannel.open.delete(this);
  }
}

// openTab は、ページを読み込んだばかりのタブを作る。モジュールの状態も、タブごとに分ける。
async function openTab() {
  vi.resetModules();
  const { noticeViewer, noticeSignedOut, watchOtherTabs } = await import('./viewerSwitch');
  const environment = new Environment({
    network: Network.create(() => Observable.create(() => {})),
    store: new Store(new RecordSource()),
  });
  watchOtherTabs(environment);

  return {
    read: (viewerId: string) => noticeViewer(environment, viewerId),
    signOut: noticeSignedOut,
  };
}

const reload = vi.fn();
// controller は、モジュールがページに足した処理を、テストごとに外す。残すと、前のテストで読み直しているタブが、処理を止め続ける。
let controller = new AbortController();
const addEventListener = window.addEventListener.bind(window);

beforeEach(() => {
  controller = new AbortController();
  vi.spyOn(window, 'addEventListener').mockImplementation(
    (type: string, listener: EventListenerOrEventListenerObject, options?: unknown) =>
      addEventListener(type, listener, {
        ...(options as AddEventListenerOptions | undefined),
        signal: controller.signal,
      }),
  );
  vi.stubGlobal('BroadcastChannel', FakeChannel);
  vi.stubGlobal('location', { reload });
});

afterEach(() => {
  controller.abort();
  vi.restoreAllMocks();
  FakeChannel.open.clear();
  reload.mockClear();
  vi.unstubAllGlobals();
});

describe('viewerSwitch', () => {
  test('同じユーザーを何度読んでも、読み直さない', async () => {
    const tab = await openTab();
    tab.read('User:a');
    tab.read('User:a');

    expect(reload).not.toHaveBeenCalled();
  });

  test('開いたときと違うユーザーを読んだら、一度だけ読み直す', async () => {
    const tab = await openTab();
    tab.read('User:a');
    tab.read('User:b');
    tab.read('User:b');

    expect(reload).toHaveBeenCalledTimes(1);
  });

  test.each([
    { name: '別のユーザーで開いたら、前のタブを読み直す', next: 'User:b', times: 1 },
    { name: '同じユーザーで開いても、前のタブを読み直さない', next: 'User:a', times: 0 },
  ])('ほかのタブを$name', async ({ next, times }) => {
    const before = await openTab();
    before.read('User:a');
    const after = await openTab();
    after.read(next);

    expect(reload).toHaveBeenCalledTimes(times);
  });

  test('ほかのタブでログアウトしたら読み直し、ログアウトしたタブは読み直さない', async () => {
    const other = await openTab();
    other.read('User:a');
    const self = await openTab();
    self.read('User:a');
    self.signOut();

    // 読み直すのは、受け取った側の 1 つだけ。
    expect(reload).toHaveBeenCalledTimes(1);
  });

  test('ログインしていないタブは、ほかのタブでログインしても読み直さない', async () => {
    await openTab();
    const other = await openTab();
    other.read('User:a');

    expect(reload).not.toHaveBeenCalled();
  });

  test('読み直すときだけ、ページを離れるときの処理を止める', async () => {
    const tab = await openTab();
    tab.read('User:a');
    const leaving = vi.fn();
    window.addEventListener('beforeunload', leaving);
    window.addEventListener('pagehide', leaving);
    window.dispatchEvent(new Event('beforeunload'));
    window.dispatchEvent(new Event('pagehide'));
    expect(leaving).toHaveBeenCalledTimes(2);

    tab.read('User:b');
    window.dispatchEvent(new Event('beforeunload'));
    window.dispatchEvent(new Event('pagehide'));
    expect(leaving).toHaveBeenCalledTimes(2);
  });
});
