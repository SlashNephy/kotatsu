import type { RemoteKey } from './useDataBroadcast';

// プレイヤーの操作の登録簿 (設計書 7.5、#809)。キー、ショートカットの一覧、OS のメディア操作、ほかの端末からの操作、操作バーは、
// どれも、ここの ID で操作を呼ぶ。画面は、今使える操作だけを PlayerCommands に入れて渡す。

// PlayerCommandArgs は、操作ごとの引数。
export type PlayerCommandArgs = {
  play: [];
  pause: [];
  togglePlay: [];
  seekBackward: [];
  seekForward: [];
  seekBackwardLong: [];
  seekForwardLong: [];
  // seekBackward15 と seekForward15 は、15 秒戻るか進む (#1572)。日本の CM は 15 秒を単位にするので、CM を 1 本ずつ飛ばせる。
  seekBackward15: [];
  seekForward15: [];
  // replaySlowly は、少し戻し、ゆっくりした速さで数秒だけ再生する (#2614)。聞き逃した台詞を聞き直す。
  replaySlowly: [];
  // playbackRateUp と playbackRateDown は、再生速度を選択肢の 1 つ速いものか遅いものにする (#2615)。端ではそのままにする。
  playbackRateUp: [];
  playbackRateDown: [];
  // seekTo は、録画の始まり (ライブのバッファでは、バッファの始まり) からの秒の位置へ移る。
  seekTo: [seconds: number];
  toggleCaptions: [];
  toggleJikkyo: [];
  toggleMute: [];
  setMuted: [muted: boolean];
  volumeUp: [];
  volumeDown: [];
  // setVolume は、音量を 0 から maxVolume の値にする。
  setVolume: [volume: number];
  selectAudio: [id: string];
  toggleFullscreen: [];
  // toggleWindowFill は、全画面にせずに、プレイヤーをウィンドウいっぱいに広げるのを切り替える (#3327)。
  toggleWindowFill: [];
  toggleDataBroadcast: [];
  // pressKey は、データ放送のリモコンのボタンを押す。
  pressKey: [key: RemoteKey];
  previousChannel: [];
  nextChannel: [];
  // lastChannel は、直前に見ていた局へ戻る (#816)。
  lastChannel: [];
  pictureInPicture: [];
  capture: [];
  // copyPositionUrl は、今の再生位置から始まる URL をクリップボードに入れる。
  copyPositionUrl: [];
  restart: [];
  // audioDelayIncrease と audioDelayDecrease は、音ずれ補正 (#818) で、音を遅らせる長さを 1 単位変える。
  audioDelayIncrease: [];
  audioDelayDecrease: [];
  audioDelayReset: [];
  // commentOffsetEarlier と commentOffsetLater は、録画の実況のコメントを流す位置 (#1357) を 1 単位変える。
  commentOffsetEarlier: [];
  commentOffsetLater: [];
  commentOffsetReset: [];
  showShortcuts: [];
  // stop は、再生をやめ、プレイヤーを閉じる。
  stop: [];
};

export type PlayerCommandId = keyof PlayerCommandArgs;

// PlayerCommands は、画面が今使える操作と、その処理。使えない操作は入れない。
export type PlayerCommands = {
  [Id in PlayerCommandId]?: (...args: PlayerCommandArgs[Id]) => void;
};

// SimpleCommandId は、引数のない操作。キーに割り当てられるのは、これだけ。
export type SimpleCommandId = {
  [Id in PlayerCommandId]: PlayerCommandArgs[Id] extends [] ? Id : never;
}[PlayerCommandId];

type PlayerCommandDefinition = {
  // repeatable は、キーを押し続けたときに、繰り返してよいかどうか。切り替える操作は、押すたびに 1 回だけにする。
  repeatable: boolean;
};

// playerCommands は、操作の定義。ショートカットの一覧も、この順に並べる。表示名は、翻訳の player.commands.<ID>。
export const playerCommands: Readonly<Record<PlayerCommandId, PlayerCommandDefinition>> = {
  togglePlay: { repeatable: false },
  play: { repeatable: false },
  pause: { repeatable: false },
  seekBackward: { repeatable: true },
  seekForward: { repeatable: true },
  seekBackwardLong: { repeatable: true },
  seekForwardLong: { repeatable: true },
  seekBackward15: { repeatable: true },
  seekForward15: { repeatable: true },
  replaySlowly: { repeatable: false },
  playbackRateUp: { repeatable: false },
  playbackRateDown: { repeatable: false },
  seekTo: { repeatable: false },
  toggleCaptions: { repeatable: false },
  toggleJikkyo: { repeatable: false },
  toggleMute: { repeatable: false },
  setMuted: { repeatable: false },
  toggleFullscreen: { repeatable: false },
  toggleWindowFill: { repeatable: false },
  volumeUp: { repeatable: true },
  volumeDown: { repeatable: true },
  setVolume: { repeatable: false },
  selectAudio: { repeatable: false },
  previousChannel: { repeatable: false },
  nextChannel: { repeatable: false },
  lastChannel: { repeatable: false },
  pictureInPicture: { repeatable: false },
  capture: { repeatable: false },
  copyPositionUrl: { repeatable: false },
  toggleDataBroadcast: { repeatable: false },
  pressKey: { repeatable: false },
  restart: { repeatable: false },
  audioDelayIncrease: { repeatable: true },
  audioDelayDecrease: { repeatable: true },
  audioDelayReset: { repeatable: false },
  commentOffsetEarlier: { repeatable: true },
  commentOffsetLater: { repeatable: true },
  commentOffsetReset: { repeatable: false },
  showShortcuts: { repeatable: false },
  stop: { repeatable: false },
};

export const playerCommandIds = Object.keys(playerCommands) as PlayerCommandId[];

// argumentCommands は、引数を取る操作。キーには割り当てられない。操作を足したら、型がここに足すことを求める。
const argumentCommands: Readonly<Record<Exclude<PlayerCommandId, SimpleCommandId>, true>> = {
  seekTo: true,
  setMuted: true,
  setVolume: true,
  selectAudio: true,
  pressKey: true,
};

// simpleCommandIds は、キーに割り当てられる操作。登録簿の順に並べる。
export const simpleCommandIds = playerCommandIds.filter(
  (id): id is SimpleCommandId => !Object.hasOwn(argumentCommands, id),
);

// runCommand は、操作を呼ぶ。今使えない操作なら、何もせず false を返す。
export function runCommand<Id extends PlayerCommandId>(
  commands: PlayerCommands,
  id: Id,
  ...args: PlayerCommandArgs[Id]
): boolean {
  const command = commands[id] as ((...args: PlayerCommandArgs[Id]) => void) | undefined;
  if (command === undefined) {
    return false;
  }
  command(...args);

  return true;
}
