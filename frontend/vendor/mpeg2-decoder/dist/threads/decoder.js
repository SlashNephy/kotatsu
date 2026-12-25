/* @ts-self-types="./decoder.d.ts" */

/**
 * Decodes the video of a broadcast.
 *
 * The getters describe the frame the last `next` found. Its planes stay in
 * WebAssembly memory, to be uploaded without a copy, until the next call to
 * `next` or `reset`.
 */
export class Mpeg2Decoder {
    __destroy_into_raw() {
        const ptr = this.__wbg_ptr;
        this.__wbg_ptr = 0;
        Mpeg2DecoderFinalization.unregister(this);
        return ptr;
    }
    free() {
        const ptr = this.__destroy_into_raw();
        wasm.__wbg_mpeg2decoder_free(ptr, 0);
    }
    /**
     * End of stream: the frames held back become due.
     */
    finish() {
        wasm.mpeg2decoder_finish(this.__wbg_ptr);
    }
    /**
     * @returns {number}
     */
    get height() {
        const ret = wasm.mpeg2decoder_height(this.__wbg_ptr);
        return ret >>> 0;
    }
    /**
     * Whether the two fields were captured at different times.
     * @returns {boolean}
     */
    get interlaced() {
        const ret = wasm.mpeg2decoder_interlaced(this.__wbg_ptr);
        return ret !== 0;
    }
    /**
     * `matrix_coefficients` (ITU-T H.262 Table 6-9), 2 when unspecified.
     * @returns {number}
     */
    get matrixCoefficients() {
        const ret = wasm.mpeg2decoder_matrixCoefficients(this.__wbg_ptr);
        return ret;
    }
    constructor() {
        const ret = wasm.mpeg2decoder_new();
        this.__wbg_ptr = ret;
        Mpeg2DecoderFinalization.register(this, this.__wbg_ptr, this);
        return this;
    }
    /**
     * Decode until a frame is due for display. False when more data is
     * needed first.
     * @returns {boolean}
     */
    next() {
        const ret = wasm.mpeg2decoder_next(this.__wbg_ptr);
        return ret !== 0;
    }
    /**
     * Where Y (0), Cb (1) or Cr (2) is in WebAssembly memory.
     * @param {number} component
     * @returns {number}
     */
    planePointer(component) {
        const ret = wasm.mpeg2decoder_planePointer(this.__wbg_ptr, component);
        return ret >>> 0;
    }
    /**
     * The bytes from one line of a plane to the next.
     * @param {number} component
     * @returns {number}
     */
    planeStride(component) {
        const ret = wasm.mpeg2decoder_planeStride(this.__wbg_ptr, component);
        return ret >>> 0;
    }
    /**
     * @returns {number | undefined}
     */
    get pts() {
        const ret = wasm.mpeg2decoder_pts(this.__wbg_ptr);
        return ret[0] === 0 ? undefined : ret[1];
    }
    /**
     * Take the payload of one PES packet, and its time stamp in any unit.
     * @param {Uint8Array} data
     * @param {number | null} [pts]
     */
    push(data, pts) {
        const ptr0 = passArray8ToWasm0(data, wasm.__wbindgen_malloc);
        const len0 = WASM_VECTOR_LEN;
        wasm.mpeg2decoder_push(this.__wbg_ptr, ptr0, len0, !isLikeNone(pts), isLikeNone(pts) ? 0 : pts);
    }
    /**
     * Forget the stream so far, as for a jump.
     */
    reset() {
        wasm.mpeg2decoder_reset(this.__wbg_ptr);
    }
    /**
     * The width of a sample over its height. 1 when the stream does not say.
     * @returns {number}
     */
    get sampleAspectRatio() {
        const ret = wasm.mpeg2decoder_sampleAspectRatio(this.__wbg_ptr);
        return ret;
    }
    /**
     * Whether to pass over B pictures.
     * @param {boolean} skip
     */
    setSkipB(skip) {
        wasm.mpeg2decoder_setSkipB(this.__wbg_ptr, skip);
    }
    /**
     * @returns {boolean}
     */
    get topFieldFirst() {
        const ret = wasm.mpeg2decoder_topFieldFirst(this.__wbg_ptr);
        return ret !== 0;
    }
    /**
     * @returns {number}
     */
    get width() {
        const ret = wasm.mpeg2decoder_width(this.__wbg_ptr);
        return ret >>> 0;
    }
}
if (Symbol.dispose) Mpeg2Decoder.prototype[Symbol.dispose] = Mpeg2Decoder.prototype.free;

/**
 * Lend a thread to the decoder: call this on a worker that was initialized
 * with the module and the memory of the decoder's. It never returns; the
 * worker has to be terminated.
 */
export function helpDecoding() {
    wasm.helpDecoding();
}
function __wbg_get_imports(memory) {
    const import0 = {
        __proto__: null,
        __wbg___wbindgen_throw_344f42d3211c4765: function(arg0, arg1) {
            throw new Error(getStringFromWasm0(arg0, arg1));
        },
        __wbindgen_init_externref_table: function() {
            const table = wasm.__wbindgen_externrefs;
            const offset = table.grow(4);
            table.set(0, undefined);
            table.set(offset + 0, undefined);
            table.set(offset + 1, null);
            table.set(offset + 2, true);
            table.set(offset + 3, false);
        },
        memory: memory || new WebAssembly.Memory({initial:19,maximum:4096,shared:true}),
    };
    return {
        __proto__: null,
        "./decoder_bg.js": import0,
    };
}

const Mpeg2DecoderFinalization = (typeof FinalizationRegistry === 'undefined')
    ? { register: () => {}, unregister: () => {} }
    : new FinalizationRegistry(ptr => wasm.__wbg_mpeg2decoder_free(ptr, 1));

function getStringFromWasm0(ptr, len) {
    return decodeText(ptr >>> 0, len);
}

let cachedUint8ArrayMemory0 = null;
function getUint8ArrayMemory0() {
    if (cachedUint8ArrayMemory0 === null || cachedUint8ArrayMemory0.buffer !== wasm.memory.buffer) {
        cachedUint8ArrayMemory0 = new Uint8Array(wasm.memory.buffer);
    }
    return cachedUint8ArrayMemory0;
}

function isLikeNone(x) {
    return x === undefined || x === null;
}

function passArray8ToWasm0(arg, malloc) {
    const ptr = malloc(arg.length * 1, 1) >>> 0;
    getUint8ArrayMemory0().set(arg, ptr / 1);
    WASM_VECTOR_LEN = arg.length;
    return ptr;
}

let cachedTextDecoder = (typeof TextDecoder !== 'undefined' ? new TextDecoder('utf-8', { ignoreBOM: true, fatal: true }) : undefined);
if (cachedTextDecoder) cachedTextDecoder.decode();

const MAX_SAFARI_DECODE_BYTES = 2146435072;
let numBytesDecoded = 0;
function decodeText(ptr, len) {
    numBytesDecoded += len;
    if (numBytesDecoded >= MAX_SAFARI_DECODE_BYTES) {
        cachedTextDecoder = new TextDecoder('utf-8', { ignoreBOM: true, fatal: true });
        cachedTextDecoder.decode();
        numBytesDecoded = len;
    }
    return cachedTextDecoder.decode(getUint8ArrayMemory0().slice(ptr, ptr + len));
}

let WASM_VECTOR_LEN = 0;

let wasmModule, wasmInstance, wasm;
function __wbg_finalize_init(instance, module, thread_stack_size) {
    wasmInstance = instance;
    wasm = instance.exports;
    wasmModule = module;
    cachedUint8ArrayMemory0 = null;
    if (typeof thread_stack_size !== 'undefined' && (typeof thread_stack_size !== 'number' || thread_stack_size === 0 || thread_stack_size % 65536 !== 0)) {
        throw new Error('invalid stack size');
    }

    wasm.__wbindgen_start(thread_stack_size);
    return wasm;
}

async function __wbg_load(module, imports) {
    if (typeof Response === 'function' && module instanceof Response) {
        if (typeof WebAssembly.instantiateStreaming === 'function') {
            try {
                return await WebAssembly.instantiateStreaming(module, imports);
            } catch (e) {
                const validResponse = module.ok && expectedResponseType(module.type);

                if (validResponse && module.headers.get('Content-Type') !== 'application/wasm') {
                    console.warn("`WebAssembly.instantiateStreaming` failed because your server does not serve Wasm with `application/wasm` MIME type. Falling back to `WebAssembly.instantiate` which is slower. Original error:\n", e);

                } else { throw e; }
            }
        }

        const bytes = await module.arrayBuffer();
        return await WebAssembly.instantiate(bytes, imports);
    } else {
        const instance = await WebAssembly.instantiate(module, imports);

        if (instance instanceof WebAssembly.Instance) {
            return { instance, module };
        } else {
            return instance;
        }
    }

    function expectedResponseType(type) {
        switch (type) {
            case 'basic': case 'cors': case 'default': return true;
        }
        return false;
    }
}

function initSync(module, memory) {
    if (wasm !== undefined) return wasm;

    let thread_stack_size
    if (module !== undefined) {
        if (Object.getPrototypeOf(module) === Object.prototype) {
            ({module, memory, thread_stack_size} = module)
        } else {
            console.warn('using deprecated parameters for `initSync()`; pass a single object instead')
        }
    }

    const imports = __wbg_get_imports(memory);
    if (!(module instanceof WebAssembly.Module)) {
        module = new WebAssembly.Module(module);
    }
    const instance = new WebAssembly.Instance(module, imports);
    return __wbg_finalize_init(instance, module, thread_stack_size);
}

async function __wbg_init(module_or_path, memory) {
    if (wasm !== undefined) return wasm;

    let thread_stack_size
    if (module_or_path !== undefined) {
        if (Object.getPrototypeOf(module_or_path) === Object.prototype) {
            ({module_or_path, memory, thread_stack_size} = module_or_path)
        } else {
            console.warn('using deprecated parameters for the initialization function; pass a single object instead')
        }
    }


    const imports = __wbg_get_imports(memory);

    if (typeof module_or_path === 'string' || (typeof Request === 'function' && module_or_path instanceof Request) || (typeof URL === 'function' && module_or_path instanceof URL)) {
        module_or_path = fetch(module_or_path);
    }

    const { instance, module } = await __wbg_load(await module_or_path, imports);

    return __wbg_finalize_init(instance, module, thread_stack_size);
}

export { initSync, __wbg_init as default };
