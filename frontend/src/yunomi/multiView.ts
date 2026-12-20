// 並べた画面 (#2925、設計書 7.5) の、格子のカラムの数と、URL の値の読み方。

// columnsFor は、count 枚を並べる格子のカラムの数を返す。縦と横がそろうよう、平方根を切り上げる (4 枚なら 2 カラム、5〜9 枚なら 3 カラム)。
export function columnsFor(count: number): number {
  return Math.max(1, Math.ceil(Math.sqrt(count)));
}

// parseServices は、URL の値を、並べるサービスの ID の並びにする。空の値は除く。
export function parseServices(value: string | undefined): string[] {
  return (value ?? '').split(',').filter((id) => id !== '');
}

// tileKeysOf は、並べた枚ごとの React の key を返す。局の ID と、同じ局の中で何枚目かで作る。前の枚を外しても、ほかの局の枚の key は
// 変わらないので、作り直さず (配信とチューナーをつなぎ直さず) に残せる。
export function tileKeysOf(services: readonly string[]): string[] {
  const seen = new Map<string, number>();

  return services.map((serviceId) => {
    const nth = seen.get(serviceId) ?? 0;
    seen.set(serviceId, nth + 1);

    return `${serviceId}#${nth}`;
  });
}
