import { useState } from 'react';

// 聞き直し (#2614、設計書 7.5)。録画とタイムシフトの再生で、少し戻し、ゆっくりした速さで数秒だけ再生してから、選んだ速さに戻す。

// replayBackSeconds は、聞き直しで戻す秒。
export const replayBackSeconds = 4;

// replaySlowSeconds は、戻した位置から、ゆっくり再生する長さ (動画の時間の秒)。
export const replaySlowSeconds = 3;

// replaySlowRate は、聞き直しの間の再生速度。選んだ速さがこれより遅ければ、選んだ速さのままにする。
export const replaySlowRate = 0.5;

// replaySeekMargin は、戻した位置より手前にいても、聞き直しの区間の中とみなす秒。シークは、指定の位置の少し手前に着くことがある。
const replaySeekMargin = 1;

// ReplayRange は、ゆっくり再生する区間 (動画の時間の秒)。
export type ReplayRange = {
  from: number;
  until: number;
};

// replaying は、position が聞き直しの区間の中かを返す。
export function replaying(range: ReplayRange | null, position: number): boolean {
  return range !== null && position >= range.from - replaySeekMargin && position < range.until;
}

// replayRate は、聞き直しの間の再生速度を返す。rate は、設定で選んだ再生速度。
export function replayRate(rate: number): number {
  return Math.min(rate, replaySlowRate);
}

// useReplaySlowly は、聞き直しの区間を持つ。速さは区間と再生位置から求めるので、元の速さは保持しない。
// 区間を過ぎれば選んだ速さに戻り、聞き直しの間に速さを選び直しても、選んだ速さが残る。
export function useReplaySlowly() {
  const [range, setRange] = useState<ReplayRange | null>(null);

  return {
    range,
    // start は、position から戻した位置を返し、そこからの区間を聞き直しの区間にする。
    // 聞き直しの間にもう一度呼ぶと、そのときの位置から区間を数え直す。
    start: (position: number): number => {
      const from = Math.max(position - replayBackSeconds, 0);
      setRange({ from, until: from + replaySlowSeconds });

      return from;
    },
    // cancel は、聞き直しをやめる。自分でシークしたときと、速さを選んだときに呼ぶ。
    cancel: () => setRange(null),
  };
}
