// 種から決まる乱数で、ストリームを壊す。同じ種からは、いつも同じものができる。

// createRandom は、[0, 1) の乱数を返す関数を作る (mulberry32)。
export function createRandom(seed) {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

// packetPayload は、TS のパケット 1 つが運ぶデータの長さ。
const packetPayload = 184;

// dropPackets は、TS のパケットが欠けたときと同じく、184 バイトずつ区切ったデータを、割合 rate で抜く。
export function dropPackets(data, rate, random) {
  const kept = [];
  for (let at = 0; at < data.length; at += packetPayload) {
    if (random() >= rate) {
      kept.push(data.subarray(at, at + packetPayload));
    }
  }
  return Buffer.concat(kept);
}

const below = (random, bound) => Math.floor(random() * bound);

// flipBits は、count 個のビットを反転する。
function flipBits(data, count, random) {
  const out = Buffer.from(data);
  for (let i = 0; i < count; i++) {
    out[below(random, out.length)] ^= 1 << below(random, 8);
  }
  return out;
}

// headerOffsets は、スタートコードの後の数バイトの位置。ヘッダーは全体の中ではわずかなので、狙って壊す。
function headerOffsets(data) {
  const offsets = [];
  for (let at = data.indexOf('\0\0\x01'); at >= 0; at = data.indexOf('\0\0\x01', at + 3)) {
    offsets.push(at + 3);
  }
  return offsets;
}

function corruptHeaders(data, count, random) {
  const out = Buffer.from(data);
  const offsets = headerOffsets(data);
  for (let i = 0; i < count; i++) {
    const at = offsets[below(random, offsets.length)] + below(random, 12);
    if (at < out.length) {
      out[at] = below(random, 256);
    }
  }
  return out;
}

function splice(data, random) {
  const [from, to] = [below(random, data.length), below(random, data.length)];
  const length = below(random, 1 << 16);
  return Buffer.concat([
    data.subarray(0, to),
    data.subarray(from, from + length),
    data.subarray(to),
  ]);
}

function noise(random) {
  const out = Buffer.alloc(1 << 16);
  for (let i = 0; i < out.length; i++) {
    // スタートコードが現れるよう、0 と 1 を多めにする。
    out[i] = random() < 0.4 ? below(random, 2) : below(random, 256);
  }
  return out;
}

export const damages = {
  packets: (data, random) => dropPackets(data, 0.002 + random() * 0.05, random),
  bits: (data, random) => flipBits(data, 1 + below(random, Math.max(1, data.length >> 10)), random),
  headers: (data, random) => corruptHeaders(data, 1 + below(random, 24), random),
  cut: (data, random) => {
    const [a, b] = [below(random, data.length), below(random, data.length)];
    return data.subarray(Math.min(a, b), Math.max(a, b) + 1);
  },
  splice,
  noise: (data, random) =>
    Buffer.concat([data.subarray(0, below(random, data.length)), noise(random), data]),
};
