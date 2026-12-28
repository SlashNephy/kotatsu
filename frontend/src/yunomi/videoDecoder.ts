import { useSyncExternalStore } from 'react';

import { browserStorage } from './volume';

// ブラウザの中でデコードする経路 (設計書 7.2) で、映像に使うデコーダの設定。

// videoDecoders は、選べるデコーダ。builtin は Kotatsu で保守する Rust のデコーダ (vendor/mpeg2-decoder)、ffmpeg は FFmpeg の mpeg2video。
export const videoDecoders = ['builtin', 'ffmpeg'] as const;
export type VideoDecoderName = (typeof videoDecoders)[number];

// storageKey は、デコーダを保存するキー。乱れずに間に合うかは端末とブラウザによるので、ほかの端末とは同期しない。
const storageKey = 'kotatsu.player.videoDecoder';
// changeEvent は、同じタブの中で変えたことを通知するイベント。storage イベントは、ほかのタブにしか届かない。
const changeEvent = 'kotatsu:video-decoder';

// loadVideoDecoder は、使うデコーダを読む。保存していないか、知らない値か、読めなければ、速い builtin を返す。
export function loadVideoDecoder(storage: Pick<Storage, 'getItem'> | null): VideoDecoderName {
  try {
    const stored = storage?.getItem(storageKey);

    return videoDecoders.find((name) => name === stored) ?? 'builtin';
  } catch {
    return 'builtin';
  }
}

function subscribe(onChange: () => void): () => void {
  window.addEventListener('storage', onChange);
  window.addEventListener(changeEvent, onChange);

  return () => {
    window.removeEventListener('storage', onChange);
    window.removeEventListener(changeEvent, onChange);
  };
}

function getSnapshot(): VideoDecoderName {
  return loadVideoDecoder(browserStorage());
}

// useVideoDecoder は、使うデコーダと、それを変える関数を返す。ほかのタブで変えても追う。
export function useVideoDecoder(): [VideoDecoderName, (name: VideoDecoderName) => void] {
  const name = useSyncExternalStore(subscribe, getSnapshot);

  return [
    name,
    (next) => {
      try {
        browserStorage()?.setItem(storageKey, next);
      } catch {
        // 書けなければ、次に開いたときは既定に戻るだけ。
      }
      window.dispatchEvent(new Event(changeEvent));
    },
  ];
}
