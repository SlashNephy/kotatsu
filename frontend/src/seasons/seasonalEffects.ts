import { useSyncExternalStore } from 'react';

import { browserStorage } from '../yunomi/volume';

// 季節に合わせた画面の飾り (冬の雪など) を出すかどうかの設定。端末ごとに保存し、同期しない。
// 動きの好みは、端末の性能や画面の大きさで変わるため。

// storageKey は、飾りを切ったことを保存するキー。保存していなければ、飾りを出す。
const storageKey = 'kotatsu.seasonalEffects';
// changeEvent は、同じタブの中で変えたことを通知するイベント。storage イベントは、ほかのタブにしか届かない。
const changeEvent = 'kotatsu:seasonal-effects';

// unsaved は、端末に保存できなかったときに、このタブの中だけで使う値。
let unsaved: boolean | null = null;

// loadSeasonalEffects は、この端末で飾りを出すかどうかを読む。切ったと保存していなければ、出す。
export function loadSeasonalEffects(storage: Pick<Storage, 'getItem'> | null): boolean {
  try {
    return storage?.getItem(storageKey) !== 'off';
  } catch {
    return true;
  }
}

// saveSeasonalEffects は、飾りを出すかどうかを保存し、同じタブの中の画面に通知する。保存できなくても、今の画面には効かせる。
export function saveSeasonalEffects(
  storage: Pick<Storage, 'setItem' | 'removeItem'> | null,
  enabled: boolean,
): void {
  unsaved = enabled;
  try {
    if (storage !== null) {
      if (enabled) {
        storage.removeItem(storageKey);
      } else {
        storage.setItem(storageKey, 'off');
      }
      unsaved = null;
    }
  } catch {
    // unsaved に残した値を使う。
  }
  window.dispatchEvent(new Event(changeEvent));
}

function subscribe(onChange: () => void): () => void {
  const onStorage = () => {
    unsaved = null;
    onChange();
  };
  window.addEventListener('storage', onStorage);
  window.addEventListener(changeEvent, onChange);

  return () => {
    window.removeEventListener('storage', onStorage);
    window.removeEventListener(changeEvent, onChange);
  };
}

function current(): boolean {
  return unsaved ?? loadSeasonalEffects(browserStorage());
}

// useSeasonalEffects は、この端末で飾りを出すかどうかと、それを変える関数を返す。ほかのタブで変えても追う。
export function useSeasonalEffects(): [boolean, (next: boolean) => void] {
  const enabled = useSyncExternalStore(subscribe, current);

  return [enabled, (next) => saveSeasonalEffects(browserStorage(), next)];
}
