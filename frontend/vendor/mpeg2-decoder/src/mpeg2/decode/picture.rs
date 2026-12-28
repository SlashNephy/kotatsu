//! Decoding one coded picture into a frame: its slices by macroblock row, on
//! as many threads as there are, then concealment of what they left out.

use std::sync::Mutex;

use super::conceal::{conceal, Kept};
use super::frame::{Band, FrameBuffer};
use super::idct::Block;
use super::pool;
use super::slice::{decode_slice, Context, Macroblock};
use crate::mpeg2::headers::Slice;

/// Storage kept from one picture to the next.
#[derive(Default)]
pub(crate) struct Work {
    macroblocks: Vec<Macroblock>,
    slices: Vec<Slice>,
    kept: Kept,
}

/// One macroblock row and what is to be decoded into it.
struct Row<'a> {
    row: usize,
    band: Band<'a>,
    line: &'a mut [Macroblock],
    /// In the order of the stream. Where slices of a damaged stream overlap,
    /// the later one stays.
    slices: &'a [Slice],
}

impl Row<'_> {
    fn decode(&mut self, context: &Context<'_>, block: &mut Block) {
        for slice in self.slices {
            // What a broken slice leaves out is not whole, and concealed.
            let _ = decode_slice(context, slice, self.row, &mut self.band, self.line, block);
        }
    }
}

impl Work {
    /// Decode `slices` into `target` and conceal the rest of the picture.
    /// Returns how many macroblocks were concealed.
    pub fn decode(
        &mut self,
        context: &Context<'_>,
        slices: &[Slice],
        target: &mut FrameBuffer,
    ) -> usize {
        self.macroblocks.clear();
        self.macroblocks
            .resize(context.columns * context.rows, Macroblock::default());
        self.slices.clear();
        self.slices.extend_from_slice(slices);
        // A stable sort: the slices of a row stay in the order of the stream.
        self.slices.sort_by_key(|slice| slice.vertical_position);

        self.decode_rows(context, target);
        // Concealment looks at the rows around, so it waits for all of them.
        conceal(
            &context.scene,
            &mut self.macroblocks,
            context.columns,
            target,
            &mut self.kept,
        )
    }

    /// Decode every row of the picture, on this thread and those that help.
    fn decode_rows(&mut self, context: &Context<'_>, target: &mut FrameBuffer) {
        let mut rest = &self.slices[..];
        let bands = target.bands(context.scene.parity);
        let lines = self.macroblocks.chunks_exact_mut(context.columns);
        let rows = bands.zip(lines).enumerate().map(|(row, (band, line))| {
            // slice_vertical_position counts from 1.
            let count = rest.partition_point(|slice| slice.vertical_position as usize <= row + 1);
            let (slices, others) = rest.split_at(count);
            rest = others;
            Row {
                row,
                band,
                line,
                slices,
            }
        });
        // Rows differ a lot in how long they take, so each thread fetches one
        // whenever it is done with the last.
        let rows = Mutex::new(rows);
        pool::run(&|| {
            let mut block = Block::EMPTY;
            loop {
                let row = rows.lock().expect("nothing panics under the lock").next();
                let Some(mut row) = row else { break };
                row.decode(context, &mut block);
            }
        });
    }
}
