/* tslint:disable */
/* eslint-disable */

/**
 * Decodes the video of a broadcast.
 *
 * The getters describe the frame the last `next` found. Its planes stay in
 * WebAssembly memory, to be uploaded without a copy, until the next call to
 * `next` or `reset`.
 */
export class Mpeg2Decoder {
    free(): void;
    [Symbol.dispose](): void;
    /**
     * End of stream: the frames held back become due.
     */
    finish(): void;
    constructor();
    /**
     * Decode until a frame is due for display. False when more data is
     * needed first.
     */
    next(): boolean;
    /**
     * Where Y (0), Cb (1) or Cr (2) is in WebAssembly memory.
     */
    planePointer(component: number): number;
    /**
     * The bytes from one line of a plane to the next.
     */
    planeStride(component: number): number;
    /**
     * Take the payload of one PES packet, and its time stamp in any unit.
     */
    push(data: Uint8Array, pts?: number | null): void;
    /**
     * Forget the stream so far, as for a jump.
     */
    reset(): void;
    /**
     * Whether to pass over B pictures.
     */
    setSkipB(skip: boolean): void;
    readonly height: number;
    /**
     * Whether the two fields were captured at different times.
     */
    readonly interlaced: boolean;
    /**
     * `matrix_coefficients` (ITU-T H.262 Table 6-9), 2 when unspecified.
     */
    readonly matrixCoefficients: number;
    readonly pts: number | undefined;
    /**
     * The width of a sample over its height. 1 when the stream does not say.
     */
    readonly sampleAspectRatio: number;
    readonly topFieldFirst: boolean;
    readonly width: number;
}

export type InitInput = RequestInfo | URL | Response | BufferSource | WebAssembly.Module;

export interface InitOutput {
    readonly memory: WebAssembly.Memory;
    readonly __wbg_mpeg2decoder_free: (a: number, b: number) => void;
    readonly mpeg2decoder_finish: (a: number) => void;
    readonly mpeg2decoder_height: (a: number) => number;
    readonly mpeg2decoder_interlaced: (a: number) => number;
    readonly mpeg2decoder_matrixCoefficients: (a: number) => number;
    readonly mpeg2decoder_new: () => number;
    readonly mpeg2decoder_next: (a: number) => number;
    readonly mpeg2decoder_planePointer: (a: number, b: number) => number;
    readonly mpeg2decoder_planeStride: (a: number, b: number) => number;
    readonly mpeg2decoder_pts: (a: number) => [number, number];
    readonly mpeg2decoder_push: (a: number, b: number, c: number, d: number, e: number) => void;
    readonly mpeg2decoder_reset: (a: number) => void;
    readonly mpeg2decoder_sampleAspectRatio: (a: number) => number;
    readonly mpeg2decoder_setSkipB: (a: number, b: number) => void;
    readonly mpeg2decoder_topFieldFirst: (a: number) => number;
    readonly mpeg2decoder_width: (a: number) => number;
    readonly __wbindgen_externrefs: WebAssembly.Table;
    readonly __wbindgen_malloc: (a: number, b: number) => number;
    readonly __wbindgen_start: () => void;
}

export type SyncInitInput = BufferSource | WebAssembly.Module;

/**
 * Instantiates the given `module`, which can either be bytes or
 * a precompiled `WebAssembly.Module`.
 *
 * @param {{ module: SyncInitInput }} module - Passing `SyncInitInput` directly is deprecated.
 *
 * @returns {InitOutput}
 */
export function initSync(module: { module: SyncInitInput } | SyncInitInput): InitOutput;

/**
 * If `module_or_path` is {RequestInfo} or {URL}, makes a request and
 * for everything else, calls `WebAssembly.instantiate` directly.
 *
 * @param {{ module_or_path: InitInput | Promise<InitInput> }} module_or_path - Passing `InitInput` directly is deprecated.
 *
 * @returns {Promise<InitOutput>}
 */
export default function __wbg_init (module_or_path: { module_or_path: InitInput | Promise<InitInput> } | InitInput | Promise<InitInput>): Promise<InitOutput>;
