import { describe, expect, test } from 'vitest';

import { BroadcastRates } from './broadcastRates';

const videoPID = 0x100;
const audioPID = 0x110;
const dataPID = 0x130;
const ecmPID = 0x200;
const pmtPID = 0x1f0;
const serviceId = 1032;

// packet は、TS のパケットを作る。adaptation を渡せば、アダプテーションフィールドを付ける。
function packet(
  pid: number,
  cc: number,
  options: {
    payload?: number[];
    unitStart?: boolean;
    pcr?: number;
    discontinuity?: boolean;
    error?: boolean;
    scrambled?: boolean;
    noPayload?: boolean;
  } = {},
): Uint8Array {
  const p = new Uint8Array(188).fill(0xff);
  const hasAdaptation =
    options.pcr !== undefined || options.discontinuity === true || options.noPayload === true;
  p[0] = 0x47;
  p[1] = (options.error ? 0x80 : 0) | (options.unitStart ? 0x40 : 0) | ((pid >> 8) & 0x1f);
  p[2] = pid & 0xff;
  p[3] =
    (options.scrambled ? 0x80 : 0) |
    (hasAdaptation ? 0x20 : 0) |
    (options.noPayload ? 0 : 0x10) |
    (cc & 0x0f);
  let at = 4;
  if (hasAdaptation) {
    const length = options.noPayload ? 183 : options.pcr !== undefined ? 7 : 1;
    p[4] = length;
    p[5] = (options.discontinuity ? 0x80 : 0) | (options.pcr !== undefined ? 0x10 : 0);
    if (options.pcr !== undefined) {
      const base = options.pcr;
      p[6] = Math.floor(base / 2 ** 25) & 0xff;
      p[7] = Math.floor(base / 2 ** 17) & 0xff;
      p[8] = Math.floor(base / 2 ** 9) & 0xff;
      p[9] = Math.floor(base / 2) & 0xff;
      p[10] = ((base & 1) << 7) | 0x7e;
      p[11] = 0;
    }
    at = 5 + length;
  }
  const payload = options.payload ?? [];
  p.set(payload.slice(0, 188 - at), at);

  return p;
}

// crc は、MPEG-2 の CRC-32 を計算する。
function crc(data: number[]): number {
  let value = 0xffffffff;
  for (const byte of data) {
    value ^= byte << 24;
    for (let bit = 0; bit < 8; bit++) {
      value = value & 0x80000000 ? (value << 1) ^ 0x04c11db7 : value << 1;
    }
  }

  return value >>> 0;
}

// section は、PSI のセクションに CRC を付け、pointer_field を前に付けたペイロードを返す。
function section(tableId: number, extension: number, body: number[]): number[] {
  const length = 5 + body.length + 4;
  const header = [
    tableId,
    0xb0 | ((length >> 8) & 0x0f),
    length & 0xff,
    extension >> 8,
    extension & 0xff,
    0xc1,
    0,
    0,
    ...body,
  ];
  const value = crc(header);

  return [0, ...header, value >>> 24, (value >>> 16) & 0xff, (value >>> 8) & 0xff, value & 0xff];
}

// pat は、programs の番組を載せた PAT のパケットを返す。
function pat(programs: [number, number][], cc = 0): Uint8Array {
  const body = programs.flatMap(([number, pid]) => [
    number >> 8,
    number & 0xff,
    0xe0 | (pid >> 8),
    pid & 0xff,
  ]);

  return packet(0, cc, { unitStart: true, payload: section(0x00, 0x7fe0, body) });
}

// pmt は、映像、音声、字幕・データの ES と、CA 記述子で ECM を指す PMT のパケットを返す。PCR_PID は映像。
function pmt(number = serviceId, cc = 0): Uint8Array {
  const ca = [0x09, 4, 0x00, 0x05, 0xe0 | (ecmPID >> 8), ecmPID & 0xff];
  const body = [
    0xe0 | (videoPID >> 8),
    videoPID & 0xff,
    0xf0,
    ca.length,
    ...ca,
    0x02,
    0xe0 | (videoPID >> 8),
    videoPID & 0xff,
    0xf0,
    0,
    0x0f,
    0xe0 | (audioPID >> 8),
    audioPID & 0xff,
    0xf0,
    0,
    0x06,
    0xe0 | (dataPID >> 8),
    dataPID & 0xff,
    0xf0,
    0,
  ];

  return packet(pmtPID, cc, { unitStart: true, payload: section(0x02, number, body) });
}

function join(packets: Uint8Array[]): Uint8Array {
  const out = new Uint8Array(packets.length * 188);
  packets.forEach((p, i) => out.set(p, i * 188));

  return out;
}

// bytesOf は、snapshot の bps を、区間のバイト数に戻す。
function bytesOf(snapshot: ReturnType<BroadcastRates['snapshot']>) {
  if (snapshot.bps === null || snapshot.seconds === null || snapshot.totalBps === null) {
    return null;
  }
  const back = (bps: number) => Math.round((bps * snapshot.seconds!) / 8 / 188);

  return {
    video: back(snapshot.bps.video),
    audio: back(snapshot.bps.audio),
    other: back(snapshot.bps.other),
    psi: back(snapshot.bps.psi),
    unknown: back(snapshot.bps.unknown),
    total: back(snapshot.totalBps),
  };
}

describe('BroadcastRates', () => {
  // サーバー (PIDQualities) と同じく、PMT の ES を映像、音声、そのほかに、PAT、PMT、ECM、決まった PID の SI を番組情報に、
  // PMT に載っていない PID を不明に分けることを確認する。全体には null パケットも含める。
  test('PID の種類ごとに、区間の PCR の進みで割ったビットレートを出す', () => {
    const rates = new BroadcastRates(serviceId);
    rates.push(
      join([
        pat([[serviceId, pmtPID]]),
        pmt(),
        packet(videoPID, 0, { pcr: 90_000 }),
        packet(videoPID, 1),
        packet(audioPID, 0),
        packet(dataPID, 0),
        packet(ecmPID, 0),
        packet(0x12, 0),
        packet(0x1ff, 0),
        packet(0x1fff, 0),
        packet(videoPID, 2, { pcr: 90_000 * 2 }),
      ]),
      1_000,
    );

    // 区間は、最初の PCR の後から、2 つ目の PCR のパケットまで。
    const snapshot = rates.snapshot();
    expect(snapshot.seconds).toBe(1);
    expect(bytesOf(snapshot)).toEqual({
      video: 2,
      audio: 1,
      other: 1,
      psi: 2,
      unknown: 1,
      total: 8,
    });
  });

  // サーバーの checkContinuity と同じく、不連続をドロップに数え、1 回の重複、ペイロードのないパケット、
  // discontinuity_indicator の立ったパケットは数えないことを確認する。誤りとスクランブルも数える。
  test('ドロップ、エラー、スクランブルを、サーバーと同じ決まりで数える', () => {
    const rates = new BroadcastRates(serviceId);
    rates.push(
      join([
        packet(audioPID, 0),
        packet(audioPID, 1),
        packet(audioPID, 1),
        packet(audioPID, 1, { noPayload: true }),
        packet(audioPID, 3),
        packet(audioPID, 9, { discontinuity: true }),
        packet(audioPID, 10, { error: true }),
        packet(audioPID, 5),
        packet(audioPID, 6, { scrambled: true }),
      ]),
      1_000,
    );

    const snapshot = rates.snapshot();
    expect({
      drops: snapshot.drops,
      errors: snapshot.errors,
      scrambled: snapshot.scrambled,
    }).toEqual({
      drops: 1,
      errors: 1,
      scrambled: 1,
    });
  });

  // シークや選局で PCR が飛んだ区間は、空いた時間をビットレートの分母に入れないよう、出さないことを確認する。次の区間は出す。
  test('PCR が飛んだ区間のビットレートは出さない', () => {
    const rates = new BroadcastRates(serviceId);
    rates.push(
      join([
        packet(videoPID, 0, { pcr: 90_000 * 100 }),
        packet(videoPID, 1, { pcr: 90_000 * 101 }),
      ]),
      1_000,
    );
    expect(rates.snapshot().bps).not.toBeNull();

    rates.push(join([packet(videoPID, 2, { pcr: 90_000 * 50 })]), 2_000);
    expect(rates.snapshot().bps).toBeNull();

    rates.push(join([packet(videoPID, 3, { pcr: 90_000 * 51 })]), 3_000);
    expect(rates.snapshot().seconds).toBe(1);
  });

  // PCR が 1 秒未満だけ戻ったときは、組は結び直さず、区間だけ数え直すことを確認する。2^33 を一周した区間と取り違えない。
  test('PCR が少しだけ戻った区間のビットレートは出さない', () => {
    const rates = new BroadcastRates(serviceId);
    rates.push(
      join([
        packet(videoPID, 0, { pcr: 90_000 * 100 }),
        packet(videoPID, 1, { pcr: 90_000 * 101 }),
      ]),
      1_000,
    );
    expect(rates.snapshot().seconds).toBe(1);

    rates.push(join([packet(videoPID, 2, { pcr: 90_000 * 100.5 })]), 2_000);
    const rewound = rates.snapshot();
    expect(rewound.bps).toBeNull();
    expect(rewound.clock).not.toBeNull();

    rates.push(join([packet(videoPID, 3, { pcr: 90_000 * 101.5 })]), 3_000);
    expect(rates.snapshot().seconds).toBe(1);
  });

  // サーバーと同じく、CRC の合わないセクションは読まないことを確認する。読むと、PID の種類と PCR_PID を取り違える。
  test('CRC の合わない PMT は読まない', () => {
    const broken = pmt();
    broken[30] = (broken[30] ?? 0) ^ 0xff;
    const rates = new BroadcastRates(serviceId);
    rates.push(
      join([
        pat([[serviceId, pmtPID]]),
        broken,
        packet(videoPID, 0, { pcr: 0 }),
        packet(videoPID, 1, { pcr: 90_000 }),
      ]),
      1_000,
    );
    expect(bytesOf(rates.snapshot())).toMatchObject({ video: 0, unknown: 1 });
  });

  // バッファの再生では、プレイヤーが実時間より速く読む。区間の長さを受け取った時刻ではなく PCR の進みで計測するので、
  // 速く読んでも放送のビットレートを出すことを確認する。
  test('速く読んでも、放送のビットレートを出す', () => {
    const rates = new BroadcastRates(serviceId);
    rates.push(
      join([
        pat([[serviceId, pmtPID]]),
        pmt(),
        packet(videoPID, 0, { pcr: 0 }),
        packet(videoPID, 1),
        packet(videoPID, 2, { pcr: 90_000 }),
        packet(videoPID, 3, { pcr: 90_000 * 2 }),
      ]),
      1_000,
    );
    rates.push(new Uint8Array(0), 1_001);

    // 2 秒分の放送を 1 ミリ秒で読んでも、PCR の進みの 2 秒で割る。
    const snapshot = rates.snapshot();
    expect(snapshot.seconds).toBe(2);
    expect(snapshot.bps?.video).toBe((3 * 188 * 8) / 2);
  });

  // サーバーの PCRClock と同じく、受け取った時刻から PCR を引いた量が最も小さい組を採ることを確認する。
  // PMT を読んだ後は、PCR_PID の PCR だけを使う。
  test('受け取った時刻から PCR を引いた量が最も小さい組を採る', () => {
    const rates = new BroadcastRates(serviceId);
    rates.push(
      join([pat([[serviceId, pmtPID]]), pmt(), packet(videoPID, 0, { pcr: 90_000 * 10 })]),
      20_000,
    );
    rates.push(join([packet(videoPID, 1, { pcr: 90_000 * 11 })]), 20_500);
    rates.push(join([packet(videoPID, 2, { pcr: 90_000 * 12 })]), 22_300);
    // PCR_PID でない PID の PCR は使わない。
    rates.push(join([packet(audioPID, 0, { pcr: 90_000 * 30 })]), 22_400);

    expect(rates.snapshot().clock).toEqual({ pcr: 11, receivedAt: 20_500 });
  });

  // 区切り (30 秒) を過ぎたら、今の区切りの最小の組と、1 つ前の区切りの最小の組のうち、小さい方を使うことを確認する。
  test('区切りごとに組を選び直す', () => {
    const rates = new BroadcastRates(serviceId);
    rates.push(join([packet(videoPID, 0, { pcr: 90_000 * 10 })]), 10_000);
    rates.push(join([packet(videoPID, 1, { pcr: 90_000 * 41 })]), 41_500);
    expect(rates.snapshot().clock).toEqual({ pcr: 10, receivedAt: 10_000 });

    // 新しい区切りの組 (受け取った時刻 − PCR が 1 秒) より、1 つ前の区切りの組 (0.5 秒) のほうが小さい。
    rates.push(join([packet(videoPID, 2, { pcr: 90_000 * 71 })]), 72_000);
    expect(rates.snapshot().clock).toEqual({ pcr: 41, receivedAt: 41_500 });
  });

  // PAT に番組がいくつあっても、渡したサービスの PMT で種類を決めることを確認する。
  test('渡したサービスの番組で種類を決める', () => {
    const rates = new BroadcastRates(serviceId);
    rates.push(
      join([
        pat([
          [serviceId + 1, 0x1e0],
          [serviceId, pmtPID],
        ]),
        pmt(),
        packet(videoPID, 0, { pcr: 0 }),
        packet(videoPID, 1, { pcr: 90_000 }),
      ]),
      1_000,
    );

    expect(bytesOf(rates.snapshot())?.video).toBe(1);
  });

  // チャンクがパケットの境目で切れていなくても、同じ結果になることを確認する。
  test('パケットの途中で切れたチャンクも数える', () => {
    const data = join([
      pat([[serviceId, pmtPID]]),
      pmt(),
      packet(videoPID, 0, { pcr: 0 }),
      packet(audioPID, 0),
      packet(videoPID, 1, { pcr: 90_000 }),
    ]);
    const rates = new BroadcastRates(serviceId);
    for (let at = 0; at < data.length; at += 100) {
      rates.push(data.subarray(at, Math.min(at + 100, data.length)), 1_000);
    }

    expect(bytesOf(rates.snapshot())).toEqual({
      video: 1,
      audio: 1,
      other: 0,
      psi: 0,
      unknown: 0,
      total: 2,
    });
  });

  // 区間の終わりの PCR より後に読んだバイトは、その区間に入れず、次の区間に数えることを確認する。短い区間は出さず、次の区間に足す。
  test('PCR を読んだ時点で区間を区切り、短い区間は次に足す', () => {
    const rates = new BroadcastRates(serviceId);
    rates.push(join([pat([[serviceId, pmtPID]]), pmt(), packet(videoPID, 0, { pcr: 0 })]), 1_000);
    // PCR の後に、映像を 3 パケット読んだところで区切っても、出さない (区間は 0 秒)。
    rates.push(join([packet(videoPID, 1), packet(videoPID, 2), packet(videoPID, 3)]), 1_100);
    expect(rates.snapshot().bps).toBeNull();
    // 0.2 秒は短いので出さない。
    rates.push(join([packet(videoPID, 4, { pcr: 90_000 * 0.2 })]), 1_200);
    expect(rates.snapshot().bps).toBeNull();
    // 1 秒の PCR まで読んだら、最初の PCR の後から数えた 5 パケットを、1 秒で割る。
    rates.push(join([packet(videoPID, 5, { pcr: 90_000 })]), 2_000);
    const snapshot = rates.snapshot();
    expect(snapshot.seconds).toBe(1);
    expect(bytesOf(snapshot)?.video).toBe(5);
  });

  // TS の穴 (隣り合う PCR の間が 1 秒より空いた) をまたいだ区間は出さず、穴の後から数え直すことを確認する。区間の長さそのものでは
  // 見分けないので、変換で忙しいワーカーが数秒おきに読んでも、穴がなければ出す。
  test('TS の穴をまたいだ区間は出さず、長い区間は出す', () => {
    const rates = new BroadcastRates(serviceId);
    const run = (from: number, to: number, cc: number) =>
      join(
        Array.from({ length: to - from + 1 }, (_, i) =>
          packet(videoPID, (cc + i) & 0x0f, { pcr: 9_000 * (from + i) }),
        ),
      );
    // 0.1 秒おきの PCR を 15 秒分読んでから区切る。
    rates.push(join([pat([[serviceId, pmtPID]]), pmt()]), 1_000);
    rates.push(run(0, 150, 0), 16_000);
    expect(rates.snapshot().seconds).toBe(15);
    // 30 秒の穴の後に 2 秒分読む。穴の前の区間の終わりから数えず、穴の後から数える。
    rates.push(run(450, 470, 7), 20_000);
    expect(rates.snapshot().seconds).toBe(2);
  });
});
