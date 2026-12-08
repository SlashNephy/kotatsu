// 録画とタイムシフトの再生速度の選択肢と、選んだ速さの保存 (#2615、設計書 7.5)。
// 選んだ速さは端末ごとに保存する。画面の大きさや、イヤホンで聞くかどうかで、聞き取れる速さが端末ごとに違うので、アカウントには保存しない。

// playbackRates は、選べる再生速度。設定のメニューにも、キーで切り替える順にも、この並びを使う。
export const playbackRates: readonly number[] = [0.75, 1, 1.25, 1.5, 2];

// defaultPlaybackRate は、選んでいないときの再生速度 (等速)。
export const defaultPlaybackRate = 1;

const storageKey = 'kotatsu.player.playbackRate';

// stepPlaybackRate は、rate の 1 つ速い (direction が 1) か、1 つ遅い (-1) 選択肢を返す。端ではそのままにする。
// rate が選択肢になければ、等速を返す。
export function stepPlaybackRate(rate: number, direction: 1 | -1): number {
  const index = playbackRates.indexOf(rate);
  if (index === -1) {
    return defaultPlaybackRate;
  }

  return playbackRates[index + direction] ?? rate;
}

// loadPlaybackRate は、保存した再生速度を読む。保存していないか、読めないか、選択肢にない値なら、等速を返す。
export function loadPlaybackRate(storage: Pick<Storage, 'getItem'> | null): number {
  try {
    const raw = storage?.getItem(storageKey);
    if (raw == null || raw === '') {
      return defaultPlaybackRate;
    }
    const rate = Number(raw);

    return playbackRates.includes(rate) ? rate : defaultPlaybackRate;
  } catch {
    // プライベートブラウジングなどで読めなくても、等速で再生する。
    return defaultPlaybackRate;
  }
}

// savePlaybackRate は、選んだ再生速度を保存する。書けなくても、再生は続ける。
export function savePlaybackRate(storage: Pick<Storage, 'setItem'> | null, rate: number): void {
  try {
    storage?.setItem(storageKey, String(rate));
  } catch {
    // 書けなければ、次に開いたときは等速になるだけ。
  }
}
