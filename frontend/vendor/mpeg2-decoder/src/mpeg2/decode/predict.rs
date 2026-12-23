//! Forming the prediction of a macroblock (H.262 7.6).

use super::frame::{Band, FrameBuffer};
use super::motion::{self, Target};
use crate::mpeg2::constants::{mb_flag, PictureType};

/// `frame_motion_type` / `field_motion_type` values (Tables 6-17, 6-18).
pub(crate) mod motion_type {
    pub const FIELD: u8 = 1;
    /// Frame-based in frame pictures; 16x8 MC in field pictures.
    pub const FRAME_OR_16X8: u8 = 2;
    pub const DUAL_PRIME: u8 = 3;
}

pub(crate) const FORWARD: u8 = mb_flag::MOTION_FORWARD as u8;
pub(crate) const BACKWARD: u8 = mb_flag::MOTION_BACKWARD as u8;

/// The frames a picture is predicted from.
#[derive(Clone, Copy)]
pub(crate) struct References<'a> {
    /// The reference before `future`: the forward reference of B pictures.
    pub past: Option<&'a FrameBuffer>,
    /// The most recently decoded reference: the forward reference of P
    /// pictures and the backward one of B pictures.
    pub future: Option<&'a FrameBuffer>,
    /// For the second field of a P frame, the frame that holds the first one
    /// (7.6.2.1). It is a copy, so that the rows of the second field can be
    /// written while others are predicted from the first.
    pub first_field: Option<&'a FrameBuffer>,
}

/// What prediction depends on besides the macroblock.
#[derive(Clone, Copy)]
pub(crate) struct Scene<'a> {
    pub picture_type: PictureType,
    /// `None` for a frame picture, else the field's parity (0 = top).
    pub parity: Option<usize>,
    pub top_field_first: bool,
    pub references: References<'a>,
}

/// How a macroblock is predicted (6.3.17, 7.6).
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub(crate) struct Motion {
    /// [`FORWARD`] and [`BACKWARD`].
    pub directions: u8,
    pub motion_type: u8,
    /// `motion_vertical_field_select` at `[r * 2 + s]`.
    pub field_select: [u8; 4],
    /// Half-sample vectors at `[r * 4 + s * 2 + t]`: r the vector index, s
    /// forward or backward, t horizontal or vertical.
    pub mv: [i16; 8],
    pub dmvector: [i8; 2],
}

impl Motion {
    /// One vector for each of `directions`, in the format of the picture:
    /// from the frame, or from the field of the same parity.
    pub fn plain(parity: Option<usize>, directions: u8, mv: [i16; 8]) -> Self {
        Self {
            directions,
            motion_type: match parity {
                None => motion_type::FRAME_OR_16X8,
                Some(_) => motion_type::FIELD,
            },
            field_select: [parity.unwrap_or(0) as u8; 4],
            mv,
            dmvector: [0; 2],
        }
    }

    #[inline(always)]
    fn vector(&self, r: usize, s: usize) -> (i32, i32) {
        let at = r * 4 + s * 2;
        (i32::from(self.mv[at]), i32::from(self.mv[at + 1]))
    }
}

/// `x // 2` (4.1): halves are rounded away from zero.
#[inline]
fn half_rounded(x: i32) -> i32 {
    if x >= 0 {
        (x + 1) >> 1
    } else {
        -((1 - x) >> 1)
    }
}

/// Which lines of the macroblock a prediction fills: from `first` (luma) and
/// `chroma_first`, every `step`-th line, `count` luma lines in all.
#[derive(Clone, Copy)]
struct Lines {
    first: usize,
    chroma_first: usize,
    step: usize,
    count: usize,
}

impl Lines {
    const WHOLE: Self = Self {
        first: 0,
        chroma_first: 0,
        step: 1,
        count: 16,
    };

    /// The lines of field `parity` in a frame macroblock.
    fn field(parity: usize) -> Self {
        Self {
            first: parity,
            chroma_first: parity,
            step: 2,
            count: 8,
        }
    }

    /// The upper (0) or lower (1) half of a field macroblock.
    fn half(half: usize) -> Self {
        Self {
            first: 8 * half,
            chroma_first: 4 * half,
            step: 1,
            count: 8,
        }
    }
}

/// Predict the macroblock at `column` of `row` into `band`, which is that
/// row. Returns false when it cannot be: a reference is absent or the mode is
/// invalid for the picture. What `band` then holds is to be concealed.
#[inline(never)]
pub(crate) fn predict(
    scene: &Scene<'_>,
    motion: &Motion,
    column: usize,
    row: usize,
    band: &mut Band<'_>,
) -> bool {
    let forward = motion.directions & FORWARD != 0;
    let backward = motion.directions & BACKWARD != 0;
    if match scene.picture_type {
        PictureType::P => !forward || backward,
        PictureType::B => !forward && !backward,
        _ => true,
    } {
        return false;
    }
    let mut form = |s: usize, average: bool| match scene.parity {
        None => frame_picture(scene, motion, s, column, row, band, average),
        Some(parity) => field_picture(scene, motion, s, parity, column, row, band, average),
    };
    // The second direction is averaged into the first.
    (!forward || form(0, false)) && (!backward || form(1, forward))
}

/// The frame that direction `s` predicts from.
#[inline(always)]
fn source<'a>(scene: &Scene<'a>, s: usize) -> Option<&'a FrameBuffer> {
    if s == 0 && scene.picture_type == PictureType::B {
        scene.references.past
    } else {
        scene.references.future
    }
}

/// The frame holding the reference field of `parity` that direction `s` of a
/// field picture predicts from (7.6.2.1).
#[inline(always)]
fn field_source<'a>(scene: &Scene<'a>, s: usize, parity: usize) -> Option<&'a FrameBuffer> {
    if scene.references.first_field.is_some() && scene.parity != Some(parity) {
        scene.references.first_field
    } else {
        source(scene, s)
    }
}

fn frame_picture(
    scene: &Scene<'_>,
    motion: &Motion,
    s: usize,
    column: usize,
    row: usize,
    band: &mut Band<'_>,
    average: bool,
) -> bool {
    let Some(source) = source(scene, s) else {
        return false;
    };
    let mut place = Place {
        column,
        y: (row * 16) as i32,
        lines: Lines::WHOLE,
        band,
    };
    match motion.motion_type {
        motion_type::FRAME_OR_16X8 => place.form(source, None, motion.vector(0, s), average),
        motion_type::FIELD => {
            // One prediction per field of the macroblock, each from the
            // reference field motion_vertical_field_select names.
            place.y = (row * 8) as i32;
            for r in 0..2 {
                let parity = usize::from(motion.field_select[r * 2 + s] & 1);
                place.lines = Lines::field(r);
                place.form(source, Some(parity), motion.vector(r, s), average);
            }
        }
        motion_type::DUAL_PRIME if scene.picture_type == PictureType::P => {
            // 7.6.3.6: each field of the macroblock averages the reference
            // field of the same parity, with the decoded vector, and the one
            // of the opposite parity, with that vector scaled by the field
            // distance m and moved by e (Tables 7-11 and 7-12).
            place.y = (row * 8) as i32;
            for r in 0..2 {
                let m = if (r == 0) == scene.top_field_first {
                    1
                } else {
                    3
                };
                place.lines = Lines::field(r);
                place.dual_prime(motion, m, r, source, source);
            }
        }
        _ => return false,
    }
    true
}

#[allow(clippy::too_many_arguments)]
fn field_picture(
    scene: &Scene<'_>,
    motion: &Motion,
    s: usize,
    parity: usize,
    column: usize,
    row: usize,
    band: &mut Band<'_>,
    average: bool,
) -> bool {
    let y = (row * 16) as i32;
    let mut place = Place {
        column,
        y,
        lines: Lines::WHOLE,
        band,
    };
    match motion.motion_type {
        motion_type::FIELD => {
            let selected = usize::from(motion.field_select[s] & 1);
            let Some(source) = field_source(scene, s, selected) else {
                return false;
            };
            place.form(source, Some(selected), motion.vector(0, s), average);
        }
        motion_type::FRAME_OR_16X8 => {
            // 16x8: the upper and lower halves each have a vector and a
            // reference field of their own (7.6.7.3).
            for r in 0..2 {
                let selected = usize::from(motion.field_select[r * 2 + s] & 1);
                let Some(source) = field_source(scene, s, selected) else {
                    return false;
                };
                place.y = y + 8 * r as i32;
                place.lines = Lines::half(r);
                place.form(source, Some(selected), motion.vector(r, s), average);
            }
        }
        motion_type::DUAL_PRIME if scene.picture_type == PictureType::P => {
            let (Some(same), Some(other)) = (
                field_source(scene, 0, parity),
                field_source(scene, 0, 1 - parity),
            ) else {
                return false;
            };
            // 7.6.3.6 for a field picture: the field distance is 1.
            place.dual_prime(motion, 1, parity, same, other);
        }
        _ => return false,
    }
    true
}

/// Where a prediction goes: `lines` of the macroblock at `column` of `band`,
/// whose first line is line `y` of the frame or field predicted from.
struct Place<'a, 'b> {
    column: usize,
    y: i32,
    lines: Lines,
    band: &'a mut Band<'b>,
}

impl Place<'_, '_> {
    /// The average of the field of `parity` in `same`, with the vector of
    /// `motion`, and of the other field in `other`, with that vector scaled by
    /// `m` and moved towards the field.
    fn dual_prime(
        &mut self,
        motion: &Motion,
        m: i32,
        parity: usize,
        same: &FrameBuffer,
        other: &FrameBuffer,
    ) {
        let (vx, vy) = motion.vector(0, 0);
        let e = if parity == 0 { -1 } else { 1 };
        let derived = (
            half_rounded(vx * m) + i32::from(motion.dmvector[0]),
            half_rounded(vy * m) + e + i32::from(motion.dmvector[1]),
        );
        self.form(same, Some(parity), (vx, vy), false);
        self.form(other, Some(1 - parity), derived, true);
    }

    /// Predict luma with the vector, and both chroma components with the
    /// vector halved towards zero (7.6.3.7) at half the position.
    #[inline(always)]
    fn form(
        &mut self,
        source: &FrameBuffer,
        parity: Option<usize>,
        vector: (i32, i32),
        average: bool,
    ) {
        if average {
            self.form_with::<true>(source, parity, vector);
        } else {
            self.form_with::<false>(source, parity, vector);
        }
    }

    #[inline(always)]
    fn form_with<const AVERAGE: bool>(
        &mut self,
        source: &FrameBuffer,
        parity: Option<usize>,
        (vx, vy): (i32, i32),
    ) {
        let Lines {
            first,
            chroma_first,
            step,
            count,
        } = self.lines;
        let x = (self.column * 16) as i32;
        let stride = self.band.stride[0];
        let offset = self.band.origin(0, self.column) + first * stride;
        let chroma_stride = self.band.stride[1];
        let chroma_offset = self.band.origin(1, self.column) + chroma_first * chroma_stride;
        let [luma, cb, cr] = &mut self.band.planes;
        motion::predict::<1, AVERAGE>(
            source.view(0, parity),
            (x, self.y),
            (vx, vy),
            count,
            Target {
                data: [luma],
                offset,
                stride: stride * step,
            },
        );
        motion::predict::<2, AVERAGE>(
            source.chroma(parity),
            (x / 2, self.y / 2),
            (vx / 2, vy / 2),
            count / 2,
            Target {
                data: [cb, cr],
                offset: chroma_offset,
                stride: chroma_stride * step,
            },
        );
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::mpeg2::decode::frame::testing::{self, Random, HEIGHT, WIDTH};

    /// 7.6.4 for one sample of component `c` at (`x`, `y`) of a frame
    /// (`parity` None) or of one of its fields, coordinates clamped to it.
    fn sample(
        frame: &FrameBuffer,
        c: usize,
        parity: Option<usize>,
        x: i32,
        y: i32,
        v: (i32, i32),
    ) -> u32 {
        let width = if c == 0 { WIDTH } else { WIDTH / 2 } as i32;
        let frame_height = if c == 0 { HEIGHT } else { HEIGHT / 2 } as i32;
        let height = if parity.is_some() {
            frame_height / 2
        } else {
            frame_height
        };
        let at = |i: i32, j: i32| -> u32 {
            let i = i.clamp(0, width - 1);
            let j = j.clamp(0, height - 1);
            let line = match parity {
                None => j,
                Some(p) => 2 * j + p as i32,
            };
            frame.planes[c][(line * width + i) as usize] as u32
        };
        let (ix, iy) = (v.0.div_euclid(2), v.1.div_euclid(2));
        let (hx, hy) = (v.0 - 2 * ix != 0, v.1 - 2 * iy != 0);
        let (px, py) = (x + ix, y + iy);
        match (hx, hy) {
            (false, false) => at(px, py),
            (true, false) => (at(px, py) + at(px + 1, py)).div_ceil(2),
            (false, true) => (at(px, py) + at(px, py + 1)).div_ceil(2),
            (true, true) => {
                (at(px, py) + at(px + 1, py) + at(px, py + 1) + at(px + 1, py + 1) + 2) / 4
            }
        }
    }

    /// `x // 2` with halves away from zero, by floating point.
    fn halve_rounded(x: i32) -> i32 {
        (x as f64 / 2.0).round() as i32
    }

    struct Case<'a> {
        scene: Scene<'a>,
        motion: Motion,
        mbx: usize,
        mby: usize,
        past: &'a FrameBuffer,
        future: &'a FrameBuffer,
        current: &'a FrameBuffer,
    }

    /// The prediction of Tables 7-13 and 7-14 sample by sample.
    fn expected(case: &Case<'_>) -> [Vec<u8>; 3] {
        let m = &case.motion;
        let p = &case.scene;
        let directions: Vec<usize> = match p.picture_type {
            PictureType::P => vec![0],
            _ => (0..2)
                .filter(|&s| m.directions & [FORWARD, BACKWARD][s] != 0)
                .collect(),
        };
        // The frame holding the reference field of `parity` for direction `s`.
        let field_frame = |s: usize, parity: usize| -> &FrameBuffer {
            if p.picture_type == PictureType::B {
                if s == 0 {
                    case.past
                } else {
                    case.future
                }
            } else if p.references.first_field.is_some() && p.parity != Some(parity) {
                case.current
            } else {
                case.future
            }
        };
        let frame_frame = |s: usize| -> &FrameBuffer {
            if p.picture_type == PictureType::B && s == 0 {
                case.past
            } else {
                case.future
            }
        };
        let mut out = [vec![0u8; 256], vec![0u8; 64], vec![0u8; 64]];
        for c in 0..3 {
            let size = if c == 0 { 16 } else { 8 };
            let scale = |v: (i32, i32)| if c == 0 { v } else { (v.0 / 2, v.1 / 2) };
            let vector = |r: usize, s: usize| scale(m.vector(r, s));
            for yy in 0..size {
                for xx in 0..size {
                    let x = (case.mbx * size + xx) as i32;
                    let one = |s: usize| -> u32 {
                        match p.parity {
                            None => {
                                let y = (case.mby * size + yy) as i32;
                                let field_line = (case.mby * size / 2 + yy / 2) as i32;
                                let own = yy & 1;
                                match m.motion_type {
                                    motion_type::FRAME_OR_16X8 => {
                                        sample(frame_frame(s), c, None, x, y, vector(0, s))
                                    }
                                    motion_type::FIELD => {
                                        let selected = m.field_select[own * 2 + s] as usize;
                                        sample(
                                            frame_frame(s),
                                            c,
                                            Some(selected),
                                            x,
                                            field_line,
                                            vector(own, s),
                                        )
                                    }
                                    _ => {
                                        let mv = m.vector(0, 0);
                                        let distance = match (own, p.top_field_first) {
                                            (0, true) | (1, false) => 1,
                                            _ => 3,
                                        };
                                        let shift = if own == 0 { -1 } else { 1 };
                                        let derived = (
                                            halve_rounded(mv.0 * distance)
                                                + i32::from(m.dmvector[0]),
                                            halve_rounded(mv.1 * distance)
                                                + shift
                                                + i32::from(m.dmvector[1]),
                                        );
                                        let same = sample(
                                            case.future,
                                            c,
                                            Some(own),
                                            x,
                                            field_line,
                                            scale(mv),
                                        );
                                        let other = sample(
                                            case.future,
                                            c,
                                            Some(1 - own),
                                            x,
                                            field_line,
                                            scale(derived),
                                        );
                                        (same + other).div_ceil(2)
                                    }
                                }
                            }
                            Some(own) => {
                                let y = (case.mby * size + yy) as i32;
                                match m.motion_type {
                                    motion_type::FIELD => {
                                        let selected = m.field_select[s] as usize;
                                        sample(
                                            field_frame(s, selected),
                                            c,
                                            Some(selected),
                                            x,
                                            y,
                                            vector(0, s),
                                        )
                                    }
                                    motion_type::FRAME_OR_16X8 => {
                                        let r = yy / (size / 2);
                                        let selected = m.field_select[r * 2 + s] as usize;
                                        sample(
                                            field_frame(s, selected),
                                            c,
                                            Some(selected),
                                            x,
                                            y,
                                            vector(r, s),
                                        )
                                    }
                                    _ => {
                                        let mv = m.vector(0, 0);
                                        let shift = if own == 0 { -1 } else { 1 };
                                        let derived = (
                                            halve_rounded(mv.0) + i32::from(m.dmvector[0]),
                                            halve_rounded(mv.1) + shift + i32::from(m.dmvector[1]),
                                        );
                                        let same = sample(
                                            field_frame(0, own),
                                            c,
                                            Some(own),
                                            x,
                                            y,
                                            scale(mv),
                                        );
                                        let other = sample(
                                            field_frame(0, 1 - own),
                                            c,
                                            Some(1 - own),
                                            x,
                                            y,
                                            scale(derived),
                                        );
                                        (same + other).div_ceil(2)
                                    }
                                }
                            }
                        }
                    };
                    let value = if directions.len() == 2 {
                        (one(0) + one(1)).div_ceil(2)
                    } else {
                        one(directions[0])
                    };
                    out[c][yy * size + xx] = value as u8;
                }
            }
        }
        out
    }

    /// The samples of the macroblock, plane after plane, or `None` if it is
    /// refused.
    fn run(case: &Case<'_>) -> Option<[Vec<u8>; 3]> {
        let mut target = testing::blank();
        let mut band = target.bands(case.scene.parity).nth(case.mby).unwrap();
        if !predict(&case.scene, &case.motion, case.mbx, case.mby, &mut band) {
            return None;
        }
        Some(std::array::from_fn(|c| {
            let size = if c == 0 { 16 } else { 8 };
            let line = |y| &band.planes[c][band.origin(c, case.mbx) + y * band.stride[c]..][..size];
            (0..size).flat_map(line).copied().collect()
        }))
    }

    fn random_motion(random: &mut Random, directions: u8, motion_type: u8) -> Motion {
        let mut vector = || {
            // Mostly within the picture, sometimes far outside it.
            if random.next() % 8 == 0 {
                random.range(-400, 400) as i16
            } else {
                random.range(-24, 24) as i16
            }
        };
        Motion {
            directions,
            motion_type,
            mv: std::array::from_fn(|_| vector()),
            dmvector: [random.range(-1, 1) as i8, random.range(-1, 1) as i8],
            field_select: std::array::from_fn(|_| (random.next() & 1) as u8),
        }
    }

    /// Every prediction mode of frame and field pictures, every direction,
    /// against the per-sample definition: frame, field and dual-prime
    /// prediction in frame pictures; field, 16x8 and dual-prime prediction in
    /// field pictures, including the second field of a P frame predicting
    /// from the first; and vectors that leave the picture.
    #[test]
    fn every_prediction_mode_matches_the_definition() {
        let mut random = Random(99);
        let past = testing::noise(&mut random);
        let future = testing::noise(&mut random);
        let current = testing::noise(&mut random);
        let directions = [FORWARD, BACKWARD, FORWARD | BACKWARD];
        let mut checked = 0;
        for trial in 0..400 {
            for tff in [true, false] {
                let structures = [
                    (None, false),
                    (Some(0), false),
                    (Some(1), false),
                    (Some(0), true),
                    (Some(1), true),
                ];
                for (parity, second_field) in structures {
                    let mb_rows = if parity.is_some() {
                        HEIGHT / 32
                    } else {
                        HEIGHT / 16
                    };
                    let mbx = trial % (WIDTH / 16);
                    let mby = (trial / 4) % mb_rows;
                    let mut cases = Vec::new();
                    for kind in [motion_type::FIELD, motion_type::FRAME_OR_16X8] {
                        for directions in directions {
                            let motion = random_motion(&mut random, directions, kind);
                            cases.push((PictureType::B, motion));
                        }
                        let motion = random_motion(&mut random, FORWARD, kind);
                        cases.push((PictureType::P, motion));
                    }
                    let motion = random_motion(&mut random, FORWARD, motion_type::DUAL_PRIME);
                    cases.push((PictureType::P, motion));
                    for (picture_type, motion) in cases {
                        if picture_type == PictureType::B && second_field {
                            continue;
                        }
                        let case = Case {
                            scene: Scene {
                                picture_type,
                                parity,
                                top_field_first: tff,
                                references: References {
                                    past: Some(&past),
                                    future: Some(&future),
                                    first_field: second_field.then_some(&current),
                                },
                            },
                            motion,
                            mbx,
                            mby,
                            past: &past,
                            future: &future,
                            current: &current,
                        };
                        let got = run(&case).expect("a valid mode predicts");
                        let want = expected(&case);
                        for c in 0..3 {
                            assert_eq!(
                                got[c], want[c],
                                "component {c}, {picture_type:?}, parity {parity:?} second {second_field}, \
                                 tff {tff}, motion type {} directions {}",
                                motion.motion_type, motion.directions
                            );
                        }
                        checked += 1;
                    }
                }
            }
        }
        assert!(checked > 10_000);
    }

    #[test]
    fn invalid_modes_and_missing_references_are_refused() {
        let mut random = Random(5);
        let frame = testing::noise(&mut random);
        let mut target = testing::blank();
        let both = References {
            past: Some(&frame),
            future: Some(&frame),
            first_field: None,
        };
        let only_future = References {
            past: None,
            future: Some(&frame),
            first_field: None,
        };
        let none = References {
            past: None,
            future: None,
            first_field: None,
        };
        let refused = [
            // Dual prime is P only.
            (PictureType::B, FORWARD, motion_type::DUAL_PRIME, both),
            // A B macroblock with no direction.
            (PictureType::B, 0, motion_type::FRAME_OR_16X8, both),
            // A reserved motion type.
            (PictureType::B, FORWARD, 0, both),
            // Backward prediction in a P picture.
            (
                PictureType::P,
                FORWARD | BACKWARD,
                motion_type::FRAME_OR_16X8,
                both,
            ),
            // Forward prediction of a B picture with no past reference.
            (
                PictureType::B,
                FORWARD,
                motion_type::FRAME_OR_16X8,
                only_future,
            ),
            // A P picture with no reference at all.
            (PictureType::P, FORWARD, motion_type::FRAME_OR_16X8, none),
        ];
        for (picture_type, directions, kind, references) in refused {
            let motion = random_motion(&mut random, directions, kind);
            let scene = Scene {
                picture_type,
                parity: None,
                top_field_first: true,
                references,
            };
            let mut band = target.bands(None).next().unwrap();
            assert!(
                !predict(&scene, &motion, 0, 0, &mut band),
                "{picture_type:?} directions {directions} motion type {kind}"
            );
        }
    }
}
