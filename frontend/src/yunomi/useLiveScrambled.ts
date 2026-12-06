import { useEffect, useRef, useInsertionEffect } from 'react';

import { useLiveScrambledEvent } from '../changes/DataChanges';

// useLiveScrambled は、ライブのサービス serviceId が、スクランブルされたまま届くと決まったら onScrambled を呼ぶ (設計書 7.1、#1517)。
// 決めるのは、ストリームを配信する tenban か kyusu で、決めたらストリームを閉じるので、プレイヤーはつなぎ直すのをやめて理由を出す。
// 通知は、接続を増やさないよう、ヘッダーで購読している viewerEvents で届く (設計書 9.1)。この画面を開く前に届いた通知では呼ばない。
export function useLiveScrambled(serviceId: string, onScrambled: () => void) {
  const event = useLiveScrambledEvent();
  // 開いたときに届いていた通知は、前に見た局のものなので、扱わない。
  const seen = useRef(event);
  const callback = useRef(onScrambled);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    callback.current = onScrambled;
  });
  useEffect(() => {
    if (event === null || event === seen.current) {
      return;
    }
    seen.current = event;
    if (event.service === serviceId) {
      callback.current();
    }
  }, [event, serviceId]);
}
