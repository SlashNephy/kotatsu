//! MPEG-2 video decoding for playing a broadcast in the browser.
//!
//! [`VideoDecoder`] takes the video PES packets of a transport stream and
//! hands back frames in display order. `bindings` is the same thing for
//! JavaScript.

// The inverse transform, dequantiser and macroblock paths index several arrays
// in step with a position or block number taken straight from the
// specification's own formulas. Rewriting those as iterator chains hides the
// correspondence that makes them checkable against the text.
#![allow(clippy::needless_range_loop)]

mod access_unit;
mod bindings;
pub mod bitreader;
mod error;
pub mod mpeg2;
mod video;

pub use error::{Error, Result};
pub use mpeg2::decode::help_decoding;
pub use video::{ShownFrame, VideoDecoder};
