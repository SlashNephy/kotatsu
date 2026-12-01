// windowCheckInterval は、要素を映しているウィンドウが替わったかを確認する間隔 (ミリ秒)。
const windowCheckInterval = 500;

// startFrameLoop は、element を映しているウィンドウの requestAnimationFrame で、画面の書き換えごとに callback を呼ぶ。
// 返した関数で止める。callback の中で止めてもよい。
// Document Picture-in-Picture では、プレイヤーの要素を別のウィンドウへ移す。元のタブを隠すと、元のウィンドウの
// requestAnimationFrame は止まるので、要素のウィンドウで予約する (#2334)。別のウィンドウを閉じると、そのウィンドウでも止まる。
// 止まったウィンドウでは callback が来ないので、ウィンドウが替わったかは、callback の中ではなく、一定の間隔で確認して予約し直す。
// callback に渡す時刻は、予約したウィンドウの requestAnimationFrame の時刻 (そのウィンドウの timeOrigin から数える)。
export function startFrameLoop(
  element: Element,
  callback: (now: DOMHighResTimeStamp) => void,
): () => void {
  let view: Window | null = null;
  let handle: number | null = null;
  let stopped = false;
  const current = () => element.ownerDocument.defaultView ?? window;

  const cancel = () => {
    if (view !== null && handle !== null) {
      try {
        view.cancelAnimationFrame(handle);
      } catch {
        // 閉じたウィンドウでは、もう走らない。
      }
    }
    view = null;
    handle = null;
  };
  const schedule = () => {
    view = current();
    handle = view.requestAnimationFrame(tick);
  };
  function tick(now: DOMHighResTimeStamp) {
    // callback が例外を投げたら、予約し直さず、ループを終える。
    view = null;
    handle = null;
    callback(now);
    if (!stopped) {
      schedule();
    }
  }

  const timer = setInterval(() => {
    if (view !== null && view !== current()) {
      cancel();
      schedule();
    }
  }, windowCheckInterval);
  schedule();

  return () => {
    stopped = true;
    clearInterval(timer);
    cancel();
  };
}
