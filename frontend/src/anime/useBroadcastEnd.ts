import { useState } from 'react';

import { useWakeAt } from '../futon';

// retryMs は、終わったはずの放送がまだ返ってきたときに、読み直すまでの時間。端末の時計がサーバーより進んでいると、
// サーバーではまだ放送中のうちに読み直すことがある。
const retryMs = 60_000;

// useBroadcastEnd は、視聴管理の画面に並ぶ放送の終わりの時刻 endTimes (ISO 8601) のうち、次の時刻になるたびに onEnd を呼ぶ。
// 読み直さないと、放送が終わっても「放送中」と「予約する」が残り、次の放送に進まない。
export function useBroadcastEnd(endTimes: readonly string[], onEnd: () => void): void {
  const [checkedAt, setCheckedAt] = useState(Date.now);
  const ends = endTimes.map((time) => Date.parse(time));
  const at = Math.min(...ends.map((end) => (end > checkedAt ? end : checkedAt + retryMs)));
  useWakeAt(Number.isFinite(at) ? at : null, () => {
    setCheckedAt(Date.now());
    onEnd();
  });
}
