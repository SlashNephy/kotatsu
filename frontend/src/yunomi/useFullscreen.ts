import { useEffect, useSyncExternalStore, type RefObject } from 'react';

import { loadFullscreenLandscape, lockLandscape, unlockOrientation } from './landscapeLock';
import { browserStorage } from './volume';
import { usePlayerTile } from './playerTile';
import { useWatchMini } from './WatchHost';

// useFullscreen は、プレイヤーを全画面にする。映像だけでなく、操作バーや重ねたものも一緒に出す。
// 全画面にするのは、視聴の画面の外枠か、並べた画面 (#2925) の枚の外枠 (target) にする。プレイヤーの要素 (box) を全画面にすると、局を替えてプレイヤーを作り直したときに
// 要素ごと消えて全画面が解けるからである (#2812)。外枠がないとき (視聴の画面のホストの外) と、プレイヤーを別のウィンドウに
// 移しているとき (外枠と文書が違う) は、プレイヤーの要素を全画面にする。
// 端末の設定で選んでいれば、全画面にしたら横向きに固定し、全画面を抜けたら戻す (#1599)。
// doc は、プレイヤーがある文書。プレイヤーを別のウィンドウに移している間は、そのウィンドウの文書を渡す。
// 全画面の API が使えないとき (iPadOS のホーム画面に追加したアプリなど) と、全画面を拒まれたときは、プレイヤーをウィンドウいっぱいに
// 広げて、全画面の代わりにする (#2775)。拒まれた理由は、コンソールに出す。
// windowFill は、全画面の代わりに、ウィンドウいっぱいに広げている要素 (#2775)。全画面の要素 (document.fullscreenElement) と同じく、
// プレイヤーの外に持つ。ライブ視聴で局を替えてプレイヤーを作り直しても、外枠を広げたまま残すためである (#2812)。
let windowFill: { element: HTMLElement; style: string } | null = null;
const windowFillListeners = new Set<() => void>();

function notifyWindowFill() {
  for (const listener of windowFillListeners) {
    listener();
  }
}

// onWindowFillKey は、広げている間の Esc で、全画面と同じく戻す。
function onWindowFillKey(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    unfillWindow();
  }
}

// fillWindow は、element をウィンドウいっぱいに広げる。全画面の API と違ってブラウザの枠は消えないが、映像と操作バーを大きく出せる。
// すでに広げていれば、何もしない (広げる前の style を上書きしない)。
function fillWindow(element: HTMLElement) {
  if (windowFill !== null) {
    return;
  }
  windowFill = { element, style: element.style.cssText };
  Object.assign(element.style, {
    position: 'fixed',
    inset: '0',
    width: '100vw',
    height: '100dvh',
    zIndex: '1000',
    background: 'black',
    border: 'none',
    borderRadius: '0',
  });
  element.ownerDocument.addEventListener('keydown', onWindowFillKey);
  notifyWindowFill();
}

// unfillWindow は、広げた要素を、広げる前の style に戻す。
function unfillWindow() {
  if (windowFill === null) {
    return;
  }
  const { element, style } = windowFill;
  windowFill = null;
  element.style.cssText = style;
  element.ownerDocument.removeEventListener('keydown', onWindowFillKey);
  notifyWindowFill();
}

function subscribeWindowFill(onChange: () => void): () => void {
  windowFillListeners.add(onChange);

  return () => windowFillListeners.delete(onChange);
}

// releaseFullscreen は、全画面にした要素が画面から外れたら、固定した向きと、広げた表示を戻す。要素が残っていれば、何もしない。
function releaseFullscreen(doc: Document) {
  // 全画面のまま画面を離れても (スリープタイマーで一覧へ戻るなど)、固定した向きを残さない。
  // 局を替えてプレイヤーを作り直すときは、外枠が全画面のまま残るので、固定も残す。
  const element = doc.fullscreenElement;
  if (element == null || !element.isConnected) {
    unlockOrientation();
  }
  // 広げた外枠が画面から外れたら (視聴の画面を離れたら)、戻す。局を替えるときは外枠が残るので、広げたままにする。
  // 外枠を外すのは、プレイヤーを外した後なので、少し待ってから確認する。
  setTimeout(() => {
    if (windowFill !== null && !windowFill.element.isConnected) {
      unfillWindow();
    }
  }, 0);
}

// useReleaseFullscreen は、全画面にする外枠を描くコンポーネントで使い、外枠を外したら全画面の後始末をする。替えた局を読んでいる間や
// 読めなかったときは、後始末をするプレイヤー (useFullscreen) がないからである。
export function useReleaseFullscreen() {
  useEffect(() => () => releaseFullscreen(document), []);
}

export function useFullscreen(
  boxRef: RefObject<HTMLElement | null>,
  target: HTMLElement | null = null,
  doc: Document = document,
): {
  active: boolean;
  toggle: () => void;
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
  const filled = useSyncExternalStore(subscribeWindowFill, () => owns(windowFill?.element));
  const mini = useWatchMini();

  useEffect(() => {
    // 小さなプレイヤーに移ったら、全画面と同じく、広げた表示を戻す。
    if (mini) {
      unfillWindow();
    }
  }, [mini]);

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

  return {
    active: fullscreen || filled,
    toggle: () => {
      if (windowFill !== null && owns(windowFill.element)) {
        unfillWindow();

        return;
      }
      // 並べた画面で、ほかの枚を広げていれば、その枚を戻してから、この枚を広げる。
      unfillWindow();
      const box = boxRef.current;
      const doc = box?.ownerDocument ?? document;
      if (doc.fullscreenElement == null || (scoped && !owns(doc.fullscreenElement))) {
        const element =
          box != null && target !== null && target.ownerDocument === doc && target.contains(box)
            ? target
            : box;
        if (element == null) {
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
