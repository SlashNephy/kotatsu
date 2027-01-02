import { useEffect, useRef, useInsertionEffect } from 'react';

import { toHalfWidth } from '../futon';
import { runCommand, type PlayerCommandId, type PlayerCommands } from './commands';
import { playerTitle, type PlayerSnapshot } from './playerState';

// PlaybackPosition は、録画のようにシークできるときの再生位置 (秒)。
type PlaybackPosition = { duration: number; position: number; playbackRate: number };

// positionState は、OS に渡す再生位置を返す。渡せない値 (長さが分からない、位置が範囲の外) は直すか、null にする。
// 再生位置は秒の単位に丸める。OS は再生速度から位置を進めるので、細かく通知し直さなくてよい。
export function positionState(position: PlaybackPosition | null): MediaPositionState | null {
  if (position === null || !Number.isFinite(position.duration) || position.duration <= 0) {
    return null;
  }
  const duration = Math.floor(position.duration);

  return {
    duration,
    position: Number.isFinite(position.position)
      ? Math.min(Math.max(Math.floor(position.position), 0), duration)
      : 0,
    playbackRate: position.playbackRate > 0 ? position.playbackRate : 1,
  };
}

// mediaSessionCommands は、OS の操作の名前と、それで呼ぶ操作。前と次のボタンは、ライブで前と次の局へ移る (#493)。
// 録画では、次のボタンで、録ってある次のエピソードへ移る (#3273)。1 つの操作に並べたコマンドを、両方とも使える画面はない。
const mediaSessionCommands: readonly (readonly [
  MediaSessionAction,
  PlayerCommandId,
  (commands: PlayerCommands, details: MediaSessionActionDetails) => void,
])[] = [
  ['play', 'play', (commands) => runCommand(commands, 'play')],
  ['pause', 'pause', (commands) => runCommand(commands, 'pause')],
  ['seekbackward', 'seekBackward', (commands) => runCommand(commands, 'seekBackward')],
  ['seekforward', 'seekForward', (commands) => runCommand(commands, 'seekForward')],
  [
    'seekto',
    'seekTo',
    (commands, details) => {
      if (details.seekTime !== undefined) {
        runCommand(commands, 'seekTo', details.seekTime);
      }
    },
  ],
  ['previoustrack', 'previousChannel', (commands) => runCommand(commands, 'previousChannel')],
  ['nexttrack', 'nextChannel', (commands) => runCommand(commands, 'nextChannel')],
  ['nexttrack', 'nextEpisode', (commands) => runCommand(commands, 'nextEpisode')],
];

// useMediaSession は、OS のメディア操作 (ロック画面やメディアキー) に、番組名、再生の状態と位置、操作を通知する (設計書 7.5)。
// 番組名の囲み文字は、OS の表示で潰れないよう外す。番組が分からなければ、局の名前を出す。autoPictureInPicture を入れると、
// タブを切り替えたときに、ブラウザが pictureInPicture の操作を呼び、視聴画面を別のウィンドウに出す (#492)。
export function useMediaSession(
  player: PlayerSnapshot,
  commands: PlayerCommands,
  autoPictureInPicture = false,
  // enabled は、OS に通知するかどうか。並べた画面 (#2925) では、アクティブな枚だけが通知する。
  enabled = true,
): void {
  const commandsRef = useRef(commands);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    commandsRef.current = commands;
  });
  const artist = toHalfWidth(player.serviceName);
  const title = playerTitle(player) ?? artist;
  const { artwork } = player;
  const state = positionState(
    player.position === null || player.duration === null
      ? null
      : { duration: player.duration, position: player.position, playbackRate: player.playbackRate },
  );
  const playing = !player.paused;
  const duration = state?.duration;
  const position = state?.position;
  const playbackRate = state?.playbackRate;

  useEffect(() => {
    if (!enabled || !('mediaSession' in navigator)) {
      return;
    }
    navigator.mediaSession.playbackState = playing ? 'playing' : 'paused';
  }, [playing, enabled]);

  // 止めたり再開したりするたびに none を挟むと、OS のメディアの操作が出たり消えたりするので、離れたときだけ none にする。
  useEffect(() => {
    if (!enabled || !('mediaSession' in navigator)) {
      return;
    }

    return () => {
      navigator.mediaSession.playbackState = 'none';
    };
  }, [enabled]);

  useEffect(() => {
    if (
      !enabled ||
      !('mediaSession' in navigator) ||
      !('setPositionState' in navigator.mediaSession)
    ) {
      return;
    }
    navigator.mediaSession.setPositionState(
      duration === undefined || position === undefined || playbackRate === undefined
        ? undefined
        : { duration, position, playbackRate },
    );
  }, [duration, position, playbackRate, enabled]);

  useEffect(() => {
    if (
      !enabled ||
      !('mediaSession' in navigator) ||
      !('setPositionState' in navigator.mediaSession)
    ) {
      return;
    }

    return () => navigator.mediaSession.setPositionState(undefined);
  }, [enabled]);

  useEffect(() => {
    if (!enabled || !('mediaSession' in navigator)) {
      return;
    }
    navigator.mediaSession.metadata = new MediaMetadata({
      title,
      artist,
      // 録画の代表画像は JPEG、サービスのロゴは PNG なので、種類は書かずにブラウザに見分けさせる。
      artwork: artwork === null ? [] : [{ src: artwork }],
    });

    return () => {
      navigator.mediaSession.metadata = null;
    };
  }, [title, artist, artwork, enabled]);

  // 使える操作だけを OS に出す。使える操作が変わったら (局の一覧を読んだ、データ放送を出したなど)、出し直す。
  const available = mediaSessionCommands
    .filter(([, id]) => commands[id] !== undefined)
    .map(([, id]) => id)
    .join(',');
  useEffect(() => {
    if (!enabled || !('mediaSession' in navigator)) {
      return;
    }
    const actions = mediaSessionCommands.filter(([, id]) => available.split(',').includes(id));
    for (const [action, , run] of actions) {
      navigator.mediaSession.setActionHandler(action, (details) =>
        run(commandsRef.current, details),
      );
    }

    return () => {
      for (const [action] of actions) {
        navigator.mediaSession.setActionHandler(action, null);
      }
    };
  }, [available, enabled]);
  // 自動で別のウィンドウに出す設定は、ほかのタブで変えても追うので、変わったら登録し直す。
  // 知らない操作を渡すと例外を投げるブラウザがあるので、受け付けなければ何もしない。
  const pictureInPicture = autoPictureInPicture && commands.pictureInPicture !== undefined;
  useEffect(() => {
    if (!enabled || !pictureInPicture || !('mediaSession' in navigator)) {
      return;
    }
    const action = 'enterpictureinpicture' as MediaSessionAction;
    try {
      navigator.mediaSession.setActionHandler(action, () =>
        runCommand(commandsRef.current, 'pictureInPicture'),
      );
    } catch {
      return;
    }

    return () => navigator.mediaSession.setActionHandler(action, null);
  }, [pictureInPicture, enabled]);
}
