//! The few vector types the transform and the prediction are written with.
//!
//! Each has two implementations with the same arithmetic. On WebAssembly they
//! are its vectors, because the compiler does not form them from arrays there.
//! Elsewhere they are arrays, which the tests run. The conformance test runs
//! the WebAssembly build.

use std::ops::{Add, Mul, Sub};

/// 1.5 * 2^23. Adding it to a value under 2^22 in magnitude leaves no bits for
/// a fraction: the sum is rounded to the nearest integer, and that integer is
/// what its bits are over those of `ROUND` itself. On WebAssembly this is two
/// operations where a conversion that handles every float takes many more.
const ROUND: f32 = 12_582_912.0;

#[cfg(target_arch = "wasm32")]
pub(crate) use wasm::{F32x4, I16x8, U8x16};

#[cfg(not(target_arch = "wasm32"))]
pub(crate) use array::{F32x4, I16x8, U8x16};

#[cfg(target_arch = "wasm32")]
mod wasm {
    use std::arch::wasm32::*;

    use super::*;

    #[derive(Clone, Copy)]
    pub(crate) struct F32x4(v128);

    impl F32x4 {
        #[inline(always)]
        pub fn new(v: [f32; 4]) -> Self {
            Self(f32x4(v[0], v[1], v[2], v[3]))
        }

        #[inline(always)]
        pub fn splat(value: f32) -> Self {
            Self(f32x4_splat(value))
        }

        /// `value` in lane 0, zero in the others.
        #[inline(always)]
        pub fn first(value: f32) -> Self {
            Self(f32x4_replace_lane::<0>(f32x4_splat(0.0), value))
        }

        #[inline(always)]
        pub fn transpose([a, b, c, d]: [Self; 4]) -> [Self; 4] {
            let ab_low = i32x4_shuffle::<0, 4, 1, 5>(a.0, b.0);
            let ab_high = i32x4_shuffle::<2, 6, 3, 7>(a.0, b.0);
            let cd_low = i32x4_shuffle::<0, 4, 1, 5>(c.0, d.0);
            let cd_high = i32x4_shuffle::<2, 6, 3, 7>(c.0, d.0);
            [
                Self(i64x2_shuffle::<0, 2>(ab_low, cd_low)),
                Self(i64x2_shuffle::<1, 3>(ab_low, cd_low)),
                Self(i64x2_shuffle::<0, 2>(ab_high, cd_high)),
                Self(i64x2_shuffle::<1, 3>(ab_high, cd_high)),
            ]
        }
    }

    impl Add for F32x4 {
        type Output = Self;
        #[inline(always)]
        fn add(self, other: Self) -> Self {
            Self(f32x4_add(self.0, other.0))
        }
    }

    impl Sub for F32x4 {
        type Output = Self;
        #[inline(always)]
        fn sub(self, other: Self) -> Self {
            Self(f32x4_sub(self.0, other.0))
        }
    }

    impl Mul<f32> for F32x4 {
        type Output = Self;
        #[inline(always)]
        fn mul(self, k: f32) -> Self {
            Self(f32x4_mul(self.0, f32x4_splat(k)))
        }
    }

    #[derive(Clone, Copy)]
    pub(crate) struct I16x8(v128);

    impl I16x8 {
        #[inline(always)]
        pub fn load(v: &[i16; 8]) -> Self {
            Self(i16x8(v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7]))
        }

        #[inline(always)]
        pub fn store(self, v: &mut [i16; 8]) {
            *v = self.to_array();
        }

        #[inline(always)]
        pub fn splat(value: i16) -> Self {
            Self(i16x8_splat(value))
        }

        #[inline(always)]
        pub fn to_array(self) -> [i16; 8] {
            let low = i64x2_extract_lane::<0>(self.0);
            let high = i64x2_extract_lane::<1>(self.0);
            std::array::from_fn(|i| ((if i < 4 { low } else { high }) >> (i % 4 * 16)) as i16)
        }

        #[inline(always)]
        pub fn low_to_f32(self) -> F32x4 {
            F32x4(f32x4_convert_i32x4(i32x4_extend_low_i16x8(self.0)))
        }

        #[inline(always)]
        pub fn high_to_f32(self) -> F32x4 {
            F32x4(f32x4_convert_i32x4(i32x4_extend_high_i16x8(self.0)))
        }

        /// The nearest integers to `low` and `high`, plus `whole`. The results
        /// must fit.
        #[inline(always)]
        pub fn rounded(low: F32x4, high: F32x4, whole: i32) -> Self {
            let round = f32x4_splat(ROUND);
            // The lower half of `ROUND` is zero, so that of each sum is the
            // integer already.
            let nearest = i16x8_shuffle::<0, 2, 4, 6, 8, 10, 12, 14>(
                f32x4_add(low.0, round),
                f32x4_add(high.0, round),
            );
            Self(i16x8_add(nearest, i16x8_splat(whole as i16)))
        }

        #[inline(always)]
        pub fn from_samples(line: &[u8; 8]) -> Self {
            Self(u16x8_extend_low_u8x16(i64x2(i64::from_le_bytes(*line), 0)))
        }

        #[inline(always)]
        pub fn store_saturated(self, line: &mut [u8; 8]) {
            let samples = u8x16_narrow_i16x8(self.0, self.0);
            *line = i64x2_extract_lane::<0>(samples).to_le_bytes();
        }
    }

    impl Add for I16x8 {
        type Output = Self;
        #[inline(always)]
        fn add(self, other: Self) -> Self {
            Self(i16x8_add(self.0, other.0))
        }
    }

    #[derive(Clone, Copy)]
    pub(crate) struct U8x16(v128);

    impl U8x16 {
        #[inline(always)]
        pub fn load(v: &[u8; 16]) -> Self {
            let bits = u128::from_le_bytes(*v);
            Self(u64x2(bits as u64, (bits >> 64) as u64))
        }

        #[inline(always)]
        pub fn load_halves(low: &[u8; 8], high: &[u8; 8]) -> Self {
            Self(u64x2(u64::from_le_bytes(*low), u64::from_le_bytes(*high)))
        }

        #[inline(always)]
        pub fn store(self, line: &mut [u8; 16]) {
            let low = i64x2_extract_lane::<0>(self.0) as u64;
            let high = i64x2_extract_lane::<1>(self.0) as u64;
            *line = (u128::from(low) | u128::from(high) << 64).to_le_bytes();
        }

        #[inline(always)]
        pub fn store_halves(self, low: &mut [u8; 8], high: &mut [u8; 8]) {
            *low = u64x2_extract_lane::<0>(self.0).to_le_bytes();
            *high = u64x2_extract_lane::<1>(self.0).to_le_bytes();
        }

        /// `(a + b + 1) >> 1` in every lane.
        #[inline(always)]
        pub fn average(self, other: Self) -> Self {
            Self(u8x16_avgr(self.0, other.0))
        }

        /// `(a + b + c + d + 2) >> 2` in every lane.
        ///
        /// `avg(avg(a, b), avg(c, d))` is that or one more. It is one more
        /// where a rounding of the first step was up, which its lowest bits
        /// tell, and the second step rounded up too.
        #[inline(always)]
        pub fn average4(a: Self, b: Self, c: Self, d: Self) -> Self {
            let first = u8x16_avgr(a.0, b.0);
            let second = u8x16_avgr(c.0, d.0);
            let up = v128_or(v128_xor(a.0, b.0), v128_xor(c.0, d.0));
            let excess = v128_and(v128_and(up, v128_xor(first, second)), u8x16_splat(1));
            Self(u8x16_sub(u8x16_avgr(first, second), excess))
        }

        /// The sum of the absolute differences of all lanes.
        #[inline(always)]
        pub fn distance(self, other: Self) -> u32 {
            let difference = v128_or(
                u8x16_sub_sat(self.0, other.0),
                u8x16_sub_sat(other.0, self.0),
            );
            let sums = u32x4_extadd_pairwise_u16x8(u16x8_extadd_pairwise_u8x16(difference));
            let sums = i32x4_add(sums, i64x2_shuffle::<1, 0>(sums, sums));
            i32x4_extract_lane::<0>(sums) as u32 + i32x4_extract_lane::<1>(sums) as u32
        }
    }
}

#[cfg(not(target_arch = "wasm32"))]
mod array {
    use std::array::from_fn;

    use super::*;

    #[derive(Clone, Copy)]
    pub(crate) struct F32x4([f32; 4]);

    impl F32x4 {
        #[inline(always)]
        pub fn new(v: [f32; 4]) -> Self {
            Self(v)
        }

        #[inline(always)]
        pub fn splat(value: f32) -> Self {
            Self([value; 4])
        }

        /// `value` in lane 0, zero in the others.
        #[inline(always)]
        pub fn first(value: f32) -> Self {
            Self([value, 0.0, 0.0, 0.0])
        }

        #[inline(always)]
        pub fn transpose(lines: [Self; 4]) -> [Self; 4] {
            from_fn(|i| Self(from_fn(|j| lines[j].0[i])))
        }
    }

    impl Add for F32x4 {
        type Output = Self;
        #[inline(always)]
        fn add(self, other: Self) -> Self {
            Self(from_fn(|i| self.0[i] + other.0[i]))
        }
    }

    impl Sub for F32x4 {
        type Output = Self;
        #[inline(always)]
        fn sub(self, other: Self) -> Self {
            Self(from_fn(|i| self.0[i] - other.0[i]))
        }
    }

    impl Mul<f32> for F32x4 {
        type Output = Self;
        #[inline(always)]
        fn mul(self, k: f32) -> Self {
            Self(self.0.map(|value| value * k))
        }
    }

    #[derive(Clone, Copy)]
    pub(crate) struct I16x8([i16; 8]);

    impl I16x8 {
        #[inline(always)]
        pub fn load(v: &[i16; 8]) -> Self {
            Self(*v)
        }

        #[inline(always)]
        pub fn store(self, v: &mut [i16; 8]) {
            *v = self.0;
        }

        #[inline(always)]
        pub fn splat(value: i16) -> Self {
            Self([value; 8])
        }

        #[inline(always)]
        pub fn to_array(self) -> [i16; 8] {
            self.0
        }

        #[inline(always)]
        pub fn low_to_f32(self) -> F32x4 {
            F32x4(from_fn(|i| f32::from(self.0[i])))
        }

        #[inline(always)]
        pub fn high_to_f32(self) -> F32x4 {
            F32x4(from_fn(|i| f32::from(self.0[i + 4])))
        }

        /// The nearest integers to `low` and `high`, plus `whole`. The results
        /// must fit.
        #[inline(always)]
        pub fn rounded(low: F32x4, high: F32x4, whole: i32) -> Self {
            Self(from_fn(|i| {
                let value = if i < 4 { low.0[i] } else { high.0[i - 4] };
                let nearest = (value + ROUND).to_bits() as i32 - ROUND.to_bits() as i32;
                i16::try_from(nearest + whole).expect("a residual")
            }))
        }

        #[inline(always)]
        pub fn from_samples(line: &[u8; 8]) -> Self {
            Self(line.map(i16::from))
        }

        #[inline(always)]
        pub fn store_saturated(self, line: &mut [u8; 8]) {
            *line = self.0.map(|value| value.clamp(0, 255) as u8);
        }
    }

    impl Add for I16x8 {
        type Output = Self;
        #[inline(always)]
        fn add(self, other: Self) -> Self {
            Self(from_fn(|i| self.0[i] + other.0[i]))
        }
    }

    #[derive(Clone, Copy)]
    pub(crate) struct U8x16([u8; 16]);

    impl U8x16 {
        #[inline(always)]
        pub fn load(v: &[u8; 16]) -> Self {
            Self(*v)
        }

        #[inline(always)]
        pub fn load_halves(low: &[u8; 8], high: &[u8; 8]) -> Self {
            Self(from_fn(|i| if i < 8 { low[i] } else { high[i - 8] }))
        }

        #[inline(always)]
        pub fn store(self, line: &mut [u8; 16]) {
            *line = self.0;
        }

        #[inline(always)]
        pub fn store_halves(self, low: &mut [u8; 8], high: &mut [u8; 8]) {
            *low = from_fn(|i| self.0[i]);
            *high = from_fn(|i| self.0[i + 8]);
        }

        /// `(a + b + 1) >> 1` in every lane.
        #[inline(always)]
        pub fn average(self, other: Self) -> Self {
            Self(from_fn(|i| {
                self.0[i].midpoint(other.0[i]) + ((self.0[i] ^ other.0[i]) & 1)
            }))
        }

        /// `(a + b + c + d + 2) >> 2` in every lane.
        #[inline(always)]
        pub fn average4(a: Self, b: Self, c: Self, d: Self) -> Self {
            Self(from_fn(|i| {
                let sum = [a, b, c, d].map(|v| u16::from(v.0[i])).iter().sum::<u16>();
                ((sum + 2) >> 2) as u8
            }))
        }

        /// The sum of the absolute differences of all lanes.
        #[inline(always)]
        pub fn distance(self, other: Self) -> u32 {
            let pairs = self.0.iter().zip(other.0);
            pairs.map(|(a, b)| u32::from(a.abs_diff(b))).sum()
        }
    }
}

#[cfg(test)]
mod tests {
    /// The identity the WebAssembly `average4` rests on, for every sum of
    /// four samples that differ in their lowest two bits.
    #[test]
    fn two_steps_of_averaging_make_one_of_four() {
        let average = |a: u8, b: u8| ((u16::from(a) + u16::from(b) + 1) >> 1) as u8;
        for a in (0..=255).step_by(5) {
            for b in (0..=255).step_by(3) {
                for c in 0..8 {
                    for d in 248..=255 {
                        let (first, second) = (average(a, b), average(c, d));
                        let excess = ((a ^ b) | (c ^ d)) & (first ^ second) & 1;
                        let sum = [a, b, c, d].map(u16::from).iter().sum::<u16>();
                        let want = ((sum + 2) >> 2) as u8;
                        assert_eq!(average(first, second) - excess, want, "{a} {b} {c} {d}");
                    }
                }
            }
        }
    }
}
