//! 8x8 inverse DCT (H.262 Annex A) in single precision.
//!
//! Separable: a horizontal pass, a transposition, a vertical pass, each on
//! four lines or columns at once. A 1-D transform splits the inverse DCT
//! matrix into its even and odd half, and leaves out the inputs from 4 on
//! where the block has none: most blocks have coefficients only among the
//! four lowest frequencies.
//!
//! F[7][7] does not go through the passes when mismatch control (7.4.4) made
//! it 1 from 0, as it does in half of the blocks. Its basis function is added
//! from a table before the final rounding.
//!
//! Accuracy: P pictures are predicted from P pictures, so whatever this
//! rounds differently from the encoder adds up until the next I picture.
//! Meeting IEEE Std 1180-1990 does not keep that from showing. Here only the
//! end result is rounded to an integer, and that is the nearest one to the
//! exact transform unless that lies next to halfway between two (see the
//! tests at the end of the file).
//!
//! WebAssembly and Rust both define these operations to the bit, and neither
//! fuses a multiplication with an addition, so every build gives the same
//! samples.

use std::sync::LazyLock;

use super::simd::{F32x4, I16x8};

/// `cos(k * pi / 16) / 2` at `[k]`; `[0]` is unused.
#[rustfmt::skip]
const K: [f32; 8] = [
    0.0, 0.49039263, 0.46193975, 0.4157348, 0.35355338, 0.27778512, 0.19134171, 0.09754516,
];

/// `cos(7 (2x + 1) pi / 16) * cos(7 (2y + 1) pi / 16) / 4` at `[y][x]`: the
/// output of a unit F[7][7].
#[rustfmt::skip]
static LAST_BASIS: [[[f32; 8]; 8]; 2] = [[[0.0; 8]; 8], [
    [0.009515058, -0.027096594, 0.040552918, -0.04783543, 0.04783543, -0.040552918, 0.027096594, -0.009515058],
    [-0.027096594, 0.07716457, -0.11548494, 0.13622378, -0.13622378, 0.11548494, -0.07716457, 0.027096594],
    [0.040552918, -0.11548494, 0.17283542, -0.20387329, 0.20387329, -0.17283542, 0.11548494, -0.040552918],
    [-0.04783543, 0.13622378, -0.20387329, 0.24048494, -0.24048494, 0.20387329, -0.13622378, 0.04783543],
    [0.04783543, -0.13622378, 0.20387329, -0.24048494, 0.24048494, -0.20387329, 0.13622378, -0.04783543],
    [-0.040552918, 0.11548494, -0.17283542, 0.20387329, -0.20387329, 0.17283542, -0.11548494, 0.040552918],
    [0.027096594, -0.07716457, 0.11548494, -0.13622378, 0.13622378, -0.11548494, 0.07716457, -0.027096594],
    [-0.009515058, 0.027096594, -0.040552918, 0.04783543, -0.04783543, 0.040552918, -0.027096594, 0.009515058],
]];

/// The dequantised coefficients of one block, column by column: F[v][u] is at
/// `u * 8 + v`, which is what the horizontal pass takes four lines at once
/// from.
///
/// Every value must lie in [-2048, 2047], which saturation (7.4.3)
/// guarantees and mismatch control keeps. The 1-D gain is at most 2.65, so
/// with that bound the residual stays under 2^14 in magnitude.
#[repr(align(16))]
pub(crate) struct Block {
    pub values: [i16; 64],
    /// The positions of the coefficients, all ORed together.
    pub positions: u32,
    /// The coefficients XORed together. Only the lowest bit matters.
    pub parity: i32,
}

/// A position with this bit has a vertical frequency of at least 4.
const HIGH_V: u32 = 4;
/// A position with this bit has a horizontal frequency of at least 4.
const HIGH_U: u32 = 32;

impl Block {
    pub const EMPTY: Self = Self {
        values: [0; 64],
        positions: 0,
        parity: 0,
    };

    /// Store the coefficient at `position`, which must not have one yet.
    #[inline(always)]
    pub fn put(&mut self, position: u8, value: i32) {
        self.values[usize::from(position & 63)] = value as i16;
        self.positions |= u32::from(position);
        self.parity ^= value;
    }

    /// Mismatch control (7.4.4): where the coefficients add up to an even
    /// number, the lowest bit of F[7][7] is toggled. Returns whether F[7][7]
    /// is 1 because of that and is not in `values`.
    #[inline(always)]
    fn control_mismatch(&mut self) -> bool {
        let even = self.parity & 1 == 0;
        if self.values[63] == 0 {
            return even;
        }
        self.values[63] ^= i16::from(even);
        false
    }
}

/// A 1-D transform of four lines at once. `FEW` says that inputs 4 to 7 are
/// zero.
#[inline(always)]
fn transform<const FEW: bool>(x: [F32x4; 8]) -> [F32x4; 8] {
    let [x0, x1, x2, x3, x4, x5, x6, x7] = x;
    let mut a = x0 * K[4];
    let mut b = a;
    let mut c = x2 * K[2];
    let mut d = x2 * K[6];
    let mut odd = [
        x1 * K[1] + x3 * K[3],
        x1 * K[3] - x3 * K[7],
        x1 * K[5] - x3 * K[1],
        x1 * K[7] - x3 * K[5],
    ];
    if !FEW {
        let e = x4 * K[4];
        a = a + e;
        b = b - e;
        c = c + x6 * K[6];
        d = d - x6 * K[2];
        odd[0] = odd[0] + (x5 * K[5] + x7 * K[7]);
        odd[1] = odd[1] - (x5 * K[1] + x7 * K[5]);
        odd[2] = odd[2] + (x5 * K[7] + x7 * K[3]);
        odd[3] = odd[3] + (x5 * K[3] - x7 * K[1]);
    }
    let even = [a + c, b + d, b - d, a - c];
    [
        even[0] + odd[0],
        even[1] + odd[1],
        even[2] + odd[2],
        even[3] + odd[3],
        even[3] - odd[3],
        even[2] - odd[2],
        even[1] - odd[1],
        even[0] - odd[0],
    ]
}

/// Rounded lines of residual.
type Residual = [I16x8; 8];

/// Transform the coefficients and take them out of the block. `FEW_U` and
/// `FEW_V` say that no horizontal or vertical frequency from 4 on is in use.
#[inline(always)]
fn inverse<const FEW_U: bool, const FEW_V: bool>(block: &mut Block, last: bool) -> Residual {
    // The part of the DC that is a multiple of 8 adds the same integer to
    // every sample. Kept out of the passes, it takes no precision from them.
    let whole = i32::from(block.values[0] >> 3);
    let zero = F32x4::splat(0.0);
    // Lines 0 to 3 and 4 to 7 side by side.
    let mut low = [zero; 8];
    let mut high = [zero; 8];
    let used = if FEW_U { 4 } else { 8 };
    for u in 0..used {
        let column = block.values[u * 8..]
            .first_chunk_mut()
            .expect("a column of the block");
        let values = I16x8::load(column);
        // Emptied one at a time: for the whole block the compiler would call
        // out of WebAssembly.
        I16x8::splat(0).store(column);
        low[u] = values.low_to_f32();
        if !FEW_V {
            high[u] = values.high_to_f32();
        }
    }
    low[0] = low[0] - F32x4::first(whole as f32 * 8.0);

    let turn = |lines: [F32x4; 8]| -> ([F32x4; 4], [F32x4; 4]) {
        let [a, b, c, d, e, f, g, h] = lines;
        (
            F32x4::transpose([a, b, c, d]),
            F32x4::transpose([e, f, g, h]),
        )
    };
    let mut left = [zero; 8];
    let mut right = [zero; 8];
    let (l, r) = turn(transform::<FEW_U>(low));
    left[..4].copy_from_slice(&l);
    right[..4].copy_from_slice(&r);
    if !FEW_V {
        let (l, r) = turn(transform::<FEW_U>(high));
        left[4..].copy_from_slice(&l);
        right[4..].copy_from_slice(&r);
    }
    let left = transform::<FEW_V>(left);
    let right = transform::<FEW_V>(right);
    let mut residual = [I16x8::splat(0); 8];
    for (y, line) in residual.iter_mut().enumerate() {
        // One block in two has it, with nothing to foresee it by: adding
        // zeros costs less than a branch.
        let [a, b, c, d, e, f, g, h] = LAST_BASIS[usize::from(last)][y];
        *line = I16x8::rounded(
            left[y] + F32x4::new([a, b, c, d]),
            right[y] + F32x4::new([e, f, g, h]),
            whole,
        );
    }
    residual
}

/// What a DC of 0 to 7 alone gives, without and with F[7][7] set to 1.
static FLAT: LazyLock<[[[[i16; 8]; 8]; 8]; 2]> = LazyLock::new(|| {
    [false, true].map(|last| {
        std::array::from_fn(|dc| {
            let mut block = Block::EMPTY;
            block.values[0] = dc as i16;
            inverse::<true, true>(&mut block, last).map(I16x8::to_array)
        })
    })
});

/// Transform `block`, hand every line of the result to `emit`, and empty the
/// block.
#[inline(always)]
fn each_line(block: &mut Block, mut emit: impl FnMut(usize, I16x8)) {
    let last = block.control_mismatch();
    let positions = block.positions;
    if positions == 0 {
        let dc = block.values[0];
        let whole = I16x8::splat(dc >> 3);
        let flat = &FLAT[usize::from(last)][usize::from(dc as u16 & 7)];
        for y in 0..8 {
            emit(y, I16x8::load(&flat[y]) + whole);
        }
        block.values[0] = 0;
    } else {
        let residual = match (positions & HIGH_U != 0, positions & HIGH_V != 0) {
            (false, false) => inverse::<true, true>(block, last),
            (false, true) => inverse::<true, false>(block, last),
            (true, false) => inverse::<false, true>(block, last),
            (true, true) => inverse::<false, false>(block, last),
        };
        for y in 0..8 {
            emit(y, residual[y]);
        }
        block.positions = 0;
    }
    block.parity = 0;
}

/// Intra blocks: store the transform, saturated to [0, 255] (7.6.8 with a
/// zero prediction), as eight lines starting at `offset`. Empties the block.
#[inline(never)]
pub(crate) fn idct_put(block: &mut Block, plane: &mut [u8], offset: usize, stride: usize) {
    let lines = &mut plane[offset..offset + 7 * stride + 8];
    each_line(block, |y, residual| {
        residual.store_saturated(
            lines[y * stride..]
                .first_chunk_mut()
                .expect("a line of the block"),
        );
    });
}

/// Non-intra blocks: add the transform to the prediction already in `plane`
/// and saturate (7.6.8). Empties the block.
#[inline(never)]
pub(crate) fn idct_add(block: &mut Block, plane: &mut [u8], offset: usize, stride: usize) {
    let lines = &mut plane[offset..offset + 7 * stride + 8];
    each_line(block, |y, residual| {
        let line = lines[y * stride..]
            .first_chunk_mut()
            .expect("a line of the block");
        (I16x8::from_samples(line) + residual).store_saturated(line);
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::f64::consts::PI;

    /// The transform saturated to [-256, 255] as 7.5 defines it, of a block
    /// in raster order whose mismatch control has been done.
    fn idct_values(coefficients: &[i32; 64]) -> [i32; 64] {
        let mut block = Block::EMPTY;
        for (p, &value) in coefficients.iter().enumerate() {
            if value != 0 {
                block.put((p % 8 * 8 + p / 8) as u8, value);
            }
        }
        // Mismatch control turns the F[7][7] this leaves out back into 1.
        if coefficients[63] == 1 && block.parity & 1 == 1 {
            let rest = Block::EMPTY;
            block = rest;
            for (p, &value) in coefficients[..63].iter().enumerate() {
                if value != 0 {
                    block.put((p % 8 * 8 + p / 8) as u8, value);
                }
            }
        } else {
            block.parity = 1;
        }
        let mut out = [0; 64];
        each_line(&mut block, |y, line| {
            for (x, value) in line.to_array().into_iter().enumerate() {
                out[y * 8 + x] = i32::from(value).clamp(-256, 255);
            }
        });
        assert!(block.values == [0; 64] && block.positions == 0 && block.parity == 0);
        out
    }

    #[test]
    fn constants_are_the_rounded_cosines() {
        for k in 1..8 {
            assert_eq!(K[k], ((k as f64 * PI / 16.0).cos() / 2.0) as f32, "{k}");
        }
        for y in 0..8 {
            for x in 0..8 {
                let exact = (7.0 * (2 * x + 1) as f64 * PI / 16.0).cos()
                    * (7.0 * (2 * y + 1) as f64 * PI / 16.0).cos()
                    / 4.0;
                assert_eq!(LAST_BASIS[1][y][x], exact as f32, "({x}, {y})");
            }
        }
    }

    /// 7.4.4 with F[7][7] absent, even and odd.
    #[test]
    fn mismatch_control_toggles_the_last_coefficient() {
        for (dc, last, in_table, stored) in [
            (4, 0, true, 0),
            (5, 0, false, 0),
            (4, 2, false, 3),
            (5, 3, false, 2),
            (4, 3, false, 3),
        ] {
            let mut block = Block::EMPTY;
            block.put(0, dc);
            if last != 0 {
                block.put(63, last);
            }
            assert_eq!(block.control_mismatch(), in_table, "{dc} and {last}");
            assert_eq!(block.values[63], stored, "{dc} and {last}");
        }
    }

    /// The IDCT of Annex A in double precision.
    fn reference_idct(input: &[i32; 64]) -> [f64; 64] {
        let c = |k: usize| if k == 0 { 1.0 / 2f64.sqrt() } else { 1.0 };
        let mut out = [0.0; 64];
        for y in 0..8 {
            for x in 0..8 {
                let mut sum = 0.0;
                for v in 0..8 {
                    for u in 0..8 {
                        sum += c(u)
                            * c(v)
                            * input[v * 8 + u] as f64
                            * (((2 * x + 1) * u) as f64 * PI / 16.0).cos()
                            * (((2 * y + 1) * v) as f64 * PI / 16.0).cos();
                    }
                }
                out[y * 8 + x] = sum / 4.0;
            }
        }
        out
    }

    fn forward_dct(input: &[i32; 64]) -> [f64; 64] {
        let c = |k: usize| if k == 0 { 1.0 / 2f64.sqrt() } else { 1.0 };
        let mut out = [0.0; 64];
        for v in 0..8 {
            for u in 0..8 {
                let mut sum = 0.0;
                for y in 0..8 {
                    for x in 0..8 {
                        sum += input[y * 8 + x] as f64
                            * (((2 * x + 1) * u) as f64 * PI / 16.0).cos()
                            * (((2 * y + 1) * v) as f64 * PI / 16.0).cos();
                    }
                }
                out[v * 8 + u] = c(u) * c(v) * sum / 4.0;
            }
        }
        out
    }

    /// The random number generator IEEE 1180-1990 specifies: a 32-bit linear
    /// congruential generator scaled onto [-low, high].
    struct Ieee1180Random {
        state: i32,
    }

    impl Ieee1180Random {
        fn new() -> Self {
            Self { state: 1 }
        }

        fn next(&mut self, low: i32, high: i32) -> i32 {
            self.state = self.state.wrapping_mul(1_103_515_245).wrapping_add(12345);
            let i = self.state & 0x7fff_fffe;
            let x = i as f64 / 0x7fff_ffff as f64 * (low + high + 1) as f64;
            x as i32 - low
        }
    }

    struct Statistics {
        peak: i32,
        pixel_mse: f64,
        overall_mse: f64,
        pixel_mean: f64,
        overall_mean: f64,
    }

    /// One run of the IEEE 1180 procedure: 10000 random blocks of samples in
    /// [-low, high] times `sign`, forward transformed and rounded to
    /// integers in [-2048, 2047], then inverse transformed by the reference
    /// and by the implementation, both rounded and saturated to [-256, 255].
    fn run(low: i32, high: i32, sign: i32) -> Statistics {
        const BLOCKS: usize = 10000;
        let mut random = Ieee1180Random::new();
        let mut peak = 0;
        let mut error_sum = [0i64; 64];
        let mut square_sum = [0i64; 64];
        for _ in 0..BLOCKS {
            let mut samples = [0i32; 64];
            for sample in samples.iter_mut() {
                *sample = random.next(low, high) * sign;
            }
            let coefficients =
                forward_dct(&samples).map(|value| (value.round() as i32).clamp(-2048, 2047));
            let reference =
                reference_idct(&coefficients).map(|value| (value.round() as i32).clamp(-256, 255));
            let tested = idct_values(&coefficients);
            for p in 0..64 {
                let error = tested[p] - reference[p];
                peak = peak.max(error.abs());
                error_sum[p] += error as i64;
                square_sum[p] += (error * error) as i64;
            }
        }
        let n = BLOCKS as f64;
        Statistics {
            peak,
            pixel_mse: square_sum.iter().map(|&s| s as f64 / n).fold(0.0, f64::max),
            overall_mse: square_sum.iter().sum::<i64>() as f64 / (64.0 * n),
            pixel_mean: error_sum
                .iter()
                .map(|&s| (s as f64 / n).abs())
                .fold(0.0, f64::max),
            overall_mean: (error_sum.iter().sum::<i64>() as f64 / (64.0 * n)).abs(),
        }
    }

    /// IEEE Std 1180-1990: for each input range [-256, 255], [-5, 5] and
    /// [-300, 300], with the samples taken as generated and negated, the
    /// peak error must not exceed 1, the mean square error 0.06 at any
    /// position and 0.02 over all positions, and the mean error 0.015 at any
    /// position and 0.0015 over all positions in magnitude.
    #[test]
    fn meets_ieee_1180() {
        for (low, high) in [(256, 255), (5, 5), (300, 300)] {
            for sign in [1, -1] {
                let s = run(low, high, sign);
                eprintln!(
                    "IEEE 1180 [-{low}, {high}] sign {sign:+}: peak {} pmse {:.4} omse {:.4} pme {:.4} ome {:.5}",
                    s.peak, s.pixel_mse, s.overall_mse, s.pixel_mean, s.overall_mean
                );
                assert!(s.peak <= 1, "peak error {}", s.peak);
                assert!(s.pixel_mse <= 0.06, "per-position mse {}", s.pixel_mse);
                assert!(s.overall_mse <= 0.02, "overall mse {}", s.overall_mse);
                assert!(s.pixel_mean <= 0.015, "per-position mean {}", s.pixel_mean);
                assert!(s.overall_mean <= 0.0015, "overall mean {}", s.overall_mean);
            }
        }
    }

    /// IEEE 1180 also requires zero output for zero input.
    #[test]
    fn zero_in_zero_out() {
        assert_eq!(idct_values(&[0; 64]), [0; 64]);
    }

    /// Every path (DC only, low half, F[7][7] alone or added to others) gives
    /// the reference rounded to the nearest integer, wherever that is not
    /// within 2^-10 of a tie, with every coefficient up to the full range
    /// [-2047, 2047] for the sparse shapes and up to [-300, 300] where all 64
    /// are set.
    #[test]
    fn sparse_blocks_match_the_reference() {
        let mut random = Ieee1180Random::new();
        let shapes: [(u64, i32); 9] = [
            (1, 2047),
            (1 << 63, 2047),
            (1 | 1 << 63, 2047),
            (0x0f0f_0f0f, 2047),
            (0x0f0f_0f0f | 1 << 63, 2047),
            (0xff, 2047),
            (0xffff_ffff, 1000),
            (0x0f0f_0f0f_0f0f_0f0f, 1000),
            (u64::MAX, 300),
        ];
        for &(shape, range) in &shapes {
            for round in 0..2000 {
                let mut coefficients = [0i32; 64];
                for p in 0..64 {
                    if shape & (1 << p) != 0 {
                        coefficients[p] = random.next(range, range);
                    }
                }
                if round % 2 == 1 && shape >> 63 != 0 {
                    // What mismatch control leaves in half of the blocks.
                    coefficients[63] = 1;
                }
                let reference = reference_idct(&coefficients);
                let tested = idct_values(&coefficients);
                for p in 0..64 {
                    let exact = reference[p];
                    if (exact - exact.floor() - 0.5).abs() < 1.0 / 1024.0 {
                        continue;
                    }
                    let expected = (exact.round() as i32).clamp(-256, 255);
                    assert_eq!(
                        tested[p], expected,
                        "shape {shape:x} position {p}: the reference is {exact}"
                    );
                }
            }
        }
    }
}
