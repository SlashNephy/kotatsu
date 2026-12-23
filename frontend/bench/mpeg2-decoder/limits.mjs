// 適合性の試験の合格の線。規格の合否の基準ではなく、Kotatsu の目標。
// 参照デコーダとの差が残るのは IDCT の丸めだけのはずで、精密な IDCT なら、P フレームが 60 枚続いても 1 を超えない。
// FFmpeg を -idct faani (浮動小数点) で動かすと、FFmpeg の誤りの分を除いて、MPEG-2 のストリームはすべてこの線に収まる。

// maxDifference は、参照デコーダとの画素の差の上限。
export const maxDifference = 1;
// minPsnr は、最も悪いフレームの PSNR (Y、U、V を合わせたもの) の下限 (dB)。
export const minPsnr = 80;

// 以下は、作り直すデコーダの目標 (README.md の「目標」)。bench.mjs が、今の値と並べて表示する。CI の合否には使わない。
//   measure  計測した結果 (bench.mjs) と、デコーダの表示名から、今の値を求める。計測できていなければ null
//   reached  今の値が目標に届いているか
//   format   今の値の表示

const ratio = (value) => `${value.toFixed(2)}x`;
const decibels = (value) => `${value >= 0 ? '+' : ''}${value.toFixed(1)} dB`;

// lossAgainstFfmpeg は、同じパケットを落としたときの FFmpeg との差の、最も悪いもの。
const lossAgainstFfmpeg = (loss, label, key) =>
  Math.min(
    ...loss
      .filter((row) => row.label === label)
      .map(
        (row) =>
          row[key] -
          loss.find(
            (other) =>
              other.label === 'ffmpeg' && other.stream === row.stream && other.rate === row.rate,
          )[key],
      ),
  );

const speedOf = (speed, label, threads) =>
  speed.filter((row) => row.label === label && row.threads === threads);

// scaling は、threads 本のスレッドを使ったときに、1 本のときの何倍速いかの、最も悪いもの。
function scaling(speed, label, threads) {
  const rows = speedOf(speed, label, threads).map(
    (row) =>
      speed.find(
        (other) => other.label === label && other.threads === 1 && other.stream === row.stream,
      ).msPerFrame / row.msPerFrame,
  );
  return rows.length === 0 ? null : Math.min(...rows);
}

export const goals = [
  {
    name: 'MPEG-2 conformance: all streams',
    measure({ conformance }, label) {
      const row = conformance.find((result) => result.label === label);
      return row === undefined ? null : row;
    },
    reached: (row) => row.passed === row.total,
    format: (row) => `${row.passed}/${row.total}`,
  },
  {
    name: 'lost packets, mean: not worse than FFmpeg',
    measure: ({ loss }, label) => lossAgainstFfmpeg(loss, label, 'mean'),
    reached: (value) => value >= 0,
    format: decibels,
  },
  {
    name: 'lost packets, worst 5%: not worse than FFmpeg',
    measure: ({ loss }, label) => lossAgainstFfmpeg(loss, label, 'p5'),
    reached: (value) => value >= 0,
    format: decibels,
  },
  {
    name: '1 thread: 1.5x as fast as FFmpeg',
    measure: ({ speed }, label) => Math.min(...speedOf(speed, label, 1).map((row) => row.relative)),
    reached: (value) => value >= 1.5,
    format: ratio,
  },
  {
    name: '4 threads: 2.5x as fast as 1 thread',
    measure: ({ speed }, label) => scaling(speed, label, 4),
    reached: (value) => value >= 2.5,
    format: ratio,
  },
  {
    name: 'wasm: 80 KiB or less with brotli',
    measure: ({ size }, label) => size.find((row) => row.label === label).brotli,
    reached: (bytes) => bytes <= 80 * 1024,
    format: (bytes) => `${(bytes / 1024).toFixed(0)} KiB`,
  },
];
