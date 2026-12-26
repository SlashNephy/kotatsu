import { createContext, useContext } from 'react';

import { useWatchMini } from './WatchHost';

// PlayerTile は、複数のライブ視聴と録画を 1 つの画面に並べるとき (#2925、設計書 7.5) の、プレイヤー 1 枚の状態と操作。
// 音、キーとゲームパッドの操作、OS のメディア操作、再生した区間の報告は、アクティブな 1 枚だけが受け持つ。
// 字幕、実況のコメント、データ放送は、どの枚にも出す。
export type PlayerTile = {
  // active は、このプレイヤーがアクティブな 1 枚かどうか。
  active: boolean;
  // tune は、このプレイヤーの局を serviceId に替える。画面を移らず、並べたまま替える。
  tune: (serviceId: string) => void;
  // fullscreenTarget は、このプレイヤーを全画面にするときに全画面にする、枚の外枠。局を替えてプレイヤーを作り直しても残る。
  // 外枠を描くまでは null。
  fullscreenTarget: HTMLElement | null;
};

// PlayerTileContext は、並べた画面のプレイヤーに、その枚の状態を渡す。並べていないプレイヤーは null。
export const PlayerTileContext = createContext<PlayerTile | null>(null);

// usePlayerTile は、並べた画面のプレイヤーなら、その枚の状態を返す。並べていなければ null を返す。
export function usePlayerTile(): PlayerTile | null {
  return useContext(PlayerTileContext);
}

// usePlayerInputsSuspended は、このプレイヤーがキーやゲームパッドの操作を受け付けないかを返す。
// 小さなプレイヤー (#1602) で描いている間と、並べた画面でアクティブでない枚 (#2925) では、受け付けない。
export function usePlayerInputsSuspended(): boolean {
  const mini = useWatchMini();
  const tile = usePlayerTile();

  return mini || (tile !== null && !tile.active);
}
