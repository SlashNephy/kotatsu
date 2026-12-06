import { useEffect, useRef, useInsertionEffect } from 'react';

import type { PlayerFrameMetadata, PlayerMedia } from './playerMedia';

// VideoFrame は、映ったフレーム 1 つ分の通知。
export type VideoFrame = {
  // mediaTime は、そのフレームの時刻 (requestVideoFrameCallback の mediaTime)。
  // requestVideoFrameCallback のないブラウザと、timeupdate で呼んだときは null で、そのときは currentTime を使う。
  mediaTime: number | null;
  // presented は、フレームが映ったことの通知かどうか。timeupdate で呼んだときは false で、映ったフレームと結びつかない。
  presented: boolean;
};

// useVideoFrames は、video にフレームが映るごとに onFrame を呼ぶ (#1512)。
// requestVideoFrameCallback があれば使い、なければ requestAnimationFrame で代える。一時停止の間は、requestVideoFrameCallback は来ない。
// 取りこぼしを防ぐため、timeupdate でも呼ぶ。video を作り直したら (画質の切り替え、つなぎ直し)、付け直す。
export function useVideoFrames(
  media: PlayerMedia | null,
  onFrame: (frame: VideoFrame) => void,
): void {
  const handler = useRef(onFrame);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    handler.current = onFrame;
  });
  useEffect(() => {
    if (media === null) {
      return;
    }
    let stopped = false;
    let cancel: () => void;
    // 呼ぶときは media から呼ぶ (取り出して呼ぶと、メソッドの this が外れる)。
    if (
      media.requestVideoFrameCallback !== undefined &&
      media.cancelVideoFrameCallback !== undefined
    ) {
      let id = 0;
      const next = (_now: number, metadata: PlayerFrameMetadata) => {
        if (stopped) {
          return;
        }
        id = media.requestVideoFrameCallback?.(next) ?? 0;
        handler.current({ mediaTime: metadata.mediaTime, presented: true });
      };
      id = media.requestVideoFrameCallback(next);
      cancel = () => media.cancelVideoFrameCallback?.(id);
    } else {
      let id = 0;
      const next = () => {
        if (stopped) {
          return;
        }
        id = requestAnimationFrame(next);
        handler.current({ mediaTime: null, presented: true });
      };
      id = requestAnimationFrame(next);
      cancel = () => cancelAnimationFrame(id);
    }
    const onTimeUpdate = () => handler.current({ mediaTime: null, presented: false });
    media.addEventListener('timeupdate', onTimeUpdate);

    return () => {
      stopped = true;
      cancel();
      media.removeEventListener('timeupdate', onTimeUpdate);
    };
  }, [media]);
}
