import { useEffect, useRef, useInsertionEffect, useState } from 'react';

import { runCommand, type PlayerCommands } from './commands';
import { createKeyboardFocus } from './keyboardFocus';
import { listenKeyDown, playerViews, pressesButton, shortcutFor, useKeymap } from './shortcuts';
import { usePlayerInputsSuspended } from './playerTile';

// usePlayerShortcuts は、キーボードで、プレイヤーを操作できるようにする (設計書 7.5)。今使えない操作のキーは、何もしない。
// キーは、この端末の割り当て (#810) で検索する。小さなプレイヤー (#1602) で描いている間は、ほかの画面の操作に譲り、何もしない。
// pipWindow は、プレイヤーを移した別のウィンドウ (Document Picture-in-Picture)。そのウィンドウに来たキーも受ける (#2395)。
export function usePlayerShortcuts(
  commands: PlayerCommands,
  pipWindow: Window | null = null,
): void {
  const commandsRef = useRef(commands);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    commandsRef.current = commands;
  });
  // 小さなプレイヤーと、並べた画面でアクティブでない枚では、ほかの画面やほかの枚の操作に譲る (#1602、#2925)。
  const mini = usePlayerInputsSuspended();
  const miniRef = useRef(mini);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    miniRef.current = mini;
  });
  const [keymap] = useKeymap();
  const keymapRef = useRef(keymap);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    keymapRef.current = keymap;
  });

  // 別のウィンドウを開閉しても、元のウィンドウの見分けを失わないよう、画面を離れるまで使い続ける。
  const [keyboardFocus] = useState(createKeyboardFocus);

  useEffect(() => {
    const stopTracking = playerViews(pipWindow).map((view) => keyboardFocus.track(view));
    const onKeyDown = (event: KeyboardEvent) => {
      // キーボードでフォーカスを移したボタンは、スペースで押せるようにする。マウスで押した後のボタンにもフォーカスは残るが、
      // そのときのスペースは、これまでどおり操作に使う。
      if (pressesButton(event) && keyboardFocus.has(event.target)) {
        return;
      }
      const id = shortcutFor(event, keymapRef.current);
      if (miniRef.current || id === null || commandsRef.current[id] === undefined) {
        return;
      }
      // スペースでページが流れないようにする。
      event.preventDefault();
      runCommand(commandsRef.current, id);
    };

    const stopKeyDown = listenKeyDown(pipWindow, onKeyDown);

    return () => {
      stopKeyDown();
      for (const stop of stopTracking) {
        stop();
      }
    };
  }, [pipWindow, keyboardFocus]);
}
