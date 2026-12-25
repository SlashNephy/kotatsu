// 並べた画面 (#2925、設計書 7.5) の、格子のカラムの数と、URL の値の読み方。

// columnsFor は、count 枚を並べる格子のカラムの数を返す。縦と横がそろうよう、平方根を切り上げる (4 枚なら 2 カラム、5〜9 枚なら 3 カラム)。
export function columnsFor(count: number): number {
  return Math.max(1, Math.ceil(Math.sqrt(count)));
}

// parseServices は、URL の値を、並べるサービスの ID の並びにする。空の値は除く。
export function parseServices(value: string | undefined): string[] {
  return (value ?? '').split(',').filter((id) => id !== '');
}

// Tiles は、並べた枚の局の ID と、枚ごとの React の key。next は、次に足す枚の key に使う番号。
export type Tiles = { services: readonly string[]; keys: readonly number[]; next: number };

// noTiles は、1 枚も並べていない状態。
export const noTiles: Tiles = { services: [], keys: [], next: 0 };

// tilesFor は、並べる局が services に変わった後の枚を返す。前の枚を外しても、後ろの枚の key は変えない。作り直さず (配信とチューナーを
// つなぎ直さず) に残すためである。1 枚の局だけが変わったら、局を替えたとみなし、その枚の key も変えない。枚を全画面にしたまま、
// 中のプレイヤーだけを作り直すためである。
// 並びの前と後ろの、変わっていない枚を除き、残りを比較する。
export function tilesFor(previous: Tiles, services: readonly string[]): Tiles {
  const shorter = Math.min(previous.services.length, services.length);
  let head = 0;
  while (head < shorter && previous.services[head] === services[head]) {
    head++;
  }
  let tail = 0;
  while (tail < shorter - head && previous.services.at(-1 - tail) === services.at(-1 - tail)) {
    tail++;
  }
  const rest = previous.services
    .map((serviceId, index) => ({ serviceId, key: previous.keys[index]! }))
    .slice(head, previous.services.length - tail);
  const changed = services.slice(head, services.length - tail);
  const tuned = rest.length === 1 && changed.length === 1;
  let next = previous.next;
  const keys = changed.map((serviceId) => {
    const found = tuned ? 0 : rest.findIndex((tile) => tile.serviceId === serviceId);

    return found === -1 ? next++ : rest.splice(found, 1)[0]!.key;
  });

  return {
    services,
    keys: [
      ...previous.keys.slice(0, head),
      ...keys,
      ...previous.keys.slice(previous.keys.length - tail),
    ],
    next,
  };
}
