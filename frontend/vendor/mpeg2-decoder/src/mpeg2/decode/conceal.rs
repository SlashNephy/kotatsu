//! Filling in the macroblocks that could not be decoded.
//!
//! What was lost has to be guessed from the rows above and below it and from
//! the frame the picture follows. The lines that border on a gap are looked
//! up in that frame, and what lies between them there goes into the gap. That
//! needs no motion vectors, which I pictures do not have, and I pictures take
//! up so much of a stream that they lose most of the packets.
//!
//! Variable-length codes do not tell that data is missing in front of them. A
//! slice goes on for a while as nonsense, until it comes to a code that is
//! none. So the macroblocks in front of that point are in doubt as well. They
//! are kept only as far as they fit the rows above and below better than what
//! would be put in their place.

use std::ops::Range;

use super::frame::FrameBuffer;
use super::motion::View;
use super::predict::{motion_type, predict, Motion, References, Scene, FORWARD};
use super::simd::U8x16;
use super::slice::Macroblock;
use crate::mpeg2::constants::PictureType;

/// How many lines above and below a gap are looked up.
const BORDER: usize = 4;
/// How far the search goes: samples, and lines of a field.
const RANGE: (i32, i32) = (80, 24);
/// How far off per sample a match is when nothing else is worth trying.
const GOOD: u32 = 2;
/// How many macroblocks of a picture are searched for. A picture that lost
/// more than this is past saving, and has to be done in time all the same.
const SEARCHES: usize = 512;
/// What another vector than that of the macroblock before has to be better
/// by, for each sample looked up.
const CHANGE: f32 = 0.25;
/// How far off per sample a match may be when the lines above and below the
/// gap are alike. Where they differ it may be off by as much more.
const TOLERANCE: u32 = 6;
/// How much rougher the edges of a doubtful macroblock have to be than those
/// of its replacement for it to be replaced: about one per sample.
const BENEFIT: i32 = 128;

/// A half-sample vector, vertically in lines of a field in frame pictures.
type Vector = (i32, i32);

/// The samples of a row with doubtful macroblocks, while they are replaced.
#[derive(Default)]
pub(crate) struct Kept([Vec<u8>; 3]);

/// Conceal every macroblock of the picture that is missing, and the doubtful
/// ones that look worse than their replacement. Returns how many there were.
pub(crate) fn conceal(
    scene: &Scene<'_>,
    macroblocks: &mut [Macroblock],
    columns: usize,
    target: &mut FrameBuffer,
    kept: &mut Kept,
) -> usize {
    if macroblocks.iter().all(|mb| mb.is_trusted()) {
        return 0;
    }
    macroblocks
        .chunks_exact_mut(columns)
        .for_each(doubt_what_ends_early);
    let mut picture = Picture {
        scene: *scene,
        columns,
        rows: macroblocks.len() / columns,
        macroblocks,
        target,
        fields: if scene.parity.is_some() { 1 } else { 2 },
        searches: SEARCHES,
        previous: (0, 0),
    };
    (0..picture.rows)
        .map(|row| picture.conceal_row(row, kept))
        .sum()
}

/// Slices leave no gaps between them (6.1.2.2). So the slice in front of a gap
/// has lost data, or its macroblocks are not where they belong.
fn doubt_what_ends_early(line: &mut [Macroblock]) {
    let mut gap = false;
    for mb in line.iter_mut().rev() {
        match mb {
            Macroblock::Missing => gap = true,
            Macroblock::Whole if gap => *mb = Macroblock::Doubtful,
            Macroblock::Whole => {}
            // The slice that broke off here explains the gap.
            _ => gap = false,
        }
    }
}

/// The width and height of a macroblock in plane `component`.
fn size(component: usize) -> usize {
    if component == 0 {
        16
    } else {
        8
    }
}

struct Picture<'a> {
    scene: Scene<'a>,
    columns: usize,
    rows: usize,
    macroblocks: &'a mut [Macroblock],
    target: &'a mut FrameBuffer,
    /// How many fields the lines alternate between: 2 in a frame picture.
    fields: usize,
    /// How many macroblocks may still be searched for.
    searches: usize,
    /// The vector of the macroblock concealed last.
    previous: Vector,
}

impl Picture<'_> {
    fn conceal_row(&mut self, row: usize, kept: &mut Kept) -> usize {
        let mut concealed = 0;
        let mut column = 0;
        self.previous = (0, 0);
        while column < self.columns {
            let line = &self.macroblocks[row * self.columns..][column..self.columns];
            let doubtful = line.iter().take_while(|mb| **mb == Macroblock::Doubtful);
            let end = column + doubtful.count();
            if end > column {
                concealed += self.settle(row, column..end, kept);
                column = end;
                continue;
            }
            if !line[0].is_trusted() {
                self.fill(column, row);
                concealed += 1;
            }
            column += 1;
        }
        concealed
    }

    fn trusted(&self, column: usize, row: usize) -> bool {
        self.macroblocks[row * self.columns + column].is_trusted()
    }

    /// Whether the macroblocks above and below are there and trusted.
    fn neighbours(&self, column: usize, row: usize) -> (bool, bool) {
        (
            row > 0 && self.trusted(column, row - 1),
            row + 1 < self.rows && self.trusted(column, row + 1),
        )
    }

    /// Sixteen or eight samples of line `y` of the picture, at `column`.
    fn line(&self, component: usize, column: usize, y: usize) -> &[u8] {
        let view = self.target.view(component, self.scene.parity);
        let at = view.offset + y * view.stride + column * size(component);
        &view.data[0][at..at + size(component)]
    }

    /// Keep the first of the doubtful macroblocks `run` and conceal the rest.
    /// They part where that leaves the smoothest edges. Returns how many were
    /// concealed.
    fn settle(&mut self, row: usize, run: Range<usize>, kept: &mut Kept) -> usize {
        let band = self.target.bands(self.scene.parity).nth(row);
        for (kept, plane) in kept.0.iter_mut().zip(band.expect("a row").planes) {
            kept.clear();
            kept.extend_from_slice(plane);
        }
        let mut best = (0, run.start);
        let mut benefit = 0;
        for column in run.clone() {
            let decoded = self.roughness(column, row);
            self.fill(column, row);
            benefit += self.roughness(column, row) + BENEFIT - decoded;
            if benefit >= best.0 {
                best = (benefit, column + 1);
            }
        }
        let end = best.1;
        let mut band = self.target.bands(self.scene.parity).nth(row);
        let band = band.as_mut().expect("a row");
        for (component, kept) in kept.0.iter().enumerate() {
            let (from, to) = (run.start * size(component), end * size(component));
            for y in 0..size(component) {
                let line = band.offset[component] + y * band.stride[component];
                let line = line + from..line + to;
                band.planes[component][line.clone()].copy_from_slice(&kept[line]);
            }
        }
        let line = &mut self.macroblocks[row * self.columns..];
        line[run.start..end].fill(Macroblock::Whole);
        line[end..run.end].fill(Macroblock::Missing);
        run.end - end
    }

    /// How much the macroblock differs from the ones above and below it,
    /// summed along the edges between them, for each field on its own.
    fn roughness(&self, column: usize, row: usize) -> i32 {
        let (above, below) = self.neighbours(column, row);
        let edge = |component: usize, row: usize| -> u32 {
            let y = row * size(component);
            (y..y + self.fields)
                .map(|y| {
                    difference(
                        self.line(component, column, y - self.fields),
                        self.line(component, column, y),
                    )
                })
                .sum()
        };
        let edges = [(above, row), (below, row + 1)];
        let edges = edges.into_iter().filter(|(there, _)| *there);
        edges
            .flat_map(|(_, row)| (0..3).map(move |component| (component, row)))
            .map(|(component, row)| edge(component, row) as i32)
            .sum()
    }

    /// Conceal one macroblock.
    fn fill(&mut self, column: usize, row: usize) {
        let borders = self.borders(column, row);
        let References { past, future, .. } = self.scene.references;
        // B pictures lie between two frames, and may be nearer to either.
        let others = past.filter(|_| self.scene.picture_type == PictureType::B);
        let sources = future.into_iter().chain(others);
        let found = sources
            .map(|source| (source, self.search(source, &borders)))
            .min_by_key(|(_, (_, error))| *error);
        if !borders.is_empty() {
            self.searches = self.searches.saturating_sub(1);
        }
        match found {
            Some((source, (vector, error))) if error <= self.limit(column, row, &borders) => {
                self.copy(source, vector, column, row);
                self.previous = vector;
            }
            _ => self.interpolate(column, row),
        }
    }

    /// How far off a match may be to be used.
    fn limit(&self, column: usize, row: usize, borders: &[Run]) -> u32 {
        let across = match self.neighbours(column, row) {
            (true, true) => difference(
                self.line(0, column, row * 16 - self.fields),
                self.line(0, column, row * 16 + 16),
            ),
            // There is nothing to interpolate between.
            _ => 16 * 255,
        };
        (TOLERANCE * 16 + across) * borders.len() as u32
    }

    /// Take the macroblock from `source`, each field from the same field.
    fn copy(&mut self, source: &FrameBuffer, vector: Vector, column: usize, row: usize) {
        let (x, y) = (vector.0 as i16, vector.1 as i16);
        let motion = Motion {
            directions: FORWARD,
            motion_type: motion_type::FIELD,
            field_select: match self.scene.parity {
                None => [0, 0, 1, 1],
                Some(parity) => [parity as u8; 4],
            },
            mv: [x, y, 0, 0, x, y, 0, 0],
            dmvector: [0; 2],
        };
        let scene = Scene {
            picture_type: PictureType::P,
            references: References {
                past: None,
                future: Some(source),
                first_field: None,
            },
            ..self.scene
        };
        let band = self.target.bands(self.scene.parity).nth(row);
        predict(&scene, &motion, column, row, &mut band.expect("a row"));
    }

    /// Blend the last lines above the macroblock into the first ones below,
    /// each field on its own. Where only one of them is there it is repeated,
    /// and between nothing at all is grey.
    fn interpolate(&mut self, column: usize, row: usize) {
        // The row above has been concealed by now.
        let above = row > 0;
        let (_, below) = self.neighbours(column, row);
        let fields = self.fields;
        for component in 0..3 {
            let size = size(component);
            let view = self.target.view(component, self.scene.parity);
            let (offset, stride) = (view.offset + column * size, view.stride);
            let plane = &mut self.target.planes[component];
            for x in 0..size {
                let at = |y: usize| offset + y * stride + x;
                for y in 0..size {
                    let field = y % fields;
                    let from = above.then(|| plane[at(row * size + field - fields)]);
                    let to = below.then(|| plane[at((row + 1) * size + field)]);
                    let (step, steps) = (y / fields + 1, size / fields + 1);
                    plane[at(row * size + y)] = match (from, to) {
                        (Some(from), Some(to)) => {
                            let sum = usize::from(from) * (steps - step) + usize::from(to) * step;
                            ((sum + steps / 2) / steps) as u8
                        }
                        (Some(only), None) | (None, Some(only)) => only,
                        (None, None) => 128,
                    };
                }
            }
        }
    }

    /// The lines to look up: those of the macroblocks above and below, and of
    /// the ones to either side of these.
    fn borders(&self, column: usize, row: usize) -> Vec<Run> {
        let mut runs = Vec::with_capacity(6 * BORDER);
        for beside in column.saturating_sub(1)..(column + 2).min(self.columns) {
            let (above, below) = self.neighbours(beside, row);
            let (top, bottom) = (row * 16, row * 16 + 16);
            let above = (top.saturating_sub(BORDER)..top).filter(|_| above);
            let below = (bottom..bottom + BORDER).filter(|_| below);
            runs.extend(above.chain(below).map(|y| Run {
                x: (beside * 16) as i32,
                y: y as i32,
            }));
        }
        runs
    }

    /// The vector at which `borders` are found best in `source`, and the sum
    /// of the differences there.
    fn search(&self, source: &FrameBuffer, borders: &[Run]) -> (Vector, u32) {
        let parity = self.scene.parity;
        let matcher = Matcher {
            target: self.target.view(0, parity),
            source: source.view(0, parity),
            borders,
            fields: self.fields as i32,
        };
        if borders.is_empty() {
            return (self.previous, 0);
        }
        let change = (CHANGE * 16.0 * borders.len() as f32) as u32;
        let mut best = (self.previous, matcher.error(self.previous, u32::MAX));
        let attempt = |best: &mut (Vector, u32), vector: Vector, cost: u32| {
            let error = matcher.error(vector, best.1.saturating_sub(cost));
            if error.saturating_add(cost) < best.1 {
                *best = (vector, error + cost);
            }
        };
        attempt(&mut best, (0, 0), 0);
        if self.searches == 0 {
            return best;
        }
        if best.1 > GOOD * 16 * borders.len() as u32 {
            for y in (-RANGE.1..=RANGE.1).step_by(4) {
                for x in (-RANGE.0..=RANGE.0).step_by(8) {
                    attempt(&mut best, (2 * x, 2 * y), change);
                }
            }
        }
        for (step_x, step_y) in [(8, 4), (4, 2), (2, 2), (1, 1)] {
            let (x, y) = best.0;
            for y in [y - step_y, y, y + step_y] {
                for x in [x - step_x, x, x + step_x] {
                    attempt(&mut best, (x, y), change);
                }
            }
        }
        best
    }
}

/// The sum of the absolute differences.
fn difference(a: &[u8], b: &[u8]) -> u32 {
    let pairs = a.iter().zip(b);
    pairs.map(|(a, b)| u32::from(a.abs_diff(*b))).sum()
}

/// Sixteen luma samples of a line, and where they start.
struct Run {
    x: i32,
    y: i32,
}

struct Matcher<'a> {
    target: View<'a, 1>,
    source: View<'a, 1>,
    borders: &'a [Run],
    fields: i32,
}

impl Matcher<'_> {
    /// How much the borders differ from what is at `vector` from them in the
    /// source. From `limit` on it may be less than that.
    fn error(&self, (vx, vy): Vector, limit: u32) -> u32 {
        let (x, y) = (vx >> 1, (vy >> 1) * self.fields);
        let (right, down) = (vx & 1, (vy & 1) * self.fields);
        let load = |view: &View<'_, 1>, x: i32, y: i32| {
            let at = view.offset + y as usize * view.stride + x as usize;
            U8x16::load(view.data[0][at..].first_chunk().expect("a run"))
        };
        let (last_x, last_y) = (self.source.width - 16, self.source.height - self.fields);
        let mut sum = 0;
        for run in self.borders {
            // What reaches outside the picture is held against its edge. It
            // counts against the vector, but does not rule it out.
            let field = run.y % self.fields;
            let inside = |x: i32, y: i32| (x.clamp(0, last_x), y.clamp(field, last_y + field));
            let (x, y) = (run.x + x, run.y + y);
            let (beside, below) = inside(x + right, y + down);
            let (x, y) = inside(x, y);
            let mut found = load(&self.source, x, y);
            if (right, down) != (0, 0) {
                // Two of the four are the same where one direction is whole.
                found = U8x16::average4(
                    found,
                    load(&self.source, beside, y),
                    load(&self.source, x, below),
                    load(&self.source, beside, below),
                );
            }
            sum += found.distance(load(&self.target, run.x, run.y));
            if sum >= limit {
                break;
            }
        }
        sum
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::mpeg2::decode::frame::testing::{self, Random, HEIGHT, WIDTH};

    const COLUMNS: usize = WIDTH / 16;

    fn scene(future: Option<&FrameBuffer>, parity: Option<usize>) -> Scene<'_> {
        Scene {
            picture_type: PictureType::I,
            parity,
            top_field_first: true,
            references: References {
                past: None,
                future,
                first_field: None,
            },
        }
    }

    /// Smooth and nowhere alike, so that there is one place each part is
    /// found at. `x` and `y` may lie outside the picture.
    fn landscape(component: usize, x: i32, y: i32) -> u8 {
        let (x, y) = (f64::from(x), f64::from(y));
        let scale = if component == 0 { 1.0 } else { 2.0 };
        let wave = |a: f64, b: f64| ((x * a + y * b) * scale).sin();
        (128.0 + 40.0 * wave(0.11, 0.05) + 40.0 * wave(0.031, -0.13) + 30.0 * wave(0.23, 0.17))
            as u8
    }

    /// The landscape seen from (`dx`, `dy`), both even for the chroma.
    fn seen_from(dx: i32, dy: i32) -> FrameBuffer {
        testing::frame(|component, x, y| {
            let shift = if component == 0 { 1 } else { 2 };
            landscape(component, x as i32 + dx / shift, y as i32 + dy / shift)
        })
    }

    /// Overwrite a macroblock of a frame or field picture.
    fn spoil(frame: &mut FrameBuffer, parity: Option<usize>, column: usize, row: usize, value: u8) {
        let band = frame.bands(parity).nth(row).unwrap();
        for component in 0..3 {
            for y in 0..size(component) {
                let at = band.origin(component, column) + y * band.stride[component];
                band.planes[component][at..at + size(component)].fill(value);
            }
        }
    }

    /// The largest difference between two frames.
    fn worst(a: &FrameBuffer, b: &FrameBuffer) -> u8 {
        let pairs = a.planes.iter().flatten().zip(b.planes.iter().flatten());
        pairs.map(|(a, b)| a.abs_diff(*b)).max().unwrap()
    }

    fn run(scene: &Scene<'_>, macroblocks: &mut [Macroblock], target: &mut FrameBuffer) -> usize {
        conceal(scene, macroblocks, COLUMNS, target, &mut Kept::default())
    }

    #[test]
    fn what_moved_is_taken_from_where_it_came_from() {
        for parity in [None, Some(0), Some(1)] {
            let fields = if parity.is_some() { 2 } else { 1 };
            // Four lines are two of each field.
            let (before, now) = (seen_from(0, 0), seen_from(12, -4));
            let mut target = seen_from(12, -4);
            let mut macroblocks = vec![Macroblock::Whole; COLUMNS * HEIGHT / 16 / fields];
            macroblocks[COLUMNS + 1] = Macroblock::Missing;
            macroblocks[COLUMNS] = Macroblock::Sure;
            spoil(&mut target, parity, 1, 1, 0);
            let concealed = run(&scene(Some(&before), parity), &mut macroblocks, &mut target);
            assert_eq!(concealed, 1);
            assert!(worst(&target, &now) <= 1, "parity {parity:?}");
        }
    }

    #[test]
    fn what_has_no_counterpart_lies_between_its_neighbours() {
        let unrelated = testing::frame(|_, _, _| 10);
        // The upper and lower half differ by 32, which is what the gap has to
        // bridge.
        let halves = |_, _, y, half| if y < half { 100 } else { 132 };
        for reference in [Some(&unrelated), None] {
            let mut target = testing::frame(|c, x, y| halves(c, x, y, size(c) * 2));
            let mut macroblocks = [Macroblock::Whole; COLUMNS * HEIGHT / 16];
            macroblocks[COLUMNS] = Macroblock::Missing;
            spoil(&mut target, None, 0, 1, 0);
            assert_eq!(
                run(&scene(reference, None), &mut macroblocks, &mut target),
                1
            );
            let stride = target.stride(0);
            let column: Vec<u8> = (15..33).map(|y| target.planes[0][y * stride]).collect();
            assert_eq!((column[0], column[17]), (100, 132));
            assert!(column.is_sorted(), "{column:?}");
            assert!(column[1] < 108 && column[16] > 124, "{column:?}");
        }
    }

    #[test]
    fn nothing_at_all_is_grey() {
        let mut target = testing::noise(&mut Random(3));
        let mut macroblocks = [Macroblock::Missing; COLUMNS * HEIGHT / 16];
        let concealed = run(&scene(None, None), &mut macroblocks, &mut target);
        assert_eq!(concealed, macroblocks.len());
        assert!(target.planes.iter().flatten().all(|sample| *sample == 128));
    }

    /// A slice that broke off was right at first and nonsense for a while.
    /// One that is known to have been cut short was right all along.
    #[test]
    fn nonsense_in_front_of_a_break_is_replaced() {
        let before = seen_from(0, 0);
        let now = seen_from(0, -4);
        for (read, concealed) in [
            (Macroblock::Doubtful, 2),
            (Macroblock::Whole, 2),
            (Macroblock::Sure, 1),
        ] {
            let mut target = seen_from(0, -4);
            // Read, read as nonsense, never reached.
            spoil(&mut target, None, 2, 1, 235);
            spoil(&mut target, None, 3, 1, 0);
            let mut macroblocks = [Macroblock::Whole; COLUMNS * HEIGHT / 16];
            macroblocks[COLUMNS..COLUMNS + 3].fill(read);
            macroblocks[COLUMNS + 3] = Macroblock::Missing;
            assert_eq!(
                run(&scene(Some(&before), None), &mut macroblocks, &mut target),
                concealed
            );
            let at = |frame: &FrameBuffer| frame.planes[0][20 * WIDTH + 40];
            if read == Macroblock::Sure {
                assert_eq!(at(&target), 235);
            } else {
                assert!(worst(&target, &now) <= 1, "{read:?}");
            }
            // What was right has not been touched.
            for y in 16..32 {
                let line = y * WIDTH..y * WIDTH + 32;
                assert_eq!(target.planes[0][line.clone()], now.planes[0][line]);
            }
        }
    }

    /// A slice that reaches the next one has lost nothing, whatever became of
    /// that.
    #[test]
    fn only_the_slice_in_front_of_a_gap_is_in_doubt() {
        use Macroblock::{Doubtful, Missing, Whole};
        for (mut line, expected) in [
            ([Whole, Doubtful, Missing], [Whole, Doubtful, Missing]),
            ([Whole, Missing, Doubtful], [Doubtful, Missing, Doubtful]),
        ] {
            doubt_what_ends_early(&mut line);
            assert_eq!(line, expected);
        }
    }

    /// The middle of a large gap touches nothing that could be searched for,
    /// and does not use up the searches of its lower edge.
    #[test]
    fn the_lower_edge_of_a_large_gap_is_searched_for() {
        const LOST: usize = 20;
        let (columns, rows) = (SEARCHES / 16, LOST + 2);
        let seen_from = |dx: i32| {
            let info = testing::noise(&mut Random(1)).info;
            let mut frame = FrameBuffer::new(columns * 16, rows * 16, info);
            let stride = frame.stride(0);
            for (at, sample) in frame.planes[0].iter_mut().enumerate() {
                *sample = landscape(0, (at % stride) as i32 + dx, (at / stride) as i32);
            }
            frame
        };
        // A place the coarse steps of the search come by.
        let (before, now, mut target) = (seen_from(0), seen_from(16), seen_from(16));
        let mut macroblocks = vec![Macroblock::Missing; columns * LOST];
        macroblocks.resize(columns * rows, Macroblock::Whole);
        target.planes[0][..columns * LOST * 256].fill(0);
        let scene = scene(Some(&before), None);
        let kept = &mut Kept::default();
        conceal(&scene, &mut macroblocks, columns, &mut target, kept);
        // The rightmost, and what they border on, come from outside the
        // reference.
        let line = (LOST * 16 - 1) * target.stride(0);
        let edge = line..line + (columns - 2) * 16;
        assert_eq!(target.planes[0][edge.clone()], now.planes[0][edge]);
    }

    /// B pictures lie between two frames, and may be nearer to either.
    #[test]
    fn a_b_picture_is_filled_from_the_nearer_frame() {
        let (alike, other) = (seen_from(12, -4), testing::frame(|_, _, _| 10));
        for (past, future) in [(&alike, &other), (&other, &alike)] {
            let mut target = seen_from(12, -4);
            let mut macroblocks = [Macroblock::Whole; COLUMNS * HEIGHT / 16];
            macroblocks[COLUMNS + 1] = Macroblock::Missing;
            spoil(&mut target, None, 1, 1, 0);
            let mut scene = scene(Some(future), None);
            scene.picture_type = PictureType::B;
            scene.references.past = Some(past);
            assert_eq!(run(&scene, &mut macroblocks, &mut target), 1);
            assert_eq!(worst(&target, &alike), 0);
        }
    }

    /// The smallest picture there is leaves a match no room to move in.
    #[test]
    fn a_single_column_is_searched_without_leaving_it() {
        let single = |random: &mut Random| {
            let info = testing::noise(&mut Random(1)).info;
            let mut frame = FrameBuffer::new(16, 32, info);
            let samples = frame.planes.iter_mut().flatten();
            samples.for_each(|sample| *sample = random.next() as u8);
            frame
        };
        let mut random = Random(9);
        for parity in [None, Some(0), Some(1)] {
            let reference = single(&mut random);
            let mut target = single(&mut random);
            let rows = if parity.is_some() { 1 } else { 2 };
            let mut macroblocks = vec![Macroblock::Whole; rows];
            macroblocks[0] = Macroblock::Missing;
            let scene = scene(Some(&reference), parity);
            let kept = &mut Kept::default();
            assert_eq!(conceal(&scene, &mut macroblocks, 1, &mut target, kept), 1);
        }
    }
}
