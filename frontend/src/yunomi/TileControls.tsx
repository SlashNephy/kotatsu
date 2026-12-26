import { Button, Checkbox, Stack, Switch, Text } from '@mantine/core';
import { Copy, Download, Pause, Play, RadioTower } from 'lucide-react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

import { runCommand, type PlayerCommands } from './commands';
import { playerControlsClasses as classes, VolumeSlider } from './PlayerControls';
import type { Capture } from './PlayerTools';
import { usePlayerTile } from './playerTile';
import type { VideoState } from './useVideoState';

// 並べた画面 (#2925、設計書 7.5) の狭い枚で、操作バーに入りきらない操作を、設定のメニューに移す (#3287)。
// どの幅で移すかは、PlayerControls.module.css のコンテナクエリで決める。並べていないプレイヤーでは、何も変えない。

// TileBarItem は、狭い枚で操作バーから外すボタンを包む。外した操作は、TileMenuItems が設定のメニューに出す。
export function TileBarItem({ children }: { children: ReactNode }) {
  const tile = usePlayerTile();

  return tile === null ? children : <div className={classes.tileBarItem}>{children}</div>;
}

// TileMenuItems は、狭い枚で操作バーから外した操作を、設定のメニューの先頭に並べる。今使えない操作は出さない。
// playButton は、操作バーに再生のボタンを出す画面かどうか (タイムシフトのバッファがあるとき)。
// onCatchUp は、放送から遅れているときに、放送中の位置へ戻る操作。遅れていなければ undefined。
export function TileMenuItems({
  commands,
  video,
  playButton,
  captions,
  jikkyo,
  capture,
  onCatchUp,
}: {
  commands: PlayerCommands;
  video: VideoState;
  playButton: boolean;
  captions: boolean;
  jikkyo: boolean;
  capture: Capture;
  onCatchUp: (() => void) | undefined;
}) {
  const { t } = useTranslation();
  if (usePlayerTile() === null) {
    return null;
  }

  return (
    <>
      <Stack gap="xs" className={classes.tileMenuStart}>
        {playButton && (
          <MenuButton
            icon={video.paused ? <Play size={16} aria-hidden /> : <Pause size={16} aria-hidden />}
            onClick={() => runCommand(commands, 'togglePlay')}
          >
            {video.paused ? t('player.play') : t('player.pause')}
          </MenuButton>
        )}
        <Switch
          size="xs"
          label={t('player.mute')}
          checked={video.muted}
          onChange={() => runCommand(commands, 'toggleMute')}
        />
      </Stack>
      <div className={classes.tileMenuVolume}>
        <Text size="xs" aria-hidden>
          {t('player.volume')}
        </Text>
        <VolumeSlider video={video} commands={commands} />
      </div>
      <Stack gap="xs" className={classes.tileMenuEnd}>
        {onCatchUp !== undefined && (
          <MenuButton icon={<RadioTower size={16} aria-hidden />} onClick={onCatchUp}>
            {t('player.catchUp')}
          </MenuButton>
        )}
        <Switch
          size="xs"
          label={t('player.captions')}
          checked={captions}
          onChange={() => runCommand(commands, 'toggleCaptions')}
        />
        {commands.toggleJikkyo !== undefined && (
          <Switch
            size="xs"
            label={t('jikkyo.toggle')}
            checked={jikkyo}
            onChange={() => runCommand(commands, 'toggleJikkyo')}
          />
        )}
        <MenuButton
          icon={<Download size={16} aria-hidden />}
          onClick={() => void capture.capture('save')}
        >
          {t('player.captureSave')}
        </MenuButton>
        {/* 操作バーのキャプチャのボタンを外しているので、コピーできたことは、この項目の名前で通知する。 */}
        <MenuButton
          icon={<Copy size={16} aria-hidden />}
          onClick={() => void capture.capture('copy')}
        >
          {capture.message ?? t('player.captureCopy')}
        </MenuButton>
        <Checkbox
          size="xs"
          label={t('player.captureOverlays')}
          checked={capture.overlays}
          onChange={(event) => capture.setOverlays(event.currentTarget.checked)}
        />
      </Stack>
    </>
  );
}

// MenuButton は、設定のメニューに並べる、押して使う項目。メニューの最後の「キーボードショートカット」と同じ見た目にする。
function MenuButton({
  icon,
  onClick,
  children,
}: {
  icon: ReactNode;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <Button
      variant="subtle"
      color="gray"
      size="xs"
      justify="flex-start"
      leftSection={icon}
      onClick={onClick}
    >
      {children}
    </Button>
  );
}
