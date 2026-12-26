// 部品へキーボードでフォーカスを移したかを見分ける (設計書 7.5)。
// :focus-visible は、フォーカスが移ったときに読む。Chromium は、マウスで押した部品にも、その後で何かのキーを押すと当てるので、
// キーを受けたときに読んでも見分けられない。

// focused は、文書ごとの、フォーカスのある部品。ウィンドウごとにフォーカスを持つので、文書ごとに分ける。
// プレイヤーの外に持つ。局を替えてプレイヤーを作り直しても、ヘッダーのボタンなど、プレイヤーの外の部品にはフォーカスが残るからである。
const focused = new WeakMap<Document, { target: Element; byKeyboard: boolean }>();

// focusedByKeyboard は、部品 target に、キーボードでフォーカスを移したかを返す。
export function focusedByKeyboard(target: EventTarget | null): boolean {
  const current =
    target !== null && 'ownerDocument' in target
      ? focused.get(target.ownerDocument as Document)
      : undefined;

  return current?.target === target && current?.byKeyboard === true;
}

// trackKeyboardFocus は、ウィンドウ view の中のフォーカスを見分け始め、やめる関数を返す。
// 同じウィンドウを何か所で見分けてもよい。記録は共有し、やめても残す。
export function trackKeyboardFocus(view: Window): () => void {
  const onFocusIn = ({ target }: { target: EventTarget | null }) => {
    const element = target as Element;
    // ほかのウィンドウから戻って、同じ部品にフォーカスが移し直されたときは、離れる前の見分けを使う。
    // 見分け始めたときに、もう記録がある部品も同じである。
    if (focused.get(element.ownerDocument)?.target === element) {
      return;
    }
    focused.set(element.ownerDocument, {
      target: element,
      byKeyboard: element.matches(':focus-visible'),
    });
  };
  const onFocusOut = ({ target }: FocusEvent) => {
    const { ownerDocument } = target as Element;
    // ほかのウィンドウへ移ったときは、文書もフォーカスを失う。
    if (ownerDocument.hasFocus()) {
      focused.delete(ownerDocument);
    }
  };
  // フォーカスのある部品をマウスで押し直しても、フォーカスは移らない。
  const onPointerDown = ({ target }: PointerEvent) => {
    const node = target as Node;
    const current = focused.get(node.ownerDocument ?? (node as Document));
    if (current?.target.contains(node) === true) {
      current.byKeyboard = false;
    }
  };

  const { activeElement, body } = view.document;
  if (activeElement !== null && activeElement !== body) {
    onFocusIn({ target: activeElement });
  }
  view.addEventListener('focusin', onFocusIn);
  view.addEventListener('focusout', onFocusOut);
  view.addEventListener('pointerdown', onPointerDown, true);

  return () => {
    view.removeEventListener('focusin', onFocusIn);
    view.removeEventListener('focusout', onFocusOut);
    view.removeEventListener('pointerdown', onPointerDown, true);
  };
}
