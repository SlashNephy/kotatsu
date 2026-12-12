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
  expect(subscribed).toEqual([{ service: 'U2VydmljZTox', session: { preset: '720p', audio: 2 } }]);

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

// ブラウザが TS を受け取る経路では、tenban から購読せず、ブラウザが受け取った TS から数えた時計を使うことを確認する (#2665)。
// 端末の時計が tenban の時計からずれていても、放送からの遅れは変わらず、実況のコメントと比較する今の時刻は tenban の時計になる。
test('ブラウザが TS を受け取る経路では、購読せず、ブラウザで数えた時計を tenban の時計に直して使う', () => {
  vi.useFakeTimers({ now: 1_000_000 });
  try {
    const { subscribed, wrapper } = setup();
    const counted = {
      mediaOrigin: 90_000 * 100,
      broadcast: {
        // PCR 100 秒を、端末の時計で 999_000 ミリ秒に受け取った。
        rates: { clock: { pcr: 100, receivedAt: 999_000 } },
        at: 999_500,
      },
    } as StreamMeter;
    const media = { currentTime: 0 } as Parameters<typeof useBroadcastClock>[1];
    // tenban の時計は、端末の時計より 5 秒進んでいる。
    const offset = { current: 5_000 };
    const { result } = renderHook(
      () => useBroadcastClock('U2VydmljZTox', media, counted, null, 1, offset),
      { wrapper },
    );

    expect(subscribed).toEqual([]);
    // 映しているフレームは PCR 100 秒の位置で、それを受け取ったのは 1 秒前。
    expect(result.current()).toEqual({ delay: 1, serverNow: 1_005_000 });
  } finally {
    vi.useRealTimers();
  }
});

// ずれを計測する前に端末の時計をそのまま使うと、端末の時計のずれの分だけコメントが場面とずれる。
test('ブラウザが TS を受け取る経路で、tenban の時計とのずれを計測する前は、時計を使わない', () => {
  const { wrapper } = setup();
  const counted = {
    mediaOrigin: 90_000 * 100,
    broadcast: { rates: { clock: { pcr: 100, receivedAt: 999_000 } }, at: 999_500 },
  } as StreamMeter;
  const media = { currentTime: 0 } as Parameters<typeof useBroadcastClock>[1];
  const { result } = renderHook(
    () => useBroadcastClock('U2VydmljZTox', media, counted, null, 1, { current: null }),
    { wrapper },
  );

  expect(result.current()).toBeNull();
});
