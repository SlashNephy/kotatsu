import { useEffect, useEffectEvent, useState } from 'react';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';

import type { KindBitrates } from '../recordings/streamQuality';
import type { useTimeshiftRatesQuery } from './__generated__/useTimeshiftRatesQuery.graphql';

// timeshiftRatesIntervalMs は、バッファの内訳を問い合わせる間隔。tenban が数える区間 (PCR の 1 秒) と同じにする。
const timeshiftRatesIntervalMs = 1_000;

const query = graphql`
  query useTimeshiftRatesQuery($service: ID!, $at: Time!) {
    timeshiftStreamRates(service: $service, at: $at) {
      videoBps
      audioBps
      otherBps
      psiBps
      unknownBps
    }
  }
`;

// useTimeshiftRates は、kyusu の経路でタイムシフトのバッファを再生している間に、再生している位置の放送の内訳を返す (#2665、設計書 7.5)。
// serviceId のサービスのバッファの、at が返す放送時刻 (Unix ミリ秒) の位置を、1 秒ごとに tenban に問い合わせる。
// kyusu はバッファを先まで変換するので、kyusu が読んでいる TS ではなく、tenban がバッファのファイルから数えたものを使う。
// serviceId が null の間は問い合わせない。数えられなかった回 (バッファの穴など) は、前の値を出し続ける。まだなければ null。
export function useTimeshiftRates(
  serviceId: string | null,
  at: () => number | null,
): KindBitrates | null {
  const environment = useRelayEnvironment();
  const [kinds, setKinds] = useState<KindBitrates | null>(null);
  const readAt = useEffectEvent(at);
  useEffect(() => {
    if (serviceId === null) {
      return;
    }
    let subscription: { unsubscribe: () => void } | null = null;
    let pending = false;
    // last は、最後に答えを受け取った位置。一時停止している間は同じ位置なので、数えられなかった位置も含めて、問い合わせ直さない。
    let last: number | null = null;
    const poll = () => {
      const position = readAt();
      if (pending || position === null || position === last) {
        return;
      }
      pending = true;
      subscription = fetchQuery<useTimeshiftRatesQuery>(
        environment,
        query,
        { service: serviceId, at: new Date(position).toISOString() },
        { fetchPolicy: 'network-only' },
      ).subscribe({
        next: (data) => {
          last = position;
          const rates = data.timeshiftStreamRates;
          if (rates == null) {
            return;
          }
          setKinds({
            video: rates.videoBps,
            audio: rates.audioBps,
            other: rates.otherBps,
            psi: rates.psiBps,
            unknown: rates.unknownBps,
          });
        },
        complete: () => {
          pending = false;
        },
        // 数えられなければ、次の回に問い合わせ直す。
        error: () => {
          pending = false;
        },
      });
    };
    poll();
    const timer = setInterval(poll, timeshiftRatesIntervalMs);

    return () => {
      clearInterval(timer);
      subscription?.unsubscribe();
      // バッファの再生をやめたら、前の位置の内訳を出さない。
      setKinds(null);
    };
  }, [environment, serviceId]);

  return serviceId === null ? null : kinds;
}
