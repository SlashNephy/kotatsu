import { Kbd, Menu, ScrollArea } from '@mantine/core';
import { useEffect, useRef, useState, type MouseEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

import {
  runCommand,
  simpleCommandIds,
  type PlayerCommands,
  type SimpleCommandId,
} from './commands';
import { keysFor, useKeymap } from './shortcuts';
import { keyLabels, splitKey } from './ShortcutsHelp';
import { controlsAttribute, onVideoSurface } from './useControlsVisibility';

// プレイヤーを右クリックしたときのメニュー (#1140、設計書 7.5)。ブラウザの動画用のメニューの代わりに、
// その画面で今使える操作を、操作の登録簿の順に並べる。

// hiddenCommands は、メニューに並べない操作。再生と一時停止は、切り替えがあるので並べない。
const hiddenCommands: ReadonlySet<SimpleCommandId> = new Set(['play', 'pause']);

// contextMenuItems は、メニューに並べる操作を返す。今使える、引数のない操作を、登録簿の順に並べる。
export function contextMenuItems(commands: PlayerCommands): SimpleCommandId[] {
  return simpleCommandIds.filter((id) => commands[id] !== undefined && !hiddenCommands.has(id));
}

// menuMaxHeight は、メニューの高さの上限。小さいプレイヤーでも収まるよう、中をスクロールさせる。
const menuMaxHeight = 360;

// usePlayerContextMenu は、プレイヤーを包む要素に渡す onContextMenu と、その中に描くメニューを返す。
// 映像の上の右クリック (Android では長押し) で、カーソルの位置にメニューを出す。操作バーの上では、ブラウザのメニューのままにする。
// Firefox の Shift+右クリックは、ブラウザがメニューを出すので、止めない。
export function usePlayerContextMenu(commands: PlayerCommands): {
  onContextMenu: (event: MouseEvent<HTMLElement>) => void;
  // openAt は、画面の座標 (x, y) にメニューを開く。長押しのまま滑らせるシーク (#1601) で、滑らせずに離したときに使う。
  openAt: (x: number, y: number) => void;
  menu: ReactNode;
} {
  const { t } = useTranslation();
  const [keymap] = useKeymap();
  // opened は、メニューを開いているかどうか。
  const [opened, setOpened] = useState(false);
  // position は、最後にメニューを出した位置 (画面の座標)。閉じても残し、閉じる間のアニメーションで
  // メニューが左上へ動いて見えないようにする (#1259)。
  const [position, setPosition] = useState({ x: 0, y: 0 });
  const anchorRef = useRef<HTMLDivElement | null>(null);
  const dropdownRef = useRef<HTMLDivElement | null>(null);
  // メニューの外を押したら閉じる。Mantine は、ページの document だけを見るので、プレイヤーを別のウィンドウ
  // (Document Picture-in-Picture) に移したときは、そのウィンドウの document でも見る。
  useEffect(() => {
    const doc = anchorRef.current?.ownerDocument;
    if (!opened || doc === undefined || doc === document) {
      return;
    }
    const onPointerDown = (event: PointerEvent) => {
      if (!(event.target instanceof Node) || !dropdownRef.current?.contains(event.target)) {
        setOpened(false);
      }
    };
    doc.addEventListener('pointerdown', onPointerDown, true);

    return () => doc.removeEventListener('pointerdown', onPointerDown, true);
  }, [opened]);

  const openAt = (x: number, y: number) => {
    setPosition({ x, y });
    setOpened(true);
  };
  const onContextMenu = (event: MouseEvent<HTMLElement>) => {
    if (!onVideoSurface(event.target)) {
      return;
    }
    event.preventDefault();
    openAt(event.clientX, event.clientY);
  };

  const items = contextMenuItems(commands);
  const menu = (
    // メニューは操作バーと同じく扱い、開いている間は操作バーを隠さず、メニューの上のクリックや長押しを映像の操作にしない。
    // メニューの中のクリックとキーが、映像のクリック (再生と一時停止) とショートカットに伝わらないよう止める。
    // この要素は伝わりを止めるだけで、操作も意味も持たないので、role="presentation" にする (#2626)。
    <div
      role="presentation"
      style={{ display: 'contents' }}
      {...{ [controlsAttribute]: '' }}
      onClick={(event) => event.stopPropagation()}
      onDoubleClick={(event) => event.stopPropagation()}
      onKeyDown={(event) => event.stopPropagation()}
    >
      <Menu
        opened={opened}
        onChange={setOpened}
        position="bottom-start"
        offset={0}
        // 全画面と別のウィンドウでも見えるよう、プレイヤーの中に描く。
        withinPortal={false}
        // Esc は、メニューの中で受けて閉じる。Mantine の既定は document で受けるので、上で伝わりを止めたキーが届かない (#3114)。
        dismissMode="legacy"
        shadow="md"
      >
        <Menu.Target>
          <div
            ref={anchorRef}
            aria-hidden
            style={{
              position: 'fixed',
              left: position.x,
              top: position.y,
              width: 1,
              height: 1,
              pointerEvents: 'none',
            }}
          />
        </Menu.Target>
        <Menu.Dropdown ref={dropdownRef}>
          <ScrollArea.Autosize mah={menuMaxHeight} type="auto">
            {items.map((id) => {
              const key = keysFor(id, keymap)[0];

              return (
                <Menu.Item
                  key={id}
                  onClick={() => runCommand(commands, id)}
                  rightSection={
                    key === undefined ? undefined : (
                      <Kbd size="xs">
                        {splitKey(key)
                          .map((part) => keyLabels[part] ?? part)
                          .join('+')}
                      </Kbd>
                    )
                  }
                >
                  {t(`player.commands.${id}`)}
                </Menu.Item>
              );
            })}
          </ScrollArea.Autosize>
        </Menu.Dropdown>
      </Menu>
    </div>
  );

  return { onContextMenu, openAt, menu };
}
