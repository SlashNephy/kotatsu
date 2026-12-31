import {
  ActionIcon,
  Button,
  Indicator,
  Loader,
  Popover,
  Slider,
  Stack,
  Text,
  Tooltip,
  VisuallyHidden,
} from '@mantine/core';
import {
  Keyboard,
  Maximize,
  Expand,
  Minimize,
  Shrink,
  Pause,
  Play,
  RotateCcw,
  RotateCw,
  Settings,
  Volume1,
  Volume2,
  VolumeX,
  type LucideIcon,
} from 'lucide-react';
import {
  useEffect,
  useRef,
  useState,
  type MouseEvent,
  type PointerEvent,
  type ReactNode,
  useInsertionEffect,
} from 'react';
import { useTranslation } from 'react-i18next';

import { runCommand, type PlayerCommands, type SimpleCommandId } from './commands';
import classes from './PlayerControls.module.css';
import { forgetKeyboardFocus } from './keyboardFocus';
import { usePlayerTile } from './playerTile';
import { controlsAttribute } from './useControlsVisibility';
import type { VideoState } from './useVideoState';
import { maxVolume } from './volume';
import { useWatchMini } from './WatchHost';

export { classes as playerControlsClasses };

type Props = {
  visible: boolean;
  // seek は、録画のシークバー。ライブにはない。
  seek?: ReactNode;
  // start は、左に並べる操作 (再生と音量)。
  start: ReactNode;
  // status は、真ん中に出す、再生位置やライブのマーク。
  status: ReactNode;
  // end は、右に並べる操作 (字幕、実況、設定、キャプチャ、全画面など)。
  end: ReactNode;
};

// PlayerControls は、映像の下端に重ねる操作バー。操作がなくなると隠れる (useControlsVisibility)。
// 小さなプレイヤー (#1602) では出さない。小さなプレイヤーは、自分の操作を重ねる。
export function PlayerControls({ visible, seek, start, status, end }: Props) {
  const mini = useWatchMini();
  const tile = usePlayerTile();
  const bar = useRef<HTMLDivElement>(null);
  // 操作バーを隠しても、ボタンのフォーカスは残る。見えないボタンをスペースで押さないようにする (設計書 7.5)。
  useEffect(() => {
    if (!visible) {
      forgetKeyboardFocus(bar.current);
    }
  }, [visible]);
  if (mini) {
    return null;
  }

  return (
    <div
      ref={bar}
      className={classes.bar}
      data-visible={visible}
      // 並べた画面の枚 (#2925) では、枚が狭いときに、入りきらない操作を設定のメニューに移す (#3287)。
      data-tile={tile !== null || undefined}
      {...{ [controlsAttribute]: '' }}
    >
      {seek}
      <div className={classes.row}>
        <div className={`${classes.group} ${classes.start}`}>{start}</div>
        <div className={classes.status}>{status}</div>
        <div className={classes.group}>{end}</div>
      </div>
    </div>
  );
}

type ButtonProps = {
  label: string;
  icon: LucideIcon;
  onClick?: () => void;
  // active は、切り替えを入れているかどうか。切り替えでなければ渡さない。
  active?: boolean;
  // optional は、狭い画面で外してよいかどうか。
  optional?: boolean;
  // notice は、名前の代わりに、しばらく出しておく通知 (失敗したことなど)。
  notice?: string | null;
  // badge は、アイコンの真ん中に重ねる短い文字 (15 秒のシークの「15」など)。
  badge?: string;
  // pressProps は、押し続けを見分けるボタン (useHoldPress) が渡す、ポインターのイベントの受け口。onClick より優先する。
  pressProps?: HoldPressProps;
};

// ControlButton は、操作バーのアイコンのボタン。名前は、ツールチップと読み上げで示す。
// 別のウィンドウに移っても出せるよう、ツールチップはプレイヤーの中に描く。
export function ControlButton({
  label,
  icon: Icon,
  onClick,
  active,
  optional = false,
  notice = null,
  badge,
  pressProps,
}: ButtonProps) {
  return (
    <Tooltip
      label={notice ?? label}
      opened={notice === null ? undefined : true}
      withinPortal={false}
    >
      <ActionIcon
        variant="transparent"
        size="lg"
        aria-label={label}
        aria-pressed={active}
        data-active={active}
        className={`${classes.button} ${optional ? classes.optional : ''} ${pressProps === undefined ? '' : classes.holdable}`}
        onClick={onClick}
        {...pressProps}
      >
        <Icon size={20} aria-hidden />
        {badge !== undefined && (
          <span className={classes.badge} aria-hidden>
            {badge}
          </span>
        )}
      </ActionIcon>
    </Tooltip>
  );
}

type CommandButtonProps = Omit<ButtonProps, 'onClick'> & {
  commands: PlayerCommands;
  command: SimpleCommandId;
};

// CommandButton は、登録簿の操作を呼ぶボタン (#809)。今使えない操作なら、出さない。
// 名前とアイコンは、今の状態 (再生中か、ミュートか、など) に合わせて、呼ぶ側が渡す。
export function CommandButton({ commands, command, ...props }: CommandButtonProps) {
  if (commands[command] === undefined) {
    return null;
  }

  return <ControlButton {...props} onClick={() => runCommand(commands, command)} />;
}

// holdDelayMs は、押し続けたとみなすまでの時間。これより早く離したら、ふつうに押したことにする。
export const holdDelayMs = 500;

export type HoldPressProps = {
  onClick: (event: MouseEvent<HTMLButtonElement>) => void;
  onPointerDown: (event: PointerEvent<HTMLButtonElement>) => void;
  onPointerUp: () => void;
  onPointerCancel: () => void;
  onLostPointerCapture: () => void;
  onContextMenu: (event: MouseEvent<HTMLButtonElement>) => void;
};

// useHoldPress は、押したら onPress を、holdDelayMs より長く押し続けたら、離すまで onHold(true) にするボタンの受け口を返す。
// 押し続けたときは、離しても onPress を呼ばない。キーボード (Enter、Space) で押したときは、いつも onPress にする。
// onHold がなければ、押し続けても、ふつうに押したことにする。
export function useHoldPress(onPress: () => void, onHold: ((held: boolean) => void) | undefined) {
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const holding = useRef(false);
  // swallowClick は、押し続けた後に届くクリックを、押したことにしないためのフラグ。
  const swallowClick = useRef(false);
  const onHoldRef = useRef(onHold);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    onHoldRef.current = onHold;
  });
  // release は、押し続けを終える。離したときのほか、指がずれて取り消されたときや、ウィンドウを離れたときにも呼ぶ。
  // 速さが戻らないままにならないよう、どの終わり方でも、ここを通す。
  // 同じ関数を、離したときの処理とウィンドウの blur の聞き手に渡すので、最初に描いたときに 1 度だけ作る。
  const [release] = useState(() => () => {
    if (timer.current !== null) {
      clearTimeout(timer.current);
      timer.current = null;
    }
    if (!holding.current) {
      return;
    }
    holding.current = false;
    onHoldRef.current?.(false);
    // 離した直後のクリックだけを飲み込む。クリックが届かなかったときに、次のキーボードの操作まで飲み込まない。
    setTimeout(() => {
      swallowClick.current = false;
    }, 0);
  });
  useEffect(() => {
    const onHidden = () => {
      if (document.visibilityState === 'hidden') {
        release();
      }
    };
    window.addEventListener('blur', release);
    document.addEventListener('visibilitychange', onHidden);

    return () => {
      window.removeEventListener('blur', release);
      document.removeEventListener('visibilitychange', onHidden);
      // ボタンが消えたら (シークできなくなった、画面を離れた)、押し続けも終える。
      release();
    };
  }, [release]);

  const props: HoldPressProps = {
    onClick: () => {
      if (swallowClick.current) {
        swallowClick.current = false;

        return;
      }
      onPress();
    },
    onPointerDown: (event) => {
      if (onHoldRef.current === undefined || event.button !== 0) {
        return;
      }
      // 指やカーソルが少しずれても、離すまでこのボタンがイベントを受ける。
      event.currentTarget.setPointerCapture(event.pointerId);
      release();
      swallowClick.current = false;
      timer.current = setTimeout(() => {
        timer.current = null;
        holding.current = true;
        swallowClick.current = true;
        onHoldRef.current?.(true);
      }, holdDelayMs);
    },
    onPointerUp: release,
    onPointerCancel: release,
    onLostPointerCapture: release,
    // タッチの長押しで、ブラウザのメニューを出さない (Android では、長押しが右クリックになる)。
    onContextMenu: (event) => {
      if (onHoldRef.current !== undefined) {
        event.preventDefault();
      }
    },
  };

  return props;
}

// SeekStepButtons は、15 秒戻るボタンと進むボタン (#1572)。シークできる画面だけが、登録簿に操作を入れて渡す。
// onFastForward を渡すと、進むボタンを押し続けている間を通知する (早回し)。
export function SeekStepButtons({
  commands,
  onFastForward,
}: {
  commands: PlayerCommands;
  onFastForward?: (held: boolean) => void;
}) {
  const { t } = useTranslation();
  const forward = useHoldPress(() => runCommand(commands, 'seekForward15'), onFastForward);
  if (commands.seekBackward15 === undefined || commands.seekForward15 === undefined) {
    return null;
  }

  return (
    <>
      <CommandButton
        commands={commands}
        command="seekBackward15"
        label={t('player.commands.seekBackward15')}
        icon={RotateCcw}
        badge="15"
      />
      <ControlButton
        label={
          onFastForward === undefined
            ? t('player.commands.seekForward15')
            : t('player.seekForward15Hold')
        }
        icon={RotateCw}
        badge="15"
        pressProps={forward}
      />
    </>
  );
}

// PlayButton は、再生と一時停止を切り替える。
export function PlayButton({ video, commands }: { video: VideoState; commands: PlayerCommands }) {
  const { t } = useTranslation();

  return (
    <CommandButton
      commands={commands}
      command="togglePlay"
      label={video.paused ? t('player.play') : t('player.pause')}
      icon={video.paused ? Play : Pause}
    />
  );
}

// shownVolume は、画面に出す音量。ミュートしている間に目盛りが残っていると、音が出るように見えるので、0 として見せる。
const shownVolume = (video: VideoState) => (video.muted ? 0 : video.volume);

// VolumeSlider は、音量のスライダー。操作バーと、狭い枚の設定のメニュー (#3287) に置く。
export function VolumeSlider({
  video,
  commands,
  color,
}: {
  video: VideoState;
  commands: PlayerCommands;
  color?: string;
}) {
  const { t } = useTranslation();

  return (
    <Slider
      aria-label={t('player.volume')}
      thumbLabel={t('player.volume')}
      min={0}
      max={maxVolume}
      step={0.01}
      // 100% より上は、WebAudio で上げる (#453)。100% の位置に目盛りを付ける。
      marks={[{ value: 1 }]}
      size={4}
      {...(color === undefined ? {} : { color })}
      label={null}
      value={shownVolume(video)}
      onChange={(volume) => runCommand(commands, 'setVolume', volume)}
    />
  );
}

// VolumeControl は、ミュートのボタンと、ホバーで広がる音量のスライダー。
// optional は、狭い画面で外してよいかどうか。外しても、右クリック (Android では長押し) のメニューと m のキーでミュートできる。
export function VolumeControl({
  video,
  commands,
  optional = false,
}: {
  video: VideoState;
  commands: PlayerCommands;
  optional?: boolean;
}) {
  const { t } = useTranslation();
  const shown = shownVolume(video);
  const icon = shown < 0.01 ? VolumeX : shown < 0.5 ? Volume1 : Volume2;

  return (
    <div className={`${classes.volume} ${optional ? classes.optional : ''}`}>
      <CommandButton
        commands={commands}
        command="toggleMute"
        label={video.muted ? t('player.unmute') : t('player.mute')}
        icon={icon}
      />
      <div className={classes.volumeSlider}>
        <VolumeSlider video={video} commands={commands} color="white" />
      </div>
    </div>
  );
}

// PositionStatus は、録画とタイムシフトの操作バーの真ん中に出す、再生位置と、続けて出す長さと時刻 (rest)。
// 狭くて入りきらないときも、再生位置は省かず、続きのほうを省く (#1572)。
// 録画中の追っかけ再生と放送中のタイムシフトでは onLatest を渡し、再生位置を、押すと最新の位置へ移るボタンにする (#2904)。
export function PositionStatus({
  position,
  rest,
  onLatest,
}: {
  position: string;
  rest: string;
  onLatest?: (() => void) | undefined;
}) {
  const { t } = useTranslation();

  if (onLatest !== undefined) {
    return (
      <button
        type="button"
        className={`${classes.positionStatus} ${classes.toLatest}`}
        title={t('player.toLatest')}
        aria-label={`${position}${rest} ${t('player.toLatest')}`}
        onClick={onLatest}
      >
        <span className={classes.position}>{position}</span>
        <span className={classes.positionRest}>{rest}</span>
      </button>
    );
  }

  return (
    <span className={classes.positionStatus}>
      <span className={classes.position}>{position}</span>
      <span className={classes.positionRest}>{rest}</span>
    </span>
  );
}

// LiveStatus は、ライブで再生していることのマーク。放送から遅れているときは、押すと放送中の位置へ戻るボタンにする (#449)。
export function LiveStatus({ onCatchUp }: { onCatchUp?: (() => void) | undefined }) {
  const { t } = useTranslation();

  if (onCatchUp !== undefined) {
    return (
      <button type="button" className={`${classes.live} ${classes.behind}`} onClick={onCatchUp}>
        {t('player.catchUp')}
      </button>
    );
  }

  return <span className={classes.live}>{t('player.live')}</span>;
}

// SettingsButton は、画質や音声、再生速度のメニューを開くボタン。
// commands を渡すと、メニューの最後に、キーボードショートカットの一覧を開く項目を出す (#2671)。一覧はいつも使う機能ではないので、
// 操作バーにボタンを置かず、このメニューと ? キーから開く。
// attention は、メニューの中に確認してほしい項目があるときの、その内容 (手で選んだ画質が重いなど)。ボタンにマークを付け、
// 読み上げにも通知する。映像の上には出さない (#2672)。
export function SettingsButton({
  children,
  commands,
  attention = null,
}: {
  children: ReactNode;
  commands?: PlayerCommands;
  attention?: string | null;
}) {
  const { t } = useTranslation();
  const [opened, setOpened] = useState(false);

  return (
    <Popover
      opened={opened}
      onChange={setOpened}
      position="top-end"
      withinPortal={false}
      shadow="md"
      width={240}
      // 高さの小さい画面では、メニューが画面の外へはみ出さないよう、空いている高さに収めて中をスクロールさせる (#2291)。
      middlewares={{
        // 上にも下にも収まらないときは、空いている高さの大きい側に開く。
        flip: { fallbackStrategy: 'bestFit' },
        shift: true,
        size: {
          apply: ({ availableHeight, elements }) => {
            elements.floating.style.setProperty(
              '--settings-available-height',
              `${Math.max(0, availableHeight)}px`,
            );
          },
        },
      }}
    >
      {/* Tooltip と Popover.Target の対象をボタンのままにするため、マークは外側に置く。 */}
      <Indicator disabled={attention === null} color="amber" size={8} offset={7}>
        <Popover.Target>
          <Tooltip label={t('player.settings')} withinPortal={false}>
            <ActionIcon
              variant="transparent"
              size="lg"
              aria-label={t('player.settings')}
              className={classes.button}
              onClick={() => setOpened((current) => !current)}
            >
              <Settings size={20} aria-hidden />
            </ActionIcon>
          </Tooltip>
        </Popover.Target>
        <VisuallyHidden role="status">{attention}</VisuallyHidden>
      </Indicator>
      <Popover.Dropdown className={classes.settingsDropdown}>
        <Stack gap="xs">
          {children}
          {commands?.showShortcuts !== undefined && (
            <Button
              variant="subtle"
              color="gray"
              size="xs"
              justify="flex-start"
              leftSection={<Keyboard size={16} aria-hidden />}
              onClick={() => {
                // メニューを閉じてから一覧を開く。開いたままだと、一覧の上にメニューが重なる。
                setOpened(false);
                runCommand(commands, 'showShortcuts');
              }}
            >
              {t('player.shortcuts.title')}
            </Button>
          )}
        </Stack>
      </Popover.Dropdown>
    </Popover>
  );
}

// FullscreenButton は、プレイヤーを全画面にする。
export function FullscreenButton({
  active,
  commands,
}: {
  active: boolean;
  commands: PlayerCommands;
}) {
  const { t } = useTranslation();

  return (
    <CommandButton
      commands={commands}
      command="toggleFullscreen"
      label={active ? t('player.exitFullscreen') : t('player.fullscreen')}
      icon={active ? Minimize : Maximize}
    />
  );
}

// WindowFillButton は、全画面にせずに、プレイヤーをウィンドウいっぱいに広げる (#3327)。
export function WindowFillButton({
  active,
  commands,
}: {
  active: boolean;
  commands: PlayerCommands;
}) {
  const { t } = useTranslation();

  return (
    <CommandButton
      commands={commands}
      command="toggleWindowFill"
      label={active ? t('player.exitWindowFill') : t('player.windowFill')}
      icon={active ? Shrink : Expand}
      // 狭い画面では、広げても大きさがほとんど変わらない。右クリック (Android では長押し) のメニューと w のキーは残す。
      // 広げている間は、戻すボタンを出しておく。
      optional={!active}
    />
  );
}

// BigPlayButton は、ブラウザに自動再生を拒否されたときに、映像の真ん中に出す再生ボタン。
// 押すと、ユーザーの操作として再生を始めるので、ブラウザは音ありの再生を許す。
export function BigPlayButton({ onPlay }: { onPlay: () => void }) {
  const { t } = useTranslation();

  return (
    <ActionIcon
      className={classes.bigPlay}
      size={72}
      radius="xl"
      variant="filled"
      color="dark"
      aria-label={t('player.play')}
      onClick={onPlay}
    >
      <Play size={36} fill="currentColor" aria-hidden />
    </ActionIcon>
  );
}

// PlayerLoading は、映像を読み込んでいる間、映像の中央に出すスピナー。操作の邪魔をしないよう、ポインタを通す。
export function PlayerLoading() {
  const { t } = useTranslation();

  return (
    <div className={classes.loading} role="status" aria-label={t('player.loading')}>
      <Loader size="lg" color="white" />
    </div>
  );
}

// PlayerNotice は、映像の右下に出す通知。操作バーのボタンに重ならないよう、バーの上に置く。
export function PlayerNotice({
  children,
  loading = false,
}: {
  children: ReactNode;
  loading?: boolean;
}) {
  return (
    <div className={classes.notice} role="status">
      {loading && <Loader size={12} color="white" />}
      {children}
    </div>
  );
}

// PlayerAlert は、切断や再生のエラーを、映像の真ん中に重ねて通知する (#435)。全画面と別のウィンドウと、並べた画面 (#2925) の枚では、
// 映像の外の通知が見えないので、そのときに使う。幅の狭いプレイヤーでは、children を出さない。
// action を渡すと、その操作 (つなぎ直す、やり直す) のボタンを添える。
export function PlayerAlert({
  title,
  children,
  action,
}: {
  title: ReactNode;
  children?: ReactNode;
  action?: { label: string; onClick: () => void };
}) {
  return (
    <div className={classes.alert} role="alert" {...{ [controlsAttribute]: '' }}>
      <Text size="sm" fw={700} className={classes.alertTitle}>
        {title}
      </Text>
      {children !== undefined && <div className={classes.alertDetail}>{children}</div>}
      {action !== undefined && (
        <Button
          size="compact-xs"
          variant="white"
          color="dark"
          className={classes.alertAction}
          onClick={action.onClick}
        >
          {action.label}
        </Button>
      )}
    </div>
  );
}

// SkipButton は、CM の区間を再生している間、映像の右下に出す、区間を飛ばすボタン (#1300)。
// 操作バーを出している間は、操作バーに重ならないよう、その上に出す。
export function SkipButton({
  raised,
  onClick,
  children,
}: {
  raised: boolean;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      className={classes.skip}
      data-raised={raised}
      onClick={onClick}
      {...{ [controlsAttribute]: '' }}
    >
      {children}
    </button>
  );
}

// PlayerFlash は、キーで操作した結果 (音量、ミュート、シークなど) を、映像の上の中央に短く出す (#448)。
export function PlayerFlash({ children }: { children: ReactNode }) {
  return (
    <div className={classes.flash} role="status">
      {children}
    </div>
  );
}

// flashDuration は、キーで操作した結果を映像の上に出しておく時間。
const flashDuration = 800;

// ShowFlash は、映像の上に短く出す関数。durationMs は出しておく時間で、省けば flashDuration にする。
export type ShowFlash = (message: string, durationMs?: number) => void;

// usePlayerFlash は、キーで操作した結果 (音量、ミュート、シークなど) を、映像の上に短く出すための状態を返す (#448)。
// 続けて操作したら、最後の結果に置き換え、出しておく時間を数え直す。
export function usePlayerFlash(): [string | null, ShowFlash] {
  const [flash, setFlash] = useState<{ message: string; durationMs: number; key: number } | null>(
    null,
  );
  useEffect(() => {
    if (flash === null) {
      return;
    }
    const timer = setTimeout(() => setFlash(null), flash.durationMs);

    return () => clearTimeout(timer);
  }, [flash]);

  return [
    flash?.message ?? null,
    (message, durationMs = flashDuration) =>
      setFlash((prev) => ({ message, durationMs, key: (prev?.key ?? 0) + 1 })),
  ];
}
