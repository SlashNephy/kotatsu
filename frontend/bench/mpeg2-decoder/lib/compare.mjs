// 画素の差の集計。

// Difference は、面ごとに画素の差を足し込み、最大の差、1 を超えた画素の数、PSNR を求める。
export class Difference {
  max = 0;
  over1 = 0;
  samples = 0;
  squared = 0;
  // worstPsnr は、frame の区切りごとに求めた PSNR の最も低いもの。
  worstPsnr = Number.POSITIVE_INFINITY;
  #frame = { samples: 0, squared: 0 };

  add(actual, expected) {
    let squared = 0;
    for (let i = 0; i < expected.length; i++) {
      const difference = Math.abs(actual[i] - expected[i]);
      if (difference !== 0) {
        squared += difference * difference;
        if (difference > 1) {
          this.over1++;
          this.max = Math.max(this.max, difference);
        }
      }
    }
    if (squared > 0) {
      this.max = Math.max(this.max, 1);
    }
    this.#frame.samples += expected.length;
    this.#frame.squared += squared;
  }

  // endFrame は、フレームの PSNR を返す。
  endFrame() {
    const value = psnr(this.#frame);
    this.worstPsnr = Math.min(this.worstPsnr, value);
    this.samples += this.#frame.samples;
    this.squared += this.#frame.squared;
    this.#frame = { samples: 0, squared: 0 };
    return value;
  }
}

export const psnr = ({ samples, squared }) =>
  squared === 0 ? Number.POSITIVE_INFINITY : 10 * Math.log10((255 * 255 * samples) / squared);

export const formatPsnr = (value) => (Number.isFinite(value) ? value.toFixed(1) : '∞');
