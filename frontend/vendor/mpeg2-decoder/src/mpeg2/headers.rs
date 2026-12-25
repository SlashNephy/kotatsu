//! MPEG-2 (H.262) header layer parsing: everything above the macroblock.
//!
//! The output of this pass is the sequence, picture and slice headers, plus the
//! byte ranges of the slices whose macroblock layer the decoder reads.

use crate::bitreader::{find_start_codes, BitReader};
use crate::error::Result;
use crate::mpeg2::constants::{
    chroma_format, extension, start_code, PictureStructure, PictureType, DEFAULT_INTRA_QUANT,
    DEFAULT_NON_INTRA_QUANT, ZIGZAG_SCAN,
};

#[derive(Clone, Copy, Debug)]
pub struct SequenceHeader {
    pub horizontal_size: u32,
    pub vertical_size: u32,
    pub aspect_ratio_information: u32,
    pub frame_rate_code: u32,
    pub bit_rate_value: u32,
    pub vbv_buffer_size_value: u32,
    pub constrained_parameters_flag: bool,
}

#[derive(Clone, Copy, Debug)]
pub struct SequenceExtension {
    pub profile_and_level: u32,
    pub progressive_sequence: bool,
    pub chroma_format: u32,
    pub bit_rate_extension: u32,
    pub vbv_buffer_size_extension: u32,
    pub low_delay: bool,
    pub frame_rate_extension_n: u32,
    pub frame_rate_extension_d: u32,
}

impl SequenceExtension {
    /// What a picture carrying no sequence extension is treated as, i.e. the
    /// MPEG-1 style case.
    fn mpeg1_default() -> Self {
        Self {
            profile_and_level: 0,
            progressive_sequence: true,
            chroma_format: chroma_format::C420,
            bit_rate_extension: 0,
            vbv_buffer_size_extension: 0,
            low_delay: false,
            frame_rate_extension_n: 0,
            frame_rate_extension_d: 0,
        }
    }
}

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub struct SampleAspectRatio {
    pub width: u32,
    pub height: u32,
}

fn gcd(mut a: u32, mut b: u32) -> u32 {
    while b != 0 {
        let t = a % b;
        a = b;
        b = t;
    }
    a
}

/// Convert MPEG-2 display aspect ratio signalling to a pixel aspect ratio.
pub fn sequence_sample_aspect_ratio(sequence: &SequenceHeader) -> Option<SampleAspectRatio> {
    if sequence.aspect_ratio_information == 1 {
        return Some(SampleAspectRatio {
            width: 1,
            height: 1,
        });
    }
    let display = match sequence.aspect_ratio_information {
        2 => (4, 3),
        3 => (16, 9),
        4 => (221, 100),
        _ => return None,
    };
    let mut width = display.0 * sequence.vertical_size;
    let mut height = display.1 * sequence.horizontal_size;
    let divisor = gcd(width, height);
    if divisor == 0 {
        return None;
    }
    width /= divisor;
    height /= divisor;
    Some(SampleAspectRatio { width, height })
}

/// All four quantiser matrices, held in raster order.
#[derive(Clone, Debug)]
pub struct QuantMatrices {
    pub intra: [i32; 64],
    pub non_intra: [i32; 64],
    pub chroma_intra: [i32; 64],
    pub chroma_non_intra: [i32; 64],
}

impl Default for QuantMatrices {
    fn default() -> Self {
        Self {
            intra: DEFAULT_INTRA_QUANT,
            non_intra: DEFAULT_NON_INTRA_QUANT,
            chroma_intra: DEFAULT_INTRA_QUANT,
            chroma_non_intra: DEFAULT_NON_INTRA_QUANT,
        }
    }
}

#[derive(Clone, Copy, Debug)]
pub struct PictureHeader {
    pub temporal_reference: u32,
    pub picture_coding_type: PictureType,
    pub vbv_delay: u32,
    /// Present for P and B pictures; MPEG-1 style whole-pel MV flag.
    pub full_pel_forward_vector: bool,
    pub forward_f_code: u32,
    pub full_pel_backward_vector: bool,
    pub backward_f_code: u32,
}

#[derive(Clone, Copy, Debug)]
pub struct PictureCodingExtension {
    /// `f_code[r][s]`: r = 0 forward / 1 backward, s = 0 horizontal / 1 vertical.
    pub f_code: [[u32; 2]; 2],
    pub intra_dc_precision: u32,
    pub picture_structure: PictureStructure,
    pub top_field_first: bool,
    pub frame_pred_frame_dct: bool,
    pub concealment_motion_vectors: bool,
    pub q_scale_type: usize,
    pub intra_vlc_format: u32,
    pub alternate_scan: bool,
    pub repeat_first_field: bool,
    pub chroma_420_type: bool,
    pub progressive_frame: bool,
}

impl PictureCodingExtension {
    /// Default picture coding extension, for the MPEG-1 style case where a
    /// picture carries no extension at all. MPEG-2 streams always have one, but
    /// defaulting keeps the picture record total.
    fn mpeg1_default(header: &PictureHeader) -> Self {
        let f = header.forward_f_code.max(1);
        let b = header.backward_f_code.max(1);
        Self {
            f_code: [[f, f], [b, b]],
            intra_dc_precision: 0,
            picture_structure: PictureStructure::Frame,
            top_field_first: false,
            frame_pred_frame_dct: true,
            concealment_motion_vectors: false,
            q_scale_type: 0,
            intra_vlc_format: 0,
            alternate_scan: false,
            repeat_first_field: false,
            chroma_420_type: true,
            progressive_frame: true,
        }
    }
}

#[derive(Clone, Copy, Debug)]
pub struct Slice {
    /// `slice_vertical_position`, i.e. the macroblock row this slice starts in (1-based).
    pub vertical_position: u32,
    pub quantiser_scale_code: u32,
    /// Bit offset of the first `macroblock()` in the stream buffer.
    pub data_start_bit: usize,
    /// Bit offset one past the last macroblock (start of the next start code).
    pub data_end_bit: Option<usize>,
    /// Whether the slice was cut short where data was lost: it ends at a
    /// `sequence_error_code`, which is how whoever read the stream in marks a
    /// loss (ITU-T H.262 6.2.1). Its bits are good up to there, and the
    /// macroblock they run out in is not whole.
    pub truncated: bool,
}

#[derive(Clone, Debug)]
pub struct Picture {
    /// True when a `group_of_pictures_header` preceded this picture, which is
    /// where `temporal_reference` restarts. Coded order alone cannot tell:
    /// within a group `temporal_reference` already runs backwards whenever B
    /// pictures are present.
    pub starts_gop: bool,
    /// Whether that header says that the B pictures shown before this one
    /// are predicted from this one alone (`closed_gop`, ITU-T H.262 6.3.8),
    /// and no edit has cut them off from it (`broken_link`).
    pub closed_gop: bool,
    pub header: PictureHeader,
    pub coding: PictureCodingExtension,
    /// Whether a picture coding extension followed the header. Without one
    /// the picture is MPEG-1 syntax and `coding` holds defaults.
    pub has_coding_extension: bool,
    /// Sequence state in effect for this picture.
    pub sequence: SequenceHeader,
    pub sequence_ext: SequenceExtension,
    pub quant: QuantMatrices,
    /// `matrix_coefficients` of the sequence display extension in effect, or
    /// `None` when the sequence carries no colour description.
    pub matrix_coefficients: Option<u8>,
    pub slices: Vec<Slice>,
}

impl Picture {
    /// Account for `bytes` put in front of the data this was parsed from.
    pub(crate) fn shift_slices(&mut self, bytes: usize) {
        for slice in &mut self.slices {
            slice.data_start_bit += bytes * 8;
            if let Some(end) = &mut slice.data_end_bit {
                *end += bytes * 8;
            }
        }
    }
}

/// Quantiser matrices are transmitted in scan order; store them in raster order.
fn read_quant_matrix(r: &mut BitReader<'_>) -> [i32; 64] {
    let mut m = [0i32; 64];
    for i in 0..64 {
        m[ZIGZAG_SCAN[i]] = r.u(8) as i32;
    }
    m
}

fn read_sequence_header(r: &mut BitReader<'_>) -> Result<(SequenceHeader, QuantMatrices)> {
    let horizontal_size = r.u(12);
    let vertical_size = r.u(12);
    let aspect_ratio_information = r.u(4);
    let frame_rate_code = r.u(4);
    let bit_rate_value = r.u(18);
    r.marker()?;
    let vbv_buffer_size_value = r.u(10);
    let constrained_parameters_flag = r.flag();
    let seq = SequenceHeader {
        horizontal_size,
        vertical_size,
        aspect_ratio_information,
        frame_rate_code,
        bit_rate_value,
        vbv_buffer_size_value,
        constrained_parameters_flag,
    };

    // A sequence header always resets the matrices: any not loaded here revert
    // to the defaults (clause 6.3.11).
    let mut quant = QuantMatrices::default();
    if r.flag() {
        quant.intra = read_quant_matrix(r);
        quant.chroma_intra = quant.intra;
    }
    if r.flag() {
        quant.non_intra = read_quant_matrix(r);
        quant.chroma_non_intra = quant.non_intra;
    }
    Ok((seq, quant))
}

fn read_sequence_extension(
    r: &mut BitReader<'_>,
    seq: &mut SequenceHeader,
) -> Result<SequenceExtension> {
    let profile_and_level = r.u(8);
    let progressive_sequence = r.flag();
    let chroma_format = r.u(2);
    let horizontal_size_extension = r.u(2);
    let vertical_size_extension = r.u(2);
    let bit_rate_extension = r.u(12);
    r.marker()?;
    let vbv_buffer_size_extension = r.u(8);
    let low_delay = r.flag();
    let frame_rate_extension_n = r.u(2);
    let frame_rate_extension_d = r.u(5);

    // The extension carries the top 2 bits of each dimension.
    seq.horizontal_size = seq.horizontal_size & 0xfff | horizontal_size_extension << 12;
    seq.vertical_size = seq.vertical_size & 0xfff | vertical_size_extension << 12;

    Ok(SequenceExtension {
        profile_and_level,
        progressive_sequence,
        chroma_format,
        bit_rate_extension,
        vbv_buffer_size_extension,
        low_delay,
        frame_rate_extension_n,
        frame_rate_extension_d,
    })
}

fn read_quant_matrix_extension(r: &mut BitReader<'_>, quant: &mut QuantMatrices) {
    if r.flag() {
        quant.intra = read_quant_matrix(r);
        quant.chroma_intra = quant.intra;
    }
    if r.flag() {
        quant.non_intra = read_quant_matrix(r);
        quant.chroma_non_intra = quant.non_intra;
    }
    if r.flag() {
        quant.chroma_intra = read_quant_matrix(r);
    }
    if r.flag() {
        quant.chroma_non_intra = read_quant_matrix(r);
    }
}

/// `matrix_coefficients` of a sequence display extension (6.2.2.4), if it
/// has a colour description.
fn read_sequence_display_matrix(r: &mut BitReader<'_>) -> Option<u8> {
    r.skip(3); // video_format
    if !r.flag() {
        return None;
    }
    r.skip(16); // colour_primaries, transfer_characteristics
    Some(r.u(8) as u8)
}

fn read_picture_header(r: &mut BitReader<'_>) -> PictureHeader {
    let temporal_reference = r.u(10);
    let picture_coding_type = PictureType::from_code(r.u(3));
    let vbv_delay = r.u(16);
    let mut full_pel_forward_vector = false;
    let mut forward_f_code = 0;
    let mut full_pel_backward_vector = false;
    let mut backward_f_code = 0;
    if matches!(picture_coding_type, PictureType::P | PictureType::B) {
        full_pel_forward_vector = r.flag();
        forward_f_code = r.u(3);
    }
    if picture_coding_type == PictureType::B {
        full_pel_backward_vector = r.flag();
        backward_f_code = r.u(3);
    }
    while r.peek(1) == 1 {
        r.skip(1); // extra_bit_picture
        r.skip(8); // extra_information_picture
    }
    r.skip(1); // extra_bit_picture == 0
    PictureHeader {
        temporal_reference,
        picture_coding_type,
        vbv_delay,
        full_pel_forward_vector,
        forward_f_code,
        full_pel_backward_vector,
        backward_f_code,
    }
}

fn read_picture_coding_extension(r: &mut BitReader<'_>) -> PictureCodingExtension {
    let f_code = [[r.u(4), r.u(4)], [r.u(4), r.u(4)]];
    let ext = PictureCodingExtension {
        f_code,
        intra_dc_precision: r.u(2),
        picture_structure: PictureStructure::from_code(r.u(2)),
        top_field_first: r.flag(),
        frame_pred_frame_dct: r.flag(),
        concealment_motion_vectors: r.flag(),
        q_scale_type: r.u(1) as usize,
        intra_vlc_format: r.u(1),
        alternate_scan: r.flag(),
        repeat_first_field: r.flag(),
        chroma_420_type: r.flag(),
        progressive_frame: r.flag(),
    };
    if r.flag() {
        // composite_display_flag
        r.skip(1 + 3 + 1 + 7 + 8);
    }
    ext
}

/// Parse a full MPEG-2 elementary stream into pictures.
pub fn parse_elementary_stream(data: &[u8]) -> Result<Vec<Picture>> {
    HeaderParser::default().parse(data)
}

/// Parses a stream given in pieces, each ending where a picture does. The
/// sequence header and the quantiser matrices hold until they are sent again,
/// so what one piece says applies to the pictures of those after it.
#[derive(Default)]
pub struct HeaderParser {
    seq: Option<SequenceHeader>,
    seq_ext: Option<SequenceExtension>,
    quant: QuantMatrices,
    matrix_coefficients: Option<u8>,
}

impl HeaderParser {
    /// Slices are recorded as bit ranges rather than being decoded here: the
    /// macroblock layer is handled by a separate pass that can run per-slice.
    pub fn parse(&mut self, data: &[u8]) -> Result<Vec<Picture>> {
        let codes = find_start_codes(data);
        let mut pictures: Vec<Picture> = Vec::new();

        let mut current: Option<usize> = None;
        let mut saw_gop_header = false;
        let mut closed_gop = false;

        for sc in &codes {
            // A start code terminates whatever slice was in progress. The slices
            // after a sequence_error_code are the rest of the same picture: a
            // loss that took a picture header with it leaves nothing to resume at
            // but the next one, which ends the picture in the ordinary way.
            if let Some(index) = current {
                if let Some(last) = pictures[index].slices.last_mut() {
                    if last.data_end_bit.is_none() {
                        last.data_end_bit = Some(sc.offset * 8);
                        last.truncated = sc.code == start_code::SEQUENCE_ERROR;
                    }
                }
            }

            let mut r = BitReader::at_bit(data, sc.payload_offset * 8);

            if sc.code == start_code::SEQUENCE_HEADER {
                let (header, matrices) = read_sequence_header(&mut r)?;
                self.seq = Some(header);
                self.quant = matrices;
                self.seq_ext = None;
                self.matrix_coefficients = None;
                // A group header follows the sequence header (6.2.2), so one
                // seen before it was for a picture that has been lost.
                saw_gop_header = false;
                closed_gop = false;
            } else if sc.code == start_code::EXTENSION {
                let id = r.u(4);
                if id == extension::SEQUENCE {
                    if let Some(header) = self.seq.as_mut() {
                        self.seq_ext = Some(read_sequence_extension(&mut r, header)?);
                    }
                } else if id == extension::SEQUENCE_DISPLAY {
                    if self.seq.is_some() {
                        self.matrix_coefficients = read_sequence_display_matrix(&mut r);
                    }
                } else if id == extension::QUANT_MATRIX {
                    // Applies to the picture it follows and those after it; the
                    // ones before keep the matrices they were coded with, which value
                    // semantics give for free.
                    read_quant_matrix_extension(&mut r, &mut self.quant);
                    if let Some(index) = current {
                        pictures[index].quant = self.quant.clone();
                    }
                } else if id == extension::PICTURE_CODING {
                    if let Some(index) = current {
                        pictures[index].coding = read_picture_coding_extension(&mut r);
                        pictures[index].has_coding_extension = true;
                    }
                }
            } else if sc.code == start_code::PICTURE {
                // A transport-stream recording can begin in the middle of a GOP.
                // Pictures before the first sequence header have no dimensions or
                // coding parameters with which to decode them, so discard that
                // incomplete prefix and start at the first self-describing unit.
                let Some(sequence) = self.seq else {
                    current = None;
                    continue;
                };
                let header = read_picture_header(&mut r);
                pictures.push(Picture {
                    starts_gop: saw_gop_header,
                    closed_gop,
                    coding: PictureCodingExtension::mpeg1_default(&header),
                    has_coding_extension: false,
                    header,
                    sequence,
                    sequence_ext: self
                        .seq_ext
                        .unwrap_or_else(SequenceExtension::mpeg1_default),
                    quant: self.quant.clone(),
                    matrix_coefficients: self.matrix_coefficients,
                    slices: Vec::new(),
                });
                saw_gop_header = false;
                closed_gop = false;
                current = Some(pictures.len() - 1);
            } else if sc.code == start_code::GROUP {
                saw_gop_header = true;
                r.skip(25); // time_code
                let closed = r.flag();
                let broken_link = r.flag();
                closed_gop = closed && !broken_link;
            } else if (start_code::SLICE_MIN..=start_code::SLICE_MAX).contains(&sc.code) {
                let Some(index) = current else { continue };
                let mut vertical_position = sc.code as u32;
                if pictures[index].sequence.vertical_size > 2800 {
                    vertical_position += r.u(3) << 7; // slice_vertical_position_extension
                }
                let quantiser_scale_code = r.u(5);
                if r.peek(1) == 1 {
                    r.skip(1); // intra_slice_flag
                    r.skip(1); // intra_slice
                    r.skip(7); // reserved_bits
                    while r.peek(1) == 1 {
                        r.skip(1); // extra_bit_slice
                        r.skip(8); // extra_information_slice
                    }
                }
                r.skip(1); // extra_bit_slice == 0
                pictures[index].slices.push(Slice {
                    vertical_position,
                    quantiser_scale_code,
                    data_start_bit: r.bit_pos(),
                    data_end_bit: None,
                    truncated: false,
                });
            }
        }

        if let Some(index) = current {
            if let Some(last) = pictures[index].slices.last_mut() {
                if last.data_end_bit.is_none() {
                    last.data_end_bit = Some(data.len() * 8);
                }
            }
        }
        Ok(pictures)
    }
}
