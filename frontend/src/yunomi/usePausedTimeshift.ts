import { useEffect } from 'react';
import { commitMutation, graphql, useRelayEnvironment } from 'react-relay';

import type { usePausedTimeshiftMutation } from './__generated__/usePausedTimeshiftMutation.graphql';
import type { PlayerMedia } from './playerMedia';

// extendIntervalMs は、一時停止している間に、タイムシフトを録り続けるよう求める間隔。tenban は、最後に求めてから 2 分で視聴が終わったとみなす。
// 隠れたタブのタイマーは 1 分に 1 回まで遅れるので、それでも期限に間に合う長さにする。
export const extendIntervalMs = 30_000;
// pausedLimitMs は、一時停止してから、タイムシフトを録り続けさせる時間の上限 (設計書 5.7)。止めたまま離れたタブが、チューナーを使い続けないようにする。
export const pausedLimitMs = 30 * 60_000;

// usePausedTimeshift は、ライブ視聴を一時停止している間も、視聴している間だけ録るタイムシフトを録り続けさせる (設計書 5.7、#3381)。
// 一時停止すると配信を受け取らない経路 (ブラウザの中でのデコード、kyusu) でも、止めた位置から続きを見られるようにするためである。
export function usePausedTimeshift(serviceId: string, media: PlayerMedia | null): void {
  const environment = useRelayEnvironment();
  useEffect(() => {
    if (media === null) {
      return;
    }
    let timer: ReturnType<typeof setInterval> | null = null;
    const stop = () => {
      if (timer !== null) {
        clearInterval(timer);
        timer = null;
      }
    };
    const pause = () => {
      stop();
      if (media.ended) {
        return;
      }
      const pausedAt = Date.now();
      const current = setInterval(() => {
        if (Date.now() - pausedAt > pausedLimitMs) {
          stop();

          return;
        }
        commitMutation<usePausedTimeshiftMutation>(environment, {
          mutation: graphql`
            mutation usePausedTimeshiftMutation($serviceId: ID!) {
              extendTimeshiftWatch(serviceId: $serviceId)
            }
          `,
          variables: { serviceId },
          onCompleted: (response) => {
            // 録っていないサービスでは、求めるのをやめる。応答を待つ間に再開して止め直していたら、新しいほうは止めない。
            if (!response.extendTimeshiftWatch && timer === current) {
              stop();
            }
          },
          // 送れなくても、次の間隔で求め直す。
          onError: () => {},
        });
      }, extendIntervalMs);
      timer = current;
    };
    media.addEventListener('pause', pause);
    media.addEventListener('play', stop);

    return () => {
      stop();
      media.removeEventListener('pause', pause);
      media.removeEventListener('play', stop);
    };
  }, [environment, serviceId, media]);
}
