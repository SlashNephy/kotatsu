// demo/stream-hls.js の型。実装を JavaScript で書く理由は、demo/stream-loop.d.ts と同じ。
import type { StreamIndex } from './stream-loop.js';

export function livePlaylist(index: StreamIndex, now: number): string;
export function recordingPlaylist(index: StreamIndex, seconds: number): string;
export function segment(index: StreamIndex, number: number): Uint8Array;
