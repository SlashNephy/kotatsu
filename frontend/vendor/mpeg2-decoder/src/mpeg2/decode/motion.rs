//! Forming one prediction block from a reference field or frame (H.262 7.6.4).
//!
//! Luma is predicted from one plane, 16 samples to a line, and chroma from two
//! at once, eight samples of each. `PLANES` tells them apart. Either way a
//! line fills one vector, and both chroma blocks take a single pass.

use super::simd::U8x16;

/// Planes of a reference frame, or one field of them. All have the same size.
#[derive(Clone, Copy)]
pub(crate) struct View<'a, const PLANES: usize> {
    pub data: [&'a [u8]; PLANES],
    /// Where line 0 starts.
    pub offset: usize,
    /// Distance between lines: the plane stride for a frame, twice it for a
    /// field.
    pub stride: usize,
    pub width: i32,
    pub height: i32,
}

impl<'a, const PLANES: usize> View<'a, PLANES> {
    /// Planes of `width` x `height` as a frame, or their field of `parity`.
    #[inline(always)]
    pub fn new(
        data: [&'a [u8]; PLANES],
        width: usize,
        height: usize,
        parity: Option<usize>,
    ) -> Self {
        let fields = if parity.is_some() { 2 } else { 1 };
        Self {
            data,
            offset: parity.unwrap_or(0) * width,
            stride: width * fields,
            width: width as i32,
            height: (height / fields) as i32,
        }
    }
}

/// Where a prediction is written: in each plane from `offset`, with lines
/// `stride` apart.
pub(crate) struct Target<'a, const PLANES: usize> {
    pub data: [&'a mut [u8]; PLANES],
    pub offset: usize,
    pub stride: usize,
}

/// Largest block predicted at once (16 x 16 luma), plus the extra column
/// and line half-sample interpolation reads.
const EDGE_STRIDE: usize = 17;

/// What a block reads: from `start` on in each plane, one more sample to a
/// line with `half_x` and one more line with `half_y`.
#[derive(Clone, Copy)]
struct Source<'a, const PLANES: usize> {
    data: [&'a [u8]; PLANES],
    start: usize,
    stride: usize,
    half_x: usize,
    half_y: usize,
}

/// Predict `h` lines whose top-left sample is at (`x`, `y`) in `src` with the
/// vector (`vx`, `vy`) in half samples. With `AVERAGE` the result is averaged
/// into what `target` already holds, rounding up (`//2` of 7.6.7.1 and
/// 7.6.7.4); otherwise it is stored.
///
/// A block that reaches outside `src` reads the nearest edge sample instead.
/// Conforming streams never do that (7.6.3.8), but damaged ones do, and the
/// vector can be anything the motion vector syntax can express.
#[inline(never)]
pub(crate) fn predict<const PLANES: usize, const AVERAGE: bool>(
    src: View<'_, PLANES>,
    (x, y): (i32, i32),
    (vx, vy): (i32, i32),
    h: usize,
    target: Target<'_, PLANES>,
) {
    // int_vec is vector DIV 2 and half_flag the remainder (7.6.4).
    let left = x + (vx >> 1);
    let top = y + (vy >> 1);
    let half_x = (vx & 1) as usize;
    let half_y = (vy & 1) as usize;
    let inside = left >= 0
        && top >= 0
        && left + (16 / PLANES + half_x) as i32 <= src.width
        && top + (h + half_y) as i32 <= src.height;
    if inside {
        let source = Source {
            data: src.data,
            start: src.offset + top as usize * src.stride + left as usize,
            stride: src.stride,
            half_x,
            half_y,
        };
        interpolate::<PLANES, AVERAGE>(source, h, target);
    } else {
        predict_from_edge::<PLANES, AVERAGE>(src, (left, top), (half_x, half_y), h, target);
    }
}

/// [`predict`] for a block that reaches outside the picture: the samples it
/// reads are first gathered with their coordinates clamped to the picture.
#[cold]
#[inline(never)]
fn predict_from_edge<const PLANES: usize, const AVERAGE: bool>(
    src: View<'_, PLANES>,
    (left, top): (i32, i32),
    (half_x, half_y): (usize, usize),
    h: usize,
    target: Target<'_, PLANES>,
) {
    let mut edge = [[0u8; EDGE_STRIDE * EDGE_STRIDE]; PLANES];
    for (edge, data) in edge.iter_mut().zip(src.data) {
        for j in 0..h + half_y {
            let line = (top + j as i32).clamp(0, src.height - 1) as usize;
            let row = &data[src.offset + line * src.stride..][..src.width as usize];
            for i in 0..16 / PLANES + half_x {
                let column = (left + i as i32).clamp(0, src.width - 1) as usize;
                edge[j * EDGE_STRIDE + i] = row[column];
            }
        }
    }
    let source = Source {
        data: edge.each_ref().map(|edge| &edge[..]),
        start: 0,
        stride: EDGE_STRIDE,
        half_x,
        half_y,
    };
    interpolate::<PLANES, AVERAGE>(source, h, target);
}

const LINE: &str = "a line of the block";

/// The samples from `at` on in a line of each plane.
#[inline(always)]
fn load<const PLANES: usize>(line: [&[u8]; PLANES], at: usize) -> U8x16 {
    if PLANES == 1 {
        U8x16::load(line[0][at..].first_chunk().expect(LINE))
    } else {
        U8x16::load_halves(
            line[0][at..].first_chunk().expect(LINE),
            line[1][at..].first_chunk().expect(LINE),
        )
    }
}

/// Store `samples` into a line of each plane, or average them into what is
/// there with rounding up.
#[inline(always)]
fn store<const PLANES: usize, const AVERAGE: bool>(samples: U8x16, line: [&mut [u8]; PLANES]) {
    let samples = if AVERAGE {
        load::<PLANES>(line.each_ref().map(|line| &**line), 0).average(samples)
    } else {
        samples
    };
    let mut line = line.into_iter();
    let mut next = || line.next().expect(LINE);
    if PLANES == 1 {
        samples.store(next().first_chunk_mut().expect(LINE));
    } else {
        samples.store_halves(
            next().first_chunk_mut().expect(LINE),
            next().first_chunk_mut().expect(LINE),
        );
    }
}

/// The four cases of 7.6.4, with the source known to cover the block and
/// the half-sample neighbours.
#[inline(always)]
fn interpolate<const PLANES: usize, const AVERAGE: bool>(
    source: Source<'_, PLANES>,
    h: usize,
    target: Target<'_, PLANES>,
) {
    let Source {
        data,
        start,
        stride,
        half_x,
        half_y,
    } = source;
    let width = 16 / PLANES;
    let wide = width + half_x;
    assert!(stride >= wide && target.stride >= width);
    // Cut into lines of a whole stride, whose length is checked once and not
    // line by line. Only the last line may end with the plane. Iterators and
    // last lines are arrays of their own, because arrays of pairs stay in
    // memory where these end up in registers.
    let above = (h + half_y - 1) * stride;
    let from = data.map(|plane| plane[start..start + above + wide].split_at(above));
    let last = from.map(|(_, last)| last);
    let mut from = from.map(|(lines, _)| lines.chunks_exact(stride));
    let above = (h - 1) * target.stride;
    let into = target
        .data
        .map(|plane| plane[target.offset..target.offset + above + width].split_at_mut(above));
    let mut end = [const { None }; PLANES];
    let mut plane = 0;
    let mut into = into.map(|(lines, last)| {
        end[plane] = Some(last);
        plane += 1;
        lines.chunks_exact_mut(target.stride)
    });
    let end = end.map(|line| line.expect(LINE));
    let mut read = || from.each_mut().map(|lines| lines.next().expect(LINE));
    let mut put = |samples| {
        let line = into.each_mut().map(|lines| lines.next().expect(LINE));
        store::<PLANES, AVERAGE>(samples, line);
    };
    let samples = match (half_x, half_y) {
        (0, 0) => {
            for _ in 1..h {
                put(load(read(), 0));
            }
            load(last, 0)
        }
        (1, 0) => {
            let across = |line| load(line, 0).average(load(line, 1));
            for _ in 1..h {
                put(across(read()));
            }
            across(last)
        }
        (0, _) => {
            let mut upper = load(read(), 0);
            for _ in 1..h {
                let lower = load(read(), 0);
                put(upper.average(lower));
                upper = lower;
            }
            upper.average(load(last, 0))
        }
        _ => {
            let both = |line| (load(line, 0), load(line, 1));
            let mut upper = both(read());
            for _ in 1..h {
                let lower = both(read());
                put(U8x16::average4(upper.0, upper.1, lower.0, lower.1));
                upper = lower;
            }
            let lower = both(last);
            U8x16::average4(upper.0, upper.1, lower.0, lower.1)
        }
    };
    store::<PLANES, AVERAGE>(samples, end);
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 7.6.4 per sample, with coordinates clamped to the picture.
    fn reference<const PLANES: usize>(
        src: &View<'_, PLANES>,
        plane: usize,
        (x, y): (i32, i32),
        (vx, vy): (i32, i32),
        h: usize,
    ) -> Vec<u8> {
        let int_x = vx.div_euclid(2);
        let int_y = vy.div_euclid(2);
        let half_x = vx - 2 * int_x != 0;
        let half_y = vy - 2 * int_y != 0;
        let at = |i: i32, j: i32| -> u32 {
            let i = i.clamp(0, src.width - 1) as usize;
            let j = j.clamp(0, src.height - 1) as usize;
            src.data[plane][src.offset + j * src.stride + i] as u32
        };
        let mut out = Vec::new();
        for j in 0..h as i32 {
            for i in 0..16 / PLANES as i32 {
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

    fn check<const PLANES: usize>(
        src: View<'_, PLANES>,
        at: (i32, i32),
        vector: (i32, i32),
        h: usize,
    ) {
        let width = 16 / PLANES;
        let before: [Vec<u8>; PLANES] = std::array::from_fn(|i| noise(width * h, 7 + i as u32));
        let into = |planes: &mut [Vec<u8>; PLANES], average: bool| {
            let target = Target {
                data: planes.each_mut().map(|plane| &mut plane[..]),
                offset: 0,
                stride: width,
            };
            if average {
                predict::<PLANES, true>(src, at, vector, h, target);
            } else {
                predict::<PLANES, false>(src, at, vector, h, target);
            }
        };
        let mut stored = before.clone();
        into(&mut stored, false);
        let mut averaged = before.clone();
        into(&mut averaged, true);
        for plane in 0..PLANES {
            let expected = reference(&src, plane, at, vector, h);
            assert_eq!(
                stored[plane], expected,
                "plane {plane} of {PLANES}, {h} lines at {at:?} vector {vector:?}"
            );
            let expected: Vec<u8> = before[plane]
                .iter()
                .zip(&expected)
                .map(|(&a, &b)| (a as u32 + b as u32).div_ceil(2) as u8)
                .collect();
            assert_eq!(
                averaged[plane], expected,
                "average of plane {plane} of {PLANES}, {h} lines at {at:?} vector {vector:?}"
            );
        }
    }

    /// The frame, or the field of `parity`, in planes of 64 x 48.
    fn view<const PLANES: usize>(
        planes: &[Vec<u8>; PLANES],
        parity: Option<usize>,
    ) -> View<'_, PLANES> {
        let planes = planes.each_ref().map(|plane| &plane[..]);
        View::new(planes, 64, 48, parity)
    }

    #[test]
    fn every_half_sample_case_matches_the_formula() {
        let luma = [noise(64 * 48, 1)];
        let chroma = [noise(64 * 48, 2), noise(64 * 48, 3)];
        for vy in -5..=5 {
            for vx in -5..=5 {
                check(view(&luma, None), (16, 16), (vx, vy), 16);
                check(view(&chroma, None), (8, 8), (vx, vy), 8);
                for parity in 0..2 {
                    check(view(&luma, Some(parity)), (16, 8), (vx, vy), 8);
                    check(view(&chroma, Some(parity)), (8, 4), (vx, vy), 4);
                }
            }
        }
    }

    /// The last line of the block is the last of the plane, and a line of the
    /// block a whole line of the picture.
    #[test]
    fn blocks_that_end_with_the_plane_are_predicted() {
        let luma = [noise(16 * 32, 1)];
        let chroma = [noise(8 * 16, 2), noise(8 * 16, 3)];
        for vector in [(0, 0), (0, -1), (1, 0), (1, -1)] {
            for parity in [None, Some(0), Some(1)] {
                let lines = if parity.is_some() { 8 } else { 16 };
                let planes = luma.each_ref().map(|plane| &plane[..]);
                check(
                    View::new(planes, 16, 32, parity),
                    (0, lines),
                    vector,
                    lines as usize,
                );
                let planes = chroma.each_ref().map(|plane| &plane[..]);
                let lines = lines / 2;
                check(
                    View::new(planes, 8, 16, parity),
                    (0, lines),
                    vector,
                    lines as usize,
                );
            }
        }
    }

    #[test]
    fn vectors_outside_the_picture_read_the_nearest_edge() {
        let luma = [noise(64 * 48, 1)];
        let chroma = [noise(64 * 48, 2), noise(64 * 48, 3)];
        for vector in [
            (-1, -1),
            (95, 0),
            (0, 65),
            (-100_001, 77),
            (1 << 19, -(1 << 19)),
            (97, 65),
        ] {
            check(view(&luma, None), (16, 16), vector, 16);
            check(view(&chroma, None), (0, 0), vector, 8);
        }
    }
}
