import { useEffect, useRef, type RefObject } from 'react';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';

import type { serverClockQuery } from './__generated__/serverClockQuery.graphql';

// serverClockIntervalMs は、tenban の時計とのずれを計測し直す間隔。端末の時計は、NTP で直されたり、少しずつ進んだり遅れたりする。
const serverClockIntervalMs = 5 * 60_000;

const query = graphql`
  query serverClockQuery {
    serverTime
  }
`;

// clockOffset は、問い合わせを送った時刻 sentAt と、応答が届いた時刻 arrivedAt (どちらも端末の時計、ミリ秒) と、tenban が答えた時刻
// serverTime から、tenban の時計から端末の時計を引いた量 (ミリ秒) を返す。応答は往復の真ん中で作られたとみなす。
export function clockOffset(sentAt: number, arrivedAt: number, serverTime: number): number {
  return serverTime - (sentAt + arrivedAt) / 2;
}

// useServerClockOffset は、enabled の間、tenban の時計から端末の時計を引いた量 (ミリ秒) を計測し、ref で返す (#2665)。
// ブラウザが受け取った TS から作る放送の時計は、端末の時計の時刻なので、実況のコメントの書き込まれた時刻と比較する前に、
// tenban の時計に直す。まだ計測できていなければ null。
export function useServerClockOffset(enabled: boolean): RefObject<number | null> {
  const environment = useRelayEnvironment();
  const offset = useRef<number | null>(null);
  useEffect(() => {
    if (!enabled) {
      return;
    }
    let subscription: { unsubscribe: () => void } | null = null;
    const measure = () => {
      subscription?.unsubscribe();
      const sentAt = Date.now();
      subscription = fetchQuery<serverClockQuery>(
        environment,
        query,
        {},
        { fetchPolicy: 'network-only' },
      ).subscribe({
        next: (data) => {
          offset.current = clockOffset(sentAt, Date.now(), Date.parse(String(data.serverTime)));
        },
        // 計測できなければ、前に計測した量を使い続ける。
        error: () => {},
      });
    };
    measure();
    const timer = setInterval(measure, serverClockIntervalMs);

    return () => {
      clearInterval(timer);
      subscription?.unsubscribe();
    };
  }, [environment, enabled]);

  return offset;
}
