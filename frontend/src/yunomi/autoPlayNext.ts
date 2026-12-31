import { useSyncExternalStore } from 'react';

import { browserStorage } from './volume';
import { preferenceChanged } from '../settings/syncedPreferences';

// storageKey は、録画を見終えたら自動で次のエピソードへ移るかを保存するキー (#3273)。端末をまたいで同期する (#1862)。
const storageKey = 'kotatsu.player.autoPlayNext';
// changeEvent は、同じタブの中で変えたことを通知するイベント。storage イベントは、ほかのタブにしか届かない。
const changeEvent = 'kotatsu:auto-play-next';

// autoPlayNextSeconds は、見終えてから次のエピソードへ移るまで待つ秒数 (設計書 付録 A)。
export const autoPlayNextSeconds = 10;

function subscribe(onChange: () => void): () => void {
  window.addEventListener('storage', onChange);
  window.addEventListener(changeEvent, onChange);

  return () => {
    window.removeEventListener('storage', onChange);
    window.removeEventListener(changeEvent, onChange);
  };
}

// getSnapshot は、自動で移るかを読む。寝落ちしたときに見ていないエピソードまで進めないよう、既定では移らない。
function getSnapshot(): boolean {
  try {
    return browserStorage()?.getItem(storageKey) === 'true';
  } catch {
    return false;
  }
}

// useAutoPlayNext は、自動で次のエピソードへ移るかと、それを変える関数を返す。ほかのタブで変えても追う。
export function useAutoPlayNext(): [boolean, (enabled: boolean) => void] {
  const enabled = useSyncExternalStore(subscribe, getSnapshot);

  return [
    enabled,
    (next) => {
      try {
        browserStorage()?.setItem(storageKey, String(next));
        preferenceChanged(storageKey);
      } catch {
        // 書けなければ、次に開いたときは既定に戻るだけ。
      }
      window.dispatchEvent(new Event(changeEvent));
    },
  ];
}
