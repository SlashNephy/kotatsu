import { useEffect, useRef, useState, type RefObject } from 'react';

// minWakeDelayMs は、呼ぶまでに最低限あける時間。時計がずれていて、過ぎた時刻を渡され続けても、呼び続けないようにする。
const minWakeDelayMs = 1000;
// maxTimerMs は、setTimeout に渡せる最大の時間。超えると、すぐに呼ばれてしまう。
const maxTimerMs = 2 ** 31 - 1;

// useWakeAt は、at (エポックからのミリ秒) になったら onWake を 1 回呼ぶ。at が null なら呼ばない (#866)。
// 端末がスリープしている間は setTimeout の時間が進まないことがあるので、画面が見えるようになったときにも時刻を確認する。
export function useWakeAt(at: number | null, onWake: () => void): void {
  const callback = useRef(onWake);
  useEffect(() => {
    callback.current = onWake;
  }, [onWake]);

  useEffect(() => {
    if (at === null) {
      return;
    }
    let done = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const wake = () => {
      if (done) {
        return;
      }
      // タイマーは、時計の進み方の違いで、少し早く呼ばれることがある。早ければ待ち直す。
      // 待ち直さずに呼ぶと、useNow が同じ区切りの時刻を決め直し、at が変わらないので、二度と呼ばれなくなる。
      if (Date.now() < at) {
        schedule();

        return;
      }
      done = true;
      clearTimeout(timer);
      callback.current();
    };
    // 遠い時刻は、上限まで待ってから、残りを待ち直す。
    const schedule = () => {
      const delay = at - Date.now();
      if (delay > maxTimerMs) {
        timer = setTimeout(schedule, maxTimerMs);
      } else {
        timer = setTimeout(wake, Math.max(delay, minWakeDelayMs));
      }
    };
    schedule();
    const onVisible = () => {
      if (document.visibilityState === 'visible' && Date.now() >= at) {
        wake();
      }
    };
    document.addEventListener('visibilitychange', onVisible);

    return () => {
      done = true;
      clearTimeout(timer);
      document.removeEventListener('visibilitychange', onVisible);
    };
  }, [at]);
}

// useNow は、今の時刻を返し、stepMs の区切りごとに進める。時刻の線など、時刻だけで描くものに使う (#866)。
export function useNow(stepMs: number): number {
  const [now, setNow] = useState(Date.now);
  useWakeAt(Math.floor(now / stepMs) * stepMs + stepMs, () => setNow(Date.now()));

  return now;
}

// nextWakeAt は、times (ISO 8601) のうち now より後で最も早い時刻を返す。maxWaitMs より先なら、now + maxWaitMs を返す。
// 放送中の番組の終わりなど、画面の内容が変わる時刻を選ぶのに使う。番組表にない番組が始まるのにも気づけるよう、上限を付ける (#866)。
export function nextWakeAt(times: Iterable<string>, now: number, maxWaitMs: number): number {
  let next = now + maxWaitMs;
  for (const time of times) {
    const at = Date.parse(time);
    if (at > now && at < next) {
      next = at;
    }
  }

  return next;
}

// useNowAt は、今の時刻を返し、times (ISO 8601) のうち次の時刻に進める。遅くとも maxWaitMs ごとに進める。
// 番組や予約の始まりと終わりで、放送中かどうかや出す操作を決め直すのに使う (#2556)。
// container を渡すと、時刻が進んで中の操作が消え、フォーカスが外へ落ちたときに、container へ戻す。container には tabIndex={-1} を付ける。
export function useNowAt(
  times: Iterable<string>,
  maxWaitMs: number,
  container?: RefObject<HTMLElement | null>,
): number {
  const [now, setNow] = useState(Date.now);
  // hadFocus は、時刻を進める前に、フォーカスが container の中にあったかどうか。
  const hadFocus = useRef(false);
  useWakeAt(nextWakeAt(times, now, maxWaitMs), () => {
    hadFocus.current = container?.current?.contains(document.activeElement) ?? false;
    setNow(Date.now());
  });
  useEffect(() => {
    if (!hadFocus.current) {
      return;
    }
    hadFocus.current = false;
    const element = container?.current;
    if (element != null && !element.contains(document.activeElement)) {
      element.focus({ preventScroll: true });
    }
  }, [now, container]);

  return now;
}
