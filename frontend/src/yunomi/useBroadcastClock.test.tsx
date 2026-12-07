import { cleanup, renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { RelayEnvironmentProvider } from 'react-relay';
import {
  Environment,
  Network,
  Observable,
  RecordSource,
  Store,
  type SubscribeFunction,
  type Variables,
} from 'relay-runtime';
import { afterEach, expect, test, vi } from 'vitest';

import type { KyusuAudio } from './route';
import type { StreamMeter } from './streamMeter';
import { useBroadcastClock } from './useBroadcastClock';

afterEach(cleanup);

// setup は、購読の変数を控え、何も送らないサーバーにつないだ環境を返す。
function setup() {
  const subscribed: Variables[] = [];
  const unsubscribe = vi.fn();
  const subscribe: SubscribeFunction = (_request, variables) =>
    Observable.create(() => {
      subscribed.push(variables);

      return unsubscribe;
    });
  const environment = new Environment({
    network: Network.create(() => Observable.create(() => undefined), subscribe),
    store: new Store(new RecordSource()),
  });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <RelayEnvironmentProvider environment={environment}>{children}</RelayEnvironmentProvider>
  );

  return { subscribed, unsubscribe, wrapper };
}

const meter = { mediaOrigin: null } as StreamMeter;

type Props = { serviceId: string | null; preset: string | null; audio: KyusuAudio };

test('kyusu の経路では、見ているセッションを渡して購読する (#2665)', () => {
  const { subscribed, unsubscribe, wrapper } = setup();
  const { rerender } = renderHook(
    ({ serviceId, preset, audio }: Props) =>
      useBroadcastClock(serviceId, null, meter, preset, audio),
    { wrapper, initialProps: { serviceId: 'U2VydmljZTox', preset: '720p', audio: 2 } },
  );
  expect(subscribed).toEqual([
    { service: 'U2VydmljZTox', session: { preset: '720p', audio: 2 } },
  ]);

  // 画質を替えたら、前のセッションの購読をやめ、新しいセッションを購読する。
  rerender({ serviceId: 'U2VydmljZTox', preset: '1080p', audio: 2 });
  expect(unsubscribe).toHaveBeenCalledTimes(1);
  expect(subscribed[1]).toEqual({
    service: 'U2VydmljZTox',
    session: { preset: '1080p', audio: 2 },
  });

  // kyusu の経路でなくなったら (ブラウザ内での変換、タイムシフトのバッファの再生)、セッションを渡さずに購読する。
  rerender({ serviceId: 'U2VydmljZTox', preset: null, audio: 2 });
  expect(unsubscribe).toHaveBeenCalledTimes(2);
  expect(subscribed[2]).toEqual({ service: 'U2VydmljZTox', session: null });
});

test('サービスがなければ、購読しない', () => {
  const { subscribed, wrapper } = setup();
  renderHook(() => useBroadcastClock(null, null, meter, '720p', 1), { wrapper });
  expect(subscribed).toEqual([]);
});
