//! Forming one prediction block from a reference field or frame (H.262 7.6.4).

use super::simd::U8x16;

/// One plane of a reference frame, or one field of it.
#[derive(Clone, Copy)]
pub(crate) struct View<'a> {
    pub data: &'a [u8],
    /// Where line 0 starts.
    pub offset: usize,
    /// Distance between lines: the plane stride for a frame, twice it for a
    /// field.
    pub stride: usize,
    pub width: i32,
    pub height: i32,
}

/// Largest block predicted at once (16 x 16 luma), plus the extra column
/// and line half-sample interpolation reads.
const EDGE_STRIDE: usize = 17;

/// Predict a `W` x `h` block whose top-left sample is at (`x`, `y`) in `src`
/// with the vector (`vx`, `vy`) in half samples, into `dst` at `offset`.
/// With `AVERAGE` the result is averaged into what `dst` already holds,
/// rounding up (`//2` of 7.6.7.1 and 7.6.7.4); otherwise it is stored.
///
/// A block that reaches outside `src` reads the nearest edge sample instead.
/// Conforming streams never do that (7.6.3.8), but damaged ones do, and the
/// vector can be anything the motion vector syntax can express.
#[inline(never)]
pub(crate) fn predict<const W: usize, const AVERAGE: bool>(
    src: View<'_>,
    (x, y): (i32, i32),
    (vx, vy): (i32, i32),
    h: usize,
    dst: &mut [u8],
    offset: usize,
    dst_stride: usize,
) {
    // int_vec is vector DIV 2 and half_flag the remainder (7.6.4).
    let left = x + (vx >> 1);
    let top = y + (vy >> 1);
    let half_x = (vx & 1) as usize;
    let half_y = (vy & 1) as usize;
    let inside = left >= 0
        && top >= 0
        && left + (W + half_x) as i32 <= src.width
        && top + (h + half_y) as i32 <= src.height;
    if inside {
        let start = src.offset + top as usize * src.stride + left as usize;
        interpolate::<W, AVERAGE>(
            src.data, start, src.stride, half_x, half_y, h, dst, offset, dst_stride,
        );
    } else {
        predict_from_edge::<W, AVERAGE>(src, left, top, half_x, half_y, h, dst, offset, dst_stride);
    }
}

/// [`predict`] for a block that reaches outside the picture: the samples it
/// reads are first gathered with their coordinates clamped to the picture.
#[cold]
#[inline(never)]
#[allow(clippy::too_many_arguments)]
fn predict_from_edge<const W: usize, const AVERAGE: bool>(
    src: View<'_>,
    left: i32,
    top: i32,
    half_x: usize,
    half_y: usize,
    h: usize,
    dst: &mut [u8],
    offset: usize,
    dst_stride: usize,
) {
    let mut edge = [0u8; EDGE_STRIDE * EDGE_STRIDE];
    for j in 0..h + half_y {
        let line = (top + j as i32).clamp(0, src.height - 1) as usize;
        let row = &src.data[src.offset + line * src.stride..][..src.width as usize];
        for i in 0..W + half_x {
            let column = (left + i as i32).clamp(0, src.width - 1) as usize;
            edge[j * EDGE_STRIDE + i] = row[column];
        }
    }
    interpolate::<W, AVERAGE>(
        &edge,
        0,
        EDGE_STRIDE,
        half_x,
        half_y,
        h,
        dst,
        offset,
        dst_stride,
    );
}

/// `W` samples of a line, 8 or 16.
#[inline(always)]
fn load<const W: usize>(line: &[u8]) -> U8x16 {
    if W == 16 {
        U8x16::load(line.first_chunk().expect("a line of the block"))
    } else {
        U8x16::load_half(line.first_chunk().expect("a line of the block"))
    }
}

/// Store `samples`, or average them into what is there with rounding up.
#[inline(always)]
fn store<const W: usize, const AVERAGE: bool>(samples: U8x16, line: &mut [u8]) {
    let samples = if AVERAGE {
        load::<W>(line).average(samples)
    } else {
        samples
    };
    if W == 16 {
        samples.store(line.first_chunk_mut().expect("a line of the block"));
    } else {
        samples.store_half(line.first_chunk_mut().expect("a line of the block"));
    }
}

/// The four cases of 7.6.4, with the source known to cover the block and
/// the half-sample neighbours.
#[inline(always)]
#[allow(clippy::too_many_arguments)]
fn interpolate<const W: usize, const AVERAGE: bool>(
    src: &[u8],
    start: usize,
    stride: usize,
    half_x: usize,
    half_y: usize,
    h: usize,
    dst: &mut [u8],
    offset: usize,
    dst_stride: usize,
) {
    let src = &src[start..start + (h + half_y - 1) * stride + W + half_x];
    let dst = &mut dst[offset..offset + (h - 1) * dst_stride + W];
    let at = |y: usize| load::<W>(&src[y * stride..]);
    let beside = |y: usize| load::<W>(&src[y * stride + 1..]);
    match (half_x, half_y) {
        (0, 0) => {
            for y in 0..h {
                store::<W, AVERAGE>(at(y), &mut dst[y * dst_stride..]);
            }
        }
        (1, 0) => {
            for y in 0..h {
                store::<W, AVERAGE>(at(y).average(beside(y)), &mut dst[y * dst_stride..]);
            }
        }
        (0, _) => {
            let mut upper = at(0);
            for y in 0..h {
                let lower = at(y + 1);
                store::<W, AVERAGE>(upper.average(lower), &mut dst[y * dst_stride..]);
                upper = lower;
            }
        }
        _ => {
            let mut upper = (at(0), beside(0));
            for y in 0..h {
                let lower = (at(y + 1), beside(y + 1));
                store::<W, AVERAGE>(
                    U8x16::average4(upper.0, upper.1, lower.0, lower.1),
                    &mut dst[y * dst_stride..],
                );
                upper = lower;
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 7.6.4 per sample, with coordinates clamped to the picture.
    fn reference(src: &View<'_>, x: i32, y: i32, vx: i32, vy: i32, w: usize, h: usize) -> Vec<u8> {
        let int_x = vx.div_euclid(2);
        let int_y = vy.div_euclid(2);
        let half_x = vx - 2 * int_x != 0;
        let half_y = vy - 2 * int_y != 0;
        let at = |i: i32, j: i32| -> u32 {
            let i = i.clamp(0, src.width - 1) as usize;
            let j = j.clamp(0, src.height - 1) as usize;
            src.data[src.offset + j * src.stride + i] as u32
        };
        let mut out = Vec::new();
        for j in 0..h as i32 {
            for i in 0..w as i32 {
                let px = x + i + int_x;
                let py = y + j + int_y;
                let value = match (half_x, half_y) {
                    (false, false) => at(px, py),
                    (false, true) => (at(px, py) + at(px, py + 1)).div_ceil(2),
                    (true, false) => (at(px, py) + at(px + 1, py)).div_ceil(2),
                    (true, true) => {
                        (at(px, py) + at(px + 1, py) + at(px, py + 1) + at(px + 1, py + 1) + 2) / 4
                    }
                };
                out.push(value as u8);
            }
        }
        out
    }

    fn noise(len: usize, seed: u32) -> Vec<u8> {
        let mut state = seed;
        (0..len)
            .map(|_| {
                state = state.wrapping_mul(1_664_525).wrapping_add(1_013_904_223);
                (state >> 24) as u8
            })
            .collect()
    }

    fn check<const W: usize>(src: View<'_>, x: i32, y: i32, vx: i32, vy: i32, h: usize) {
        let mut dst = noise(W * h, 7);
        let before = dst.clone();
        predict::<W, false>(src, (x, y), (vx, vy), h, &mut dst, 0, W);
        let expected = reference(&src, x, y, vx, vy, W, h);
        assert_eq!(
            dst, expected,
            "put {W}x{h} at ({x}, {y}) vector ({vx}, {vy})"
        );
        let mut averaged = before.clone();
        predict::<W, true>(src, (x, y), (vx, vy), h, &mut averaged, 0, W);
        let expected: Vec<u8> = before
            .iter()
            .zip(&expected)
            .map(|(&a, &b)| (a as u32 + b as u32).div_ceil(2) as u8)
            .collect();
        assert_eq!(
            averaged, expected,
            "average {W}x{h} at ({x}, {y}) vector ({vx}, {vy})"
        );
    }

    #[test]
    fn every_half_sample_case_matches_the_formula() {
        let plane = noise(64 * 48, 1);
        let frame = View {
            data: &plane,
            offset: 0,
            stride: 64,
            width: 64,
            height: 48,
        };
        for parity in 0..2 {
            let field = View {
                data: &plane,
                offset: parity * 64,
                stride: 128,
                width: 64,
                height: 24,
            };
            for vy in -5..=5 {
                for vx in -5..=5 {
                    check::<16>(frame, 16, 16, vx, vy, 16);
                    check::<16>(field, 16, 8, vx, vy, 8);
                    check::<8>(frame, 8, 8, vx, vy, 8);
                    check::<8>(field, 8, 4, vx, vy, 4);
                }
            }
        }
    }

    #[test]
    fn vectors_outside_the_picture_read_the_nearest_edge() {
        let plane = noise(32 * 32, 3);
        let view = View {
            data: &plane,
            offset: 0,
            stride: 32,
            width: 32,
            height: 32,
        };
        for &(vx, vy) in &[
            (-1, -1),
            (31, 0),
            (0, 33),
            (-100_001, 77),
            (1 << 19, -(1 << 19)),
            (33, 33),
        ] {
            check::<16>(view, 16, 16, vx, vy, 16);
            check::<8>(view, 0, 0, vx, vy, 8);
        }
    }
}
