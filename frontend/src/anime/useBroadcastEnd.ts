import { useState } from 'react';

import { nextWakeAt, useWakeAt } from '../futon';

// maxWaitMs は、放送の終わりを待つ最大の時間。サーバーより端末の時計が進んでいて、終わった放送がまだ返ってきたときも、読み直せるようにする。
const maxWaitMs = 60 * 60_000;

// useBroadcastEnd は、視聴管理の画面に並ぶ放送の終わりの時刻 endTimes (ISO 8601) のうち、次の時刻になるたびに onEnd を呼ぶ。
// 読み直さないと、放送が終わっても「放送中」と「予約する」が残り、次の放送に進まない。
export function useBroadcastEnd(endTimes: Iterable<string>, onEnd: () => void): void {
  const [checkedAt, setCheckedAt] = useState(Date.now);
  useWakeAt(nextWakeAt(endTimes, checkedAt, maxWaitMs), () => {
    setCheckedAt(Date.now());
    onEnd();
  });
}
