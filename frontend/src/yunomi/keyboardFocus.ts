// KeyboardFocus は、キーボードでフォーカスを移した部品の見分け。
export type KeyboardFocus = {
  // has は、部品 target に、キーボードでフォーカスを移したか。
  has: (target: EventTarget | null) => boolean;
  stop: () => void;
};

// trackKeyboardFocus は、ウィンドウ views の中で、部品へキーボードでフォーカスを移したかを見分ける (設計書 7.5)。
// :focus-visible は、フォーカスが移ったときに読む。Chromium は、マウスで押した部品にも、その後で何かのキーを押すと当てるので、
// キーを受けたときに読んでも見分けられない。
export function trackKeyboardFocus(views: readonly Window[]): KeyboardFocus {
  let last: { target: EventTarget | null; byKeyboard: boolean } | null = null;
  const onFocusIn = ({ target }: FocusEvent) => {
    // ほかのウィンドウから戻って、同じ部品にフォーカスが移し直されたときは、離れる前の見分けを使う。
    if (last?.target === target) {
      return;
    }
    last = { target, byKeyboard: (target as Element).matches(':focus-visible') };
  };
  const onFocusOut = ({ target }: FocusEvent) => {
    // ほかのウィンドウへ移ったときは、文書もフォーカスを失う。
    if ((target as Element).ownerDocument.hasFocus()) {
      last = null;
    }
  };
  for (const view of views) {
    view.addEventListener('focusin', onFocusIn);
    view.addEventListener('focusout', onFocusOut);
  }

  return {
    has: (target) => last !== null && last.target === target && last.byKeyboard,
    stop: () => {
      for (const view of views) {
        view.removeEventListener('focusin', onFocusIn);
        view.removeEventListener('focusout', onFocusOut);
      }
    },
  };
}
