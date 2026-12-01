import { useEffect, useEffectEvent, useRef } from 'react';

// useStartSeek は、開いたままのプレイヤーに URL で別の位置 start (秒) を渡されたら、その位置へシークする (#2393)。
// 小さなプレイヤーで再生している間に同じ録画の別の場面を開くと、プレイヤーを作り直さずに大きく戻すので、開いたときに
// 決めた位置は使われない。開いたときの位置は、プレイヤーが読み始める位置として渡すので、ここではシークしない。
// 位置のないリンクで開き直して位置がなくなったときは、今の位置のまま続ける。
// 同じ位置のリンクを開き直したときは、小さなプレイヤーを押して戻ったときと URL では見分けられないので、シークしない。
export function useStartSeek(start: number | undefined, seek: (seconds: number) => void): void {
  const previous = useRef(start);
  const seekTo = useEffectEvent((seconds: number) => seek(seconds));
  useEffect(() => {
    const changed = start !== undefined && start !== previous.current;
    previous.current = start;
    if (changed) {
      seekTo(start);
    }
  }, [start]);
}
