// 適合性の試験の合格の線。規格の合否の基準ではなく、Kotatsu の目標。
// 今のデコーダの逆 DCT だけを倍精度に替えて試すと、フレームを出さない不具合のある 2 本を除き、MPEG-2 のストリームはすべてこの線に届いた。

// maxDifference は、参照デコーダとの画素の差の上限。
export const maxDifference = 1;
// minPsnr は、最も悪いフレームの PSNR (Y、U、V を合わせたもの) の下限 (dB)。
export const minPsnr = 80;

// 以下は、作り直すデコーダの目標 (docs/mpeg2-decoder.md の「目標」)。bench.mjs が、今の値と並べて表示する。CI の合否には使わない。
//   measure  計測した結果 (bench.mjs) と、デコーダの表示名から、今の値を求める。計測できていなければ null
//   reached  今の値が目標に届いているか
//   format   今の値の表示

const ratio = (value) => `${value.toFixed(2)}x`;
const decibels = (value) => `${value >= 0 ? '+' : ''}${value.toFixed(1)} dB`;

// lossAgainstFfmpeg は、同じパケットを落としたときの、平均の PSNR の FFmpeg との差。
// 映像や割合ごとの差は、落とすパケットの選び方で 1 dB ほど動くので、すべてを平均する。
function lossAgainstFfmpeg(loss, label) {
  const mean = (name) => {
    const rows = loss.filter((row) => row.label === name);
    return rows.reduce((sum, row) => sum + row.mean, 0) / rows.length;
  };
  return mean(label) - mean('ffmpeg');
}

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
    name: 'lost packets: 1 dB better than FFmpeg',
    measure: ({ loss }, label) => lossAgainstFfmpeg(loss, label),
    reached: (value) => value >= 1,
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
