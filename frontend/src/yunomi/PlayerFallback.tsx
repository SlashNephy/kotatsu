import { Button } from '@mantine/core';
import { type ReactNode, useRef } from 'react';
import { useTranslation } from 'react-i18next';

import classes from './PlayerFallback.module.css';
import { usePlayerTile } from './playerTile';
import { useFullscreen } from './useFullscreen';
import { useWatchFullscreenTarget } from './WatchHost';

// PlayerFallback は、読み込みのエラーなど、プレイヤーを描けないときの表示を包む (設計書 7.5)。
// 全画面のまま局や録画を替えると、外枠が全画面のまま残り、プレイヤーのほかは隠れる。その間は、children を全画面の中央に出す。
// 全画面を終えるボタンはプレイヤーにあるので、代わりのボタンも置く。
export function PlayerFallback({ children }: { children: ReactNode }) {
  const { t } = useTranslation();
  const box = useRef<HTMLDivElement>(null);
  const tile = usePlayerTile();
  const hostTarget = useWatchFullscreenTarget();
  const fullscreen = useFullscreen(box, tile === null ? hostTarget : tile.fullscreenTarget);

  return (
    <div ref={box} className={classes.root} data-fullscreen={fullscreen.active || undefined}>
      {children}
      {fullscreen.active && (
        <Button variant="default" onClick={fullscreen.toggle}>
          {t('player.exitFullscreen')}
        </Button>
      )}
    </div>
  );
}
