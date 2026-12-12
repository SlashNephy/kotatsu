import { useEffect, useRef, useInsertionEffect, type RefObject } from 'react';
import { graphql, useRelayEnvironment } from 'react-relay';
import { requestSubscription } from 'relay-runtime';

import type { BroadcastNow } from '../jikkyo/liveSync';
import type { useBroadcastClockSubscription } from './__generated__/useBroadcastClockSubscription.graphql';
import {
  broadcastDelaySeconds,
  browserClockSample,
  type BroadcastClockSample,
} from './broadcastDelay';
import type { StreamMeter } from './streamMeter';
import type { PlayerMedia } from './playerMedia';
import type { KyusuAudio } from './route';

// maxDelaySeconds は、放送からの遅れとして使う上限。これを超える値は、組と画面の時刻の取り違えとみなして使わない。
const maxDelaySeconds = 3_600;

// useBroadcastClock は、ライブのサービス serviceId の放送の時計を tenban から受け取り、映しているフレームの放送からの遅れを返す関数を返す (#1515)。
// 実況のコメントを、映している場面の時刻に合わせるのに使う。serviceId が null の間は受け取らない。
// kyusu の経路でライブの端を見ている間は、画質 kyusuPreset と音声 kyusuAudio を渡す。見ているセッションの kyusu が数えた時計を受け取り、
// tenban は放送のストリームを別に開かない (#2665)。kyusuPreset が null なら、tenban がストリームを開いて数える。
// ブラウザが TS を受け取る経路 (ブラウザの中で変換する経路と decode の経路) では、serverOffset (tenban の時計から端末の時計を引いた量) を
// 渡す。ブラウザが受け取った TS から数えた時計 (meter.broadcast) を tenban の時計に直して使い、購読しない (#2665)。
// 返す関数は、映像、画面の時刻の起点 (ブラウザの中で変換する経路と、kyusu の経路のライブが通知する)、放送の時計のどれかがなければ null を返す。
export function useBroadcastClock(
  serviceId: string | null,
  media: PlayerMedia | null,
  meter: StreamMeter,
  kyusuPreset: string | null,
  kyusuAudio: KyusuAudio,
  serverOffset: RefObject<number | null> | null = null,
): () => BroadcastNow | null {
  const environment = useRelayEnvironment();
  const sample = useRef<BroadcastClockSample | null>(null);
  const mediaRef = useRef(media);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    mediaRef.current = media;
  });

  const browser = serverOffset !== null;
  useEffect(() => {
    sample.current = null;
    if (serviceId === null || browser) {
      return;
    }
    const disposable = requestSubscription<useBroadcastClockSubscription>(environment, {
      subscription: graphql`
        subscription useBroadcastClockSubscription(
          $service: ID!
          $session: LiveStreamSessionInput
        ) {
          liveStreamRates(service: $service, session: $session) {
            broadcastClock {
              pcr
              receivedAt
            }
            serverTime
          }
        }
      `,
      variables: {
        service: serviceId,
        session: kyusuPreset === null ? null : { preset: kyusuPreset, audio: kyusuAudio },
      },
      onNext: (response) => {
        const rates = response?.liveStreamRates;
        sample.current =
          rates?.broadcastClock == null
            ? null
            : {
                pcr: rates.broadcastClock.pcr,
                receivedAt: Date.parse(rates.broadcastClock.receivedAt),
                serverTime: Date.parse(rates.serverTime),
                arrivedAt: Date.now(),
              };
      },
      // 受け取れなければ、受け取った時刻で流す。
      onError: () => {
        sample.current = null;
      },
    });

    return () => {
      disposable.dispose();
      sample.current = null;
    };
  }, [environment, serviceId, kyusuPreset, kyusuAudio, browser]);

  return () => {
    const counted = meter.broadcast;
    const clock =
      serverOffset === null
        ? sample.current
        : serviceId === null ||
            counted === null ||
            counted.rates.clock === null ||
            serverOffset.current === null
          ? // tenban の時計とのずれを計測するまでは、コメントの書き込まれた時刻と比較できないので、時計がないときと同じく流す。
            null
          : browserClockSample(counted.rates.clock, counted.at, serverOffset.current);
    const current = mediaRef.current;
    const origin = meter.mediaOrigin;
    if (clock === null || current === null || origin === null) {
      return null;
    }
    const now = Date.now();
    const delay = broadcastDelaySeconds(current.currentTime, origin, clock, now);
    if (Math.abs(delay) > maxDelaySeconds) {
      return null;
    }

    return { delay, serverNow: now + (clock.serverTime - clock.arrivedAt) };
  };
}
