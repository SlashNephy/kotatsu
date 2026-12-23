//! The decoder on the checked-in fixtures: golden output, and damaged input
//! that must decode without panicking.

use std::collections::HashSet;

use kotatsu_mpeg2_decoder::mpeg2::constants::{PictureStructure, PictureType};
use kotatsu_mpeg2_decoder::mpeg2::decode::{DecodedFrame, Decoder, DisplayOrder};
use kotatsu_mpeg2_decoder::mpeg2::headers::{parse_elementary_stream, Picture, Slice};
use kotatsu_mpeg2_decoder::{ShownFrame, VideoDecoder};

fn read_fixture(name: &str) -> Vec<u8> {
    std::fs::read(format!("{}/testdata/{name}", env!("CARGO_MANIFEST_DIR")))
        .expect("fixture is readable")
}

/// FNV-1a, so a golden test can pin the output without a checked-in blob.
fn fnv1a(data: &[u8]) -> u64 {
    data.iter().fold(0xcbf2_9ce4_8422_2325, |hash, &byte| {
        (hash ^ u64::from(byte)).wrapping_mul(0x0000_0100_0000_01b3)
    })
}

/// Frames output and FNV-1a of their visible Y, Cb and Cr samples, in
/// display order. The values were taken from a decode within 1 of the
/// reference decoder's on every sample (`conformance.mjs` in
/// `frontend/bench/mpeg2-decoder` compares the two); they pin the output so
/// that any change to it has to be explained.
const GOLDEN: [(&str, usize, u64); 7] = [
    ("altscan.m2v", 8, 0x48e4_4ac3_ec63_bffc),
    ("escape.m2v", 6, 0x5652_e359_e560_01ce),
    ("hd1080i.m2v", 15, 0x5ab7_6c37_0587_67d8),
    ("i_only.m2v", 3, 0xf582_7121_55c2_9a8a),
    ("ibbp.m2v", 15, 0x9358_2b61_167e_ea31),
    ("ip.m2v", 10, 0xeb78_cfb6_bddd_55e9),
    ("open_gop_leading_bb.m2v", 46, 0x982f_4e96_12da_6644),
];

/// Visible samples of a frame, plane after plane.
fn samples(frame: &DecodedFrame) -> Vec<u8> {
    let mut out = Vec::new();
    for component in 0..3 {
        let plane = frame.plane(component);
        for y in 0..plane.height {
            out.extend_from_slice(plane.row(y));
        }
    }
    out
}

/// Every frame of `data`, given in packets of `size` bytes.
fn shown_frames(decoder: &mut VideoDecoder, data: &[u8], size: usize) -> Vec<ShownFrame> {
    let mut frames = Vec::new();
    for packet in data.chunks(size) {
        decoder.push(packet, None);
        frames.extend(std::iter::from_fn(|| decoder.next_frame()));
    }
    decoder.finish();
    frames.extend(std::iter::from_fn(|| decoder.next_frame()));
    frames
}

/// Decode `data` in packets of `size` bytes, checking every frame's shape.
fn decode_stream(data: &[u8], size: usize) -> (usize, Vec<u8>) {
    let frames = shown_frames(&mut VideoDecoder::default(), data, size);
    let mut all = Vec::new();
    for shown in &frames {
        let frame = &shown.frame;
        let (width, height) = frame.size();
        let (coded_width, coded_height) = frame.coded_size();
        assert!(width <= coded_width && height <= coded_height);
        let luma = frame.plane(0);
        assert_eq!((luma.width, luma.height), (width, height));
        let chroma = frame.plane(1);
        assert_eq!(
            (chroma.width, chroma.height),
            (width.div_ceil(2), height.div_ceil(2))
        );
        assert!(frame.info().concealed_macroblocks <= frame.info().macroblocks);
        all.extend_from_slice(&samples(frame));
    }
    (frames.len(), all)
}

#[test]
fn decodes_every_fixture_to_the_expected_frames() {
    let mut mismatches = Vec::new();
    for &(name, frames, hash) in &GOLDEN {
        let (count, all) = decode_stream(&read_fixture(name), 1 << 20);
        let actual = (name, count, fnv1a(&all));
        if actual != (name, frames, hash) {
            mismatches.push(format!("(\"{name}\", {count}, 0x{:016x})", actual.2));
        }
    }
    assert!(
        mismatches.is_empty(),
        "golden mismatch:\n{}",
        mismatches.join("\n")
    );
}

#[test]
fn packet_size_does_not_change_the_output() {
    let data = read_fixture("ibbp.m2v");
    let whole = decode_stream(&data, data.len());
    for chunk in [1, 7, 188, 4096] {
        assert_eq!(decode_stream(&data, chunk), whole, "packets of {chunk}");
    }
}

/// Macroblock rows depend on nothing of each other.
#[test]
fn the_order_of_the_rows_does_not_change_the_output() {
    for name in ["ip.m2v", "hd1080i.m2v"] {
        let data = read_fixture(name);
        let decode = |reversed: bool| -> Vec<Vec<u8>> {
            let mut decoder = Decoder::new();
            let pictures = parse_elementary_stream(&data).expect("the fixture parses");
            let decode = |mut picture: Picture| {
                if reversed {
                    picture.slices.reverse();
                }
                let frame = decoder.decode_frame(&data, &picture, None);
                samples(&frame.expect("a frame"))
            };
            pictures.into_iter().map(decode).collect()
        };
        assert!(decode(true) == decode(false), "{name}");
    }
}

/// A small deterministic generator, so that failures reproduce.
struct Random(u64);

impl Random {
    fn next(&mut self) -> u64 {
        self.0 ^= self.0 << 13;
        self.0 ^= self.0 >> 7;
        self.0 ^= self.0 << 17;
        self.0
    }

    fn below(&mut self, bound: usize) -> usize {
        (self.next() % bound as u64) as usize
    }
}

#[test]
fn truncated_streams_decode_without_panicking() {
    for (name, ..) in GOLDEN {
        let data = read_fixture(name);
        for step in 1..24 {
            let cut = data.len() * step / 24 + step;
            decode_stream(&data[..cut.min(data.len())], 1 << 16);
        }
    }
}

#[test]
fn corrupted_streams_decode_without_panicking() {
    let mut random = Random(0x9e37_79b9_7f4a_7c15);
    for (name, ..) in GOLDEN {
        let data = read_fixture(name);
        for round in 0..12 {
            let mut damaged = data.clone();
            // From a few bytes to one in a hundred.
            let count = 4 + round * damaged.len() / 1200;
            for _ in 0..count {
                let at = random.below(damaged.len());
                damaged[at] = random.next() as u8;
            }
            // Cut a few holes as well, as lost transport packets leave.
            for _ in 0..round {
                let at = random.below(damaged.len());
                let end = (at + random.below(400)).min(damaged.len());
                damaged.drain(at..end);
            }
            decode_stream(&damaged, 1 << 16);
        }
    }
}

#[test]
fn pictures_without_their_references_are_concealed() {
    let data = read_fixture("ibbp.m2v");
    let pictures = parse_elementary_stream(&data).expect("parses");
    let p = pictures
        .iter()
        .find(|picture| picture.header.picture_coding_type == PictureType::P)
        .expect("has a P picture");
    let b = pictures
        .iter()
        .find(|picture| picture.header.picture_coding_type == PictureType::B)
        .expect("has a B picture");

    let mut decoder = Decoder::new();
    let frame = decoder.decode_frame(&data, b, None).expect("decodes");
    assert!(frame.info().missing_reference);
    assert!(frame.info().concealed_macroblocks > 0);
    // A B frame never becomes a reference.
    assert_eq!(decoder.references(), 0);

    let frame = decoder.decode_frame(&data, p, None).expect("decodes");
    assert!(frame.info().missing_reference);
    assert!(frame.info().concealed_macroblocks > 0);
    assert_eq!(decoder.references(), 1);

    decoder.reset();
    assert_eq!(decoder.references(), 0);
}

#[test]
fn a_field_without_its_second_field_conceals_the_other_one() {
    let data = read_fixture("i_only.m2v");
    let pictures = parse_elementary_stream(&data).expect("parses");
    // A frame picture's slices read as a top field: valid syntax, the wrong
    // picture, which is all this needs.
    let mut field = pictures[0].clone();
    field.coding.picture_structure = PictureStructure::TopField;
    field.sequence_ext.progressive_sequence = false;
    let mut decoder = Decoder::new();
    let frame = decoder.decode_frame(&data, &field, None).expect("decodes");
    let info = frame.info();
    assert!(info.missing_field);
    assert!(info.concealed_macroblocks >= info.macroblocks / 2);

    // A second field of the same parity cannot complete the frame.
    assert!(decoder.decode_frame(&data, &field, Some(&field)).is_err());
    // Nor can anything complete a frame picture.
    assert!(decoder
        .decode_frame(&data, &pictures[0], Some(&field))
        .is_err());
}

/// `data` with the slice at `slice` of `picture` cut at byte `cut`: the rest of
/// its bytes replaced by a `sequence_error_code`, as a reader that lost the
/// transport packets after `cut` marks the loss. The slices after it follow.
fn with_slice_cut(data: &[u8], slice: &Slice, cut: usize) -> Vec<u8> {
    let end = slice.data_end_bit.expect("the slice ends at a start code") / 8;
    [&data[..cut], &[0, 0, 1, 0xb4][..], &data[end..]].concat()
}

/// A slice that ends at a `sequence_error_code` was cut short, and the slices
/// after the code are still the same picture's.
#[test]
fn a_sequence_error_code_marks_the_slice_it_ends_as_cut_short() {
    let data = read_fixture("i_only.m2v");
    let pictures = parse_elementary_stream(&data).expect("parses");
    let slices = &pictures[0].slices;
    let middle = slices.len() / 2;
    let cut = slices[middle].data_start_bit / 8 + 4;
    let damaged =
        parse_elementary_stream(&with_slice_cut(&data, &slices[middle], cut)).expect("parses");
    assert_eq!(damaged.len(), pictures.len());
    let marked: Vec<usize> = damaged[0]
        .slices
        .iter()
        .enumerate()
        .filter(|(_, slice)| slice.truncated)
        .map(|(index, _)| index)
        .collect();
    assert_eq!(marked, [middle]);
    assert_eq!(damaged[0].slices[middle].data_end_bit, Some(cut * 8));
    assert_eq!(damaged[0].slices.len(), slices.len());
}

/// What a slice holds before the point it was cut at decodes as it would have;
/// the macroblock the cut came in the middle of, and everything after it in the
/// slice, is concealed rather than decoded out of the zeros of the start code.
/// With no reference to conceal from, a concealed macroblock is mid-grey.
#[test]
fn a_slice_cut_short_keeps_what_came_before_the_cut() {
    let data = read_fixture("i_only.m2v");
    let pictures = parse_elementary_stream(&data).expect("parses");
    assert_eq!(
        pictures[0].coding.picture_structure,
        PictureStructure::Frame
    );
    let clean = Decoder::new()
        .decode_frame(&data, &pictures[0], None)
        .expect("decodes");
    let slice = &pictures[0].slices[pictures[0].slices.len() / 2];
    let (width, height) = clean.size();
    for cut in slice.data_start_bit / 8 + 1..slice.data_end_bit.unwrap() / 8 {
        let damaged_data = with_slice_cut(&data, slice, cut);
        let damaged_pictures = parse_elementary_stream(&damaged_data).expect("parses");
        let damaged = Decoder::new()
            .decode_frame(&damaged_data, &damaged_pictures[0], None)
            .expect("decodes");
        assert!(damaged.info().concealed_macroblocks > 0, "cut at {cut}");
        for mby in 0..height.div_ceil(16) {
            for mbx in 0..width.div_ceil(16) {
                let mut same = true;
                let mut grey = true;
                for component in 0..3 {
                    let size = if component == 0 { 16 } else { 8 };
                    let (a, b) = (clean.plane(component), damaged.plane(component));
                    for y in mby * size..((mby + 1) * size).min(a.height) {
                        let span = mbx * size..((mbx + 1) * size).min(a.width);
                        let (a, b) = (&a.row(y)[span.clone()], &b.row(y)[span]);
                        same &= a == b;
                        grey &= b.iter().all(|&sample| sample == 128);
                    }
                }
                assert!(same || grey, "cut at {cut}: macroblock {mbx},{mby}");
            }
        }
    }
}

#[test]
fn frames_are_reused_once_released() {
    let data = read_fixture("ibbp.m2v");
    let pictures = parse_elementary_stream(&data).expect("parses");
    let mut decoder = Decoder::new();
    let mut order = DisplayOrder::new();
    let mut buffers = HashSet::new();
    for _ in 0..4 {
        for picture in &pictures {
            let frame = decoder.decode_frame(&data, picture, None).expect("decodes");
            buffers.insert(frame.plane(0).data.as_ptr() as usize);
            // Showing the frame and letting it go, as a renderer does.
            drop(order.push(frame));
        }
    }
    drop(order.flush());
    // Two references, the frame being decoded and the anchor held for
    // display, and nothing more however long the stream runs.
    assert!(buffers.len() <= 4, "{} frame buffers", buffers.len());
}

/// The pictures of `name` with their headers, one to an entry.
fn pictures_of(name: &str) -> Vec<Vec<u8>> {
    let data = read_fixture(name);
    let mut starts: Vec<usize> = Vec::new();
    let mut in_picture = true;
    for at in 0..data.len() - 3 {
        if data[at..at + 3] != [0, 0, 1] {
            continue;
        }
        if in_picture && matches!(data[at + 3], 0x00 | 0xb3 | 0xb8) {
            starts.push(at);
            in_picture = false;
        }
        in_picture |= data[at + 3] == 0x00;
    }
    starts.push(data.len());
    starts
        .windows(2)
        .map(|range| data[range[0]..range[1]].to_vec())
        .collect()
}

/// Every time stamp comes out with the picture it went in with, and so in
/// display order.
#[test]
fn time_stamps_follow_their_pictures_into_display_order() {
    let pictures = pictures_of("ibbp.m2v");
    let mut decoder = VideoDecoder::default();
    let mut times = Vec::new();
    let mut gop = 0;
    for (seen, picture) in pictures.iter().enumerate() {
        let parsed = at_start_code(picture, 0x00);
        if at_start_code(picture, 0xb8).is_some() {
            gop = seen;
        }
        let header = &picture[parsed.expect("has a picture") + 4..];
        let temporal_reference = usize::from(header[0]) << 2 | usize::from(header[1] >> 6);
        decoder.push(picture, Some((gop + temporal_reference) as f64));
        times.extend(std::iter::from_fn(|| decoder.next_frame()).map(|shown| shown.pts));
    }
    decoder.finish();
    times.extend(std::iter::from_fn(|| decoder.next_frame()).map(|shown| shown.pts));
    let expected: Vec<_> = (0..pictures.len()).map(|time| Some(time as f64)).collect();
    assert_eq!(times, expected);
}

fn at_start_code(data: &[u8], code: u8) -> Option<usize> {
    data.windows(4).position(|bytes| bytes == [0, 0, 1, code])
}

#[test]
fn skipping_b_pictures_leaves_the_others_as_they_were() {
    let data = read_fixture("ibbp.m2v");
    let anchors: Vec<_> = shown_frames(&mut VideoDecoder::default(), &data, 4096)
        .iter()
        .filter(|shown| shown.frame.info().picture_type != PictureType::B)
        .map(|shown| samples(&shown.frame))
        .collect();
    let mut decoder = VideoDecoder::default();
    decoder.set_skip_b(true);
    let skipped: Vec<_> = shown_frames(&mut decoder, &data, 4096)
        .iter()
        .map(|shown| samples(&shown.frame))
        .collect();
    assert!(skipped == anchors);
}

/// After a jump nothing is shown until an I picture, and from there on it is
/// what decoding afresh from that picture shows.
#[test]
fn a_reset_decoder_starts_again_at_an_i_picture() {
    let data = read_fixture("open_gop_leading_bb.m2v");
    let expected = decode_stream(&data, 4096);
    let mut decoder = VideoDecoder::default();
    decoder.push(&data[..data.len() / 2], None);
    while decoder.next_frame().is_some() {}
    decoder.reset();
    let frames = shown_frames(&mut decoder, &data, 4096);
    let all: Vec<u8> = frames
        .iter()
        .flat_map(|shown| samples(&shown.frame))
        .collect();
    assert!((frames.len(), all) == expected);
}

/// A field picture of `structure` made of a frame picture: valid syntax, the
/// wrong picture, which is all pairing needs.
fn as_field(picture: &[u8], structure: u8) -> Vec<u8> {
    let mut out = picture.to_vec();
    let header = at_start_code(&out, 0x00).expect("has a picture") + 4;
    // temporal_reference 0.
    out[header] = 0;
    out[header + 1] &= 0x3f;
    for at in 0..out.len() - 8 {
        if out[at..at + 4] != [0, 0, 1, 0xb5] {
            continue;
        }
        match out[at + 4] >> 4 {
            // progressive_sequence 0.
            1 => out[at + 5] &= !0x08,
            8 => out[at + 6] = out[at + 6] & !0x03 | structure,
            _ => {}
        }
    }
    out
}

#[test]
fn two_fields_make_one_frame() {
    let picture = &pictures_of("i_only.m2v")[0];
    let (top, bottom) = (as_field(picture, 1), as_field(picture, 2));
    let mut decoder = VideoDecoder::default();
    // The last top field has lost its other half.
    for (time, field) in [&bottom, &top, &top, &bottom, &top].into_iter().enumerate() {
        decoder.push(field, Some(time as f64));
    }
    decoder.finish();
    let frames: Vec<_> = std::iter::from_fn(|| decoder.next_frame())
        .map(|shown| {
            let info = shown.frame.info();
            (shown.pts, info.top_field_first, info.missing_field)
        })
        .collect();
    assert_eq!(
        frames,
        [
            (Some(0.0), false, false),
            (Some(2.0), true, false),
            (Some(4.0), true, true),
        ]
    );
}

/// Writes fields most significant bit first, as H.262 codes them.
#[derive(Default)]
struct BitWriter {
    bytes: Vec<u8>,
    free: u32,
}

impl BitWriter {
    fn put(&mut self, value: u32, bits: u32) {
        for bit in (0..bits).rev() {
            if self.free == 0 {
                self.bytes.push(0);
                self.free = 8;
            }
            self.free -= 1;
            *self.bytes.last_mut().expect("pushed") |= ((value >> bit & 1) as u8) << self.free;
        }
    }

    fn start_code(&mut self, code: u8) {
        self.free = 0;
        self.bytes.extend([0, 0, 1, code]);
    }
}

/// A sequence header and extension (6.2.2.1, 6.2.2.3) for one macroblock.
fn small_sequence() -> Vec<u8> {
    let mut w = BitWriter::default();
    w.start_code(0xb3);
    w.put(16, 12); // horizontal_size_value
    w.put(16, 12); // vertical_size_value
    w.put(1, 4); // aspect_ratio_information
    w.put(4, 4); // frame_rate_code
    w.put(1000, 18); // bit_rate_value
    w.put(1, 1); // marker_bit
    w.put(10, 10); // vbv_buffer_size_value
    w.put(0, 3); // no constrained parameters, no matrices
    w.start_code(0xb5);
    w.put(1, 4); // sequence_extension_id
    w.put(0x48, 8); // Main profile at Main level
    w.put(1, 1); // progressive_sequence
    w.put(1, 2); // chroma_format
    w.put(0, 16); // size and bit rate extensions
    w.put(1, 1); // marker_bit
    w.put(0, 16); // vbv_buffer_size, low_delay, frame rate extensions
    w.bytes
}

/// A group of pictures header (6.2.2.6).
fn small_group(closed_gop: bool, broken_link: bool) -> Vec<u8> {
    let mut w = BitWriter::default();
    w.start_code(0xb8);
    w.put(1 << 12, 25); // time_code, with its marker_bit
    w.put(closed_gop.into(), 1);
    w.put(broken_link.into(), 1);
    w.bytes
}

/// A picture of one macroblock without coefficients: intra, or predicted
/// with zero vectors. B pictures say which way with `macroblock_type`
/// (Table B.4), given as its value and length.
fn small_picture(kind: PictureType, temporal_reference: u32, b_type: (u32, u32)) -> Vec<u8> {
    let mut w = BitWriter::default();
    w.start_code(0x00);
    w.put(temporal_reference, 10);
    let code = match kind {
        PictureType::I => 1,
        PictureType::P => 2,
        _ => 3,
    };
    w.put(code, 3);
    w.put(0xffff, 16); // vbv_delay
    if code >= 2 {
        w.put(7, 4); // full_pel_forward_vector, forward_f_code
    }
    if code == 3 {
        w.put(7, 4); // full_pel_backward_vector, backward_f_code
    }
    w.put(0, 1); // extra_bit_picture
    w.start_code(0xb5);
    w.put(8, 4); // picture_coding_extension_id
    w.put(if code >= 2 { 0x11 } else { 0xff }, 8); // forward f_code
    w.put(if code == 3 { 0x11 } else { 0xff }, 8); // backward f_code
    w.put(0, 2); // intra_dc_precision
    w.put(3, 2); // picture_structure
    w.put(0, 1); // top_field_first
    w.put(1, 1); // frame_pred_frame_dct
    w.put(0, 5); // no concealment vectors, linear scale, zigzag, table 0
    w.put(1, 1); // chroma_420_type
    w.put(1, 1); // progressive_frame
    w.put(0, 1); // composite_display_flag
    w.start_code(0x01);
    w.put(1, 5); // quantiser_scale_code
    w.put(0, 1); // extra_bit_slice
    w.put(1, 1); // macroblock_address_increment 1
    match kind {
        PictureType::I => {
            w.put(1, 1); // macroblock_type: intra
            for block in 0..6 {
                // dct_dc_size 0, then end of block.
                if block < 4 {
                    w.put(0b100, 3);
                } else {
                    w.put(0b00, 2);
                }
                w.put(0b10, 2);
            }
        }
        PictureType::P => {
            w.put(0b001, 3); // macroblock_type: motion, not coded
            w.put(0b11, 2); // both components 0
        }
        _ => {
            w.put(b_type.0, b_type.1);
            let vectors = if b_type == INTERPOLATED { 2 } else { 1 };
            w.put((1 << (2 * vectors)) - 1, 2 * vectors);
        }
    }
    w.bytes
}

const BACKWARD: (u32, u32) = (0b010, 3);
const FORWARD: (u32, u32) = (0b0010, 4);
const INTERPOLATED: (u32, u32) = (0b10, 2);

/// `temporal_reference` and concealed macroblocks of what `units` show.
fn shown_small(units: &[Vec<u8>]) -> Vec<(u32, usize)> {
    shown_frames(&mut VideoDecoder::default(), &units.concat(), 4096)
        .iter()
        .map(|shown| {
            let info = shown.frame.info();
            (info.temporal_reference, info.concealed_macroblocks)
        })
        .collect()
}

/// The B pictures shown before the I picture of a closed group are predicted
/// from that picture alone (6.3.8), so a stream can begin with them.
#[test]
fn a_stream_can_begin_with_the_b_pictures_of_a_closed_group() {
    use PictureType::{B, I, P};
    let group = |closed, broken| {
        [
            small_sequence(),
            small_group(closed, broken),
            small_picture(I, 2, BACKWARD),
            small_picture(B, 0, BACKWARD),
            small_picture(B, 1, BACKWARD),
            small_picture(P, 4, BACKWARD),
            small_picture(B, 3, INTERPOLATED),
        ]
    };
    let whole = [(0, 0), (1, 0), (2, 0), (3, 0), (4, 0)];
    assert_eq!(shown_small(&group(true, false)), whole);
    // Those of an open group, or of one cut off from what it was predicted
    // from, need the group before.
    assert_eq!(shown_small(&group(false, false)), whole[2..]);
    assert_eq!(shown_small(&group(true, true)), whole[2..]);
}

/// What a group header says is about the picture after it, not about one
/// after another sequence header.
#[test]
fn a_group_header_does_not_reach_past_a_sequence_header() {
    let data = [
        small_group(true, false),
        small_sequence(),
        small_picture(PictureType::I, 2, BACKWARD),
    ]
    .concat();
    let pictures = parse_elementary_stream(&data).expect("parses");
    assert!(!pictures[0].starts_gop && !pictures[0].closed_gop);
}

/// With one reference, only what is predicted from it can be shown: not a B
/// picture that comes after the I picture, whose other reference was lost,
/// nor one that is predicted from before a group said to be closed.
#[test]
fn b_pictures_without_their_reference_are_not_shown() {
    use PictureType::{B, I, P};
    let lost_reference = [
        small_sequence(),
        small_group(true, false),
        small_picture(I, 0, BACKWARD),
        // The P picture 2 was here.
        small_picture(B, 1, BACKWARD),
        small_picture(P, 4, BACKWARD),
    ];
    assert_eq!(shown_small(&lost_reference), [(0, 0), (4, 0)]);
    let not_closed = [
        small_sequence(),
        small_group(true, false),
        small_picture(I, 2, BACKWARD),
        small_picture(B, 0, FORWARD),
        small_picture(B, 1, INTERPOLATED),
    ];
    assert_eq!(shown_small(&not_closed), [(2, 0)]);
}
