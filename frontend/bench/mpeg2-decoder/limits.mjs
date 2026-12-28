// 適合性の試験の合格の線。規格の合否の基準ではなく、Kotatsu の目標。
// 逆 DCT が正確なら、参照デコーダと違うのは、丸める前の値が 2 つの整数のちょうど中間に近い画素だけになり、この線に届く。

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

// lossByStream は、同じパケットを落としたときの、壊れたフレームの PSNR の FFmpeg との差を、映像ごとに平均したもの。
// 割合ごとの差は、落とすパケットの選び方で 1 dB ほど動くので、映像の中では平均する。
function lossByStream(loss, label) {
  const rows = loss.filter((row) => row.label === label);
  return [...new Set(rows.map((row) => row.stream))].map((stream) =>
    average(rows.filter((row) => row.stream === stream).map((row) => row.againstFfmpeg)),
  );
}

const average = (values) => values.reduce((sum, value) => sum + value, 0) / values.length;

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
    // 複数のスレッドのものも計測したときは、合格の少ない方。
    measure({ conformance }, label) {
      const rows = conformance.filter((result) => result.label === label);
      return rows.toSorted((a, b) => a.passed - b.passed)[0] ?? null;
    },
    reached: (row) => row.passed === row.total,
    format: (row) => `${row.passed}/${row.total}`,
  },
  {
    name: 'lost packets, damaged frames: 1 dB better than FFmpeg',
    measure: ({ loss }, label) => average(lossByStream(loss, label)),
    reached: (value) => value >= 1,
    format: decibels,
  },
  {
    name: 'lost packets, worst stream: no worse than FFmpeg',
    measure: ({ loss }, label) => Math.min(...lossByStream(loss, label)),
    reached: (value) => value >= 0,
    format: decibels,
  },
  {
    name: '1 thread: 1.7x as fast as FFmpeg',
    measure: ({ speed }, label) => Math.min(...speedOf(speed, label, 1).map((row) => row.relative)),
    reached: (value) => value >= 1.7,
    format: ratio,
  },
  {
    name: '4 threads: 3x as fast as 1 thread',
    measure: ({ speed }, label) => scaling(speed, label, 4),
    reached: (value) => value >= 3,
    format: ratio,
  },
  {
    name: 'wasm: 80 KiB or less with brotli',
    measure: ({ size }, label) =>
      Math.max(...size.filter((row) => row.label === label).map((row) => row.brotli)),
    reached: (bytes) => bytes <= 80 * 1024,
    format: (bytes) => `${(bytes / 1024).toFixed(0)} KiB`,
  },
];
