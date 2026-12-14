import { useEffect, useState, type RefObject } from 'react';

import { loadFullscreenLandscape, lockLandscape, unlockOrientation } from './landscapeLock';
import { browserStorage } from './volume';

// useFullscreen は、プレイヤーを全画面にする。映像だけでなく、操作バーや重ねたものも一緒に出す。
// 全画面にするのは、視聴の画面の外枠 (target) にする。プレイヤーの要素 (box) を全画面にすると、局を替えてプレイヤーを作り直したときに
// 要素ごと消えて全画面が解けるからである (#2812)。外枠がないとき (視聴の画面のホストの外) と、プレイヤーを別のウィンドウに
// 移しているとき (外枠と文書が違う) は、プレイヤーの要素を全画面にする。
// 端末の設定で選んでいれば、全画面にしたら横向きに固定し、全画面を抜けたら戻す (#1599)。
export function useFullscreen(
  boxRef: RefObject<HTMLElement | null>,
  target: HTMLElement | null = null,
): {
  active: boolean;
  toggle: () => void;
} {
  // 局を替えて作り直したプレイヤーは、全画面のまま描き始めるので、今の文書の状態から始める。
  const [active, setActive] = useState(() => document.fullscreenElement != null);

  useEffect(() => {
    const update = () => {
      const fullscreen = document.fullscreenElement !== null;
      setActive(fullscreen);
      // 戻るボタンや Esc で抜けたときも、固定した向きを戻す。
      if (!fullscreen) {
        unlockOrientation();
      }
    };
    document.addEventListener('fullscreenchange', update);

    return () => {
      document.removeEventListener('fullscreenchange', update);
      // 全画面のまま画面を離れても (スリープタイマーで一覧へ戻るなど)、固定した向きを残さない。
      // 局を替えてプレイヤーを作り直すときは、外枠が全画面のまま残るので、固定も残す。
      const element = document.fullscreenElement;
      if (element == null || !element.isConnected) {
        unlockOrientation();
      }
    };
  }, []);

  return {
    active,
    toggle: () => {
      const box = boxRef.current;
      const doc = box?.ownerDocument ?? document;
      if (doc.fullscreenElement === null) {
        const element =
          box != null && target !== null && target.ownerDocument === doc && target.contains(box)
            ? target
            : box;
        void element
          ?.requestFullscreen()
          .then(() => {
            if (loadFullscreenLandscape(browserStorage())) {
              lockLandscape();
            }
          })
          .catch(() => {});
      } else {
        void doc.exitFullscreen().catch(() => {});
      }
    },
  };
}
