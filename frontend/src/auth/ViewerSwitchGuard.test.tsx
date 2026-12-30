import { act, cleanup, render } from '@testing-library/react';
import { RelayEnvironmentProvider } from 'react-relay';
import { Environment, Network, RecordSource, Store } from 'relay-runtime';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';

import { ViewerSwitchGuard } from './ViewerSwitchGuard';
import { noticeViewer } from './viewerSwitch';

const route = vi.hoisted(() => ({ pathname: '/guide' }));
vi.mock('@tanstack/react-router', () => ({ useRouterState: () => route.pathname }));
vi.mock('./viewerSwitch', () => ({ noticeViewer: vi.fn(), watchOtherTabs: () => () => {} }));

let visibility: DocumentVisibilityState = 'visible';

beforeEach(() => {
  route.pathname = '/guide';
  visibility = 'visible';
  vi.mocked(noticeViewer).mockClear();
  vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => visibility);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// open は、画面を開く。respond は、自分のユーザーを読むリクエストへの応答。
function open(respond: () => Promise<{ data: object }>) {
  const environment = new Environment({
    network: Network.create(respond),
    store: new Store(new RecordSource()),
  });
  const guard = () => (
    <RelayEnvironmentProvider environment={environment}>
      <ViewerSwitchGuard />
    </RelayEnvironmentProvider>
  );
  const { rerender, unmount } = render(guard());

  return {
    navigate: (pathname: string) =>
      act(async () => {
        route.pathname = pathname;
        rerender(guard());
      }),
    show: (state: DocumentVisibilityState) =>
      act(async () => {
        visibility = state;
        document.dispatchEvent(new Event('visibilitychange'));
      }),
    unmount,
  };
}

const viewer = (id: string) => () => Promise.resolve({ data: { viewer: { id } } });
const seen = () => vi.mocked(noticeViewer).mock.calls.map(([, id]) => id);

test('画面を移ったときと、タブが前面に戻ったときに、今のユーザーを確認する', async () => {
  const tab = open(viewer('User:2'));
  expect(seen()).toEqual([]);

  await tab.navigate('/recordings');
  expect(seen()).toEqual(['User:2']);

  await tab.show('hidden');
  expect(seen()).toHaveLength(1);
  await tab.show('visible');
  expect(seen()).toEqual(['User:2', 'User:2']);
});

test('読めないときは、何もしない', async () => {
  const tab = open(() => Promise.reject(new Error('offline')));
  await tab.navigate('/recordings');

  expect(seen()).toEqual([]);
});

test('画面を閉じた後に届いた応答は、使わない', async () => {
  let resolve: (response: { data: object }) => void = () => {};
  const tab = open(
    () =>
      new Promise((done) => {
        resolve = done;
      }),
  );
  await tab.show('visible');
  tab.unmount();
  await act(async () => resolve({ data: { viewer: { id: 'User:2' } } }));

  expect(seen()).toEqual([]);
});
