//! Lookup tables for the macroblock layer, expanded from the code tables of
//! Annex B, and the products of the weighting matrices with each quantiser
//! scale.

use std::sync::LazyLock;

use crate::mpeg2::constants::{ALTERNATE_SCAN, ZIGZAG_SCAN};
use crate::mpeg2::vlc_tables::{
    CODED_BLOCK_PATTERN, DCT_COEFF_TABLE0, DCT_COEFF_TABLE1, DCT_DC_SIZE_CHROMA, DCT_DC_SIZE_LUMA,
    DMVECTOR, EOB, ESCAPE, MB_ADDR_ESCAPE, MB_ADDR_INCREMENT, MB_TYPE_B, MB_TYPE_I, MB_TYPE_P,
    MOTION_CODE,
};

/// A code table indexed directly with the next `BITS` bits. An entry is the
/// value over the length of the code; zero means that no code starts so.
pub(crate) struct Lookup<const BITS: u32, const SIZE: usize>([i16; SIZE]);

impl<const BITS: u32, const SIZE: usize> Lookup<BITS, SIZE> {
    fn new(codes: &[(&str, i32)]) -> Self {
        assert_eq!(SIZE, 1 << BITS);
        let mut entries = [0; SIZE];
        for &(code, value) in codes {
            let length = code.len() as u32;
            let entry = i16::try_from(value << 4 | length as i32).expect("a small value");
            assert!((1..=BITS.min(15)).contains(&length));
            fill(&mut entries, BITS, code, entry);
        }
        Self(entries)
    }

    /// The value and length of the code at the head of `window`.
    #[inline(always)]
    pub fn find(&self, window: u64) -> Option<(i32, u32)> {
        let entry = self.0[(window >> (64 - BITS)) as usize & (SIZE - 1)] as i32;
        (entry != 0).then_some((entry >> 4, entry as u32 & 15))
    }
}

/// Put `entry` wherever an index of `bits` bits starts with `code`.
fn fill<T: Copy + Default + PartialEq>(entries: &mut [T], bits: u32, code: &str, entry: T) {
    let spare = bits - code.len() as u32;
    let first = usize::from_str_radix(code, 2).expect("a string of bits") << spare;
    for slot in &mut entries[first..first + (1 << spare)] {
        assert!(*slot == T::default(), "code {code} collides");
        *slot = entry;
    }
}

/// One entry of [`Coefficients`]. The low five bits are the length of the code
/// with its sign, and the sixth says that the end of the block follows it and
/// is part of that length. The next byte is how far it moves the scan position
/// (the run and the coefficient itself), and the high half what inverse
/// quantisation multiplies by (7.4.2.3): `2 * level`, plus the sign of the
/// level outside intra blocks.
#[derive(Clone, Copy, Default, PartialEq)]
pub(crate) struct Entry(u32);

impl Entry {
    /// What is not a coefficient moves the position beyond every block, so
    /// that the loop over the coefficients has one condition to check.
    pub const END: u32 = 128;
    pub const ESCAPE: u32 = 129;
    /// Six zeros: a code of [`Coefficients::long`], or none.
    pub const LONG: u32 = 130;

    fn new(length: usize, step: u32, factor: i32) -> Self {
        Self(length as u32 | step << 8 | (factor as u32) << 16)
    }

    #[inline(always)]
    pub fn length(self) -> u32 {
        self.0 & 31
    }

    /// Whether the end of the block has been read along with it.
    #[inline(always)]
    pub fn is_last(self) -> bool {
        self.0 & 32 != 0
    }

    #[inline(always)]
    pub fn step(self) -> u32 {
        self.0 >> 8 & 0xff
    }

    #[inline(always)]
    pub fn factor(self) -> i32 {
        self.0 as i32 >> 16
    }
}

/// Table B.14 or B.15 with the sign folded into the codes. No code of up to
/// nine bits starts with six zeros, and all of the longer ones do.
///
/// Every block ends with a code of its own, and most have only a few
/// coefficients. Where that code still fits into the index, the last
/// coefficient and it are one entry, in both tables.
pub(crate) struct Coefficients {
    short: [Entry; 1 << SHORT],
    long: [Entry; 2048],
}

/// Bits that index [`Coefficients::short`].
const SHORT: u32 = 10;

impl Coefficients {
    fn new(codes: &[(&str, i32)], intra: bool) -> Self {
        let mut table = Self {
            short: [Entry::default(); 1 << SHORT],
            long: [Entry::default(); 2048],
        };
        fill(
            &mut table.short,
            SHORT,
            "000000",
            Entry::new(0, Entry::LONG, 0),
        );
        for &(code, value) in codes {
            if value == EOB || value == ESCAPE {
                let step = if value == EOB {
                    Entry::END
                } else {
                    Entry::ESCAPE
                };
                fill(
                    &mut table.short,
                    SHORT,
                    code,
                    Entry::new(code.len(), step, 0),
                );
                continue;
            }
            let (run, level) = (value as u32 >> 8, value & 0xff);
            let factor = 2 * level + i32::from(!intra);
            for (sign, factor) in [("0", factor), ("1", -factor)] {
                let code = format!("{code}{sign}");
                let entry = Entry::new(code.len(), run + 1, factor);
                match code.strip_prefix("000000") {
                    Some(rest) => fill(&mut table.long, 11, rest, entry),
                    None => fill(&mut table.short, SHORT, &code, entry),
                }
            }
        }
        let (end, _) = codes
            .iter()
            .find(|(_, value)| *value == EOB)
            .expect("an end");
        let short = (0..).map(|index| format!("{index:0width$b}", width = SHORT as usize));
        let long = (0..).map(|index| format!("000000{index:011b}"));
        let entries = short.zip(&mut table.short).chain(long.zip(&mut table.long));
        for (code, entry) in entries {
            let length = entry.length() as usize;
            let is_coefficient = entry.step() < Entry::END && length != 0;
            if is_coefficient && code[length..].starts_with(end) {
                entry.0 += end.len() as u32 | 32;
            }
        }
        table
    }

    #[inline(always)]
    pub fn short(&self, window: u64) -> Entry {
        self.short[(window >> (64 - SHORT)) as usize & ((1 << SHORT) - 1)]
    }

    /// The entry for a `window` that starts with six zeros.
    #[inline(always)]
    pub fn long(&self, window: u64) -> Option<Entry> {
        let entry = self.long[(window >> 47) as usize & 2047];
        (entry != Entry::default()).then_some(entry)
    }
}

pub(crate) struct Tables {
    pub address: Lookup<11, 2048>,
    /// `macroblock_type` in I, P and B pictures.
    pub kind: [Lookup<6, 64>; 3],
    pub pattern: Lookup<9, 512>,
    pub motion: Lookup<11, 2048>,
    pub dmvector: Lookup<2, 4>,
    pub dc_size: [Lookup<10, 1024>; 2],
    pub non_intra: Coefficients,
    /// Intra blocks, by `intra_vlc_format`.
    pub intra: [Coefficients; 2],
    /// By `alternate_scan`, where each coefficient goes in a
    /// [`Block`](super::idct::Block).
    pub scan: [[u8; 64]; 2],
}

/// [`Tables::address`] for `macroblock_escape`.
pub(crate) const ADDRESS_ESCAPE: i32 = MB_ADDR_ESCAPE;

pub(crate) static TABLES: LazyLock<Tables> = LazyLock::new(|| Tables {
    address: Lookup::new(MB_ADDR_INCREMENT),
    kind: [MB_TYPE_I, MB_TYPE_P, MB_TYPE_B].map(Lookup::new),
    pattern: Lookup::new(CODED_BLOCK_PATTERN),
    motion: Lookup::new(MOTION_CODE),
    dmvector: Lookup::new(DMVECTOR),
    dc_size: [DCT_DC_SIZE_LUMA, DCT_DC_SIZE_CHROMA].map(Lookup::new),
    non_intra: Coefficients::new(DCT_COEFF_TABLE0, false),
    intra: [DCT_COEFF_TABLE0, DCT_COEFF_TABLE1].map(|codes| Coefficients::new(codes, true)),
    scan: [ZIGZAG_SCAN, ALTERNATE_SCAN]
        .map(|scan| scan.map(|raster| (raster % 8 * 8 + raster / 8) as u8)),
});

/// The weighting matrices times every quantiser scale of a picture, in scan
/// order, so that a coefficient takes one multiplication.
pub(crate) struct Weights {
    /// By whether the block is intra, then by `quantiser_scale_code`.
    products: [[[u16; 64]; 32]; 2],
    /// What `products` was made of.
    made_of: Option<Factors>,
}

/// The two matrices, the scales and whether the scan is the alternate one.
type Factors = ([[i32; 64]; 2], &'static [i32; 32], bool);

impl Weights {
    pub fn new() -> Self {
        Self {
            products: [[[0; 64]; 32]; 2],
            made_of: None,
        }
    }

    /// `matrices` are the non-intra and the intra one, in raster order.
    pub fn update(
        &mut self,
        matrices: [&[i32; 64]; 2],
        scales: &'static [i32; 32],
        alternate_scan: bool,
    ) {
        let made_of = (matrices.map(|matrix| *matrix), scales, alternate_scan);
        if self.made_of.as_ref() == Some(&made_of) {
            return;
        }
        let scan = if alternate_scan {
            &ALTERNATE_SCAN
        } else {
            &ZIGZAG_SCAN
        };
        for (products, matrix) in self.products.iter_mut().zip(matrices) {
            for (products, scale) in products.iter_mut().zip(scales) {
                for (product, &raster) in products.iter_mut().zip(scan) {
                    // At most 255 * 112.
                    *product = (matrix[raster] * scale) as u16;
                }
            }
        }
        self.made_of = Some(made_of);
    }

    #[inline(always)]
    pub fn of(&self, intra: bool, scale_code: u32) -> &[u16; 64] {
        &self.products[usize::from(intra)][scale_code as usize & 31]
    }
}

/// A coefficient other than the DC of an intra block (7.4.2.3, 7.4.3).
#[inline(always)]
pub(crate) fn dequantise(factor: i32, weight: u16) -> i32 {
    (factor * i32::from(weight) / 32).clamp(-2048, 2047)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::mpeg2::constants::{DEFAULT_INTRA_QUANT, DEFAULT_NON_INTRA_QUANT, QUANTISER_SCALE};

    /// Every code followed by either filling must be found, with its value.
    fn check<const BITS: u32, const SIZE: usize>(
        table: &Lookup<BITS, SIZE>,
        codes: &[(&str, i32)],
    ) {
        for &(code, value) in codes {
            let bits = u64::from_str_radix(code, 2).unwrap() << (64 - code.len());
            for filling in [0, u64::MAX >> code.len()] {
                let found = table.find(bits | filling);
                assert_eq!(found, Some((value, code.len() as u32)), "{code}");
            }
        }
    }

    #[test]
    fn every_code_is_found() {
        check(&TABLES.address, MB_ADDR_INCREMENT);
        check(&TABLES.kind[0], MB_TYPE_I);
        check(&TABLES.kind[1], MB_TYPE_P);
        check(&TABLES.kind[2], MB_TYPE_B);
        check(&TABLES.pattern, CODED_BLOCK_PATTERN);
        check(&TABLES.motion, MOTION_CODE);
        check(&TABLES.dmvector, DMVECTOR);
        check(&TABLES.dc_size[0], DCT_DC_SIZE_LUMA);
        check(&TABLES.dc_size[1], DCT_DC_SIZE_CHROMA);
        assert_eq!(TABLES.address.find(0), None);
    }

    #[test]
    fn every_coefficient_code_is_found_with_its_sign() {
        for (table, codes, intra) in [
            (&TABLES.non_intra, DCT_COEFF_TABLE0, false),
            (&TABLES.intra[0], DCT_COEFF_TABLE0, true),
            (&TABLES.intra[1], DCT_COEFF_TABLE1, true),
        ] {
            for &(code, value) in codes {
                let bits = u64::from_str_radix(code, 2).unwrap() << (64 - code.len());
                if value == EOB || value == ESCAPE {
                    let entry = table.short(bits);
                    let step = if value == EOB {
                        Entry::END
                    } else {
                        Entry::ESCAPE
                    };
                    assert_eq!((entry.length(), entry.step()), (code.len() as u32, step));
                    continue;
                }
                let (run, level) = (value as u32 >> 8, value & 0xff);
                for sign in [1, -1] {
                    let sign_bit = u64::from(sign < 0) << (63 - code.len());
                    let window = bits | sign_bit;
                    let mut entry = table.short(window);
                    if entry.step() == Entry::LONG {
                        entry = table.long(window).expect("a code");
                    }
                    let odd = if intra { 0 } else { sign };
                    assert_eq!(entry.length(), code.len() as u32 + 1, "{code}");
                    assert_eq!(entry.step(), run + 1, "{code}");
                    assert_eq!(entry.factor(), 2 * level * sign + odd, "{code}");
                }
            }
        }
    }

    /// The end of the block belongs to the entry of the coefficient in front
    /// of it as long as both fit, and is left to be read otherwise.
    #[test]
    fn the_last_coefficient_takes_the_end_with_it() {
        for (table, codes) in [
            (&TABLES.non_intra, DCT_COEFF_TABLE0),
            (&TABLES.intra[0], DCT_COEFF_TABLE0),
            (&TABLES.intra[1], DCT_COEFF_TABLE1),
        ] {
            let (end, _) = codes.iter().find(|(_, value)| *value == EOB).unwrap();
            let mut taken = 0;
            let coded = codes.iter().filter(|(_, v)| *v != EOB && *v != ESCAPE);
            for ((code, _), sign) in coded.flat_map(|code| [(code, 0), (code, 1)]) {
                let text = format!("{code}{sign}{end}");
                let bits = u64::from_str_radix(&text, 2).unwrap() << (64 - text.len());
                let (entry, fits) = match table.short(bits) {
                    entry if entry.step() == Entry::LONG => (table.long(bits).unwrap(), 17),
                    entry => (entry, SHORT as usize),
                };
                if text.len() <= fits {
                    assert!(entry.is_last(), "{code}");
                    assert_eq!(entry.length(), text.len() as u32, "{code}");
                    taken += 1;
                } else {
                    assert!(!entry.is_last(), "{code}");
                    assert_eq!(entry.length(), code.len() as u32 + 1, "{code}");
                }
            }
            assert_ne!(taken, 0);
        }
    }

    /// 7.4.2.3 and 7.4.3 by floating point, over levels, matrices and scales
    /// that reach both ends of the range.
    #[test]
    fn dequantisation_matches_the_formula() {
        let largest = [255; 64];
        for (matrices, scales, alternate) in [
            (
                [&DEFAULT_NON_INTRA_QUANT, &DEFAULT_INTRA_QUANT],
                &QUANTISER_SCALE[0],
                false,
            ),
            ([&largest, &DEFAULT_INTRA_QUANT], &QUANTISER_SCALE[1], true),
        ] {
            let mut weights = Weights::new();
            weights.update(matrices, scales, alternate);
            let scan = if alternate {
                &ALTERNATE_SCAN
            } else {
                &ZIGZAG_SCAN
            };
            for intra in [false, true] {
                let matrix = matrices[usize::from(intra)];
                for code in 1..32 {
                    for level in [-2047, -300, -40, -1, 1, 2, 7, 40, 2047] {
                        let k = if intra { 0 } else { i32::signum(level) };
                        for n in [1, 20, 63] {
                            let exact = f64::from(2 * level + k)
                                * f64::from(matrix[scan[n]])
                                * f64::from(scales[code as usize])
                                / 32.0;
                            let want = (exact.trunc() as i32).clamp(-2048, 2047);
                            let weight = weights.of(intra, code)[n];
                            assert_eq!(dequantise(2 * level + k, weight), want);
                        }
                    }
                }
            }
        }
    }
}
