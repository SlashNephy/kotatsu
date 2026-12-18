import { useSyncExternalStore } from 'react';

import { preferenceChanged } from '../settings/syncedPreferences';

// 視聴の画面の右のカラムの枠で選んだ見出し (WatchPanelTab の value) を、端末に保存する。ライブ視聴と録画の再生で共通にし、
// 開き直しても、選んだ見出しで開く。

const storageKey = 'kotatsu.player.panelTab';

// saveWatchPanelTab は、選んだ見出しを端末に保存する。保存できなくても、今の画面には効かせる。
export function saveWatchPanelTab(value: string): void {
  try {
    localStorage.setItem(storageKey, value);
    preferenceChanged(storageKey);
  } catch {
    // 端末に保存できないだけで、表示は変える。
  }
  window.dispatchEvent(new Event(changeEvent));
}

// changeEvent は、同じタブの中で変えたことを通知するイベント。storage イベントは、ほかのタブと、ほかの端末から同期した値 (#1862) にしか届かない。
const changeEvent = 'kotatsu:watch-panel-tab';

function subscribe(onChange: () => void): () => void {
  window.addEventListener('storage', onChange);
  window.addEventListener(changeEvent, onChange);

  return () => {
    window.removeEventListener('storage', onChange);
    window.removeEventListener(changeEvent, onChange);
  };
}

// useWatchPanelTab は、選んだ見出しと、それを変える関数を返す。選んでいなければ null。ほかのタブや、ほかの端末で変えても追う (#1862)。
export function useWatchPanelTab(): [string | null, (next: string) => void] {
  return [useSyncExternalStore(subscribe, rawSnapshot), saveWatchPanelTab];
}

function rawSnapshot(): string | null {
  try {
    return localStorage.getItem(storageKey);
  } catch {
    return null;
  }
}
