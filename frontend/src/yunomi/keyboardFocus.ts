// ボタンへキーボードでフォーカスを移したかを見分ける (設計書 7.5)。
// :focus-visible だけでは見分けられない。Chromium は、マウスで押したボタンにも、その後で何かのキーを押すと当てる。キーで閉じた
// ダイアログから、開く前に押したボタンへフォーカスが戻ったときも当てる。

// byKeyboard は、部品ごとの、最後にキーボードでフォーカスを移したか。マウスやタッチで押したら false にする。
// プレイヤーの外に持つ。局を替えてプレイヤーを作り直しても、ヘッダーのボタンなど、プレイヤーの外の部品にはフォーカスが残るからである。
const byKeyboard = new WeakMap<EventTarget, boolean>();

// movingKeys は、フォーカスを移すキー。
const movingKeys = new Set([
  'Tab',
  'ArrowUp',
  'ArrowDown',
  'ArrowLeft',
  'ArrowRight',
  'Home',
  'End',
]);

// focusedByKeyboard は、フォーカスのある部品 target に、キーボードでフォーカスを移したかを返す。
export function focusedByKeyboard(target: EventTarget | null): boolean {
  return target !== null && byKeyboard.get(target) === true;
}

// forgetKeyboardFocus は、要素 container の中にフォーカスがあれば、マウスで押した部品と同じ扱いにする。
export function forgetKeyboardFocus(container: Element | null): void {
  const active = container?.ownerDocument.activeElement ?? null;
  if (active !== null && container?.contains(active) === true) {
    byKeyboard.set(active, false);
  }
}

// trackKeyboardFocus は、ウィンドウ view の中のフォーカスを見分け始め、やめる関数を返す。
// 同じウィンドウを何か所で見分けてもよい。記録は共有し、やめても残す。
export function trackKeyboardFocus(view: Window): () => void {
  // moving は、フォーカスを移すキーを押している間か。
  let moving = false;
  const onKeyDown = ({ key, ctrlKey, altKey, metaKey }: KeyboardEvent) => {
    moving = movingKeys.has(key) && !ctrlKey && !altKey && !metaKey;
  };
  const onKeyUp = () => {
    moving = false;
  };
  const onFocusIn = ({ target }: { target: EventTarget | null }) => {
    const element = target as Element;
    if (moving) {
      byKeyboard.set(element, true);
    } else if (!byKeyboard.has(element)) {
      // 利用者がキーで移したのでなければ、部品の前の記録を使う。ダイアログを閉じたときや、ほかのウィンドウから戻ったときに、
      // フォーカスが元のボタンへ戻る場合である。初めてフォーカスが移った部品だけ、:focus-visible で決める。
      byKeyboard.set(element, element.matches(':focus-visible'));
    }
  };
  // フォーカスが移る前に届く。フォーカスのあるボタンを押し直したときは、フォーカスは移らない。
  const onPointerDown = ({ target }: PointerEvent) => {
    moving = false;
    const button = (target as Partial<Element>).closest?.('button') ?? null;
    if (button !== null) {
      byKeyboard.set(button, false);
    }
  };

  const { activeElement, body } = view.document;
  if (activeElement !== null && activeElement !== body) {
    onFocusIn({ target: activeElement });
  }
  view.addEventListener('keydown', onKeyDown, true);
  view.addEventListener('keyup', onKeyUp, true);
  view.addEventListener('focusin', onFocusIn);
  view.addEventListener('pointerdown', onPointerDown, true);

  return () => {
    view.removeEventListener('keydown', onKeyDown, true);
    view.removeEventListener('keyup', onKeyUp, true);
    view.removeEventListener('focusin', onFocusIn);
    view.removeEventListener('pointerdown', onPointerDown, true);
  };
}
