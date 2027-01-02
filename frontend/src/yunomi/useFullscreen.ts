import { useEffect, useSyncExternalStore, type RefObject } from 'react';

import { loadFullscreenLandscape, lockLandscape, unlockOrientation } from './landscapeLock';
import { browserStorage } from './volume';
import { usePlayerTile } from './playerTile';
import { useWatchMini } from './WatchHost';
import {
  fillWindow,
  releaseFullscreen,
  subscribeWindowFill,
  unfillWindow,
  windowFillChosen,
  windowFillElement,
} from './windowFill';

// useFullscreen は、プレイヤーを全画面にする。映像だけでなく、操作バーや重ねたものも一緒に出す。
// 全画面にするのは、視聴の画面の外枠か、並べた画面 (#2925) の枚の外枠 (target) にする。プレイヤーの要素 (box) を全画面にすると、局を替えてプレイヤーを作り直したときに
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
  // active は、全画面か、ウィンドウいっぱいに広げているか。どちらも、映像の外が見えない。
  active: boolean;
  toggle: () => void;
  // windowFilled は、利用者が選んで、ウィンドウいっぱいに広げているか (#3327)。全画面の代わりに広げているときは false。
  windowFilled: boolean;
  // toggleWindowFill は、全画面にせずに、ウィンドウいっぱいに広げるのを切り替える (#3327)。使えないときは null。
  toggleWindowFill: (() => void) | null;
} {
  // 全画面かは、文書から読む。局を替えて作り直したプレイヤーも、全画面のまま描き始め、描いてから見張り始めるまでの変化も取りこぼさない。
  // 全画面の API のないブラウザ (iPhone の Safari など) では、fullscreenElement が undefined になる。
  // 並べた画面 (#2925) では、全画面か広げているのが、この枚の外枠か、このプレイヤーを含む要素のときだけ、全画面とみなす。
  // ほかの枚を全画面にしている間も、この枚は重ねて描く表示 (操作バーなど) を全画面のものにしない。
  const scoped = usePlayerTile() !== null;
  const owns = (element: Element | null | undefined) =>
    element != null &&
    (!scoped ||
      element === target ||
      (boxRef.current !== null && element.contains(boxRef.current)));
  const fullscreen = useSyncExternalStore(
    (onChange) => {
      doc.addEventListener('fullscreenchange', onChange);

      return () => doc.removeEventListener('fullscreenchange', onChange);
    },
    () => owns(doc.fullscreenElement),
  );
  const filled = useSyncExternalStore(subscribeWindowFill, () => owns(windowFillElement()));
  const chosen = useSyncExternalStore(subscribeWindowFill, windowFillChosen);
  const mini = useWatchMini();

  const detached = doc !== document;
  useEffect(() => {
    // 小さなプレイヤーに移ったら、全画面と同じく、広げた表示を戻す。別のウィンドウに出したときも戻す。戻さないと、元のウィンドウに
    // 残った外枠が、画面を黒く覆ったままになる (#3327)。並べた画面で、ほかの枚を広げていれば、そのままにする。
    const element = windowFillElement();
    if (mini || (detached && element !== null && (!scoped || element === target))) {
      unfillWindow();
    }
  }, [mini, detached, scoped, target]);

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
      releaseFullscreen(doc);
    };
  }, [doc]);

  // fillTarget は、全画面にするか広げる要素を返す。
  const fillTarget = () => {
    const box = boxRef.current;

    return box !== null &&
      target !== null &&
      target.ownerDocument === box.ownerDocument &&
      target.contains(box)
      ? target
      : box;
  };
  // 全画面の API が使えないときは、全画面の操作で広げるので、同じ操作を 2 つ出さない。別のウィンドウは、いつもウィンドウいっぱいに映す。
  const fillable =
    !detached && doc.fullscreenEnabled !== false && typeof doc.exitFullscreen === 'function';

  return {
    active: fullscreen || filled,
    windowFilled: filled && chosen,
    toggleWindowFill: fillable
      ? () => {
          // 全画面の代わりに広げていれば、縮めずに、利用者が選んだ表示にする。
          if (owns(windowFillElement()) && windowFillChosen()) {
            unfillWindow();

            return;
          }
          unfillWindow();
          const element = fillTarget();
          if (element === null) {
            return;
          }
          if (doc.fullscreenElement == null) {
            fillWindow(element, true);

            return;
          }
          // 全画面の間は、抜けてから広げる。抜けられなければ、全画面のままにする。
          void doc
            .exitFullscreen()
            .then(() => fillWindow(element, true))
            .catch(() => {});
        }
      : null,
    toggle: () => {
      // 全画面の代わりに広げていれば戻す。利用者が選んで広げていれば、戻してから全画面にする。
      if (owns(windowFillElement()) && !windowFillChosen()) {
        unfillWindow();

        return;
      }
      // 並べた画面で、ほかの枚を広げていれば、その枚を戻してから、この枚を広げる。
      unfillWindow();
      const box = boxRef.current;
      const doc = box?.ownerDocument ?? document;
      if (doc.fullscreenElement == null || (scoped && !owns(doc.fullscreenElement))) {
        const element = fillTarget();
        if (element === null) {
          return;
        }
        if (doc.fullscreenEnabled === false || typeof element.requestFullscreen !== 'function') {
          fillWindow(element);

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
            fillWindow(element);
          });
      } else if (typeof doc.exitFullscreen === 'function') {
        void doc.exitFullscreen().catch(() => {});
      }
    },
  };
}
