// 放送の TS の内訳と放送の時計を、ブラウザが受け取った TS から数える (#2665、設計書 7.5)。
// tenban と kyusu が数えるもの (backend/internal/usecase/stream/rates.go と、backend/internal/lib/ts の Analyzer、PIDQualities、
// PCRClock) と同じ結果になるよう、PID の種類の分け方、continuity_counter の数え方、PCR と受け取った時刻の組の選び方をそろえる。
//
// このファイルは、ブラウザの中で変換するプレイヤー (mpeg2toh264 とそのフォーク) にも、ビルドのときに取り込む
// (scripts/build-mpeg2toh264.sh)。プレイヤーのワーカーが TS を読んだところで数えるためである。取り込めるよう、ほかのファイルを
// import しない。

// packetSize は、TS のパケットの大きさ。
const packetSize = 188;
// nullPID は、null パケットの PID。数えない。
const nullPID = 0x1fff;
// patPID は、PAT の PID。
const patPID = 0x0000;
// pcrPerSecond は、PCR の基準部の 1 秒の値。
const pcrPerSecond = 90_000;
// pcrWrap は、33 ビットの PCR の基準部が一周する値。
const pcrWrap = 2 ** 33;
// pcrRewindLimit は、PCR がこれ以上戻ったら、選局などで飛んだとみなして組を結び直す量 (基準部の 1 秒)。サーバーと同じ。
const pcrRewindLimit = pcrPerSecond;
// pcrPairWindowMs は、最小の組を選び直す区切りの長さ。サーバーと同じ。
const pcrPairWindowMs = 30_000;
// pcrGapLimit は、隣り合う PCR の間がこれより空いたら、TS の穴 (バッファの穴、途切れた後の読み直し) とみなす量 (基準部の 1 秒)。
// PCR は 0.1 秒おきほどに届くので、それより十分長くする。穴をまたいだ区間は出さず、空いた時間をビットレートの分母に入れない。
// 区間の長さそのものでは見分けない。変換で忙しいワーカーは、TS を数秒おきにまとめて読むことがあるからである。
const pcrGapLimit = pcrPerSecond;
// minRateSpanSeconds は、ビットレートを出す区間の PCR の長さの下限。短い区間は出さずに、次の区間に足す。
// PCR は 0.1 秒おきほどにしか届かないので、短い区間では PCR の間隔の分の誤差が大きく出るためである。
const minRateSpanSeconds = 0.5;
// siPIDs は、ARIB で決まった PID で送る PSI と SI のテーブルの PID。サーバーの isSIPID と同じ。
const siPIDs = new Set([
  0x00, 0x01, 0x10, 0x11, 0x12, 0x13, 0x14, 0x23, 0x24, 0x26, 0x27, 0x28, 0x29,
]);
// descriptorTagCA は、限定受信方式記述子 (CA_descriptor) の記述子タグ。
const descriptorTagCA = 0x09;

// PIDKind は、PID の種類。サーバーの PIDKind と同じ。
export type PIDKind = 'video' | 'audio' | 'other' | 'psi' | 'unknown';

// BroadcastClockPair は、PCR と、その PCR を含む TS を受け取った時刻の組。
export type BroadcastClockPair = {
  // pcr は、PCR の基準部を秒にしたもの。
  pcr: number;
  // receivedAt は、PCR を含むチャンクを受け取った時刻 (Unix ミリ秒、端末の時計)。
  receivedAt: number;
};

// BroadcastRatesSnapshot は、区間の内訳と、数え始めてからの異常の数と、放送の時計。区間は、PCR を読んだ時点の間で区切る。
export type BroadcastRatesSnapshot = {
  // bps は、PID の種類ごとのビットレート。区間の長さは、その間に読んだ PCR の進みで計測する。区間を計測できなければ (短い区間、
  // シークや選局で PCR が飛んだ直後、TS の穴をまたいだ直後) null。
  bps: Record<PIDKind, number> | null;
  // totalBps は、null パケットも含めた、全体のビットレート。サーバーと同じく数える。
  totalBps: number | null;
  // seconds は、ビットレートを計測した区間の長さ (秒)。PCR の進みで計測する。計測できなければ null。
  seconds: number | null;
  // drops、errors、scrambled は、数え始めてからの、すべての PID の合計。
  drops: number;
  errors: number;
  scrambled: number;
  // clock は、受け取った時刻から PCR を引いた量が最も小さい組。まだ読めていなければ null。
  clock: BroadcastClockPair | null;
};

// streamKind は、PMT の stream_type から PID の種類を決める。サーバーの streamKind と同じ。
function streamKind(streamType: number): PIDKind {
  switch (streamType) {
    case 0x01:
    case 0x02:
    case 0x1b:
    case 0x24:
      return 'video';
    case 0x03:
    case 0x04:
    case 0x0f:
    case 0x11:
      return 'audio';
    default:
      return 'other';
  }
}

// pidState は、PID ごとの continuity_counter の状態。
type pidState = { packets: number; lastCC: number; duplicated: boolean };

// sectionAssembler は、PSI のセクションを、パケットをまたいで組み立てる。
class SectionAssembler {
  #buffer: number[] = [];
  #collecting = false;

  reset() {
    this.#buffer = [];
    this.#collecting = false;
  }

  // feed は、パケットのペイロードを足し、組み立てたセクションを next に渡す。
  feed(unitStart: boolean, payload: Uint8Array, next: (section: Uint8Array) => void) {
    let data = payload;
    if (unitStart) {
      const pointer = data[0] ?? 0;
      // pointer_field の前は、組み立て中のセクションの続き。
      if (this.#collecting) {
        this.#append(data.subarray(1, 1 + pointer), next);
      }
      data = data.subarray(1 + pointer);
      this.#buffer = [];
      this.#collecting = true;
    }
    if (this.#collecting) {
      this.#append(data, next);
    }
  }

  #append(data: Uint8Array, next: (section: Uint8Array) => void) {
    for (const byte of data) {
      this.#buffer.push(byte);
    }
    for (;;) {
      if (this.#buffer.length < 3 || this.#buffer[0] === 0xff) {
        return;
      }
      const length = 3 + ((((this.#buffer[1] ?? 0) & 0x0f) << 8) | (this.#buffer[2] ?? 0));
      if (this.#buffer.length < length) {
        return;
      }
      next(Uint8Array.from(this.#buffer.slice(0, length)));
      this.#buffer = this.#buffer.slice(length);
    }
  }
}

// BroadcastRates は、受け取った TS を数える。push で TS を足し、snapshot で、前の snapshot から今までの内訳を取り出す。
export class BroadcastRates {
  // serviceId は、数えるサービスの service_id (PAT の program_number)。null なら、PAT の最初の番組を使う。
  #serviceId: number | null;
  #carry = new Uint8Array(0);
  #pids = new Map<number, pidState>();
  #kinds = new Map<number, PIDKind>();
  #pmtPID: number | null = null;
  #pcrPID: number | null = null;
  #pat = new SectionAssembler();
  #pmt = new SectionAssembler();
  #drops = 0;
  #errors = 0;
  #scrambled = 0;
  // #bytes は、PID ごとの、数え始めてから読んだバイト数。#totalBytes は、null パケットも含めた全体。
  #bytes = new Map<number, number>();
  #totalBytes = 0;
  // ビットレートは、PCR を読んだ時点 (アンカー) の間で数える。区間の終わりの PCR より後に読んだバイトを、その区間に入れないためである。
  // #anchor は、最後に読んだ PCR の時点、#spanStart は、今の区間を始めた PCR の時点。
  #anchor: Anchor | null = null;
  #spanStart: Anchor | null = null;
  // 放送の時計の組。サーバーの PCRClock と同じく、区切りごとに最小の組を選び直す。
  #windowStart: number | null = null;
  #current: BroadcastClockPair | null = null;
  #previous: BroadcastClockPair | null = null;

  constructor(serviceId: number | null = null) {
    this.#serviceId = serviceId;
  }

  // push は、receivedAt (Unix ミリ秒) に受け取った TS のチャンクを数える。チャンクは、パケットの境目で切れていなくてよい。
  push(chunk: Uint8Array, receivedAt: number) {
    this.#rotate(receivedAt);
    let data = chunk;
    if (this.#carry.length > 0) {
      const joined = new Uint8Array(this.#carry.length + chunk.length);
      joined.set(this.#carry);
      joined.set(chunk, this.#carry.length);
      data = joined;
    }
    let offset = 0;
    while (offset + packetSize <= data.length) {
      if (data[offset] !== 0x47) {
        // 同期が外れたら、次の sync byte を探す。
        offset++;
        continue;
      }
      this.#handle(data.subarray(offset, offset + packetSize), receivedAt);
      offset += packetSize;
    }
    this.#carry = data.slice(offset);
  }

  // snapshot は、区間の内訳と、異常の数と、放送の時計を返す。区間は、前に内訳を出した PCR の時点から、最後に読んだ PCR の時点まで。
  // 区間が短ければ、内訳を出さずに、次の snapshot まで区間を延ばす。
  snapshot(): BroadcastRatesSnapshot {
    let bps: Record<PIDKind, number> | null = null;
    let total: number | null = null;
    let seconds: number | null = null;
    const start = this.#spanStart;
    const end = this.#anchor;
    if (start !== null && end !== null) {
      const span = ((((end.pcr - start.pcr) % pcrWrap) + pcrWrap) % pcrWrap) / pcrPerSecond;
      if (span >= minRateSpanSeconds) {
        seconds = span;
        bps = this.#rates(start, end, span);
        total = ((end.total - start.total) * 8) / span;
        this.#spanStart = end;
      }
    }
    let clock = this.#current;
    if (this.#previous !== null && (clock === null || lag(this.#previous) < lag(clock))) {
      clock = this.#previous;
    }

    return {
      bps,
      totalBps: total,
      seconds,
      drops: this.#drops,
      errors: this.#errors,
      scrambled: this.#scrambled,
      clock: clock === null ? null : { ...clock },
    };
  }

  // #rates は、start から end までの区間の、PID の種類ごとのビットレートを返す。
  #rates(start: Anchor, end: Anchor, seconds: number): Record<PIDKind, number> {
    const bps: Record<PIDKind, number> = { video: 0, audio: 0, other: 0, psi: 0, unknown: 0 };
    for (const [pid, bytes] of end.bytes) {
      bps[this.#kindOf(pid)] += ((bytes - (start.bytes.get(pid) ?? 0)) * 8) / seconds;
    }

    return bps;
  }

  #kindOf(pid: number): PIDKind {
    const kind = this.#kinds.get(pid);
    if (kind !== undefined) {
      return kind;
    }

    return siPIDs.has(pid) ? 'psi' : 'unknown';
  }

  #handle(packet: Uint8Array, receivedAt: number) {
    const pid = (((packet[1] ?? 0) & 0x1f) << 8) | (packet[2] ?? 0);
    this.#totalBytes += packetSize;
    if (pid === nullPID) {
      return;
    }
    let state = this.#pids.get(pid);
    if (state === undefined) {
      state = { packets: 0, lastCC: -1, duplicated: false };
      this.#pids.set(pid, state);
    }
    state.packets++;
    this.#bytes.set(pid, (this.#bytes.get(pid) ?? 0) + packetSize);
    if (((packet[1] ?? 0) & 0x80) !== 0) {
      // 誤りのあるパケットは、ヘッダーも信用できないので、continuity_counter も見ない。
      this.#errors++;
      state.lastCC = -1;
      this.#discardPayload(pid);

      return;
    }
    const control = ((packet[3] ?? 0) >> 4) & 0b11;
    const hasAdaptation = (control & 0b10) !== 0;
    const hasPayload = (control & 0b01) !== 0;
    let payloadStart = 4;
    let discontinuity = false;
    if (hasAdaptation) {
      const length = packet[4] ?? 0;
      if (5 + length > packetSize) {
        // アダプテーションフィールドの長さが壊れている。次のパケットを基準に数え直す。
        state.lastCC = -1;
        this.#discardPayload(pid);

        return;
      }
      if (length > 0) {
        const flags = packet[5] ?? 0;
        discontinuity = (flags & 0x80) !== 0;
        if ((flags & 0x10) !== 0 && length >= 7) {
          this.#observePCR(pid, packet, receivedAt);
        }
      }
      payloadStart = 5 + length;
    }
    const dropsBefore = this.#drops;
    const duplicate = this.#checkContinuity(
      state,
      hasPayload,
      discontinuity,
      (packet[3] ?? 0) & 0x0f,
    );
    if (((packet[3] ?? 0) & 0xc0) !== 0) {
      this.#scrambled++;
      this.#discardPayload(pid);

      return;
    }
    if (!hasPayload || duplicate || payloadStart >= packetSize) {
      return;
    }
    if (this.#drops !== dropsBefore) {
      // 途中のパケットが欠けたセクションは、組み立てても CRC で弾かれるので、破棄して次の始まりを待つ。サーバーと同じ。
      this.#discardPayload(pid);
    }
    const unitStart = ((packet[1] ?? 0) & 0x40) !== 0;
    const payload = packet.subarray(payloadStart);
    if (pid === patPID) {
      this.#pat.feed(unitStart, payload, (section) => this.#handlePAT(section));
    } else if (pid === this.#pmtPID) {
      this.#pmt.feed(unitStart, payload, (section) => this.#handlePMT(section));
    }
  }

  // #discardPayload は、ペイロードを読めなかった PID の、組み立て中のセクションを破棄する。
  // 欠けたペイロードをまたいでつなぐと、壊れたセクションを読んでしまうからである。サーバーの discardPayload と同じ。
  #discardPayload(pid: number) {
    if (pid === patPID) {
      this.#pat.reset();
    } else if (pid === this.#pmtPID) {
      this.#pmt.reset();
    }
  }

  // #checkContinuity は、continuity_counter の不連続を数える。サーバーの checkContinuity と同じ決まりで数える。
  // 重複したパケットなら true を返す。
  #checkContinuity(
    state: pidState,
    hasPayload: boolean,
    discontinuity: boolean,
    cc: number,
  ): boolean {
    if (!hasPayload) {
      if (discontinuity) {
        state.lastCC = -1;
      }

      return false;
    }
    const last = state.lastCC;
    state.lastCC = cc;
    if (last < 0 || discontinuity) {
      state.duplicated = false;

      return false;
    }
    if (cc === last && !state.duplicated) {
      state.duplicated = true;

      return true;
    }
    state.duplicated = false;
    if (cc !== ((last + 1) & 0x0f)) {
      this.#drops++;
    }

    return false;
  }

  #handlePAT(section: Uint8Array) {
    if (section[0] !== 0x00 || !validSection(section)) {
      return;
    }
    const end = section.length - 4;
    for (let at = 8; at + 4 <= end; at += 4) {
      const number = ((section[at] ?? 0) << 8) | (section[at + 1] ?? 0);
      if (number === 0) {
        continue;
      }
      if (this.#serviceId !== null && number !== this.#serviceId) {
        continue;
      }
      const pid = (((section[at + 2] ?? 0) & 0x1f) << 8) | (section[at + 3] ?? 0);
      if (pid !== this.#pmtPID) {
        this.#pmtPID = pid;
        this.#pmt.reset();
      }

      return;
    }
  }

  #handlePMT(section: Uint8Array) {
    if (section[0] !== 0x02 || !validSection(section)) {
      return;
    }
    const number = ((section[3] ?? 0) << 8) | (section[4] ?? 0);
    if (this.#serviceId !== null && number !== this.#serviceId) {
      return;
    }
    const end = section.length - 4;
    const kinds = new Map<number, PIDKind>();
    if (this.#pmtPID !== null) {
      kinds.set(this.#pmtPID, 'psi');
    }
    this.#pcrPID = (((section[8] ?? 0) & 0x1f) << 8) | (section[9] ?? 0);
    const programInfoLength = (((section[10] ?? 0) & 0x0f) << 8) | (section[11] ?? 0);
    let at = 12;
    collectECM(section.subarray(at, Math.min(at + programInfoLength, end)), kinds);
    at += programInfoLength;
    while (at + 5 <= end) {
      const streamType = section[at] ?? 0;
      const pid = (((section[at + 1] ?? 0) & 0x1f) << 8) | (section[at + 2] ?? 0);
      const infoLength = (((section[at + 3] ?? 0) & 0x0f) << 8) | (section[at + 4] ?? 0);
      kinds.set(pid, streamKind(streamType));
      collectECM(section.subarray(at + 5, Math.min(at + 5 + infoLength, end)), kinds);
      at += 5 + infoLength;
    }
    this.#kinds = kinds;
  }

  #observePCR(pid: number, packet: Uint8Array, receivedAt: number) {
    // PMT を読んだら、PCR_PID の PCR だけを使う。0x1FFF は「PCR なし」を表す。
    if (this.#pcrPID !== null && (this.#pcrPID === nullPID || pid !== this.#pcrPID)) {
      return;
    }
    const base =
      (packet[6] ?? 0) * 2 ** 25 +
      (packet[7] ?? 0) * 2 ** 17 +
      (packet[8] ?? 0) * 2 ** 9 +
      (packet[9] ?? 0) * 2 +
      ((packet[10] ?? 0) >> 7);
    const last = this.#anchor?.pcr ?? null;
    const anchor: Anchor = { pcr: base, total: this.#totalBytes, bytes: new Map(this.#bytes) };
    if (last !== null && (base < last - pcrRewindLimit || base - last > pcrWrap / 2)) {
      // 選局かシークで飛んだ。組を結び直し、飛んだ前の区間のビットレートは出さずに、ここから数え直す。
      this.#current = null;
      this.#previous = null;
      this.#windowStart = receivedAt;
      this.#spanStart = anchor;
    } else if (last !== null && (base < last || base - last > pcrGapLimit)) {
      // TS の穴をまたいだか、PCR が少しだけ戻った。放送の時計の組はサーバーと同じく結び直さず、ビットレートだけ、ここから数え直す。
      this.#spanStart = anchor;
    }
    if (this.#spanStart === null) {
      this.#spanStart = anchor;
    }
    this.#anchor = anchor;
    const pair = { pcr: base / pcrPerSecond, receivedAt };
    if (this.#current === null || lag(pair) < lag(this.#current)) {
      this.#current = pair;
    }
  }

  // #rotate は、区切りの長さが経ったら、今の区切りの組を 1 つ前の区切りの組にし、新しい区切りを始める。
  #rotate(now: number) {
    if (this.#windowStart === null) {
      this.#windowStart = now;

      return;
    }
    const elapsed = now - this.#windowStart;
    if (elapsed < 0) {
      // 端末の時計が戻った。戻る前の組とは比較できないので、組を選び直す。
      this.#previous = null;
      this.#current = null;
      this.#windowStart = now;

      return;
    }
    if (elapsed >= pcrPairWindowMs) {
      // 区切り 2 つ分より長く途切れたら、前の区切りの組も古いので使わない。
      this.#previous = elapsed >= 2 * pcrPairWindowMs ? null : this.#current;
      this.#current = null;
      this.#windowStart = now;
    }
  }
}

// Anchor は、PCR を読んだ時点。pcr は PCR の基準部、total と bytes は、その PCR を含むパケットまでに読んだ、全体と PID ごとのバイト数。
type Anchor = { pcr: number; total: number; bytes: Map<number, number> };

// lag は、受け取った時刻から PCR を引いた量 (秒)。小さいほど、遅れずに読んだ組である。
// validSection は、セクションが現在有効で、section_syntax_indicator が立ち、CRC が正しいかを返す。サーバーの parseSectionHeader と同じ。
function validSection(section: Uint8Array): boolean {
  return (
    section.length >= 12 &&
    ((section[1] ?? 0) & 0x80) !== 0 &&
    ((section[5] ?? 0) & 0x01) !== 0 &&
    crc32MPEG(section) === 0
  );
}

// crc32MPEG は、MPEG-2 の CRC-32 (多項式 0x04C11DB7、初期値 0xFFFFFFFF、反転なし) を計算する。
// CRC_32 まで含めて計算すると、正しいセクションでは 0 になる。
function crc32MPEG(data: Uint8Array): number {
  let crc = 0xffffffff;
  for (const byte of data) {
    crc ^= byte << 24;
    for (let bit = 0; bit < 8; bit++) {
      crc = crc & 0x80000000 ? (crc << 1) ^ 0x04c11db7 : crc << 1;
    }
  }

  return crc >>> 0;
}

function lag(pair: BroadcastClockPair): number {
  return pair.receivedAt / 1_000 - pair.pcr;
}

// collectECM は、記述子の並びから、CA 記述子が指す ECM の PID を、番組情報 (psi) として kinds に足す。
function collectECM(descriptors: Uint8Array, kinds: Map<number, PIDKind>) {
  let at = 0;
  while (at + 2 <= descriptors.length) {
    const tag = descriptors[at] ?? 0;
    const length = descriptors[at + 1] ?? 0;
    if (at + 2 + length > descriptors.length) {
      return;
    }
    if (tag === descriptorTagCA && length >= 4) {
      kinds.set((((descriptors[at + 4] ?? 0) & 0x1f) << 8) | (descriptors[at + 5] ?? 0), 'psi');
    }
    at += 2 + length;
  }
}
