//! Filling in the macroblocks that could not be decoded.

use super::frame::FrameBuffer;
use super::predict::Scene;
use super::slice::Macroblock;

/// Fill every macroblock of the picture that is not whole with the samples at
/// the same place of the most recent reference, or with grey where there is
/// none. Returns how many there were.
pub(crate) fn conceal(
    scene: &Scene<'_>,
    macroblocks: &[Macroblock],
    columns: usize,
    target: &mut FrameBuffer,
) -> usize {
    let mut concealed = 0;
    for (row, (band, line)) in target
        .bands(scene.parity)
        .zip(macroblocks.chunks_exact(columns))
        .enumerate()
    {
        for (column, _) in line.iter().enumerate().filter(|(_, mb)| !mb.whole) {
            concealed += 1;
            for component in 0..3 {
                let size = if component == 0 { 16 } else { 8 };
                let source = scene
                    .references
                    .future
                    .map(|frame| frame.view(component, scene.parity));
                for y in 0..size {
                    let at = band.origin(component, column) + y * band.stride[component];
                    let line = &mut band.planes[component][at..at + size];
                    match source {
                        Some(source) => {
                            let from =
                                source.offset + (row * size + y) * source.stride + column * size;
                            line.copy_from_slice(&source.data[from..from + size]);
                        }
                        None => line.fill(128),
                    }
                }
            }
        }
    }
    concealed
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::mpeg2::constants::PictureType;
    use crate::mpeg2::decode::frame::testing::{self, Random, HEIGHT, WIDTH};
    use crate::mpeg2::decode::predict::References;

    const COLUMNS: usize = WIDTH / 16;

    #[test]
    fn only_what_is_missing_is_filled_from_the_newest_reference_or_with_grey() {
        let mut random = Random(11);
        let source = testing::noise(&mut random);
        let before = testing::noise(&mut random);
        for parity in [None, Some(1)] {
            let fields = if parity.is_some() { 2 } else { 1 };
            let missing = COLUMNS + 1;
            let mut macroblocks = vec![Macroblock { whole: true }; COLUMNS * HEIGHT / 16 / fields];
            macroblocks[missing].whole = false;
            for future in [Some(&source), None] {
                let scene = Scene {
                    picture_type: PictureType::B,
                    parity,
                    top_field_first: true,
                    references: References {
                        past: None,
                        future,
                        first_field: None,
                    },
                };
                let mut target =
                    testing::frame(|c, x, y| before.planes[c][y * before.stride(c) + x]);
                assert_eq!(conceal(&scene, &macroblocks, COLUMNS, &mut target), 1);
                for c in 0..3 {
                    let size = if c == 0 { 16 } else { 8 };
                    let stride = target.stride(c);
                    for (at, &sample) in target.planes[c].iter().enumerate() {
                        let (x, y) = (at % stride, at / stride);
                        let hit = y % fields == parity.unwrap_or(0)
                            && y / fields / size == 1
                            && x / size == 1;
                        let want = match (hit, future) {
                            (false, _) => before.planes[c][at],
                            (true, Some(source)) => source.planes[c][at],
                            (true, None) => 128,
                        };
                        assert_eq!(sample, want, "component {c} at ({x}, {y})");
                    }
                }
            }
        }
    }
}
