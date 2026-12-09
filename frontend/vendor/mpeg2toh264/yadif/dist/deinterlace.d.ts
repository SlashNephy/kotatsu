import { EncodedVideoFrames } from "./encoded-video.js";
/** How often pictures come out: one per frame, one per field, or film at 24p. */
export type Cadence = "frame" | "field" | "film";
/**
 * Something that makes the pictures between two filtered pictures, such as
 * motion-compensated frame interpolation. It is handed this filter's own
 * context and textures, so nothing leaves the GPU: it draws onto the
 * framebuffer it is given (null for the canvas) itself, and puts back any
 * state it changes.
 *
 * Making a picture between two needs the second one already filtered, so the
 * pictures of a cadence it wants are put up one picture late. Only the
 * main-thread renderer uses one.
 */
export interface PictureInterpolator {
    /** Whether to make pictures between pictures of this cadence. */
    wants(cadence: Cadence): boolean;
    /**
     * The two pictures the next draws fall between: called once for each pair,
     * before the first draw between them. Textures are held the way a
     * framebuffer is, rows from the bottom, `width` by `height`.
     */
    pair(gl: WebGL2RenderingContext, previous: WebGLTexture, next: WebGLTexture, width: number, height: number): void;
    /**
     * Draw the picture `t` (0 to 1) of the way from the first to the second
     * onto `target`, `width` by `height`, and say whether it did: one that keeps
     * to a rate of its own can leave the picture on the canvas as it is for a
     * refresh. The target is a texture of the picture's size rather than the
     * canvas while a PictureScaler puts the pictures up.
     */
    draw(gl: WebGL2RenderingContext, t: number, width: number, height: number, target: WebGLFramebuffer | null): boolean;
}
/**
 * Something that puts a filtered picture onto the canvas at a size of its
 * own, such as an upscaler drawing at the size the canvas is shown at rather
 * than the size the picture is coded at. Like a PictureInterpolator, it is
 * handed this filter's own context and textures and puts back any state it
 * changes. Only the main-thread renderer uses one.
 */
export interface PictureScaler {
    /**
     * The size to give the canvas's buffer for a picture `width` by `height`
     * shown across `boxWidth` by `boxHeight` device pixels, or null to keep the
     * picture's own size and copy it texel for texel. The context is there to
     * read its limits from.
     */
    size(gl: WebGL2RenderingContext, width: number, height: number, boxWidth: number, boxHeight: number): {
        width: number;
        height: number;
    } | null;
    /**
     * Draw `texture`, `width` by `height`, across the whole of the canvas,
     * `outputWidth` by `outputHeight`, and say whether it did. The texture
     * holds rows from the bottom the way a framebuffer does, or from the top
     * when `flipped`. One that did not is let go of, and the canvas goes back to
     * the picture's own size.
     */
    draw(gl: WebGL2RenderingContext, texture: WebGLTexture, flipped: boolean, width: number, height: number, outputWidth: number, outputHeight: number): boolean;
}
/**
 * How the filter is getting on, and where it is being let down.
 *
 * A deinterlacer is only as good as the frames it is given. yadif reads the
 * frame either side of the one it is filtering, and every count here that is
 * not `filtered` is a way of not having them: a frame the callback never saw
 * leaves the two neighbours two frames apart, and one filtered against a copy
 * of itself has no motion to measure at all. Both show up as combing that
 * comes and goes, which is worth being able to point at rather than guess at.
 */
export interface DeinterlaceStats {
    /** Frames filtered with a real frame on either side: the good case. */
    filtered: number;
    /**
     * Frames the element presented that the filter never saw, counted from the
     * gaps in `presentedFrames` (`mozPaintedFrames` on Firefox). The neighbours
     * of the frames either side of a gap are further apart in time than the
     * filter believes, so its idea of what moved is wrong. A page that sees
     * this climbing is asking the filter
     * to keep up with more than it can.
     */
    missed: number;
    /**
     * Frames the browser decoded and threw away without presenting, as the
     * element itself counts them. This is the machine being behind rather than
     * this filter: it happens with the deinterlacer off as well.
     */
    dropped: number;
    /**
     * Frames filtered with a copy of themselves standing in for a neighbour,
     * which is the start of a stream, the frame a seek lands on, and the last
     * frame before playback stops. Expected in ones and twos; a stream of them
     * means the held frames keep being thrown away.
     */
    degraded: number;
    /** Times the held frames were dropped as stale: seeks, and stream changes. */
    discontinuities: number;
    /**
     * Times the schedule was restarted from the clock instead of following on
     * from the last picture: a seek, a stall, a cadence change, or a missed
     * frame. Climbing during steady playback means the cadence is not holding.
     * (otya)
     */
    resynced: number;
    /** Fields skipped because their display time passed or disagreed with the presentation clock. */
    late: number;
    /**
     * Times the presentation queue was reset because its scheduled lead exceeded
     * the useful display window.
     */
    queueResetted: number;
    /** Frames presented per second over the last report. */
    fps: number;
    /**
     * Average rendering-thread time per input frame spent uploading, filtering
     * and presenting during the last report. Excludes GPU execution time and,
     * when rendering in a Worker, time spent on the main thread.
     */
    frameMs: number;
    /**
     * The largest number of pictures queued during the last reporting interval,
     * across both the field-rate and film scheduling paths.
     */
    maxQueuedFields: number;
    /** Pictures actually copied to the canvas per second. */
    outputFps: number;
    /**
     * GPU processing time, supported only in Chrome. On ANGLE's Metal backend
     * it spans command buffers rather than the work in them, so it overstates
     * anything split into many small passes; a change is best judged by its
     * direction here and by a synchronous readback in isolation.
     */
    gpuMs: number | undefined;
    /** Whether 2:3 pulldown has been detected and the frames are shown at 24p. */
    film: boolean;
    /**
     * Why requested film reconstruction is currently unavailable, or null
     * while healthy. The requesting option (`film`) stays as the
     * caller set it -- intent is preserved -- while pictures continue through
     * plain YADIF. Cleared on the next retry (start, scan change, resize, or
     * re-setting the option); a repeated failure notifies again as a new
     * episode. Always null when film reconstruction is not requested.
     */
    filmError?: string | null;
}
export interface DeinterlacerOptions {
    /** Rendering target, defaulting to `main`; `auto` prefers the bundled Worker and falls back to the main thread if initialization fails. */
    rendering?: "auto" | "worker" | "main";
    /** The module Worker's URL, defaulting to the file bundled with the package. */
    workerUrl?: string | URL;
    /**
     * Whether to show a picture for every field rather than for every frame.
     *
     * Interlaced video carries two moments in each frame, and one output frame
     * per input frame throws the second one away: motion that was captured
     * fifty or sixty times a second is shown twenty-five or thirty. With this
     * on, each frame is filtered twice -- once keeping the field that came
     * first and once keeping the other -- and the second picture is put up half
     * a frame after the first, which is the moment it was taken at. Motion is
     * as smooth as the broadcast was, at twice the filtering.
     *
     * It needs a display that can show them: at 59.94 fields a second there is
     * one refresh of a 60 Hz screen for each, and nothing to spare.
     *
     * With `spatialCheck`, this is which of yadif's four modes runs: off/on is
     * `send_frame`, on/on is `send_field`, and the two with `spatialCheck` off
     * are the `nospatial` pair.
     */
    doubleRate?: boolean;
    /**
     * Whether to let the local vertical range widen what the temporal check
     * allows. This is yadif's default and its `nospatial` mode turns it off.
     */
    spatialCheck?: boolean;
    /**
     * Called about once a second while frames are arriving, and not at all while
     * nothing is playing -- there is nothing to say about a filter that is not
     * being asked for anything.
     */
    onStats?(stats: DeinterlaceStats): void;
    /**
     * Whether to detect 2:3 pulldown and show film at 24 frames a second.
     * Frames that are not film are filtered as usual. Needs
     * `EXT_color_buffer_float`.
     */
    film?: boolean;
    /**
     * Called when a rendering resource fails after construction: a GPU film detector that throws mid-stream,
     * a Worker that died twice, or a lost WebGL context.
     * The same message is dispatched as a `failure` event.
     * This option lets callers install the handler alongside `onStats`.
     */
    onFailure?(message: string): void;
    /**
     * Whether to draw the pulldown detection over the picture while `film` is enabled.
     */
    debug?: boolean;
    /** What to make the pictures between pictures with. See PictureInterpolator. */
    interpolator?: PictureInterpolator | null;
    /** What to put the pictures up with at a size of its own. See PictureScaler. */
    scaler?: PictureScaler | null;
}
/** Field information supplied by a player or another video source. */
export interface Scan {
    interlaced: boolean;
    topFieldFirst: boolean;
}
export interface VideoState {
    start: number;
    codedSize?: {
        width: number;
        height: number;
    };
    scan?: Scan;
}
export interface DeinterlacerEventMap {
    stats: CustomEvent<DeinterlaceStats>;
    /** A rendering resource failed after construction; detail is the reason. */
    failure: CustomEvent<string>;
}
/** Whether this browser has the two things the deinterlacer is built on. */
export declare function supportsDeinterlace(): boolean;
/**
 * Puts a deinterlaced copy of a `<video>` over the top of it.
 *
 * ```ts
 * const deinterlacer = new Deinterlacer(video);
 * deinterlacer.start();
 * ```
 *
 * `start()` wraps the element in a positioned `<div>` and adds a canvas over
 * it. The canvas takes no pointer events, so anything the page put on the
 * element still works, but it does cover the element's own controls; a page
 * that wants controls with this on has to draw them itself. `stop()` hides the
 * canvas again, which is all it takes to compare the two.
 *
 * While frames are arriving, the current counters are also dispatched as a
 * `stats` event about once a second. The optional `onStats` callback receives
 * the same snapshot for callers that prefer a constructor option.
 */
export declare class Deinterlacer extends EventTarget {
    #private;
    /** Receive fMP4 from the player and decode supplemental input only above 1.25x playback speed. */
    readonly encodedVideo: EncodedVideoFrames | null;
    constructor(video: HTMLVideoElement, options?: DeinterlacerOptions);
    get running(): boolean;
    /** The HTML canvas currently placed over the media element. */
    get canvas(): HTMLCanvasElement;
    /** Whether the caller wants filtering, independently of the current source. */
    get enabled(): boolean;
    set enabled(enabled: boolean);
    /** Update whether the source needs filtering and which field comes first. */
    set scan(scan: Scan | null);
    get scan(): Scan | null;
    set videoTimeline(timeline: readonly VideoState[]);
    get videoTimeline(): readonly VideoState[];
    /**
     * What to put on the screen for fullscreen: the `<div>` holding both the
     * element and the canvas once there is one, and the element itself before
     * that. Fullscreening the element alone would leave the canvas behind in
     * the page, and with it the only deinterlaced picture there is.
     */
    get container(): HTMLElement;
    /** Whether a picture goes up for every field rather than every frame. */
    get doubleRate(): boolean;
    set doubleRate(doubleRate: boolean);
    get spatialCheck(): boolean;
    set spatialCheck(spatialCheck: boolean);
    get film(): boolean;
    set film(film: boolean);
    get debug(): boolean;
    set debug(debug: boolean);
    get interpolator(): PictureInterpolator | null;
    set interpolator(interpolator: PictureInterpolator | null);
    get scaler(): PictureScaler | null;
    /**
     * Setting the same scaler again asks it for the size afresh, for a page
     * that changed something the size depends on that this cannot see.
     */
    set scaler(scaler: PictureScaler | null);
    start(): void;
    /** Take the deinterlaced picture away, leaving the element's own showing. */
    stop(): void;
    destroy(): void;
    /**
     * Copy the picture currently represented by the deinterlacer.
     *
     * The WebGL drawing buffer is deliberately not preserved between browser
     * composites. Repeating the exact draw path of the presented picture before
     * `createImageBitmap` makes a snapshot reliable without imposing the
     * permanent cost of `preserveDrawingBuffer` on ordinary playback.
     */
    capture(): Promise<ImageBitmap>;
    addEventListener<K extends keyof DeinterlacerEventMap>(type: K, listener: (event: DeinterlacerEventMap[K]) => void, options?: boolean | AddEventListenerOptions): void;
    addEventListener(type: string, listener: EventListenerOrEventListenerObject | null, options?: boolean | AddEventListenerOptions): void;
    removeEventListener<K extends keyof DeinterlacerEventMap>(type: K, listener: (event: DeinterlacerEventMap[K]) => void, options?: boolean | EventListenerOptions): void;
    removeEventListener(type: string, listener: EventListenerOrEventListenerObject | null, options?: boolean | EventListenerOptions): void;
}
