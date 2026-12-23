import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { controlsHideDelayMs } from './controlsVisibility';
import { controlsAttribute, useControlsVisibility } from './useControlsVisibility';

// popupOpened は、設定のポップアップ (Mantine の Popover は role="dialog") を開いていること。
// extra は操作バーの中に、overlay は操作バーの外に足す部品。
function Harness({
  playing,
  menuOpened = false,
  popupOpened = false,
  extra,
  overlay,
}: {
  playing: boolean;
  menuOpened?: boolean;
  popupOpened?: boolean;
  extra?: ReactNode;
  overlay?: ReactNode;
}) {
  const { visible, containerProps } = useControlsVisibility({ playing });

  return (
    <div data-testid="container" {...containerProps}>
      <div data-testid="video" />
      <div data-testid="controls" data-visible={visible} {...{ [controlsAttribute]: '' }}>
        <button type="button">play</button>
        <button type="button" aria-haspopup="menu" aria-expanded={menuOpened}>
          settings
        </button>
        {menuOpened && <div role="menu" />}
        {popupOpened && <div role="dialog" />}
        {extra}
      </div>
      {overlay}
    </div>
  );
}

const visible = () => screen.getByTestId('controls').dataset.visible === 'true';
const advance = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('useControlsVisibility', () => {
  test('止めている間は、時間が経っても隠さない', () => {
    render(<Harness playing={false} />);
    advance(controlsHideDelayMs * 2);

    expect(visible()).toBe(true);
  });

  test('再生中に操作がなくなると隠し、マウスが動くと出して数え直す', () => {
    render(<Harness playing />);
    advance(controlsHideDelayMs + 100);
    expect(visible()).toBe(false);

    fireEvent.pointerMove(screen.getByTestId('container'), { pointerType: 'mouse' });
    expect(visible()).toBe(true);
    advance(controlsHideDelayMs - 100);
    fireEvent.pointerMove(screen.getByTestId('container'), { pointerType: 'mouse' });
    advance(controlsHideDelayMs - 100);
    expect(visible()).toBe(true);
  });

  test('設定やキャプチャのポップアップを開いたまま外へ出ても隠さず、閉じたら待ってから隠す', () => {
    const { rerender } = render(<Harness playing popupOpened />);
    fireEvent.pointerMove(screen.getByTestId('video'), { pointerType: 'mouse' });
    fireEvent.pointerLeave(screen.getByTestId('container'), { pointerType: 'mouse' });
    expect(visible()).toBe(true);
    advance(controlsHideDelayMs * 2);
    expect(visible()).toBe(true);

    rerender(<Harness playing />);
    advance(controlsHideDelayMs + 100);
    expect(visible()).toBe(false);
  });

  test('マウスがプレイヤーの外へ出たら、待たずに隠す', () => {
    render(<Harness playing />);
    fireEvent.pointerLeave(screen.getByTestId('container'), { pointerType: 'mouse' });

    expect(visible()).toBe(false);
  });

  test('映像のタップで、出すと隠すを切り替える', () => {
    render(<Harness playing />);
    const video = screen.getByTestId('video');

    fireEvent.pointerDown(video, { pointerType: 'touch' });
    expect(visible()).toBe(false);
    fireEvent.pointerDown(video, { pointerType: 'touch' });
    expect(visible()).toBe(true);
  });

  test('操作バーの中のタップでは隠さない', () => {
    render(<Harness playing />);
    fireEvent.pointerDown(screen.getByRole('button', { name: 'play' }), { pointerType: 'touch' });

    expect(visible()).toBe(true);
  });

  test('マウスが操作バーの上にある間は隠さない', () => {
    render(<Harness playing />);
    fireEvent.pointerMove(screen.getByRole('button', { name: 'play' }), { pointerType: 'mouse' });
    advance(controlsHideDelayMs * 2);
    expect(visible()).toBe(true);

    // 映像の上へ戻ったら、また数えて隠す。
    fireEvent.pointerMove(screen.getByTestId('video'), { pointerType: 'mouse' });
    advance(controlsHideDelayMs + 100);
    expect(visible()).toBe(false);
  });

  test('設定や選択肢を開いている間は隠さない', () => {
    const { rerender } = render(<Harness playing menuOpened />);
    // 開いていることを示す属性 (aria-expanded) がボタンから外れても、メニューがあれば開いているとみなす。
    screen.getByRole('button', { name: 'settings' }).removeAttribute('aria-expanded');
    fireEvent.pointerMove(screen.getByTestId('video'), { pointerType: 'mouse' });
    advance(controlsHideDelayMs * 2);
    expect(visible()).toBe(true);

    rerender(<Harness playing menuOpened={false} />);
    advance(controlsHideDelayMs + 100);
    expect(visible()).toBe(false);
  });

  test('操作バーの中を押したまま動かしている間 (シークバーを掴んでいる間) は隠さない', () => {
    render(<Harness playing />);
    fireEvent.pointerDown(screen.getByRole('button', { name: 'play' }), { pointerType: 'mouse' });
    fireEvent.pointerMove(screen.getByTestId('video'), { pointerType: 'mouse' });
    advance(controlsHideDelayMs * 2);
    expect(visible()).toBe(true);

    fireEvent.pointerUp(window, { pointerType: 'mouse' });
    advance(controlsHideDelayMs + 100);
    expect(visible()).toBe(false);
  });

  test('タッチでシークバーを動かしている間は隠さない', () => {
    render(<Harness playing />);
    fireEvent.pointerDown(screen.getByRole('button', { name: 'play' }), { pointerType: 'touch' });
    advance(controlsHideDelayMs * 2);
    expect(visible()).toBe(true);

    fireEvent.pointerUp(window, { pointerType: 'touch' });
    advance(controlsHideDelayMs + 100);
    expect(visible()).toBe(false);
  });

  test('シークバーを掴んだまま外へ出ても、離すまでは隠さない', () => {
    render(<Harness playing />);
    fireEvent.pointerDown(screen.getByRole('button', { name: 'play' }), { pointerType: 'mouse' });
    fireEvent.pointerLeave(screen.getByTestId('container'), { pointerType: 'mouse' });
    expect(visible()).toBe(true);
  });

  test('キーボードで開いたメニューも、開いている間は隠さない', () => {
    render(<Harness playing menuOpened />);
    // フォーカスを移して外す (ポインタは使わない)。
    act(() => screen.getByRole('button', { name: 'settings' }).focus());
    act(() => screen.getByRole('button', { name: 'settings' }).blur());
    advance(controlsHideDelayMs * 2);
    expect(visible()).toBe(true);
  });

  test('操作バーにフォーカスがある間は隠さない', () => {
    render(<Harness playing />);
    act(() => screen.getByRole('button', { name: 'play' }).focus());
    advance(controlsHideDelayMs * 2);

    expect(visible()).toBe(true);
  });

  test('キーボードでフォーカスを移した後でも、マウスで映像の上へ動かしたら、待ってから隠す', () => {
    render(<Harness playing />);
    act(() => screen.getByRole('button', { name: 'play' }).focus());
    advance(controlsHideDelayMs * 2);
    expect(visible()).toBe(true);

    fireEvent.pointerMove(screen.getByTestId('video'), { pointerType: 'mouse' });
    advance(controlsHideDelayMs + 100);
    expect(visible()).toBe(false);
  });

  test('隠した後に、フォーカスの残る操作バーのボタンでキーを押したら、また出して待ってから隠す', () => {
    render(<Harness playing />);
    const play = screen.getByRole('button', { name: 'play' });
    act(() => play.focus());
    fireEvent.pointerMove(screen.getByTestId('video'), { pointerType: 'mouse' });
    advance(controlsHideDelayMs + 100);
    expect(visible()).toBe(false);

    // 修飾キーだけでは、何も操作していないので出さない。
    fireEvent.keyDown(play, { key: 'Shift' });
    expect(visible()).toBe(false);

    fireEvent.keyDown(play, { key: 'Enter' });
    expect(visible()).toBe(true);
    advance(controlsHideDelayMs + 100);
    expect(visible()).toBe(false);
  });

  test('マウスを外へ出した後でも、キーボードで操作バーへフォーカスを移したら出す', () => {
    render(<Harness playing />);
    fireEvent.pointerLeave(screen.getByTestId('container'), { pointerType: 'mouse' });
    expect(visible()).toBe(false);

    act(() => screen.getByRole('button', { name: 'play' }).focus());
    advance(controlsHideDelayMs * 2);
    expect(visible()).toBe(true);
  });

  test('キーボードのフォーカスを操作バーの外へ移したら、待ってから隠す', () => {
    render(<Harness playing overlay={<button type="button">outside</button>} />);
    act(() => screen.getByRole('button', { name: 'play' }).focus());
    advance(controlsHideDelayMs * 2);
    act(() => screen.getByRole('button', { name: 'outside' }).focus());
    expect(visible()).toBe(true);
    advance(controlsHideDelayMs + 100);

    expect(visible()).toBe(false);
  });

  test('フォーカスのある部品が画面から消えたら、待ってから隠す', () => {
    const { rerender } = render(<Harness playing extra={<button type="button">extra</button>} />);
    act(() => screen.getByRole('button', { name: 'extra' }).focus());
    rerender(<Harness playing />);
    advance(controlsHideDelayMs * 2);

    expect(visible()).toBe(false);
  });

  test('マウスの下の部品が画面から消えたら、待ってから隠す', () => {
    const skip = (
      <button type="button" {...{ [controlsAttribute]: '' }}>
        skip
      </button>
    );
    const { rerender } = render(<Harness playing overlay={skip} />);
    fireEvent.pointerMove(screen.getByRole('button', { name: 'skip' }), { pointerType: 'mouse' });
    rerender(<Harness playing />);
    advance(controlsHideDelayMs * 2);

    expect(visible()).toBe(false);
  });

  test('操作バーの外 (データ放送など) にフォーカスがあっても、待ってから隠す', () => {
    render(<Harness playing overlay={<button type="button">outside</button>} />);
    act(() => screen.getByRole('button', { name: 'outside' }).focus());
    advance(controlsHideDelayMs + 100);

    expect(visible()).toBe(false);
  });

  test('データ放送のリモコンを開いていても、待ってから隠す', () => {
    const remote = (
      <div {...{ [controlsAttribute]: '' }}>
        <button type="button" aria-expanded>
          remote
        </button>
      </div>
    );
    render(<Harness playing overlay={remote} />);
    fireEvent.pointerMove(screen.getByTestId('video'), { pointerType: 'mouse' });
    advance(controlsHideDelayMs + 100);

    expect(visible()).toBe(false);
  });

  test('別のウィンドウに移したプレイヤーでも、押したボタンを離したら、待ってから隠す', () => {
    const frame = document.createElement('iframe');
    document.body.append(frame);
    const other = frame.contentDocument;
    if (other === null) {
      throw new Error('iframe has no document');
    }
    // PipHost と同じく、このページで作った要素を、別の文書へ移す。
    const container = document.createElement('div');
    other.body.append(container);
    try {
      render(<Harness playing />, { container });
      const view = within(container);
      const isVisible = () => view.getByTestId('controls').dataset.visible === 'true';
      const play = view.getByRole('button', { name: 'play' });
      fireEvent.pointerDown(play, { pointerType: 'mouse' });
      advance(controlsHideDelayMs * 2);
      expect(isVisible()).toBe(true);

      fireEvent.pointerUp(play, { pointerType: 'mouse' });
      fireEvent.pointerMove(view.getByTestId('video'), { pointerType: 'mouse' });
      advance(controlsHideDelayMs + 100);
      expect(isVisible()).toBe(false);
    } finally {
      cleanup();
      frame.remove();
    }
  });
});
