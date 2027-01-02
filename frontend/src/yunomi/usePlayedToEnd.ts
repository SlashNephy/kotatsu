import { useEffect, useEffectEvent, useState } from 'react';

import type { PlayerMedia } from './playerMedia';
import { endedEarly } from './reconnect';

// usePlayedToEnd は、再生元を終わりまで再生して止まっているかどうかを返す (#3273)。もう一度再生するか、シークしたら、false に戻す。
// 配信が途中で切れたときも映像の要素は終わったことにするので、再生の位置が終わりの近くのときだけ、終わりまで再生したとみなす。
export function usePlayedToEnd(
  media: PlayerMedia | null,
  currentPosition: () => number,
  duration: number,
  // growing は、録画中かどうか。録り終えた所まで追いついて止まっても、終わりまで再生したことにしない。
  growing: boolean,
): boolean {
  // endedMedia は、終わりまで再生した要素。画質を変えて要素が作り直されたら、終わりまで再生したことにしない。
  const [endedMedia, setEndedMedia] = useState<PlayerMedia | null>(null);
  const markEnded = useEffectEvent((ended: PlayerMedia) => {
    if (!growing && !endedEarly(currentPosition(), duration)) {
      setEndedMedia(ended);
    }
  });

  useEffect(() => {
    if (media === null) {
      return;
    }
    const onEnded = () => markEnded(media);
    const onLeave = () => setEndedMedia(null);
    const leaving = ['play', 'seeking', 'loadstart'] as const;
    media.addEventListener('ended', onEnded);
    for (const type of leaving) {
      media.addEventListener(type, onLeave);
    }

    return () => {
      media.removeEventListener('ended', onEnded);
      for (const type of leaving) {
        media.removeEventListener(type, onLeave);
      }
    };
  }, [media]);

  return media !== null && endedMedia === media;
}
