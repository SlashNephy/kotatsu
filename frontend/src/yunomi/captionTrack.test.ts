import { describe, expect, test } from 'vitest';

import { loadCaptionTrack, saveCaptionTrack } from './captionTrack';

describe('captionTrack', () => {
  test('選んだ種類を保存し、次に開いたときに読む', () => {
    localStorage.clear();
    expect(loadCaptionTrack(localStorage)).toBe('broadcast');
    saveCaptionTrack(localStorage, 'auto');
    expect(loadCaptionTrack(localStorage)).toBe('auto');
    saveCaptionTrack(localStorage, 'broadcast');
    expect(loadCaptionTrack(localStorage)).toBe('broadcast');
  });

  test('読み書きできなくても、放送の字幕で続ける', () => {
    const refusing = {
      getItem: () => {
        throw new Error('refused');
      },
      setItem: () => {
        throw new Error('refused');
      },
    };

    expect(() => saveCaptionTrack(refusing, 'auto')).not.toThrow();
    expect(loadCaptionTrack(refusing)).toBe('broadcast');
  });
});
