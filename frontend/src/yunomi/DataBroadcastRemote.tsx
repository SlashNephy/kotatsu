import { Button, SimpleGrid, Stack, Text } from '@mantine/core';
import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';

import classes from './DataBroadcastRemote.module.css';
import { playerControlsClasses } from './PlayerControls';
import { controlsAttribute } from './useControlsVisibility';
import type { DataBroadcastState, KeyGroup, RemoteKey } from './useDataBroadcast';
import { keyGroup, RemoteKey as Keys } from './useDataBroadcast';

// colorKeys は、リモコンの色のボタン。並びは、受信機のリモコンと同じ青、赤、緑、黄にする。
const colorKeys = [
  { key: Keys.blue, color: 'blue', label: 'player.remote.blue' },
  { key: Keys.red, color: 'red', label: 'player.remote.red' },
  { key: Keys.green, color: 'green', label: 'player.remote.green' },
  { key: Keys.yellow, color: 'yellow', label: 'player.remote.yellow' },
] as const;

// digitKeys は、リモコンの数字のボタン。受信機のリモコンと同じく 1〜12 を並べ、最後に 0 を置く。
const digitKeys = [
  { key: Keys.digit1, label: '1' },
  { key: Keys.digit2, label: '2' },
  { key: Keys.digit3, label: '3' },
  { key: Keys.digit4, label: '4' },
  { key: Keys.digit5, label: '5' },
  { key: Keys.digit6, label: '6' },
  { key: Keys.digit7, label: '7' },
  { key: Keys.digit8, label: '8' },
  { key: Keys.digit9, label: '9' },
  { key: Keys.digit10, label: '10' },
  { key: Keys.digit11, label: '11' },
  { key: Keys.digit12, label: '12' },
  { key: Keys.digit0, label: '0' },
] as const;

// DataBroadcastRemote は、データ放送を操作するリモコンのボタン (設計書 7.4)。
// 受信機のリモコンと同じく、上から十字キーと決定、d と戻る、色のボタン、数字のボタンの順に縦に並べる。
export function DataBroadcastRemote({
  shown = true,
  state,
  receiving,
  keyGroups,
  onPress,
}: {
  // shown は、データ放送を出しているか。出していなければ、d ボタンだけを押せるようにし、押すとデータ放送を出す。
  shown?: boolean;
  state: DataBroadcastState;
  // receiving は、データ放送の画面を出せるまで、受け取っているか、d ボタンで入っている途中であること。
  receiving: boolean;
  // keyGroups は、いまの文書が使うキーのグループ。使わないグループのボタンは押せなくする (#441)。
  keyGroups: ReadonlySet<KeyGroup>;
  onPress: (key: RemoteKey) => void;
}) {
  const { t } = useTranslation();
  // 矢印は、押し続けると繰り返す (#441)。
  const repeat = useRepeatPress(onPress);
  // データ放送の画面が出て、操作を受けられるようになるまでは押せない。
  const ready = shown && state === 'shown' && !receiving;
  const disabledFor = (group: KeyGroup) => !ready || !keyGroups.has(group);
  const disabled = disabledFor(keyGroup(Keys.enter));
  const colorDisabled = disabledFor(keyGroup(Keys.blue));
  const digitsDisabled = disabledFor(keyGroup(Keys.digit0));
  const arrow = (key: RemoteKey, label: string, symbol: string, area: string) => (
    <Button
      variant="default"
      size="sm"
      px={0}
      disabled={disabled}
      aria-label={label}
      style={{ gridArea: area }}
      {...repeat.handlers(key)}
    >
      {symbol}
    </Button>
  );

  return (
    <Stack gap="md" w="100%" maw={240} mx="auto" role="group" aria-label={t('player.remote.title')}>
      {/* 十字キーは決定を真ん中に置いて、上下左右を囲む。 */}
      <div className={classes.cross}>
        {arrow(Keys.up, t('player.remote.up'), '↑', 'up')}
        {arrow(Keys.left, t('player.remote.left'), '←', 'left')}
        <Button
          variant="default"
          size="sm"
          px={0}
          disabled={disabled}
          style={{ gridArea: 'enter' }}
          onClick={() => onPress(Keys.enter)}
        >
          {t('player.remote.enter')}
        </Button>
        {arrow(Keys.right, t('player.remote.right'), '→', 'right')}
        {arrow(Keys.down, t('player.remote.down'), '↓', 'down')}
      </div>
      <SimpleGrid cols={2} spacing={6}>
        {/* d ボタンは文書に渡す (#433)。データ放送を出していなければ、押すとデータ放送を出す。 */}
        <Button
          variant="default"
          size="sm"
          disabled={shown && disabled}
          aria-label={t('player.remote.dLabel')}
          onClick={() => onPress(Keys.d)}
        >
          d
        </Button>
        <Button variant="default" size="sm" disabled={disabled} onClick={() => onPress(Keys.back)}>
          {t('player.remote.back')}
        </Button>
      </SimpleGrid>
      {/* 色のボタンは名前を書き、下端にその色の帯を付ける。 */}
      <SimpleGrid cols={4} spacing={6}>
        {colorKeys.map(({ key, color, label }) => (
          <Button
            key={key}
            variant="default"
            size="xs"
            px={0}
            disabled={colorDisabled}
            onClick={() => onPress(key)}
            style={{ borderBottom: `4px solid var(--mantine-color-${color}-6)` }}
          >
            {t(label)}
          </Button>
        ))}
      </SimpleGrid>
      {/* 数字のボタンは受信機のリモコンと同じく 1〜12 を 3 つずつ横に並べ、0 を最後の行の真ん中に置く。 */}
      <SimpleGrid cols={3} spacing={6} verticalSpacing={6}>
        {digitKeys.map(({ key, label }) => (
          <Button
            key={key}
            variant="default"
            size="sm"
            px={0}
            disabled={digitsDisabled}
            aria-label={t('player.remote.digit', { digit: label })}
            onClick={() => onPress(key)}
            style={key === Keys.digit0 ? { gridColumn: 2 } : undefined}
          >
            {label}
          </Button>
        ))}
      </SimpleGrid>
      {!shown && (
        <Text size="xs" c="dimmed" ta="center">
          {t('player.remote.hidden')}
        </Text>
      )}
      {shown && state === 'ended' && (
        <Text size="xs" c="dimmed" ta="center">
          {t('player.dataBroadcastEnded')}
        </Text>
      )}
    </Stack>
  );
}

// DataBroadcastRemoteOverlay は、全画面と別のウィンドウで、映像の左下に重ねるデータ放送のリモコン (#435)。
// 映像を隠さないよう、既定では閉じ、開くボタンだけを出す。
export function DataBroadcastRemoteOverlay(props: Parameters<typeof DataBroadcastRemote>[0]) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);

  return (
    <div className={playerControlsClasses.remote} {...{ [controlsAttribute]: '' }}>
      {open && (
        <div className={playerControlsClasses.remotePanel}>
          <DataBroadcastRemote {...props} />
        </div>
      )}
      <Button
        size="compact-sm"
        variant={open ? 'white' : 'default'}
        color="dark"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        {t(open ? 'player.remote.close' : 'player.remote.open')}
      </Button>
    </div>
  );
}

// repeatDelayMs と repeatIntervalMs は、矢印を押し続けたときに、繰り返し始めるまでの時間と、繰り返す間隔。
export const repeatDelayMs = 400;
export const repeatIntervalMs = 120;

// useRepeatPress は、押し続けると繰り返すボタンのハンドラーを返す。ポインターで押したときに 1 回押し、押し続けると繰り返す。
// キーボードでボタンを押したときは click だけが届くので、そのときに 1 回押す。キーボードの click は detail が 0 になる。
// ポインターの後に届く click (detail が 1 以上) では押さない。タッチでは pointerleave が click より先に届くので、フラグでは見分けない。
function useRepeatPress(onPress: (key: RemoteKey) => void) {
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const stop = () => {
    if (timer.current !== null) {
      clearTimeout(timer.current);
      timer.current = null;
    }
  };
  useEffect(() => stop, []);

  return {
    handlers: (key: RemoteKey) => ({
      onPointerDown: (event: { button: number }) => {
        if (event.button !== 0) {
          return;
        }
        stop();
        onPress(key);
        const again = (delay: number) => {
          timer.current = setTimeout(() => {
            onPress(key);
            again(repeatIntervalMs);
          }, delay);
        };
        again(repeatDelayMs);
      },
      onPointerUp: stop,
      onPointerLeave: stop,
      onPointerCancel: stop,
      onClick: (event: { detail: number }) => {
        if (event.detail === 0) {
          onPress(key);
        }
      },
    }),
  };
}
