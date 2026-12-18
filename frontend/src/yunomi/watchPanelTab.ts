import { useSyncExternalStore } from 'react';

import { preferenceChanged } from '../settings/syncedPreferences';

// 視聴の画面の右のカラムの枠で選んだ見出し (WatchPanelTab の value) を、端末に保存する。ライブ視聴と録画の再生で共通にし、
// 開き直しても、選んだ見出しで開く。

const storageKey = 'kotatsu.player.panelTab';

// unsaved は、端末に保存できなかったときに選んだ見出し。保存できない端末でも、開いている間は選んだ見出しを出す。
let unsaved: string | null = null;

// saveWatchPanelTab は、選んだ見出しを端末に保存する。保存できなくても、今の画面には効かせる。
export function saveWatchPanelTab(value: string): void {
  try {
    localStorage.setItem(storageKey, value);
    unsaved = null;
    preferenceChanged(storageKey);
  } catch {
    // 端末に保存できないだけで、表示は変える。
    unsaved = value;
  }
  window.dispatchEvent(new Event(changeEvent));
}

// changeEvent は、同じタブの中で変えたことを通知するイベント。storage イベントは、ほかのタブと、ほかの端末から同期した値 (#1862) にしか届かない。
const changeEvent = 'kotatsu:watch-panel-tab';

function subscribe(onChange: () => void): () => void {
  // ほかのタブや、ほかの端末で変えたら、保存できなかった見出しより、その値を出す。
  const onStorage = (event: StorageEvent) => {
    if (event.key === storageKey || event.key === null) {
      unsaved = null;
      onChange();
    }
  };
  window.addEventListener('storage', onStorage);
  window.addEventListener(changeEvent, onChange);

  return () => {
    window.removeEventListener('storage', onStorage);
    window.removeEventListener(changeEvent, onChange);
  };
}

// useWatchPanelTab は、選んだ見出しと、それを変える関数を返す。選んでいなければ null。ほかのタブや、ほかの端末で変えても追う (#1862)。
export function useWatchPanelTab(): [string | null, (next: string) => void] {
  return [useSyncExternalStore(subscribe, rawSnapshot), saveWatchPanelTab];
}

function rawSnapshot(): string | null {
  if (unsaved !== null) {
    return unsaved;
  }
  try {
    return localStorage.getItem(storageKey);
  } catch {
    return null;
  }
}
