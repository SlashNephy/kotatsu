import { fastForwardEdgeMargin } from './fastForward';

// latestPosition は、伸び続けている再生 (録画中の追っかけ再生、放送中のタイムシフト) で、操作バーの再生位置を押したときに移る、
// 最新の位置 (#2904)。今の端 (duration) ちょうどに移ると、まだ届いていない所を読もうとして止まるので、早回しを止めるのと同じだけ手前にする。
export function latestPosition(duration: number): number {
  return Math.max(duration - fastForwardEdgeMargin, 0);
}

// shouldJumpToLatest は、今の位置 position から最新の位置へ移るかを返す。すでに最新の位置より先にいれば、戻さない。
export function shouldJumpToLatest(position: number, duration: number): boolean {
  return position < latestPosition(duration);
}
