//! Cutting an elementary stream into pictures as it arrives.

use std::collections::VecDeque;

use crate::mpeg2::constants::start_code;

/// Bytes held without finding the end of a picture before they are given up
/// on. The largest coded picture of High level is about 1.2 MB (the VBV
/// buffer, ITU-T H.262 Table 8-14), so only a damaged stream gets here.
const MAX_PENDING: usize = 4 << 20;

/// One coded picture with the headers in front of it: a frame picture, or one
/// field of a frame.
#[derive(Debug, PartialEq)]
pub struct AccessUnit {
    pub data: Vec<u8>,
    /// The time stamp of the packet this is the first picture to start in.
    pub pts: Option<f64>,
}

/// Cuts a stream in front of the headers of every picture.
///
/// A picture ends where the next one's headers begin, so each comes out once
/// the start of the one after it has arrived.
#[derive(Default)]
pub struct AccessUnitSplitter {
    buffer: Vec<u8>,
    /// Where to go on looking for start codes.
    scanned: usize,
    /// Where the picture start code of the unit being gathered is.
    picture: Option<usize>,
    /// Where each packet not yet claimed by a picture begins, and its time
    /// stamp.
    packets: VecDeque<(usize, Option<f64>)>,
    units: VecDeque<AccessUnit>,
}

impl AccessUnitSplitter {
    /// Take the payload of one PES packet. Its time stamp belongs to the first
    /// picture that starts in it (ISO/IEC 13818-1 2.4.3.7).
    pub fn push(&mut self, data: &[u8], pts: Option<f64>) {
        self.packets.push_back((self.buffer.len(), pts));
        self.buffer.extend_from_slice(data);
        self.scan();
        if self.buffer.len() > MAX_PENDING {
            let units = std::mem::take(&mut self.units);
            *self = Self {
                units,
                ..Self::default()
            };
        }
    }

    /// The next whole picture, in coding order.
    pub fn pop(&mut self) -> Option<AccessUnit> {
        self.units.pop_front()
    }

    /// End of stream: the bytes held are the last picture.
    pub fn finish(&mut self) {
        if self.picture.is_some() {
            self.cut(self.buffer.len());
        }
        self.clear_input();
    }

    /// Forget everything, as for a jump.
    pub fn reset(&mut self) {
        self.units.clear();
        self.clear_input();
    }

    fn clear_input(&mut self) {
        self.buffer.clear();
        self.packets.clear();
        self.scanned = 0;
        self.picture = None;
    }

    fn scan(&mut self) {
        // A start code is four bytes; one cut short is looked at again when
        // the rest of it arrives.
        while self.scanned + 3 < self.buffer.len() {
            let at = self.scanned;
            let third = self.buffer[at + 2];
            if third > 1 {
                self.scanned += 3;
                continue;
            }
            if third != 1 || self.buffer[at] != 0 || self.buffer[at + 1] != 0 {
                self.scanned += 1;
                continue;
            }
            let code = self.buffer[at + 3];
            let begins_picture = matches!(
                code,
                start_code::PICTURE | start_code::SEQUENCE_HEADER | start_code::GROUP
            );
            if begins_picture && self.picture.is_some() {
                // Moves the start code to the front of the buffer, where it
                // is read again as the beginning of the next unit.
                self.cut(at);
                continue;
            }
            if code == start_code::PICTURE {
                self.picture = Some(at);
            }
            self.scanned += 4;
        }
    }

    /// End the unit being gathered at `end`.
    fn cut(&mut self, end: usize) {
        let picture = self.picture.take().unwrap_or(0);
        // Packets that began after the picture did are for later ones.
        let mut pts = None;
        while let Some(&(start, time)) = self.packets.front() {
            if start > picture {
                break;
            }
            pts = time;
            self.packets.pop_front();
        }
        for (start, _) in &mut self.packets {
            *start = start.saturating_sub(end);
        }
        let rest = self.buffer.split_off(end);
        let data = std::mem::replace(&mut self.buffer, rest);
        self.units.push_back(AccessUnit { data, pts });
        self.scanned = 0;
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const SEQUENCE: &[u8] = &[0, 0, 1, 0xb3, 0x11, 0x22];
    const PICTURE: &[u8] = &[0, 0, 1, 0x00, 0x33, 0x44];
    const SLICE: &[u8] = &[0, 0, 1, 0x01, 0x55, 0x66];

    fn units(splitter: &mut AccessUnitSplitter) -> Vec<(Vec<u8>, Option<f64>)> {
        std::iter::from_fn(|| splitter.pop())
            .map(|unit| (unit.data, unit.pts))
            .collect()
    }

    #[test]
    fn a_picture_takes_the_headers_in_front_of_it() {
        let mut splitter = AccessUnitSplitter::default();
        let first = [SEQUENCE, PICTURE, SLICE].concat();
        let second = [PICTURE, SLICE].concat();
        let third = [SEQUENCE, PICTURE].concat();
        splitter.push(&first, Some(1.0));
        splitter.push(&second, Some(2.0));
        assert_eq!(units(&mut splitter), [(first, Some(1.0))]);
        splitter.push(&third, Some(3.0));
        assert_eq!(units(&mut splitter), [(second, Some(2.0))]);
        splitter.finish();
        assert_eq!(units(&mut splitter), [(third, Some(3.0))]);
    }

    #[test]
    fn a_time_stamp_goes_to_the_first_picture_that_starts_in_its_packet() {
        let picture = [PICTURE, SLICE].concat();
        let mut splitter = AccessUnitSplitter::default();
        // Two pictures in one packet: the second has no time stamp.
        splitter.push(&[&picture[..], &picture].concat(), Some(1.0));
        // The rest of the second picture, and the start of the third.
        splitter.push(&[SLICE, &picture].concat(), Some(2.0));
        // A packet without a time stamp.
        splitter.push(&picture, None);
        splitter.finish();
        let times: Vec<_> = units(&mut splitter)
            .into_iter()
            .map(|unit| unit.1)
            .collect();
        assert_eq!(times, [Some(1.0), None, Some(2.0), None]);
    }

    #[test]
    fn packets_cut_anywhere_give_the_same_pictures() {
        let stream = [
            SEQUENCE, PICTURE, SLICE, PICTURE, SLICE, SEQUENCE, PICTURE, SLICE,
        ]
        .concat();
        let mut whole = AccessUnitSplitter::default();
        whole.push(&stream, None);
        whole.finish();
        let expected = units(&mut whole);
        assert_eq!(expected.len(), 3);
        for size in 1..stream.len() {
            let mut splitter = AccessUnitSplitter::default();
            for piece in stream.chunks(size) {
                splitter.push(piece, None);
            }
            splitter.finish();
            assert_eq!(units(&mut splitter), expected, "packets of {size}");
        }
    }

    #[test]
    fn a_stream_without_pictures_is_not_held_forever() {
        let mut splitter = AccessUnitSplitter::default();
        for _ in 0..100 {
            splitter.push(&vec![0xff; 100_000], Some(1.0));
            assert!(splitter.buffer.len() <= MAX_PENDING);
        }
        let picture = [PICTURE, SLICE].concat();
        splitter.push(&picture, Some(2.0));
        splitter.finish();
        assert_eq!(units(&mut splitter).last().unwrap().1, Some(2.0));
    }
}
