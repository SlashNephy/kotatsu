//! Decoding the video of a broadcast from PES packets to frames in display
//! order.

use std::collections::VecDeque;

use crate::access_unit::{AccessUnit, AccessUnitSplitter};
use crate::mpeg2::constants::{PictureStructure, PictureType};
use crate::mpeg2::decode::{DecodedFrame, Decoder, DisplayOrder, Reorderable};
use crate::mpeg2::headers::{
    sequence_sample_aspect_ratio, HeaderParser, Picture, SampleAspectRatio,
};

/// A decoded frame, with what the stream says about showing it.
pub struct ShownFrame {
    pub frame: DecodedFrame,
    /// The time stamp its picture came with, if one did.
    pub pts: Option<f64>,
    pub sample_aspect_ratio: Option<SampleAspectRatio>,
    /// `matrix_coefficients` (ITU-T H.262 Table 6-9), if the stream has a
    /// colour description.
    pub matrix_coefficients: Option<u8>,
}

impl Reorderable for ShownFrame {
    fn picture_type(&self) -> PictureType {
        self.frame.picture_type()
    }
}

/// The first field of a frame, waiting for the second.
struct PendingField {
    data: Vec<u8>,
    picture: Picture,
    pts: Option<f64>,
}

/// Decodes an elementary stream given one PES packet at a time.
///
/// Nothing is decoded at the start, after [`Self::reset`], or after an I or P
/// picture that failed, until an I picture arrives; a B picture is decoded
/// only with two references.
#[derive(Default)]
pub struct VideoDecoder {
    splitter: AccessUnitSplitter,
    headers: HeaderParser,
    decoder: Decoder,
    display: DisplayOrder<ShownFrame>,
    field: Option<PendingField>,
    /// Frames due for display that have not been taken.
    due: VecDeque<ShownFrame>,
    /// Whether the references are good to predict from.
    has_intra: bool,
    skip_b: bool,
}

impl VideoDecoder {
    /// Take the payload of one PES packet. Nothing is decoded until
    /// [`Self::next_frame`].
    pub fn push(&mut self, data: &[u8], pts: Option<f64>) {
        self.splitter.push(data, pts);
    }

    /// Decode until a frame is due for display, or the pictures that have
    /// arrived whole run out.
    pub fn next_frame(&mut self) -> Option<ShownFrame> {
        loop {
            if let Some(frame) = self.due.pop_front() {
                return Some(frame);
            }
            let unit = self.splitter.pop()?;
            self.decode_unit(unit);
        }
    }

    /// End of stream: the frames that were waiting for what comes after them
    /// become due. Take the frames already due first.
    pub fn finish(&mut self) {
        self.splitter.finish();
        while let Some(unit) = self.splitter.pop() {
            self.decode_unit(unit);
        }
        if let Some(field) = self.field.take() {
            self.decode(&field.data, &field.picture, None, field.pts);
        }
        self.due.extend(self.display.flush());
    }

    /// Whether to pass over B pictures, for when decoding falls behind.
    pub fn set_skip_b(&mut self, skip: bool) {
        self.skip_b = skip;
    }

    /// Forget the stream so far, as for a jump. Whether B pictures are passed
    /// over stays.
    pub fn reset(&mut self) {
        self.splitter.reset();
        self.headers = HeaderParser::default();
        self.decoder.reset();
        self.display = DisplayOrder::new();
        self.field = None;
        self.due.clear();
        self.has_intra = false;
    }

    fn decode_unit(&mut self, unit: AccessUnit) {
        let Ok(pictures) = self.headers.parse(&unit.data) else {
            // Whatever the headers were to change is unknown from here on.
            self.field = None;
            self.lose_references();
            return;
        };
        // None before the first sequence header.
        let Some(mut picture) = pictures.into_iter().next() else {
            return;
        };
        if let Some(mut first) = self.field.take() {
            if completes(&first.picture, &picture) {
                picture.shift_slices(first.data.len());
                first.data.extend_from_slice(&unit.data);
                self.decode(&first.data, &first.picture, Some(&picture), first.pts);
                return;
            }
            self.decode(&first.data, &first.picture, None, first.pts);
        }
        if picture.coding.picture_structure == PictureStructure::Frame {
            self.decode(&unit.data, &picture, None, unit.pts);
        } else {
            self.field = Some(PendingField {
                data: unit.data,
                picture,
                pts: unit.pts,
            });
        }
    }

    fn decode(
        &mut self,
        data: &[u8],
        picture: &Picture,
        second_field: Option<&Picture>,
        pts: Option<f64>,
    ) {
        let kind = picture.header.picture_coding_type;
        if !self.has_intra && kind != PictureType::I {
            return;
        }
        if kind == PictureType::B && (self.skip_b || self.decoder.references() < 2) {
            return;
        }
        match self.decoder.decode_frame(data, picture, second_field) {
            Ok(frame) => {
                self.has_intra = true;
                self.due.extend(self.display.push(ShownFrame {
                    frame,
                    pts,
                    sample_aspect_ratio: sequence_sample_aspect_ratio(&picture.sequence),
                    matrix_coefficients: picture.matrix_coefficients,
                }));
            }
            // A lost reference would leave everything up to the next I
            // picture predicted from the wrong one.
            Err(_) if kind != PictureType::B => self.lose_references(),
            Err(_) => {}
        }
    }

    fn lose_references(&mut self) {
        self.decoder.reset();
        self.has_intra = false;
    }
}

/// Whether `second` is the other field of the frame `first` began. The two
/// need not be coded the same way: the second field of an I frame is
/// routinely predicted from the first (ITU-T H.262 6.1.1.4.1).
fn completes(first: &Picture, second: &Picture) -> bool {
    second.coding.picture_structure != PictureStructure::Frame
        && second.coding.picture_structure != first.coding.picture_structure
        && second.header.temporal_reference == first.header.temporal_reference
        && matches!(
            (
                first.header.picture_coding_type,
                second.header.picture_coding_type
            ),
            (PictureType::I, PictureType::I | PictureType::P)
                | (PictureType::P, PictureType::P)
                | (PictureType::B, PictureType::B)
        )
}
