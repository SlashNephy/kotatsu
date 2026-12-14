import { useEffect, useSyncExternalStore, type RefObject } from 'react';

import { loadFullscreenLandscape, lockLandscape, unlockOrientation } from './landscapeLock';
import { browserStorage } from './volume';

// useFullscreen は、プレイヤーを全画面にする。映像だけでなく、操作バーや重ねたものも一緒に出す。
// 全画面にするのは、視聴の画面の外枠 (target) にする。プレイヤーの要素 (box) を全画面にすると、局を替えてプレイヤーを作り直したときに
// 要素ごと消えて全画面が解けるからである (#2812)。外枠がないとき (視聴の画面のホストの外) と、プレイヤーを別のウィンドウに
// 移しているとき (外枠と文書が違う) は、プレイヤーの要素を全画面にする。
// 端末の設定で選んでいれば、全画面にしたら横向きに固定し、全画面を抜けたら戻す (#1599)。
// doc は、プレイヤーがある文書。プレイヤーを別のウィンドウに移している間は、そのウィンドウの文書を渡す。
export function useFullscreen(
  boxRef: RefObject<HTMLElement | null>,
  target: HTMLElement | null = null,
  doc: Document = document,
): {
  active: boolean;
  toggle: () => void;
} {
  // 全画面かは、文書から読む。局を替えて作り直したプレイヤーも、全画面のまま描き始め、描いてから見張り始めるまでの変化も取りこぼさない。
  const active = useSyncExternalStore(
    (onChange) => {
      doc.addEventListener('fullscreenchange', onChange);

      return () => doc.removeEventListener('fullscreenchange', onChange);
    },
    () => doc.fullscreenElement != null,
  );

  useEffect(() => {
    // 戻るボタンや Esc で抜けたときも、固定した向きを戻す。
    const update = () => {
      if (doc.fullscreenElement == null) {
        unlockOrientation();
      }
    };
    doc.addEventListener('fullscreenchange', update);

    return () => {
      doc.removeEventListener('fullscreenchange', update);
      // 全画面のまま画面を離れても (スリープタイマーで一覧へ戻るなど)、固定した向きを残さない。
      // 局を替えてプレイヤーを作り直すときは、外枠が全画面のまま残るので、固定も残す。
      const element = doc.fullscreenElement;
      if (element == null || !element.isConnected) {
        unlockOrientation();
      }
    };
  }, [doc]);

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
