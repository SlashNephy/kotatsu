import { useEffect } from 'react';

import { unlockOrientation } from './landscapeLock';

// windowFill は、全画面の代わりに、ウィンドウいっぱいに広げている要素 (#2775)。全画面の要素 (document.fullscreenElement) と同じく、
// プレイヤーの外に持つ。ライブ視聴で局を替えてプレイヤーを作り直しても、外枠を広げたまま残すためである (#2812)。
// chosen は、全画面の代わりではなく、利用者が選んで広げたか (#3327)。overflow は、広げる前のページの overflow。
let windowFill: { element: HTMLElement; style: string; chosen: boolean; overflow: string } | null =
  null;
const windowFillListeners = new Set<() => void>();

function notifyWindowFill() {
  for (const listener of windowFillListeners) {
    listener();
  }
}

// windowFillElement は、ウィンドウいっぱいに広げている要素を返す。広げていなければ null を返す。
export function windowFillElement(): HTMLElement | null {
  return windowFill?.element ?? null;
}

// windowFillChosen は、広げているのが、利用者が選んだものか (#3327) を返す。
export function windowFillChosen(): boolean {
  return windowFill?.chosen ?? false;
}

// onWindowFillKey は、広げている間の Esc で、全画面と同じく戻す。
function onWindowFillKey(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    unfillWindow();
  }
}

// fillWindow は、element をウィンドウいっぱいに広げる。全画面の API と違ってブラウザの枠は消えないが、映像と操作バーを大きく出せる。
// すでに広げていれば、何もしない (広げる前の style を上書きしない)。画面から外れた要素も広げない。全画面を抜けるか拒まれるのを待つ間に
// 画面を離れると、戻す機会がなく、ページをスクロールできないままになるからである。
// ページのスクロールバーが残ると、映像の右端に重なるので、広げている間は隠す。
export function fillWindow(element: HTMLElement, chosen = false) {
  if (windowFill !== null || !element.isConnected) {
    return;
  }
  const root = element.ownerDocument.documentElement;
  windowFill = {
    element,
    style: element.style.cssText,
    chosen,
    overflow: root.style.overflow,
  };
  root.style.overflow = 'hidden';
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
export function unfillWindow() {
  if (windowFill === null) {
    return;
  }
  const { element, style, overflow } = windowFill;
  windowFill = null;
  element.style.cssText = style;
  element.ownerDocument.documentElement.style.overflow = overflow;
  element.ownerDocument.removeEventListener('keydown', onWindowFillKey);
  notifyWindowFill();
}

// subscribeWindowFill は、広げている要素が変わるたびに onChange を呼び、やめる関数を返す。
export function subscribeWindowFill(onChange: () => void): () => void {
  windowFillListeners.add(onChange);

  return () => windowFillListeners.delete(onChange);
}

// releaseFullscreen は、全画面にした要素が画面から外れたら、固定した向きと、広げた表示を戻す。要素が残っていれば、何もしない。
export function releaseFullscreen(doc: Document) {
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
