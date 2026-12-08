import { useEffect, useEffectEvent, useRef } from 'react';

import type { PlayerMedia } from './playerMedia';

// usePictureInPictureReturn は、プレイヤーが別のウィンドウ (Document Picture-in-Picture) からこのページに戻ったときに、onReturn を呼ぶ (#2611)。
// Chromium は別のウィンドウの文書へ移して戻した video 要素の requestVideoFrameCallback を呼ばなくなる。登録し直しても、
// 一時停止して再生しても、シークしても戻らず、映像を読み直すと戻る。フレームの通知に頼る機能 (CM の自動スキップ、映像に重ねる描画、
// 遅れの計測など) が止まったままにならないよう、戻ったら読み直させる。
// resumeWith を渡すと、戻ったときに一時停止していれば、再生を始めるまで onReturn を待つ。読み直すと再生を始めてしまう再生元
// (ライブ) で、利用者が止めた映像を勝手に動かさないために使う。止まっている間は、フレームの通知が要らない。
export function usePictureInPictureReturn(
  open: boolean,
  onReturn: () => void,
  resumeWith: Pick<
    PlayerMedia,
    'paused' | 'addEventListener' | 'removeEventListener'
  > | null = null,
): void {
  const wasOpen = useRef(open);
  const returned = useEffectEvent(onReturn);
  const pausedMedia = useEffectEvent(() => (resumeWith?.paused === true ? resumeWith : null));
  useEffect(() => {
    const back = wasOpen.current && !open;
    wasOpen.current = open;
    if (!back) {
      return;
    }
    const media = pausedMedia();
    if (media === null) {
      returned();

      return;
    }
    const play = () => {
      media.removeEventListener('play', play);
      returned();
    };
    media.addEventListener('play', play);

    // 再生を始める前にまた別のウィンドウへ出したら、待つのをやめる。次に戻ったときに改めて決める。
    return () => media.removeEventListener('play', play);
  }, [open]);
}
