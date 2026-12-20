import { useEffect, useState, useSyncExternalStore, type RefObject } from 'react';

import { loadFullscreenLandscape, lockLandscape, unlockOrientation } from './landscapeLock';
import { browserStorage } from './volume';

// useFullscreen は、プレイヤーを全画面にする。映像だけでなく、操作バーや重ねたものも一緒に出す。
// 全画面にするのは、視聴の画面の外枠 (target) にする。プレイヤーの要素 (box) を全画面にすると、局を替えてプレイヤーを作り直したときに
// 要素ごと消えて全画面が解けるからである (#2812)。外枠がないとき (視聴の画面のホストの外) と、プレイヤーを別のウィンドウに
// 移しているとき (外枠と文書が違う) は、プレイヤーの要素を全画面にする。
// 端末の設定で選んでいれば、全画面にしたら横向きに固定し、全画面を抜けたら戻す (#1599)。
// doc は、プレイヤーがある文書。プレイヤーを別のウィンドウに移している間は、そのウィンドウの文書を渡す。
// 全画面の API が使えないとき (iPadOS のホーム画面に追加したアプリなど) と、全画面を拒まれたときは、プレイヤーをウィンドウいっぱいに
// 広げて、全画面の代わりにする (#2775)。拒まれた理由は、コンソールに出す。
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

  // filled は、全画面の代わりに、ウィンドウいっぱいに広げている要素と、広げる前の style。
  const [filled, setFilled] = useState<{ element: HTMLElement; style: string } | null>(null);
  useEffect(() => {
    if (filled === null) {
      return;
    }
    // 全画面と同じく、Esc で抜ける。
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setFilled(null);
      }
    };
    doc.addEventListener('keydown', onKeyDown);

    return () => {
      doc.removeEventListener('keydown', onKeyDown);
      // oxlint-disable-next-line react/immutability -- DOM の要素は書き換えて使うもので、effect の中で戻しているため (#2626)
      filled.element.style.cssText = filled.style;
    };
  }, [filled, doc]);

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

  // fill は、element をウィンドウいっぱいに広げる。全画面の API と違ってブラウザの枠は消えないが、映像と操作バーを大きく出せる。
  const fill = (element: HTMLElement) => {
    const style = element.style.cssText;
    Object.assign(element.style, {
      position: 'fixed',
      inset: '0',
      width: '100vw',
      height: '100dvh',
      zIndex: '1000',
      background: 'black',
    });
    setFilled({ element, style });
  };

  return {
    active: active || filled !== null,
    toggle: () => {
      if (filled !== null) {
        setFilled(null);

        return;
      }
      const box = boxRef.current;
      const doc = box?.ownerDocument ?? document;
      if (doc.fullscreenElement === null) {
        const element =
          box != null && target !== null && target.ownerDocument === doc && target.contains(box)
            ? target
            : box;
        if (element == null) {
          return;
        }
        if (doc.fullscreenEnabled === false || typeof element.requestFullscreen !== 'function') {
          fill(element);

          return;
        }
        void element
          .requestFullscreen()
          .then(() => {
            if (loadFullscreenLandscape(browserStorage())) {
              lockLandscape();
            }
          })
          .catch((error: unknown) => {
            console.warn(
              'the browser refused to enter fullscreen; filling the window instead',
              error,
            );
            fill(element);
          });
      } else {
        void doc.exitFullscreen().catch(() => {});
      }
    },
  };
}
