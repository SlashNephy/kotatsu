import { MantineProvider } from '@mantine/core';
import { act, cleanup, fireEvent, render, renderHook, screen } from '@testing-library/react';
import { Captions } from 'lucide-react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import {
  CommandButton,
  holdDelayMs,
  PlayerControls,
  PositionStatus,
  SeekStepButtons,
  SettingsButton,
  usePlayerFlash,
} from './PlayerControls';
import { usePlayerShortcuts } from './usePlayerShortcuts';

afterEach(() => {
  cleanup();
});

describe('PlayerControls', () => {
  test('キーボードでボタンにフォーカスを移しても、操作バーを隠した後のスペースは、再生と一時停止に使う', () => {
    const togglePlay = vi.fn();
    renderHook(() => usePlayerShortcuts({ togglePlay }));
    const controls = (visible: boolean) => (
      <MantineProvider env="test">
        <PlayerControls
          visible={visible}
          start={<button type="button">ミュート</button>}
          status={null}
          end={null}
        />
      </MantineProvider>
    );
    const { rerender } = render(controls(true));
    const button = screen.getByRole('button', { name: 'ミュート' });
    vi.spyOn(button, 'matches').mockReturnValue(true);
    act(() => button.focus());
    fireEvent.keyDown(button, { key: ' ' });
    expect(togglePlay).not.toHaveBeenCalled();

    rerender(controls(false));
    fireEvent.keyDown(button, { key: ' ' });
    expect(togglePlay).toHaveBeenCalledOnce();

    // キーを受けて操作バーを出し直しても、続くスペースの働きは変えない。
    rerender(controls(true));
    fireEvent.keyDown(button, { key: ' ' });
    expect(togglePlay).toHaveBeenCalledTimes(2);
  });
});

describe('CommandButton', () => {
  test('押すと、登録簿の操作を呼ぶ', () => {
    const toggleCaptions = vi.fn();
    render(
      <MantineProvider env="test">
        <CommandButton
          commands={{ toggleCaptions }}
          command="toggleCaptions"
          label="字幕"
          icon={Captions}
        />
      </MantineProvider>,
    );

    fireEvent.click(screen.getByRole('button', { name: '字幕' }));
    expect(toggleCaptions).toHaveBeenCalledOnce();
  });

  test('今使えない操作のボタンは、出さない', () => {
    // 実況のない局のように、その画面にない操作。
    render(
      <MantineProvider env="test">
        <CommandButton
          commands={{ toggleCaptions: () => {} }}
          command="toggleJikkyo"
          label="実況"
          icon={Captions}
        />
      </MantineProvider>,
    );

    expect(screen.queryByRole('button')).toBeNull();
  });
});

describe('PositionStatus (#2904)', () => {
  test('伸び続けている再生では、押すと最新の位置へ移る', () => {
    const onLatest = vi.fn();
    render(
      <MantineProvider env="test">
        <PositionStatus position="12:34" rest=" / 30:00" onLatest={onLatest} />
      </MantineProvider>,
    );

    fireEvent.click(screen.getByRole('button', { name: /最新の位置へ移る/ }));
    expect(onLatest).toHaveBeenCalledOnce();
  });

  test('録り終えた録画では、押せる所にしない', () => {
    render(
      <MantineProvider env="test">
        <PositionStatus position="12:34" rest=" / 30:00" />
      </MantineProvider>,
    );

    expect(screen.getByText('12:34')).not.toBeNull();
    expect(screen.queryByRole('button')).toBeNull();
  });
});

describe('SeekStepButtons', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    // jsdom の要素には、ポインターを捕まえる API がない。
    Element.prototype.setPointerCapture = () => undefined;
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  const renderButtons = (onFastForward?: (held: boolean) => void) => {
    const commands = { seekBackward15: vi.fn(), seekForward15: vi.fn() };
    render(
      <MantineProvider env="test">
        <SeekStepButtons
          commands={commands}
          {...(onFastForward === undefined ? {} : { onFastForward })}
        />
      </MantineProvider>,
    );

    return commands;
  };
  const forwardButton = () => screen.getByRole('button', { name: /15 秒進む/ });
  // press は、ポインターで押して、ms だけ待ってから離す。ブラウザと同じく、離したらクリックも届く。
  const press = (button: HTMLElement, ms: number) => {
    fireEvent.pointerDown(button, { button: 0, pointerId: 1 });
    act(() => {
      vi.advanceTimersByTime(ms);
    });
    fireEvent.pointerUp(button, { button: 0, pointerId: 1 });
    fireEvent.click(button);
  };

  test('押すと、15 秒戻るか進む', () => {
    const commands = renderButtons(() => {});

    fireEvent.click(screen.getByRole('button', { name: '15 秒戻る' }));
    press(forwardButton(), 100);

    expect(commands.seekBackward15).toHaveBeenCalledOnce();
    expect(commands.seekForward15).toHaveBeenCalledOnce();
  });

  test('進むボタンを押し続けると、離すまで早回しにし、離しても 15 秒進まない', () => {
    const onFastForward = vi.fn();
    const commands = renderButtons(onFastForward);

    fireEvent.pointerDown(forwardButton(), { button: 0, pointerId: 1 });
    act(() => {
      vi.advanceTimersByTime(holdDelayMs);
    });
    expect(onFastForward).toHaveBeenLastCalledWith(true);

    fireEvent.pointerUp(forwardButton(), { button: 0, pointerId: 1 });
    fireEvent.click(forwardButton());
    expect(onFastForward).toHaveBeenLastCalledWith(false);
    expect(commands.seekForward15).not.toHaveBeenCalled();

    // 押し続けた後でも、次に押したら、また 15 秒進む。
    act(() => {
      vi.runAllTimers();
    });
    fireEvent.click(forwardButton());
    expect(commands.seekForward15).toHaveBeenCalledOnce();
  });

  test('押し続けている間にウィンドウを離れたら、早回しをやめる', () => {
    const onFastForward = vi.fn();
    renderButtons(onFastForward);

    fireEvent.pointerDown(forwardButton(), { button: 0, pointerId: 1 });
    act(() => {
      vi.advanceTimersByTime(holdDelayMs);
    });
    fireEvent.blur(window);

    expect(onFastForward).toHaveBeenLastCalledWith(false);
  });

  test('押し続けている間にタブを隠したら、早回しをやめる', () => {
    const onFastForward = vi.fn();
    renderButtons(onFastForward);

    fireEvent.pointerDown(forwardButton(), { button: 0, pointerId: 1 });
    act(() => {
      vi.advanceTimersByTime(holdDelayMs);
    });
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
    try {
      fireEvent(document, new Event('visibilitychange'));
    } finally {
      visibility.mockRestore();
    }

    expect(onFastForward).toHaveBeenLastCalledWith(false);
  });

  test('キーボードで押したら、早回しにせず 15 秒進む', () => {
    const onFastForward = vi.fn();
    const commands = renderButtons(onFastForward);

    // キーボードの Enter や Space では、ポインターのイベントは届かず、クリックだけが届く。
    fireEvent.click(forwardButton());
    act(() => {
      vi.advanceTimersByTime(holdDelayMs * 2);
    });

    expect(commands.seekForward15).toHaveBeenCalledOnce();
    expect(onFastForward).not.toHaveBeenCalled();
  });

  test('指がずれて取り消されたら、早回しをやめる', () => {
    const onFastForward = vi.fn();
    renderButtons(onFastForward);

    fireEvent.pointerDown(forwardButton(), { button: 0, pointerId: 1 });
    act(() => {
      vi.advanceTimersByTime(holdDelayMs);
    });
    fireEvent.pointerCancel(forwardButton(), { pointerId: 1 });

    expect(onFastForward).toHaveBeenLastCalledWith(false);
  });

  test('早回しを渡さなければ、押し続けても 15 秒進む', () => {
    const commands = renderButtons();

    press(forwardButton(), holdDelayMs * 2);

    expect(commands.seekForward15).toHaveBeenCalledOnce();
  });

  test('シークできない画面では、出さない', () => {
    render(
      <MantineProvider env="test">
        <SeekStepButtons commands={{ togglePlay: () => {} }} onFastForward={() => {}} />
      </MantineProvider>,
    );

    expect(screen.queryByRole('button')).toBeNull();
  });
});

describe('SettingsButton (#2671)', () => {
  test('メニューの最後の項目でキーボードショートカットの一覧を開き、メニューを閉じる', async () => {
    const showShortcuts = vi.fn();
    render(
      <MantineProvider env="test">
        <SettingsButton commands={{ showShortcuts }}>
          <span>画質</span>
        </SettingsButton>
      </MantineProvider>,
    );

    fireEvent.click(screen.getByRole('button', { name: '設定' }));
    const item = await screen.findByRole('button', { name: 'キーボードショートカット' });
    fireEvent.click(item);

    expect(showShortcuts).toHaveBeenCalledOnce();
    await vi.waitFor(() =>
      expect(screen.queryByRole('button', { name: 'キーボードショートカット' })).toBeNull(),
    );
  });

  test('確認してほしい項目があれば、その内容を読み上げに通知する (#2672)', () => {
    const { rerender } = render(
      <MantineProvider env="test">
        <SettingsButton attention="回線の帯域が足りていません">
          <span>画質</span>
        </SettingsButton>
      </MantineProvider>,
    );

    expect(screen.getByRole('status').textContent).toBe('回線の帯域が足りていません');

    rerender(
      <MantineProvider env="test">
        <SettingsButton>
          <span>画質</span>
        </SettingsButton>
      </MantineProvider>,
    );

    expect(screen.getByRole('status').textContent).toBe('');
  });

  test('一覧を開けない画面では、項目を出さない', async () => {
    render(
      <MantineProvider env="test">
        <SettingsButton commands={{}}>
          <span>画質</span>
        </SettingsButton>
      </MantineProvider>,
    );

    fireEvent.click(screen.getByRole('button', { name: '設定' }));
    expect(await screen.findByText('画質')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'キーボードショートカット' })).toBeNull();
  });
});

describe('usePlayerFlash', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  test.each([
    { name: '時間を渡さなければ、0.8 秒だけ出す', durationMs: undefined, want: 800 },
    { name: '時間を渡したら、その間だけ出す', durationMs: 3_000, want: 3_000 },
  ])('$name', ({ durationMs, want }) => {
    const { result } = renderHook(() => usePlayerFlash());
    act(() => result.current[1]('通知', durationMs));

    act(() => {
      vi.advanceTimersByTime(want - 1);
    });
    expect(result.current[0]).toBe('通知');
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(result.current[0]).toBeNull();
  });
});
