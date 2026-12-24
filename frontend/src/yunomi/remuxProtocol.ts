// ブラウザの中で詰め替える経路 (設計書 7.2) の、メインスレッドと worker のやり取り。
import type { BroadcastRatesSnapshot } from './broadcastRates';
import type { RemuxInit, RemuxTrack } from './hevcRemuxer';

export type ToRemuxWorker =
  | { type: 'load'; load: number; url: string; audioPid: number | null }
  | { type: 'stop' }
  // flow は、続きを読んでよいか。十分にバッファしたら止める。
  | { type: 'flow'; load: number; ready: boolean }
  | { type: 'selectAudio'; pid: number };

export type RemuxPrivateStream = {
  kind: 'captions' | 'superimpose';
  pid: number;
  data: ArrayBuffer;
  // pts は、映像の要素の時刻 (秒)。
  pts: number;
};

export type FromRemuxWorker = { load: number } & (
  | { type: 'open'; video: RemuxInit; audio: RemuxInit | null }
  | { type: 'init'; track: RemuxTrack; init: RemuxInit }
  | { type: 'segment'; track: RemuxTrack; data: Uint8Array<ArrayBuffer> }
  | { type: 'origin'; ticks: number }
  | { type: 'picture'; width: number; height: number }
  | { type: 'private'; stream: RemuxPrivateStream }
  | {
      type: 'audio';
      available: { pid: number; componentTag: number | null }[];
      current: number | null;
    }
  // unsupportedAudio は、選んだ音声を、この経路では鳴らせない。
  | { type: 'unsupportedAudio' }
  | { type: 'progress'; bytesRead: number; rates: BroadcastRatesSnapshot }
  | { type: 'finish' }
  | { type: 'error'; message: string }
);
