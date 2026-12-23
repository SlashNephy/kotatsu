import {
  useEffect,
  useRef,
  useState,
  type FocusEvent,
  type KeyboardEvent,
  type PointerEvent,
  useInsertionEffect,
} from 'react';

import { controlsHideDelayMs, shouldHoldControls } from './controlsVisibility';

// controlsAttribute は、操作バーの要素に付けるマーク。タップが操作バーの中かどうかを見分けるのに使う。
export const controlsAttribute = 'data-player-controls';

// modifierKeys は、ほかのキーと組み合わせて使い、それだけでは何も操作しないキー。
const modifierKeys = new Set(['Shift', 'Control', 'Alt', 'Meta']);

// controlsOf は、target を含む操作バーの要素を返す。操作バーの外なら null。
// 別のウィンドウ (Document Picture-in-Picture) に移した後に React が作った要素は、そのウィンドウの Element なので、
// instanceof Element では見分けられない。
const controlsOf = (target: EventTarget | null): Element | null =>
  target !== null && 'closest' in target
    ? (target as Element).closest(`[${controlsAttribute}]`)
    : null;

// menuOpenedIn は、プレイヤーの操作バーで、設定のポップアップやメニュー、選択肢を開いているかを返す。
// 操作バーのメニューと選択肢は、操作バーの中に描く (withinPortal={false})。開いている間だけ、その要素がある。
// データ放送のリモコンは、開いたまま映像を見るものなので、aria-expanded が付いていても、メニューとはみなさない。
const menuOpenedIn = (container: HTMLElement | null) =>
  container?.querySelector(
    `[${controlsAttribute}] :is([aria-expanded="true"][aria-haspopup], [role="menu"], [role="listbox"], [role="dialog"])`,
  ) != null;

// onVideoSurface は、押した所が、操作バーや映像に重ねたボタンでなく、映像そのものかどうかを返す。
// 映像のクリックやダブルタップを、操作バーやボタンの操作と取り違えないために使う。
export function onVideoSurface(target: EventTarget | null): boolean {
  return (
    target instanceof Element &&
    target.closest(`[${controlsAttribute}], button, a, input, [role="slider"]`) === null
  );
}

export type ControlsVisibility = {
  visible: boolean;
  // hide は、操作バーをすぐに隠す。映像を縦にスワイプしたとき (#1598)、押したときに出した操作バーを隠し直すのに使う。
  hide: () => void;
  // containerProps は、プレイヤーを包む要素に渡す。
  containerProps: {
    onPointerMove: (event: PointerEvent<HTMLElement>) => void;
    onPointerDown: (event: PointerEvent<HTMLElement>) => void;
    onPointerLeave: (event: PointerEvent<HTMLElement>) => void;
    onFocusCapture: (event: FocusEvent<HTMLElement>) => void;
    onBlurCapture: () => void;
    onKeyDownCapture: (event: KeyboardEvent<HTMLElement>) => void;
  };
};

// useControlsVisibility は、操作バーを出すかどうかを決める。マウスが動くと出し、操作がなくなって controlsHideDelayMs 経つと隠す。
// タッチでは pointermove が届かないので、映像をタップするたびに、出すと隠すを切り替える。
export function useControlsVisibility({ playing }: { playing: boolean }): ControlsVisibility {
  // 最後に動いた時刻ではなく、世代の番号を持つ。時刻だと、同じミリ秒の中の動きで数え直されない。
  const [generation, setGeneration] = useState(0);
  const [pointerLeft, setPointerLeft] = useState(false);
  const [timedOut, setTimedOut] = useState(false);
  // container は、プレイヤーを包む要素。開いている選択肢を探すのに使う。
  const container = useRef<HTMLElement | null>(null);
  // hoveredControls は、マウスが上にある操作バーの要素。CM のスキップのボタンなど、マウスの下のまま画面から消える要素が
  // あるので、上にあるかどうかではなく要素を持ち、まだ画面にあるかを、隠す時間に確認する。
  const hoveredControls = useRef<Element | null>(null);
  // pressingControls は、操作バーの中を押したままか。
  const pressingControls = useRef(false);
  // stopWaiting は、押したものを離すのを待つのをやめる関数。待っていなければ null。
  const stopWaiting = useRef<(() => void) | null>(null);
  // keyboardFocus は、キーボードで操作バーへフォーカスを移し、その後でマウスやタッチを使っていないこと。
  const keyboardFocus = useRef(false);
  // pointerLeftRef は、pointerLeft を、隠す時間の判定から読むためのコピー。
  const pointerLeftRef = useRef(false);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    pointerLeftRef.current = pointerLeft;
  });
  // 止めている間は、次の操作を選ぶ場面なので隠さない。
  const forceVisible = !playing;

  // 動いたときと、出し続ける条件が変わったときは、隠したことを取り消す。effect の中で毎回 setState すると
  // 描画が連鎖するので、描画の中で前の値と比較して合わせる (React の推奨する、状態の調整)。
  const [resetKey, setResetKey] = useState({ generation, forceVisible });
  if (resetKey.generation !== generation || resetKey.forceVisible !== forceVisible) {
    setResetKey({ generation, forceVisible });
    setTimedOut(false);
  }

  useEffect(() => {
    if (forceVisible) {
      return;
    }
    const timer = setTimeout(() => {
      const menuOpened = menuOpenedIn(container.current);
      const hold = shouldHoldControls({
        pointerOverControls: hoveredControls.current?.isConnected === true,
        pressingControls: pressingControls.current,
        menuOpened,
        // フォーカスのある部品が画面から消えると、blur が届かない。今フォーカスのある要素を、ここで確認する。
        keyboardFocused:
          keyboardFocus.current &&
          controlsOf(container.current?.ownerDocument.activeElement ?? null) !== null,
      });
      // 使っている最中なら、隠さずに数え直す。プレイヤーの外へ出て隠しているなら、数え直さない。
      if (hold && !pointerLeftRef.current) {
        setGeneration((n) => n + 1);
      } else {
        setTimedOut(true);
      }
    }, controlsHideDelayMs);

    return () => clearTimeout(timer);
  }, [generation, forceVisible]);

  // 押している間に画面を離れたら、離すのを待つのをやめる。
  useEffect(() => () => stopWaiting.current?.(), []);

  const visible = forceVisible || (!timedOut && !pointerLeft);
  const activate = () => {
    setPointerLeft(false);
    setGeneration((n) => n + 1);
  };

  return {
    visible,
    hide: () => setTimedOut(true),
    containerProps: {
      onPointerMove: (event) => {
        container.current = event.currentTarget;
        if (event.pointerType === 'mouse') {
          hoveredControls.current = controlsOf(event.target);
          keyboardFocus.current = false;
          activate();
        }
      },
      onPointerDown: (event) => {
        container.current = event.currentTarget;
        // タッチでシークバーを動かしている間も、隠さない。
        pressingControls.current = controlsOf(event.target) !== null;
        // 操作バーの外で離しても、押していないことにする。プレイヤーを別のウィンドウに移している間は、
        // 離したことがそのウィンドウにだけ届くので、押した要素のあるウィンドウで待つ。
        stopWaiting.current?.();
        const view = event.currentTarget.ownerDocument.defaultView;
        if (pressingControls.current && view !== null) {
          const release = () => {
            pressingControls.current = false;
            stopWaiting.current?.();
          };
          view.addEventListener('pointerup', release);
          view.addEventListener('pointercancel', release);
          stopWaiting.current = () => {
            view.removeEventListener('pointerup', release);
            view.removeEventListener('pointercancel', release);
            stopWaiting.current = null;
          };
        }
        keyboardFocus.current = false;
        if (event.pointerType === 'mouse') {
          activate();

          return;
        }
        // 操作バーの中のタップは、ボタンの操作なので、出したままにする。
        if (controlsOf(event.target) !== null) {
          activate();

          return;
        }
        if (visible) {
          setTimedOut(true);
        } else {
          activate();
        }
      },
      // プレイヤーの外へ出たら、待たずに隠す。タッチでは、指を離しても pointerleave が届くので、隠さない。
      onPointerLeave: (event) => {
        if (event.pointerType !== 'mouse') {
          return;
        }
        hoveredControls.current = null;
        keyboardFocus.current = false;
        // シークバーを掴んだまま外へ出ても、離すまでは隠さない。設定やキャプチャのポップアップを開いたまま外へ出ても、
        // 使っている最中なので隠さない (#662)。閉じたら、ほかの操作がなくなったときと同じく、待ってから隠す。
        if (!pressingControls.current && !menuOpenedIn(event.currentTarget)) {
          setPointerLeft(true);
        }
      },
      // キーボードで操作バーへフォーカスを移したときだけ、出し続ける。マウスでボタンを押したときもフォーカスは残るが、
      // そのままだと、プレイヤーの外へマウスを出しても隠れなくなる。
      onFocusCapture: (event) => {
        // キーボードだけで操作したときも、開いているメニューを探せるようにする。
        container.current = event.currentTarget;
        keyboardFocus.current =
          controlsOf(event.target) !== null && event.target.matches(':focus-visible');
        if (keyboardFocus.current) {
          activate();
        }
      },
      // フォーカスが操作バーの外へ移ったら、数え直してから隠す。操作バーの中で移ったときは、続けて届く focus で出し続ける。
      onBlurCapture: () => {
        if (keyboardFocus.current) {
          keyboardFocus.current = false;
          setGeneration((n) => n + 1);
        }
      },
      // マウスを動かして隠した後も、操作バーのボタンにはフォーカスが残る。そのままキーで操作したら、操作している先が
      // 見えるように出す。マウスで押したボタンにフォーカスが残っているだけのこともあるので、出し続けはしない。
      onKeyDownCapture: (event) => {
        if (!modifierKeys.has(event.key) && controlsOf(event.target) !== null) {
          container.current = event.currentTarget;
          activate();
        }
      },
    },
  };
}
