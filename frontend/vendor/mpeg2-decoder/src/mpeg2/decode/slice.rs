//! Decoding one slice: the macroblock and block layers (H.262 6.2.4 to
//! 6.2.6), each macroblock reconstructed as it is read.
//!
//! A slice depends on nothing but its picture's headers, its own bits and the
//! frames the picture is predicted from, and writes only to its macroblock
//! row. So rows can be decoded in any order, or at the same time.

use std::ops::Range;

use super::frame::Band;
use super::idct::{idct_add, idct_put, Block};
use super::predict::{motion_type, predict, Motion, Scene, BACKWARD, FORWARD};
use super::tables::{dequantise, Coefficients, Entry, Tables, Weights, ADDRESS_ESCAPE, TABLES};
use crate::bitreader::BitReader;
use crate::mpeg2::constants::{mb_flag, PictureStructure, PictureType};
use crate::mpeg2::headers::{Picture, Slice};

/// What the slices of a picture have in common.
pub(crate) struct Context<'a> {
    pub data: &'a [u8],
    pub scene: Scene<'a>,
    pub weights: &'a Weights,
    /// Macroblocks to a row, and rows of this picture: of the frame, or of
    /// one field.
    pub columns: usize,
    pub rows: usize,
    tables: &'static Tables,
    intra: &'static Coefficients,
    scan: &'static [u8; 64],
    /// Table 7-4, as a shift.
    intra_dc_shift: u32,
    frame_pred_frame_dct: bool,
    concealment_vectors: bool,
    f_code: [[u32; 2]; 2],
}

impl<'a> Context<'a> {
    pub fn new(
        data: &'a [u8],
        picture: &Picture,
        scene: Scene<'a>,
        weights: &'a Weights,
        columns: usize,
        rows: usize,
    ) -> Self {
        let coding = &picture.coding;
        let tables = &*TABLES;
        Self {
            data,
            scene,
            weights,
            columns,
            rows,
            tables,
            intra: &tables.intra[usize::from(coding.intra_vlc_format == 1)],
            scan: &tables.scan[usize::from(coding.alternate_scan)],
            intra_dc_shift: 3 - coding.intra_dc_precision,
            frame_pred_frame_dct: coding.frame_pred_frame_dct
                && coding.picture_structure == PictureStructure::Frame,
            concealment_vectors: coding.concealment_motion_vectors,
            f_code: coding.f_code,
        }
    }
}

/// What became of a macroblock once its row has been decoded.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub(crate) enum Macroblock {
    /// No slice reached it.
    #[default]
    Missing,
    /// It was read, but there is nothing to predict it from.
    Unpredicted,
    /// Read out of a slice that broke off after it, and perhaps out of the
    /// wrong bits.
    Doubtful,
    Whole,
    /// Whole, and out of a slice that is known to be right up to where it was
    /// cut short.
    Sure,
}

impl Macroblock {
    /// Whether its samples are those that were encoded, as far as can be told.
    pub fn is_trusted(self) -> bool {
        matches!(self, Self::Whole | Self::Sure)
    }

    fn predicted(done: bool) -> Self {
        if done {
            Self::Whole
        } else {
            Self::Unpredicted
        }
    }
}

/// A slice cannot be read on from here: a code that is none, a value that is
/// not allowed, or the end of its data.
#[derive(Debug)]
pub(crate) struct Broken;

type Read<T> = Result<T, Broken>;

/// What a slice carries from one macroblock to the next.
struct State {
    scale_code: u32,
    /// DC predictors for Y, Cb and Cr.
    dc: [i32; 3],
    /// Motion vector predictors, as in [`Motion::mv`].
    predictors: [i32; 8],
    /// How the previous macroblock was predicted, which a skipped one of a B
    /// picture repeats.
    directions: u8,
}

/// Decode `slice`, which is of macroblock row `row`, into `band` and `line`.
/// A slice that breaks off leaves the macroblocks before that point, in doubt
/// unless it is known where its data ends.
pub(crate) fn decode_slice(
    context: &Context<'_>,
    slice: &Slice,
    row: usize,
    band: &mut Band<'_>,
    line: &mut [Macroblock],
    block: &mut Block,
) -> Read<()> {
    let mut decoded = 0..0;
    let target = Target { row, band, line };
    let result = macroblocks(context, slice, target, block, &mut decoded);
    let whole = line[decoded].iter_mut();
    for mb in whole.filter(|mb| **mb == Macroblock::Whole) {
        if slice.truncated {
            *mb = Macroblock::Sure;
        } else if result.is_err() {
            *mb = Macroblock::Doubtful;
        }
    }
    result
}

/// The macroblock row that a slice is decoded into.
struct Target<'a, 'b> {
    row: usize,
    band: &'a mut Band<'b>,
    line: &'a mut [Macroblock],
}

/// The macroblocks of [`decode_slice`], which are noted in `decoded`.
#[inline(always)]
fn macroblocks(
    context: &Context<'_>,
    slice: &Slice,
    target: Target<'_, '_>,
    block: &mut Block,
    decoded: &mut Range<usize>,
) -> Read<()> {
    let Target { row, band, line } = target;
    let end = slice.data_end_bit.unwrap_or(context.data.len() * 8);
    let mut r = BitReader::at_bit(context.data, slice.data_start_bit);
    let mut state = State {
        scale_code: slice.quantiser_scale_code,
        dc: [context.dc_reset(); 3],
        predictors: [0; 8],
        directions: 0,
    };
    // The first increment counts from the left edge. What it passes over
    // belongs to other slices.
    let Some(increment) = address_increment(context.tables, &mut r)? else {
        return Ok(());
    };
    let mut column = increment - 1;
    loop {
        // Every macroblock takes at least one bit.
        if r.bit_pos() >= end || column >= context.columns {
            return Err(Broken);
        }
        let read = macroblock(context, &mut r, &mut state, column, row, band, block);
        let macroblock = match read {
            // Past the end it was read out of what follows the slice as much
            // as out of its own bits.
            Ok(macroblock) if r.bit_pos() <= end => macroblock,
            _ => {
                *block = Block::EMPTY;
                line[column] = Macroblock::Missing;
                return Err(Broken);
            }
        };
        line[column] = macroblock;
        if decoded.start == decoded.end {
            decoded.start = column;
        }
        decoded.end = column + 1;
        let Some(increment) = address_increment(context.tables, &mut r)? else {
            return Ok(());
        };
        if r.bit_pos() >= end || column + increment >= context.columns {
            return Err(Broken);
        }
        if increment > 1 {
            let motion = context.skip(&mut state)?;
            for column in column + 1..column + increment {
                let done = predict(&context.scene, &motion, column, row, band);
                line[column] = Macroblock::predicted(done);
            }
            decoded.end = column + increment;
        }
        column += increment;
    }
}

impl Context<'_> {
    fn dc_reset(&self) -> i32 {
        1 << (10 - self.intra_dc_shift)
    }

    /// How the macroblocks skipped after the previous one are predicted
    /// (7.6.6).
    #[inline(always)]
    fn skip(&self, state: &mut State) -> Read<Motion> {
        state.dc = [self.dc_reset(); 3];
        let parity = self.scene.parity;
        match self.scene.picture_type {
            PictureType::P => {
                state.predictors = [0; 8];
                Ok(Motion::plain(parity, FORWARD, [0; 8]))
            }
            PictureType::B if state.directions != 0 => Ok(Motion::plain(
                parity,
                state.directions,
                state.predictors.map(|component| component as i16),
            )),
            _ => Err(Broken),
        }
    }
}

/// `macroblock_address_increment`, or `None` where the slice ends: 23 zero
/// bits follow a macroblock only there (6.2.4).
#[inline(always)]
fn address_increment(tables: &Tables, r: &mut BitReader<'_>) -> Read<Option<usize>> {
    let mut increment = 0;
    loop {
        r.ensure(23);
        let Some((value, length)) = tables.address.find(r.window()) else {
            return if increment == 0 && r.window() >> 41 == 0 {
                Ok(None)
            } else {
                Err(Broken)
            };
        };
        r.consume(length);
        if value != ADDRESS_ESCAPE {
            return Ok(Some(increment + value as usize));
        }
        increment += 33;
    }
}

/// The macroblock at `column`, from after its address.
#[inline(always)]
fn macroblock(
    context: &Context<'_>,
    r: &mut BitReader<'_>,
    state: &mut State,
    column: usize,
    row: usize,
    band: &mut Band<'_>,
    block: &mut Block,
) -> Read<Macroblock> {
    let scene = &context.scene;
    let tables = context.tables;
    let frame = scene.parity.is_none();
    r.ensure(20);
    let kind = match scene.picture_type {
        PictureType::I => &tables.kind[0],
        PictureType::P => &tables.kind[1],
        _ => &tables.kind[2],
    };
    let (flags, length) = kind.find(r.window()).ok_or(Broken)?;
    r.consume(length);
    let intra = flags & mb_flag::INTRA != 0;
    let directions = flags as u8 & (FORWARD | BACKWARD);

    let kind = if directions != 0 && !context.frame_pred_frame_dct {
        r.take(2) as u8
    } else if frame {
        // Inferred with frame_pred_frame_dct, and the format of a
        // concealment vector (7.6.3.9).
        motion_type::FRAME_OR_16X8
    } else {
        motion_type::FIELD
    };
    let field_dct = frame
        && !context.frame_pred_frame_dct
        && flags & (mb_flag::INTRA | mb_flag::PATTERN) != 0
        && r.take(1) != 0;
    if flags & mb_flag::QUANT != 0 {
        state.scale_code = r.take(5);
    }

    if intra {
        if context.concealment_vectors {
            motion_vectors(context, r, state, FORWARD, kind)?;
            r.ensure(1);
            r.consume(1); // marker_bit
        } else {
            state.predictors = [0; 8];
        }
        state.directions = 0;
        let weights = context.weights.of(true, state.scale_code);
        for index in 0..6 {
            intra_block(context, r, state, index, weights, block)?;
            let (component, at, stride) = place(band, column, index, field_dct);
            idct_put(block, band.planes[component], at, stride);
        }
        return Ok(Macroblock::Whole);
    }

    let motion = if directions != 0 {
        motion_vectors(context, r, state, directions, kind)?
    } else {
        // Coded without a vector, which only P pictures have (7.6.3.5).
        state.predictors = [0; 8];
        Motion::plain(scene.parity, FORWARD, [0; 8])
    };
    state.directions = directions;
    state.dc = [context.dc_reset(); 3];
    let mut pattern = 0;
    if flags & mb_flag::PATTERN != 0 {
        r.ensure(9);
        let (value, length) = tables.pattern.find(r.window()).ok_or(Broken)?;
        r.consume(length);
        pattern = value;
    }
    // Even when it cannot be predicted its blocks are read, so that the slice
    // stays in step.
    let done = predict(scene, &motion, column, row, band);
    if pattern != 0 {
        let weights = context.weights.of(false, state.scale_code);
        // One pass for each coded block and none for the others: how many there
        // are is easier for a processor to foresee than which ones.
        let mut left = (pattern as u32) << 26;
        while left != 0 {
            let index = left.leading_zeros() as usize;
            left &= !(0x8000_0000 >> index);
            non_intra_block(context, r, weights, block)?;
            let (component, at, stride) = place(band, column, index, field_dct);
            idct_add(block, band.planes[component], at, stride);
        }
    }
    Ok(Macroblock::predicted(done))
}

/// The plane block `index` is in, where it starts and how far apart its lines
/// are. Field DCT (6.3.17.1) puts the lines of each field in their own luma
/// blocks: blocks 0 and 1 hold the top field, 2 and 3 the bottom one.
#[inline(always)]
fn place(band: &Band<'_>, column: usize, index: usize, field_dct: bool) -> (usize, usize, usize) {
    if index >= 4 {
        let component = index - 3;
        return (
            component,
            band.origin(component, column),
            band.stride[component],
        );
    }
    let stride = band.stride[0];
    let at = band.origin(0, column) + (index & 1) * 8;
    if field_dct {
        (0, at + (index >> 1) * stride, stride * 2)
    } else {
        (0, at + (index >> 1) * 8 * stride, stride)
    }
}

/// `motion_vectors()` for each of `directions` (6.2.5.2, 7.6.3).
#[inline(always)]
fn motion_vectors(
    context: &Context<'_>,
    r: &mut BitReader<'_>,
    state: &mut State,
    directions: u8,
    kind: u8,
) -> Read<Motion> {
    let frame = context.scene.parity.is_none();
    let dual_prime = kind == motion_type::DUAL_PRIME;
    // Tables 6-17 and 6-18.
    let two = kind
        == if frame {
            motion_type::FIELD
        } else {
            motion_type::FRAME_OR_16X8
        };
    if kind == 0 {
        return Err(Broken);
    }
    let field_format = !(frame && kind == motion_type::FRAME_OR_16X8);
    let mut motion = Motion {
        directions,
        motion_type: kind,
        ..Motion::default()
    };
    for s in 0..2 {
        if directions & [FORWARD, BACKWARD][s] == 0 {
            continue;
        }
        for v in 0..if two { 2 } else { 1 } {
            // At most a bit for the field, and for each component a code of 11
            // bits, 8 of residual and 2 of `dmvector`.
            r.ensure(43);
            if field_format && !dual_prime {
                motion.field_select[v * 2 + s] = r.take(1) as u8;
            }
            for t in 0..2 {
                let at = v * 4 + s * 2 + t;
                let delta = motion_delta(context, r, context.f_code[s][t])?;
                // The predictors count in lines of the frame, a field vector
                // in a frame picture in lines of the field (7.6.3.1).
                let halved = u32::from(t == 1 && frame && field_format);
                let vector = wrap(
                    (state.predictors[at] >> halved) + delta,
                    context.f_code[s][t],
                );
                state.predictors[at] = vector << halved;
                motion.mv[at] = vector as i16;
                if dual_prime {
                    let (value, length) = context.tables.dmvector.find(r.window()).ok_or(Broken)?;
                    r.consume(length);
                    motion.dmvector[t] = value as i8;
                }
            }
        }
        if !two {
            // Table 7-23: a lone vector is the predictor of both.
            state.predictors[4 + s * 2] = state.predictors[s * 2];
            state.predictors[5 + s * 2] = state.predictors[1 + s * 2];
        }
    }
    Ok(motion)
}

/// `motion_code` and `motion_residual` of one component (7.6.3.1), at most 19
/// bits, which `r` must hold.
#[inline(always)]
fn motion_delta(context: &Context<'_>, r: &mut BitReader<'_>, f_code: u32) -> Read<i32> {
    // The largest f_code of any level is 9; 15 says there are no vectors.
    if !(1..=9).contains(&f_code) {
        return Err(Broken);
    }
    let (code, length) = context.tables.motion.find(r.window()).ok_or(Broken)?;
    r.consume(length);
    // Whether a component changes, and which way, cannot be foreseen, so
    // neither can a branch on it.
    let r_size = if code == 0 { 0 } else { f_code - 1 };
    let magnitude = ((code.abs() - 1) << r_size) + r.take(r_size) as i32 + 1;
    Ok(magnitude * code.signum())
}

/// Bring a vector component into the range of `f_code`, [-16f, 16f).
#[inline(always)]
fn wrap(vector: i32, f_code: u32) -> i32 {
    let unused = 32 - 4 - f_code;
    vector << unused >> unused
}

#[inline(always)]
fn intra_block(
    context: &Context<'_>,
    r: &mut BitReader<'_>,
    state: &mut State,
    index: usize,
    weights: &[u16; 64],
    block: &mut Block,
) -> Read<()> {
    let component = index.saturating_sub(3);
    r.ensure(21);
    let (size, length) = context.tables.dc_size[usize::from(component != 0)]
        .find(r.window())
        .ok_or(Broken)?;
    r.consume(length);
    let bits = r.take(size as u32) as i32;
    // Without a leading one it is negative (7.2.1).
    let negative = 2 * bits < 1 << size;
    state.dc[component] += bits - if negative { (1 << size) - 1 } else { 0 };
    // A predictor out of its range, which only damage causes, saturates here
    // and is not let run away.
    let dc = &mut state.dc[component];
    *dc = (*dc).clamp(-4096, 4095);
    block.put(0, (*dc << context.intra_dc_shift).clamp(-2048, 2047));
    r.refill();
    coefficients(r, context.intra, true, weights, context.scan, 0, block)
}

#[inline(always)]
fn non_intra_block(
    context: &Context<'_>,
    r: &mut BitReader<'_>,
    weights: &[u16; 64],
    block: &mut Block,
) -> Read<()> {
    // The first coefficient has a code of its own for run 0 and level 1: `1`
    // instead of `11`, which leaves `10` free to be a coefficient there and
    // the end of the block everywhere else (Table B.14, note 2).
    // Read as `11` there, it is a code like any other.
    r.refill();
    r.double_one();
    coefficients(
        r,
        &context.tables.non_intra,
        false,
        weights,
        context.scan,
        u32::MAX,
        block,
    )
}

/// Run and level codes up to the end of the block, the last coefficient so
/// far being at `position` of the scan.
#[inline(always)]
fn coefficients(
    r: &mut BitReader<'_>,
    table: &Coefficients,
    intra: bool,
    weights: &[u16; 64],
    scan: &[u8; 64],
    mut position: u32,
    block: &mut Block,
) -> Read<()> {
    let mut bits = *r;
    let result = 'block: loop {
        // An escape is 24 bits and the longest other entry 17. Two fit into what
        // a refill leaves, and refilling whether it is needed or not costs less
        // than a branch nobody can foresee.
        for _ in 0..2 {
            let mut entry = table.short(bits.window());
            let mut factor = entry.factor();
            let mut next = position.wrapping_add(entry.step());
            bits.consume(entry.length());
            if next > 63 {
                match entry.step() {
                    Entry::END => break 'block Ok(()),
                    Entry::ESCAPE => {
                        let run = bits.take(6);
                        let level = (bits.take(12) << 20) as i32 >> 20;
                        factor = 2 * level + if intra { 0 } else { level.signum() };
                        next = position.wrapping_add(run + 1);
                    }
                    Entry::LONG => {
                        let Some(long) = table.long(bits.window()) else {
                            break 'block Err(Broken);
                        };
                        entry = long;
                        bits.consume(entry.length());
                        factor = entry.factor();
                        next = position.wrapping_add(entry.step());
                    }
                    _ => {}
                }
                if next > 63 {
                    break 'block Err(Broken);
                }
            }
            position = next;
            let at = position as usize & 63;
            block.put(scan[at], dequantise(factor, weights[at]));
            if entry.is_last() {
                break 'block Ok(());
            }
        }
        bits.refill();
    };
    *r = bits;
    result
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::mpeg2::constants::QUANTISER_SCALE;
    use crate::mpeg2::decode::frame::{testing, FrameBuffer};
    use crate::mpeg2::decode::predict::References;
    use crate::mpeg2::headers::parse_elementary_stream;

    /// Six blocks of a zero DC difference (`100` for luma, `00` for chroma)
    /// and an end of block (`10`).
    const BLANK: &str = "10010 10010 10010 10010 0010 0010";
    /// A zero motion vector component.
    const ZERO: &str = "1";
    /// A component of one half sample, for an `f_code` of 1.
    const ONE: &str = "010";
    /// What the samples hold before a slice is decoded.
    const UNTOUCHED: u8 = 7;
    const COLUMNS: usize = testing::WIDTH / 16;
    use Macroblock::{Doubtful, Missing, Sure, Unpredicted, Whole};

    /// A frame picture of `kind` with nothing but defaults for the
    /// macroblock layer.
    fn picture(kind: PictureType) -> Picture {
        let data = include_bytes!("../../../testdata/i_only.m2v");
        let mut picture = parse_elementary_stream(data).expect("parses").remove(0);
        picture.header.picture_coding_type = kind;
        picture.coding.f_code = [[1; 2]; 2];
        picture.coding.frame_pred_frame_dct = true;
        picture.coding.concealment_motion_vectors = false;
        picture.coding.intra_vlc_format = 0;
        picture.coding.intra_dc_precision = 0;
        picture
    }

    /// `text` as bits, followed by the zeros of the next start code.
    fn bytes(text: &str) -> (Vec<u8>, usize) {
        let bits: Vec<u8> = text.bytes().filter(|b| *b != b' ').collect();
        let mut data = vec![0; bits.len().div_ceil(8) + 8];
        for (at, _) in bits.iter().enumerate().filter(|(_, bit)| **bit == b'1') {
            data[at / 8] |= 0x80 >> (at % 8);
        }
        (data, bits.len())
    }

    struct Decoded {
        result: Read<()>,
        line: [Macroblock; COLUMNS],
        frame: FrameBuffer,
    }

    impl Decoded {
        /// The first sample of each macroblock.
        fn corners(&self) -> [u8; COLUMNS] {
            std::array::from_fn(|column| self.frame.planes[0][column * 16])
        }
    }

    /// Decode a slice of the first row out of `text`, which it ends at `end`
    /// of or at the end of.
    fn decode(
        picture: &Picture,
        reference: Option<&FrameBuffer>,
        text: &str,
        end: Option<usize>,
    ) -> Decoded {
        decode_marked(picture, reference, text, end, false)
    }

    fn decode_marked(
        picture: &Picture,
        reference: Option<&FrameBuffer>,
        text: &str,
        end: Option<usize>,
        truncated: bool,
    ) -> Decoded {
        let (data, length) = bytes(text);
        let slice = Slice {
            vertical_position: 1,
            quantiser_scale_code: 1,
            data_start_bit: 0,
            data_end_bit: Some(end.unwrap_or(length + 23)),
            truncated,
        };
        let mut weights = Weights::new();
        weights.update([&[16; 64], &[16; 64]], &QUANTISER_SCALE[0], false);
        let scene = Scene {
            picture_type: picture.header.picture_coding_type,
            parity: None,
            top_field_first: true,
            references: References {
                past: reference,
                future: reference,
                first_field: None,
            },
        };
        let context = Context::new(&data, picture, scene, &weights, COLUMNS, 4);
        let mut frame = testing::frame(|_, _, _| UNTOUCHED);
        let mut line = [Macroblock::default(); COLUMNS];
        let mut block = Block::EMPTY;
        let mut band = frame.bands(None).next().expect("a row");
        let result = decode_slice(&context, &slice, 0, &mut band, &mut line, &mut block);
        assert!(block.values == [0; 64] && block.positions == 0 && block.parity == 0);
        Decoded {
            result,
            line,
            frame,
        }
    }

    /// Luma that rises by two from one column to the next.
    fn slope() -> FrameBuffer {
        testing::frame(|_, x, _| 2 * x as u8)
    }

    #[test]
    fn macroblocks_in_front_of_the_first_one_are_left_alone() {
        let text = format!("011 1 {BLANK} 1 1 {BLANK}");
        let decoded = decode(&picture(PictureType::I), None, &text, None);
        assert!(decoded.result.is_ok());
        assert_eq!(decoded.line, [Missing, Whole, Whole, Missing]);
        assert_eq!(decoded.corners(), [UNTOUCHED, 128, 128, UNTOUCHED]);
    }

    #[test]
    fn a_slice_breaks_off_at_the_end_of_its_row() {
        let text = format!("1 1 {BLANK}").repeat(COLUMNS + 1);
        let decoded = decode(&picture(PictureType::I), None, &text, None);
        assert!(decoded.result.is_err());
        assert_eq!(decoded.line, [Doubtful; COLUMNS]);
        // The row below is still what it was.
        assert_eq!(decoded.frame.planes[0][16 * testing::WIDTH], UNTOUCHED);
    }

    /// The bits after the end of a slice may well look like more of it, as
    /// where data was lost.
    #[test]
    fn a_macroblock_that_reaches_past_the_end_of_the_slice_is_not_whole() {
        let one = format!("1 1 {BLANK}");
        let length = bytes(&one).1;
        let text = one.repeat(3);
        for (end, line) in [
            (2 * length + 1, [Doubtful, Doubtful, Missing, Missing]),
            (2 * length - 1, [Doubtful, Missing, Missing, Missing]),
        ] {
            let decoded = decode(&picture(PictureType::I), None, &text, Some(end));
            assert!(decoded.result.is_err());
            assert_eq!(decoded.line, line, "ending at bit {end}");
        }
    }

    /// Another slice may have had that macroblock right.
    #[test]
    fn a_slice_that_ends_in_front_of_a_macroblock_leaves_it_alone() {
        let text = format!("1 1 {BLANK}").repeat(2);
        for (end, blank) in [(1, 0), (bytes(&text).1 / 2 + 1, 1)] {
            let decoded = decode(&picture(PictureType::I), None, &text, Some(end));
            assert!(decoded.result.is_err());
            let corners = decoded.corners();
            let touched = corners.iter().filter(|corner| **corner != UNTOUCHED);
            assert_eq!(touched.count(), blank, "ending at bit {end}");
        }
    }

    /// Skipped macroblocks lie between two that are coded (6.3.17). Without the
    /// second, the bits that skip them are none.
    #[test]
    fn a_slice_that_ends_after_an_address_skips_nothing() {
        // The second is skipped, and the third is not there.
        let text = format!("1 001 {ZERO} {ZERO} 011");
        let picture = picture(PictureType::P);
        let decoded = decode(&picture, Some(&slope()), &text, Some(bytes(&text).1));
        assert!(decoded.result.is_err());
        assert_eq!(decoded.line, [Doubtful, Missing, Missing, Missing]);
        assert_eq!(decoded.corners()[1], UNTOUCHED);
    }

    /// Where a loss is marked, what is in front of it is right.
    #[test]
    fn a_slice_marked_as_cut_short_leaves_no_doubt() {
        let text = format!("1 1 {BLANK}").repeat(2);
        let picture = picture(PictureType::I);
        let decoded = decode_marked(&picture, None, &text, Some(bytes(&text).1 - 1), true);
        assert!(decoded.result.is_err());
        assert_eq!(decoded.line, [Sure, Missing, Missing, Missing]);
    }

    /// Skipped macroblocks are as good as the ones around them.
    #[test]
    fn skipped_macroblocks_share_the_doubt_about_their_slice() {
        // The second and third are skipped, and the fourth is of no type.
        let text = format!("1 001 {ZERO} {ZERO} 010 000000");
        let picture = picture(PictureType::P);
        for (truncated, read) in [(false, Doubtful), (true, Sure)] {
            let decoded = decode_marked(&picture, Some(&slope()), &text, None, truncated);
            assert!(decoded.result.is_err());
            assert_eq!(decoded.line, [read, read, read, Missing]);
        }
    }

    #[test]
    fn a_code_that_is_none_breaks_the_slice() {
        let text = format!("1 1 {BLANK} 1 1 10010 100 000000 000000 1");
        let decoded = decode(&picture(PictureType::I), None, &text, None);
        assert!(decoded.result.is_err());
        assert_eq!(decoded.line, [Doubtful, Missing, Missing, Missing]);
    }

    /// A block has 64 coefficients, also when the end comes right after one
    /// too many.
    #[test]
    fn a_coefficient_past_the_last_breaks_the_slice() {
        // Escaped, with levels of 1, runs of 31 and 30 fill the block after
        // the DC. The shortest coefficient is read together with the end.
        let run = "000001 011111 000000000001";
        for (last, whole) in [("", true), ("110", false)] {
            let rest = "10010 10010 10010 0010 0010";
            let runs = format!("{run} 000001 011110 000000000001");
            let text = format!("1 1 100 {runs} {last} 10 {rest}");
            let decoded = decode(&picture(PictureType::I), None, &text, None);
            assert_eq!(decoded.result.is_ok(), whole, "{last}");
        }
    }

    /// 7.2.1: the DC is predicted from the block before, starts from the
    /// middle of the range and counts in steps of `intra_dc_precision`.
    #[test]
    fn dc_differences_add_up() {
        // A size of 3 is `101` for luma, and 4 is `100` in three bits.
        let up = "101 100 10 10010 10010 10010 0010 0010";
        let text = format!("1 1 {up} 1 1 {up}");
        for (precision, corners) in [(0, [132, 136]), (1, [130, 132]), (2, [129, 130])] {
            let mut picture = picture(PictureType::I);
            picture.coding.intra_dc_precision = precision;
            let decoded = decode(&picture, None, &text, None);
            assert!(decoded.result.is_ok());
            assert_eq!(decoded.corners()[..2], corners, "precision {precision}");
        }
    }

    /// 7.2.1: a difference that does not start with a one is negative.
    #[test]
    fn dc_differences_go_down_as_well() {
        let down = "101 011 10 10010 10010 10010 0010 0010";
        // The second starts from the last luma block of the first.
        let text = format!("1 1 {down} 1 1 {down}");
        let decoded = decode(&picture(PictureType::I), None, &text, None);
        assert!(decoded.result.is_ok());
        assert_eq!(decoded.corners()[..2], [124, 120]);
    }

    /// 7.2.2.1 and Table B.14: at the start of a block that is not intra, `1`
    /// is a run of 0 and a level of 1, and `coded_block_pattern` says which
    /// blocks follow. With a scale of 62 its coefficient is 93, which adds 12
    /// to every sample.
    #[test]
    fn coded_blocks_are_added_where_the_pattern_says() {
        const UP: &str = "10 10";
        const DOWN: &str = "11 10";
        // A level of 8, a code of [`Coefficients::long`]: 527, or 66 a sample.
        const FAR_UP: &str = "0000000111010 10";
        let all = [UP, DOWN, DOWN, UP, FAR_UP, DOWN].concat();
        for (pattern, blocks, expected) in [
            ("001100", all, [112, 88, 88, 112, 166, 88]),
            (
                "001110",
                [FAR_UP, DOWN].concat(),
                [166, 100, 100, 88, 100, 100],
            ),
            ("01011", UP.to_owned(), [100, 100, 100, 100, 100, 112]),
        ] {
            let reference = testing::frame(|_, _, _| 100);
            // The macroblock after it shows that nothing is left unread.
            let text = format!("1 00001 11111 {pattern} {blocks} 1 001 {ZERO} {ZERO}");
            let decoded = decode(&picture(PictureType::P), Some(&reference), &text, None);
            assert!(decoded.result.is_ok(), "{pattern}");
            assert_eq!(decoded.line, [Whole, Whole, Missing, Missing], "{pattern}");
            let [luma, cb, cr] = &decoded.frame.planes;
            let below = 8 * testing::WIDTH;
            let samples = [luma[0], luma[8], luma[below], luma[below + 8], cb[0], cr[0]];
            assert_eq!(samples, expected, "{pattern}");
        }
    }

    /// Nothing between the type of an intra macroblock and its vector says
    /// how the vector is to be read: motion types are sent only with the
    /// motion of a predicted macroblock (6.2.5.1), and the one concealment
    /// vector is in the format of the picture (7.6.3.9).
    #[test]
    fn a_concealment_vector_comes_without_a_motion_type() {
        let mut picture = picture(PictureType::I);
        picture.coding.frame_pred_frame_dct = false;
        picture.coding.concealment_motion_vectors = true;
        let text = format!("1 1 0 {ONE} {ZERO} 1 {BLANK}").repeat(2);
        let decoded = decode(&picture, None, &text, None);
        assert!(decoded.result.is_ok());
        assert_eq!(decoded.line, [Whole, Whole, Missing, Missing]);
    }

    /// 7.6.3.1 and 7.6.6.2: a vector is coded as the difference to the one
    /// before, and a skipped macroblock of a P picture has none and resets it.
    #[test]
    fn vectors_add_up_until_a_macroblock_is_skipped() {
        let coded = format!("1 001 {ONE} {ZERO}");
        // The third is skipped.
        let text = format!("{coded} {coded} 011 001 {ONE} {ZERO}");
        let decoded = decode(&picture(PictureType::P), Some(&slope()), &text, None);
        assert!(decoded.result.is_ok());
        assert_eq!(decoded.line, [Whole; COLUMNS]);
        assert_eq!(decoded.corners(), [1, 32 + 2, 64, 96 + 1]);
    }

    /// 7.6.6.4: a skipped macroblock of a B picture is predicted as the one
    /// before it, so there has to be a prediction to repeat.
    #[test]
    fn a_skipped_b_macroblock_repeats_the_prediction_before_it() {
        let predicted = format!("1 0010 {ONE} {ZERO}");
        let text = format!("{predicted} 011 0010 {ZERO} {ZERO}");
        let decoded = decode(&picture(PictureType::B), Some(&slope()), &text, None);
        assert!(decoded.result.is_ok());
        assert_eq!(decoded.corners(), [1, 32 + 1, 64 + 1, UNTOUCHED]);

        let text = format!("1 00011 {BLANK} 011 0010 {ZERO} {ZERO}");
        let decoded = decode(&picture(PictureType::B), Some(&slope()), &text, None);
        assert!(decoded.result.is_err());
        assert_eq!(decoded.line, [Doubtful, Missing, Missing, Missing]);
    }

    /// A slice whose reference is absent is read to its end all the same.
    #[test]
    fn prediction_without_a_reference_leaves_the_slice_in_step() {
        let text = format!("1 001 {ZERO} {ZERO} 1 00011 {BLANK}");
        let decoded = decode(&picture(PictureType::P), None, &text, None);
        assert!(decoded.result.is_ok());
        assert_eq!(decoded.line, [Unpredicted, Whole, Missing, Missing]);
    }
}
