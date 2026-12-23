//! Decoded frames: planar 4:2:0 sample buffers and what is known about them.

use std::sync::Arc;

use crate::mpeg2::constants::{PictureStructure, PictureType};
use crate::mpeg2::decode::motion::View;

/// Display and decoding facts about one decoded frame.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct FrameInfo {
    /// Visible size, `horizontal_size` x `vertical_size`.
    pub width: usize,
    pub height: usize,
    /// Type of the first coded picture. An I field followed by a P field is
    /// an I frame.
    pub picture_type: PictureType,
    /// `Frame` for a frame picture; for a field pair, the parity of the field
    /// coded first.
    pub picture_structure: PictureStructure,
    pub temporal_reference: u32,
    pub progressive_sequence: bool,
    pub progressive_frame: bool,
    /// Which field comes first in time. For a field pair this is whether the
    /// top field was coded first, since `top_field_first` is always zero in
    /// field pictures (6.3.10).
    pub top_field_first: bool,
    pub repeat_first_field: bool,
    /// Macroblocks of the frame that were not decoded from the stream but
    /// copied from a reference or filled with grey. See [`super`] for when.
    pub concealed_macroblocks: usize,
    /// All macroblocks of the frame, both fields together.
    pub macroblocks: usize,
    /// Whether a reference the frame's type needs was absent: no forward
    /// reference for P, fewer than two for B.
    pub missing_reference: bool,
    /// Whether the frame was coded as a field picture whose second field was
    /// not supplied.
    pub missing_field: bool,
}

/// Sample storage of one frame at the coded size, which is the visible size
/// rounded up to whole macroblocks (to 32 lines for interlaced sequences,
/// 6.3.3), so that every macroblock has samples to land in.
pub(crate) struct FrameBuffer {
    pub planes: [Vec<u8>; 3],
    pub width: usize,
    pub height: usize,
    pub info: FrameInfo,
}

impl FrameBuffer {
    pub fn new(width: usize, height: usize, info: FrameInfo) -> Self {
        let chroma = (width / 2) * (height / 2);
        Self {
            planes: [vec![0; width * height], vec![0; chroma], vec![0; chroma]],
            width,
            height,
            info,
        }
    }

    /// Take over the field of `parity` from `source`, a frame of the same size.
    pub fn copy_field(&mut self, source: &Self, parity: usize) {
        for component in 0..3 {
            let stride = self.stride(component);
            let lines = self.planes[component].chunks_exact_mut(stride);
            let from = source.planes[component].chunks_exact(stride);
            for (line, from) in lines.zip(from).skip(parity).step_by(2) {
                line.copy_from_slice(from);
            }
        }
    }

    /// Line length of plane `component` (0 = Y, 1 = Cb, 2 = Cr).
    #[inline]
    pub fn stride(&self, component: usize) -> usize {
        if component == 0 {
            self.width
        } else {
            self.width / 2
        }
    }

    /// The macroblock rows of the frame, or of its field of `parity`.
    pub fn bands(&mut self, parity: Option<usize>) -> impl Iterator<Item = Band<'_>> {
        let fields = if parity.is_some() { 2 } else { 1 };
        let strides = [self.width, self.width / 2, self.width / 2];
        let [luma, cb, cr] = &mut self.planes;
        let luma = luma.chunks_exact_mut(strides[0] * 16 * fields);
        let cb = cb.chunks_exact_mut(strides[1] * 8 * fields);
        let cr = cr.chunks_exact_mut(strides[2] * 8 * fields);
        luma.zip(cb).zip(cr).map(move |((luma, cb), cr)| Band {
            planes: [luma, cb, cr],
            offset: strides.map(|stride| parity.unwrap_or(0) * stride),
            stride: strides.map(|stride| stride * fields),
        })
    }

    /// Plane `component` as a frame, or as the field of `parity` (0 = top).
    #[inline]
    pub fn view(&self, component: usize, parity: Option<usize>) -> View<'_> {
        let stride = self.stride(component);
        let height = if component == 0 {
            self.height
        } else {
            self.height / 2
        };
        match parity {
            None => View {
                data: &self.planes[component],
                offset: 0,
                stride,
                width: stride as i32,
                height: height as i32,
            },
            Some(parity) => View {
                data: &self.planes[component],
                offset: parity * stride,
                stride: stride * 2,
                width: stride as i32,
                height: (height / 2) as i32,
            },
        }
    }
}

/// The samples of one macroblock row of a picture, for whoever decodes that
/// row to write. No two bands of a picture share a sample.
pub(crate) struct Band<'a> {
    pub planes: [&'a mut [u8]; 3],
    /// Where the first line of the row starts in each plane, and how far
    /// apart its lines are. In a field picture the lines between are the
    /// other field's.
    pub offset: [usize; 3],
    pub stride: [usize; 3],
}

impl Band<'_> {
    /// Where macroblock `column` starts in plane `component`.
    #[inline(always)]
    pub fn origin(&self, component: usize, column: usize) -> usize {
        self.offset[component] + column * if component == 0 { 16 } else { 8 }
    }
}

/// One plane of a decoded frame at its visible size.
#[derive(Clone, Copy)]
pub struct Plane<'a> {
    /// `height` lines of `stride` bytes, the first `width` of each visible.
    pub data: &'a [u8],
    pub stride: usize,
    pub width: usize,
    pub height: usize,
}

impl<'a> Plane<'a> {
    /// The visible samples of line `y`.
    #[inline]
    pub fn row(&self, y: usize) -> &'a [u8] {
        &self.data[y * self.stride..][..self.width]
    }
}

/// A decoded frame, shared with the decoder that made it.
///
/// Cheap to clone. The decoder reuses a frame's storage once every handle to
/// it has been dropped and it is no longer a reference, so a caller that
/// keeps handles makes the decoder allocate new frames instead.
#[derive(Clone)]
pub struct DecodedFrame {
    pub(crate) buffer: Arc<FrameBuffer>,
}

impl DecodedFrame {
    #[inline]
    pub fn info(&self) -> &FrameInfo {
        &self.buffer.info
    }

    /// Visible width and height of the luma plane.
    #[inline]
    pub fn size(&self) -> (usize, usize) {
        (self.buffer.info.width, self.buffer.info.height)
    }

    /// Coded width and height of the luma plane: the visible size rounded up
    /// to whole macroblocks. Samples beyond the visible size are decoded but
    /// not meant to be shown.
    #[inline]
    pub fn coded_size(&self) -> (usize, usize) {
        (self.buffer.width, self.buffer.height)
    }

    /// Plane `component` (0 = Y, 1 = Cb, 2 = Cr) at the visible size. The
    /// chroma planes are 4:2:0: half the width and height, rounded up.
    pub fn plane(&self, component: usize) -> Plane<'_> {
        let info = &self.buffer.info;
        let (width, height) = if component == 0 {
            (info.width, info.height)
        } else {
            (info.width.div_ceil(2), info.height.div_ceil(2))
        };
        let stride = self.buffer.stride(component);
        let data = &self.buffer.planes[component];
        Plane {
            data: &data[..height * stride],
            stride,
            width,
            height,
        }
    }
}

/// Frames for the tests of the modules around this one.
#[cfg(test)]
pub(crate) mod testing {
    use super::*;

    pub const WIDTH: usize = 64;
    pub const HEIGHT: usize = 64;

    pub struct Random(pub u32);

    impl Random {
        pub fn next(&mut self) -> u32 {
            self.0 = self.0.wrapping_mul(1_664_525).wrapping_add(1_013_904_223);
            self.0 >> 8
        }

        pub fn range(&mut self, low: i32, high: i32) -> i32 {
            low + (self.next() % (high - low + 1) as u32) as i32
        }
    }

    pub fn blank() -> FrameBuffer {
        let info = FrameInfo {
            width: WIDTH,
            height: HEIGHT,
            picture_type: PictureType::I,
            picture_structure: PictureStructure::Frame,
            temporal_reference: 0,
            progressive_sequence: false,
            progressive_frame: false,
            top_field_first: true,
            repeat_first_field: false,
            concealed_macroblocks: 0,
            macroblocks: 0,
            missing_reference: false,
            missing_field: false,
        };
        FrameBuffer::new(WIDTH, HEIGHT, info)
    }

    /// A frame with `sample(component, x, y)` at every place.
    pub fn frame(mut sample: impl FnMut(usize, usize, usize) -> u8) -> FrameBuffer {
        let mut frame = blank();
        for component in 0..3 {
            let stride = frame.stride(component);
            for (at, value) in frame.planes[component].iter_mut().enumerate() {
                *value = sample(component, at % stride, at / stride);
            }
        }
        frame
    }

    pub fn noise(random: &mut Random) -> FrameBuffer {
        frame(|_, _, _| random.next() as u8)
    }
}
