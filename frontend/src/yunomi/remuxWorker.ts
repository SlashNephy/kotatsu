/// <reference lib="webworker" />
// ブラウザの中で詰め替える経路 (設計書 7.2) の worker。
// TS を読んで PES に分け (tsDemux)、HEVC の映像と AAC の音声を fMP4 に詰め替えて (hevcRemuxer)、メインスレッドへ渡す。
// MSE に入れるのはメインスレッドで行う (remuxSink)。worker の中の MediaSource は、使えないブラウザがあるため。
import { BroadcastRates } from './broadcastRates';
import { chooseAudioPid } from './decodeAudio';
import { HevcRemuxer } from './hevcRemuxer';
import type { FromRemuxWorker, RemuxPrivateStream, ToRemuxWorker } from './remuxProtocol';
import { decodeStreamEndpoint } from './route';
import { streamTypes, TsDemuxer, type TsPes, type TsStream } from './tsDemux';

declare const self: DedicatedWorkerGlobalScope;

// progressIntervalMs は、読んだ量と放送の内訳を送る間隔。
const progressIntervalMs = 1_000;
// sliceBytes は、続きを読んでよいかを確認するまでに、続けて詰め替える量。
const sliceBytes = 256 * 1024;
// maxEarlyCaptions は、時刻が決まる前に届いた字幕を取っておく数の上限。
const maxEarlyCaptions = 32;

type Loading = {
  load: number;
  abort: AbortController;
  // ready は、続きを読んでよいか。resume は、読むのを待っている間の、待ちを解く関数。
  ready: boolean;
  resume: (() => void) | null;
  selectAudio: (pid: number) => void;
};

let loading: Loading | null = null;

function post(message: FromRemuxWorker, transfer: Transferable[] = []): void {
  self.postMessage(message, transfer);
}

self.onmessage = (event: MessageEvent<ToRemuxWorker>) => {
  // 専用の Worker に送れるのは、作った画面のスレッドだけで、そのメッセージの origin は空になる (Chromium と Firefox)。
  // 空にしないブラウザでも通るよう、同じ origin も受け、ほかの origin のものは読まない。
  if (event.origin !== '' && event.origin !== self.location.origin) {
    return;
  }
  const message = event.data;
  switch (message.type) {
    case 'load':
      stop();
      void read(message.load, message.url, message.audioPid);
      break;
    case 'stop':
      stop();
      break;
    case 'flow':
      if (loading?.load === message.load) {
        loading.ready = message.ready;
        if (message.ready) {
          wake(loading);
        }
      }
      break;
    case 'selectAudio':
      loading?.selectAudio(message.pid);
      break;
  }
};

function stop(): void {
  if (loading !== null) {
    loading.abort.abort();
    wake(loading);
    loading = null;
  }
}

function wake(current: Loading): void {
  const resume = current.resume;
  current.resume = null;
  resume?.();
}

async function read(load: number, url: string, audioPid: number | null): Promise<void> {
  const abort = new AbortController();
  let preferred = audioPid;
  let audios: readonly TsStream[] = [];
  let early: TsPes[] = [];
  const remuxer = new HevcRemuxer({
    onOpen: (video, audio) => post({ type: 'open', load, video, audio }),
    onInit: (track, init) => post({ type: 'init', load, track, init }),
    onSegment: (track, data) => {
      const owned = data as Uint8Array<ArrayBuffer>;
      post({ type: 'segment', load, track, data: owned }, [owned.buffer]);
    },
    onOrigin: (ticks) => post({ type: 'origin', load, ticks }),
    onPicture: ({ width, height }) => post({ type: 'picture', load, width, height }),
    onUnsupportedAudio: () => post({ type: 'unsupportedAudio', load }),
  });
  const applyAudio = () => {
    const current = chooseAudioPid(
      audios.map((stream) => stream.pid),
      preferred,
    );
    remuxer.selectAudio(current);
    post({
      type: 'audio',
      load,
      available: audios.map(({ pid, componentTag }) => ({ pid, componentTag })),
      current,
    });
  };
  const postCaption = (pes: TsPes): boolean => {
    // 文字スーパーは時刻を持たないので、届いたときの映像の時刻で出す。
    const time = pes.pts === null ? remuxer.videoTime() : remuxer.timeOf(pes.pts);
    if (time === null) {
      return false;
    }
    const data = pes.data.slice().buffer;
    const stream: RemuxPrivateStream = {
      kind: pes.kind === 'captions' ? 'captions' : 'superimpose',
      pid: pes.pid,
      data,
      pts: Math.max(time, 0),
    };
    post({ type: 'private', load, stream }, [data]);

    return true;
  };
  const demuxer = new TsDemuxer({
    serviceId: null,
    videoType: streamTypes.hevcVideo,
    onProgram: (program) => {
      ({ audios } = program);
      applyAudio();
    },
    onPes: (pes) => {
      switch (pes.kind) {
        case 'video':
          remuxer.pushVideo(pes);
          if (early.length > 0) {
            early = early.filter((caption) => !postCaption(caption));
          }
          break;
        case 'audio':
          remuxer.pushAudio(pes.pid, pes);
          break;
        case 'captions':
        case 'superimpose':
          if (!postCaption(pes)) {
            early = [...early, pes].slice(-maxEarlyCaptions);
          }
          break;
      }
    },
  });
  const current: Loading = {
    load,
    abort,
    ready: true,
    resume: null,
    selectAudio: (pid) => {
      if (preferred !== pid) {
        preferred = pid;
        applyAudio();
      }
    },
  };
  loading = current;
  const { signal } = abort;
  const rates = new BroadcastRates();
  let bytesRead = 0;
  let reportedAt = Number.NEGATIVE_INFINITY;
  const report = () => {
    reportedAt = performance.now();
    post({ type: 'progress', load, bytesRead, rates: rates.snapshot() });
  };
  try {
    // 受け取った URL をそのまま読まずに、決まったパスへ組み直し、ほかのホストやパスを読まないようにする。
    const endpoint = decodeStreamEndpoint(url);
    if (endpoint === null) {
      throw new Error('the stream is neither a live stream nor a recording');
    }
    const response = await fetch(endpoint, {
      signal,
      cache: 'no-store',
      credentials: 'same-origin',
    });
    if (!response.ok || response.body === null) {
      throw new Error(`failed to read the stream: ${response.status}`);
    }
    const reader = response.body.getReader();
    for (;;) {
      const { done, value } = await reader.read();
      if (done) {
        break;
      }
      bytesRead += value.length;
      // 受け取ったところで数え、受け取った時刻と PCR の組を作る。待った時間を、放送の時計に入れないためである。
      rates.push(value, Date.now());
      for (let offset = 0; offset < value.length; offset += sliceBytes) {
        while (!current.ready && !signal.aborted) {
          await new Promise<void>((resolve) => {
            current.resume = resolve;
          });
        }
        if (signal.aborted) {
          return;
        }
        demuxer.push(value.subarray(offset, offset + sliceBytes));
      }
      if (performance.now() - reportedAt >= progressIntervalMs) {
        report();
      }
    }
    demuxer.flush();
    remuxer.flush();
    report();
    post({ type: 'finish', load });
  } catch (error) {
    if (!signal.aborted) {
      // 読み込みを止めて、サーバーに無駄な読み込みをさせない。
      abort.abort();
      post({
        type: 'error',
        load,
        message: error instanceof Error ? error.message : String(error),
      });
    }
  }
}
