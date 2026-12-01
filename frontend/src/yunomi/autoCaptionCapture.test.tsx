import { MantineProvider } from '@mantine/core';
import { act, cleanup, render } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import { PositionedAutoCaptionOverlay } from './AutoCaptionOverlay';
import { autoCaptionLayout } from './autoCaptionCapture';
import { overlayCanvases } from './capture';

afterEach(cleanup);

// measure は、1 文字の幅を、文字の大きさと同じとして返す。
const graphemes = new Intl.Segmenter('ja', { granularity: 'grapheme' });
const length = (text: string) => [...graphemes.segment(text)].length;
const measure = (text: string, fontSize: number) => length(text) * fontSize;

describe('autoCaptionLayout', () => {
  test('枠の幅に収まらない文は、文字の単位で折り返す', () => {
    // 文字は 10px。帯の幅の上限は 86% の 860px で、文に使える幅は 860 - 左右の余白 14 - マーク 28.95 - 間 6 = 811.05px。
    const layout = autoCaptionLayout(
      { badge: '自動生成', text: 'あ'.repeat(100) },
      { width: 1000, height: 600, fontSize: 10, scale: 1 },
      measure,
    );

    expect(layout.lines).toEqual(['あ'.repeat(81), 'あ'.repeat(19)]);
  });

  test('改行で行を分け、続く空白は 1 つに詰め、行の端の空白は除く', () => {
    const layout = autoCaptionLayout(
      { badge: '自動生成', text: ' こんにちは   世界 \n  さようなら' },
      { width: 1000, height: 600, fontSize: 10, scale: 1 },
      measure,
    );

    expect(layout.lines).toEqual(['こんにちは 世界', 'さようなら']);
  });

  test('サロゲートペアの文字と、肌の色を付けた絵文字を分けずに数える', () => {
    const layout = autoCaptionLayout(
      { badge: '', text: '𠮷👋🏽'.repeat(3) },
      { width: 70, height: 600, fontSize: 10, scale: 1 },
      measure,
    );

    // 帯の幅の上限は 60.2px で、文に使える幅は 60.2 - 左右の余白 14 - 空のマーク 6.95 - 間 6 = 33.25px の 3 文字。
    expect(layout.lines).toEqual(['𠮷👋🏽𠮷', '👋🏽𠮷👋🏽']);
  });

  test('帯は、横の真ん中の、下から枠の幅の 5% の所に置き、画面との比率で大きくする', () => {
    // 画面の 2 倍の大きさに描く。描く文字は 20px で、文は 5 文字の 100px。
    const layout = autoCaptionLayout(
      { badge: 'AI', text: 'あいうえお' },
      { width: 1920, height: 1080, fontSize: 20, scale: 2 },
      measure,
    );

    // マークは 11px の文字で、幅は 22 + 左右の余白 9.9 + 枠 4、高さは 15.95 + 上下の余白 2.2 + 枠 4。
    expect(layout.badge.width).toBeCloseTo(35.9);
    expect(layout.badge.height).toBeCloseTo(22.15);
    // 帯の幅は、左右の余白 28 + マーク + 間 12 + 文 100。高さは、上下の余白 14 + 1 行 29。
    expect(layout.box.width).toBeCloseTo(175.9);
    expect(layout.box.height).toBeCloseTo(43);
    expect(layout.box.x).toBeCloseTo((1920 - 175.9) / 2);
    expect(layout.box.y).toBeCloseTo(1080 - 96 - 43);
  });
});

// recordingContext は、描いた文字を記録する、2D の canvas の代わり。jsdom には canvas がない。
function recordingContext(texts: string[]) {
  return new Proxy(
    {
      measureText: (text: string) => ({ width: length(text) * 10 }),
      fillText: (text: string) => texts.push(text),
    },
    {
      get: (target, key) => (key in target ? target[key as keyof typeof target] : () => undefined),
      set: () => true,
    },
  );
}

describe('overlayCanvases', () => {
  let frames: FrameRequestCallback[] = [];
  let texts: string[] = [];
  beforeEach(() => {
    frames = [];
    texts = [];
    vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
      frames.push(callback);

      return frames.length;
    });
    vi.stubGlobal('cancelAnimationFrame', () => {});
    const getContext = vi
      .spyOn(HTMLCanvasElement.prototype, 'getContext')
      .mockImplementation(() => recordingContext(texts) as unknown as CanvasRenderingContext2D);

    return () => {
      getContext.mockRestore();
      vi.unstubAllGlobals();
    };
  });

  test('自動生成した字幕を出していれば、マークと文を描いた canvas を、コメントの下に重ねる', () => {
    const comments = document.createElement('canvas');
    comments.dataset['overlay'] = 'comments';
    const { container } = render(
      <MantineProvider env="test">
        <div data-testid="frame">
          <PositionedAutoCaptionOverlay
            captions={[{ from: 0, to: 10, text: 'こんにちは' }]}
            clock={() => 1}
          />
        </div>
      </MantineProvider>,
    );
    const frame = container.querySelector<HTMLElement>('[data-testid="frame"]');
    if (frame === null) {
      throw new Error('the frame is not rendered');
    }
    const pending = frames;
    frames = [];
    act(() => {
      for (const callback of pending) {
        callback(0);
      }
    });
    // 画面では、コメントを自動生成した字幕の後に置く。
    frame.append(comments);

    const canvases = overlayCanvases(frame);

    expect(canvases).toHaveLength(2);
    expect(canvases[0]?.dataset['overlay']).toBe('auto-captions');
    expect(canvases[1]).toBe(comments);
    expect(texts).toEqual(['自動生成', 'こんにちは']);
  });
});
