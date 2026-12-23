//! The JavaScript side of [`VideoDecoder`].

use wasm_bindgen::prelude::wasm_bindgen;

use crate::video::{ShownFrame, VideoDecoder};

/// Lend a thread to the decoder: call this on a worker that was initialized
/// with the module and the memory of the decoder's. It never returns; the
/// worker has to be terminated.
#[cfg(target_feature = "atomics")]
#[wasm_bindgen(js_name = helpDecoding)]
pub fn help_decoding() {
    crate::help_decoding()
}

/// `matrix_coefficients` of a stream without a colour description.
const MATRIX_UNSPECIFIED: u8 = 2;

/// Decodes the video of a broadcast.
///
/// The getters describe the frame the last `next` found. Its planes stay in
/// WebAssembly memory, to be uploaded without a copy, until the next call to
/// `next` or `reset`.
#[wasm_bindgen]
#[derive(Default)]
pub struct Mpeg2Decoder {
    decoder: VideoDecoder,
    shown: Option<ShownFrame>,
}

#[wasm_bindgen]
impl Mpeg2Decoder {
    #[wasm_bindgen(constructor)]
    pub fn new() -> Self {
        Self::default()
    }

    /// Take the payload of one PES packet, and its time stamp in any unit.
    pub fn push(&mut self, data: &[u8], pts: Option<f64>) {
        self.decoder.push(data, pts);
    }

    /// Decode until a frame is due for display. False when more data is
    /// needed first.
    #[allow(clippy::should_implement_trait)]
    pub fn next(&mut self) -> bool {
        // Released before decoding, so that its buffer can be used again.
        self.shown = None;
        self.shown = self.decoder.next_frame();
        self.shown.is_some()
    }

    /// End of stream: the frames held back become due.
    pub fn finish(&mut self) {
        self.decoder.finish();
    }

    /// Whether to pass over B pictures.
    #[wasm_bindgen(js_name = setSkipB)]
    pub fn set_skip_b(&mut self, skip: bool) {
        self.decoder.set_skip_b(skip);
    }

    /// Forget the stream so far, as for a jump.
    pub fn reset(&mut self) {
        self.shown = None;
        self.decoder.reset();
    }

    #[wasm_bindgen(getter)]
    pub fn width(&self) -> usize {
        self.shown.as_ref().map_or(0, |shown| shown.frame.size().0)
    }

    #[wasm_bindgen(getter)]
    pub fn height(&self) -> usize {
        self.shown.as_ref().map_or(0, |shown| shown.frame.size().1)
    }

    #[wasm_bindgen(getter)]
    pub fn pts(&self) -> Option<f64> {
        self.shown.as_ref().and_then(|shown| shown.pts)
    }

    /// Whether the two fields were captured at different times.
    #[wasm_bindgen(getter)]
    pub fn interlaced(&self) -> bool {
        self.shown
            .as_ref()
            .is_some_and(|shown| !shown.frame.info().progressive_frame)
    }

    #[wasm_bindgen(getter, js_name = topFieldFirst)]
    pub fn top_field_first(&self) -> bool {
        self.shown
            .as_ref()
            .is_some_and(|shown| shown.frame.info().top_field_first)
    }

    /// The width of a sample over its height. 1 when the stream does not say.
    #[wasm_bindgen(getter, js_name = sampleAspectRatio)]
    pub fn sample_aspect_ratio(&self) -> f64 {
        self.shown
            .as_ref()
            .and_then(|shown| shown.sample_aspect_ratio)
            .map_or(1.0, |ratio| {
                f64::from(ratio.width) / f64::from(ratio.height)
            })
    }

    /// `matrix_coefficients` (ITU-T H.262 Table 6-9), 2 when unspecified.
    #[wasm_bindgen(getter, js_name = matrixCoefficients)]
    pub fn matrix_coefficients(&self) -> u8 {
        self.shown
            .as_ref()
            .and_then(|shown| shown.matrix_coefficients)
            .unwrap_or(MATRIX_UNSPECIFIED)
    }

    /// Where Y (0), Cb (1) or Cr (2) is in WebAssembly memory.
    #[wasm_bindgen(js_name = planePointer)]
    pub fn plane_pointer(&self, component: usize) -> *const u8 {
        self.shown.as_ref().map_or(std::ptr::null(), |shown| {
            shown.frame.plane(component).data.as_ptr()
        })
    }

    /// The bytes from one line of a plane to the next.
    #[wasm_bindgen(js_name = planeStride)]
    pub fn plane_stride(&self, component: usize) -> usize {
        self.shown
            .as_ref()
            .map_or(0, |shown| shown.frame.plane(component).stride)
    }
}
