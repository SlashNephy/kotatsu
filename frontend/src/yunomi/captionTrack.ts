// 録画とライブラリのファイルの再生で出す、字幕の種類と、選んだ種類の保存 (#2835、設計書 7.4)。
// 再生速度と同じく端末ごとに保存し、次に開いたときも使う。

// CaptionTrack は、出す字幕の種類。放送の字幕 (ARIB) か、録画の音声から自動生成した字幕 (#1682)。
export type CaptionTrack = 'broadcast' | 'auto';

const storageKey = 'kotatsu.player.captionTrack';

// loadCaptionTrack は、保存した字幕の種類を読む。保存していないか、読めなければ、放送の字幕にする。
export function loadCaptionTrack(storage: Pick<Storage, 'getItem'> | null): CaptionTrack {
  try {
    return storage?.getItem(storageKey) === 'auto' ? 'auto' : 'broadcast';
  } catch {
    return 'broadcast';
  }
}

// saveCaptionTrack は、選んだ字幕の種類を保存する。書けなくても、再生は続ける。
export function saveCaptionTrack(
  storage: Pick<Storage, 'setItem'> | null,
  track: CaptionTrack,
): void {
  try {
    storage?.setItem(storageKey, track);
  } catch {
    // 書けなければ、次に開いたときは放送の字幕に戻るだけ。
  }
}
