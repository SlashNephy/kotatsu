import { useCallback, useEffect, useRef, useState, useInsertionEffect } from 'react';
import { graphql, useRelayEnvironment } from 'react-relay';
import { requestSubscription, type Environment } from 'relay-runtime';

import { retryDelayMs } from '../relay/connection';
import { graphQLErrorDetails } from '../relay/environment';
import { isTransientError } from '../relay/transient';
import { mutate } from '../settings/mutate';
import type { useRemotePlayerCommandsSubscription } from './__generated__/useRemotePlayerCommandsSubscription.graphql';
import type { useRemotePlayerRegisterMutation } from './__generated__/useRemotePlayerRegisterMutation.graphql';
import type { useRemotePlayerUnregisterMutation } from './__generated__/useRemotePlayerUnregisterMutation.graphql';
import type { useRemotePlayerUpdateMutation } from './__generated__/useRemotePlayerUpdateMutation.graphql';
import { runCommand, type PlayerCommands } from './commands';
import {
  usePlayerEvent,
  type PlayerEvents,
  type PlayerEventType,
  type PlayerSnapshot,
} from './playerState';
import { RemoteKey } from './useDataBroadcast';

// heartbeatMs は、状態を送る間隔。サーバーは、3 回分送られてこなければ、閉じたとみなす (設計書 7.7)。
export const heartbeatMs = 10_000;
// announceDelayMs は、状態が変わってから、ほかの端末に通知するまでの間。続けて変わったときに、まとめて送る。
export const announceDelayMs = 300;

// RemoteState は、ほかの端末に見せる、プレイヤーの状態 (GraphQL の PlayerStateInput)。
export type RemoteState = {
  kind: 'LIVE' | 'RECORDING';
  target: string;
  title: string | null;
  paused: boolean;
  position: number | null;
  duration: number | null;
  volume: number;
  muted: boolean;
  audios: ReadonlyArray<{ id: string; label: string }>;
  audio: string | null;
  dataBroadcast: boolean;
  keyGroups: ReadonlyArray<string>;
};

// RemoteCommand は、ほかの端末から届いた操作 (GraphQL の PlayerCommand)。
export type RemoteCommand = {
  id: string;
  type:
    | 'PLAY'
    | 'PAUSE'
    | 'SEEK'
    | 'SET_VOLUME'
    | 'SET_MUTED'
    | 'SELECT_AUDIO'
    | 'PRESS_KEY'
    | 'STOP'
    | 'OPEN';
  position: number | null;
  volume: number | null;
  muted: boolean | null;
  audio: string | null;
  key: string | null;
  // serviceId と recordingId は、開かせるもの (OPEN、#802)。どちらか 1 つが入る。
  serviceId: string | null;
  recordingId: string | null;
};

// RemoteTarget は、ほかの端末から開かせるもの (キャスト、#802)。
export type RemoteTarget =
  | { kind: 'LIVE'; serviceId: string }
  | { kind: 'RECORDING'; recordingId: string };

// RemoteApi は、サーバーとのやり取り。テストでは差し替える。
export type RemoteApi = {
  // register の key は、画面が登録ごとに作る値。登録をやり直すときに同じ key を渡すと、サーバーは先に登録したプレイヤーを返す (#2332)。
  register: (state: RemoteState, key: string) => Promise<string>;
  update: (id: string, state: RemoteState, announce: boolean) => Promise<void>;
  unregister: (id: string) => void;
  // subscribe は、操作を購読し、やめる関数を返す。
  subscribe: (id: string, onCommand: (command: RemoteCommand) => void) => () => void;
};

// RemotePlayerSnapshot は、ほかの端末から操作できるプレイヤーの状態。タイムシフトの再生は、まだ登録しない。
export type RemotePlayerSnapshot = PlayerSnapshot & { kind: RemoteState['kind'] };

// remoteState は、プレイヤーの状態のうち、ほかの端末に見せる部分。
export function remoteState(state: RemotePlayerSnapshot): RemoteState {
  return {
    kind: state.kind,
    target: state.target,
    title: state.program?.name ?? null,
    paused: state.paused,
    position: state.position,
    duration: state.duration,
    volume: state.volume,
    muted: state.muted,
    audios: state.audios,
    audio: state.audio,
    dataBroadcast: state.dataBroadcast,
    keyGroups: state.keyGroups,
  };
}

// announcedEvents は、ほかの端末に通知するイベント。RemoteState のうち、再生位置と長さのほかが変わったときに出る。
// 再生位置と長さは、10 秒ごとに送る状態で伝わる。追っかけ再生では、長さも描くたびに延びるので、通知すると、
// ほかの端末に一覧を読み直させ続けることになる。
const announcedEvents = [
  'programChanged',
  'pausedChanged',
  'volumeChanged',
  'audioChanged',
  'dataBroadcastChanged',
] as const satisfies readonly PlayerEventType[];

// remoteKey は、操作で届いたキーの名前を、データ放送のリモコンのボタンにする。知らない名前なら null。
export function remoteKey(name: string): RemoteKey | null {
  return Object.hasOwn(RemoteKey, name) ? RemoteKey[name as keyof typeof RemoteKey] : null;
}

// dispatch は、届いた操作を、登録簿の操作にして呼ぶ。今使えない操作と、値の足りない操作は破棄する。
// 開かせる操作 (OPEN) は、open で、その画面へ移る。open がなければ破棄する。
export function dispatch(
  command: RemoteCommand,
  commands: PlayerCommands,
  open?: (target: RemoteTarget) => void,
) {
  switch (command.type) {
    case 'PLAY':
      runCommand(commands, 'play');
      break;
    case 'PAUSE':
      runCommand(commands, 'pause');
      break;
    case 'SEEK':
      if (command.position !== null) {
        runCommand(commands, 'seekTo', command.position);
      }
      break;
    case 'SET_VOLUME':
      if (command.volume !== null) {
        runCommand(commands, 'setVolume', command.volume);
      }
      break;
    case 'SET_MUTED':
      if (command.muted !== null) {
        runCommand(commands, 'setMuted', command.muted);
      }
      break;
    case 'SELECT_AUDIO':
      if (command.audio !== null) {
        runCommand(commands, 'selectAudio', command.audio);
      }
      break;
    case 'PRESS_KEY': {
      const key = command.key === null ? null : remoteKey(command.key);
      if (key !== null) {
        runCommand(commands, 'pressKey', key);
      }
      break;
    }
    case 'STOP':
      runCommand(commands, 'stop');
      break;
    case 'OPEN':
      if (command.serviceId !== null) {
        open?.({ kind: 'LIVE', serviceId: command.serviceId });
      } else if (command.recordingId !== null) {
        open?.({ kind: 'RECORDING', recordingId: command.recordingId });
      }
      break;
  }
}

// registerKey は、登録をやり直したときに同じプレイヤーを返してもらうための値を、登録ごとに作る。
// crypto.randomUUID は安全なコンテキスト (HTTPS など) でしか使えないので、HTTP で開いた画面でも使える getRandomValues で作る。
function registerKey(): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) =>
    byte.toString(16).padStart(2, '0'),
  ).join('');
}

// useRemotePlayer は、このプレイヤーを「再生中のプレイヤー」として登録し、同じアカウントのほかの端末から操作できるようにする
// (#459、設計書 7.7)。state が null の間は登録しない。登録したら、状態を 10 秒ごとに送る。events で再生位置のほかが
// 変わったと知ったら、少し待ってから、ほかの端末に通知する。届いた操作は、commands の操作にして呼ぶ。画面を離れたら、登録を取り消す。
export function useRemotePlayer(
  state: RemotePlayerSnapshot | null,
  events: PlayerEvents,
  commands: PlayerCommands,
  api?: RemoteApi,
  // open は、ほかの端末から開かせられたものの画面へ移る (#802)。
  open?: (target: RemoteTarget) => void,
): void {
  const environment = useRelayEnvironment();
  // remote は、最初に描いたときの API を使い続ける。
  const [remoteApi] = useState(() => api ?? relayRemoteApi(environment));
  const apiRef = useRef(remoteApi);
  const stateRef = useRef(state);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    stateRef.current = state;
  });
  const commandsRef = useRef(commands);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    commandsRef.current = commands;
  });
  const openRef = useRef(open);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    openRef.current = open;
  });
  // id は、登録したプレイヤーの ID。
  const idRef = useRef<string | null>(null);
  // changed は、最後に送ってから、通知するべき変化があったかどうか。登録の返事を待つ間に変わったら、返事が来たところで通知する。
  const changed = useRef(false);
  const announceTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const active = state !== null;

  // announceSoon は、少し待ってから、今の状態をほかの端末に通知する。待つ間にまた変わったら、最後の変化から待ち直してまとめて送る。
  const announceSoon = useCallback(() => {
    changed.current = true;
    const id = idRef.current;
    if (id === null) {
      return;
    }
    if (announceTimer.current !== null) {
      clearTimeout(announceTimer.current);
    }
    announceTimer.current = setTimeout(() => {
      announceTimer.current = null;
      const current = stateRef.current;
      if (current === null || idRef.current !== id) {
        return;
      }
      changed.current = false;
      void apiRef.current.update(id, remoteState(current), true).catch(() => {});
    }, announceDelayMs);
  }, []);
  usePlayerEvent(events, announcedEvents, announceSoon);

  // 登録、状態の送信、操作の購読、取り消し。
  useEffect(() => {
    if (!active) {
      return;
    }
    const remote = apiRef.current;
    let closed = false;
    let unsubscribe: (() => void) | null = null;
    let timer: ReturnType<typeof setInterval> | null = null;
    let retryTimer: ReturnType<typeof setTimeout> | null = null;
    // handled は、渡し終えた操作の ID。つなぎ直したときに、同じ操作をもう一度渡さないようにする。
    let handled = 0;
    const initial = stateRef.current;
    if (initial === null) {
      return;
    }
    changed.current = false;
    // key は、登録できるまで使い続ける。一時的な障害でやり直すときも同じ値を渡し、最初の応答だけが失われていても、
    // サーバーに同じプレイヤーを返してもらう (#2332)。
    let key = registerKey();
    const disconnect = () => {
      unsubscribe?.();
      unsubscribe = null;
      if (timer !== null) {
        clearInterval(timer);
        timer = null;
      }
      idRef.current = null;
    };
    // heartbeat は、閉じていないことを伝える。スリープの間などに、サーバーがプレイヤーを閉じたとみなして消していたら、登録し直す。
    const heartbeat = (id: string) => {
      const latest = stateRef.current;
      if (latest === null) {
        return;
      }
      remote.update(id, remoteState(latest), false).catch((error: unknown) => {
        if (idRef.current !== id || graphQLErrorDetails(error).code !== 'NOT_FOUND') {
          return;
        }
        disconnect();
        key = registerKey();
        register(0);
      });
    };
    const register = (retries: number) => {
      // やり直すときは、そのときの状態で登録する。
      remote.register(remoteState(stateRef.current ?? initial), key).then(
        (id) => {
          if (closed) {
            remote.unregister(id);

            return;
          }
          idRef.current = id;
          if (changed.current) {
            announceSoon();
          }
          unsubscribe = remote.subscribe(id, (command) => {
            const commandId = Number(command.id);
            if (commandId <= handled) {
              return;
            }
            handled = commandId;
            dispatch(command, commandsRef.current, openRef.current);
          });
          timer = setInterval(() => heartbeat(id), heartbeatMs);
        },
        (error: unknown) => {
          // tenban の入れ替えのような一時的な障害なら、プレイヤーを開いている間は、間をおいてやり直す。
          // 一時的でない失敗 (ログインが切れたなど) は、やり直しても通らないので、やめる。
          if (closed || !isTransientError(error)) {
            return;
          }
          retryTimer = setTimeout(
            () => {
              retryTimer = null;
              register(retries + 1);
            },
            retryDelayMs(retries, Math.random()),
          );
        },
      );
    };
    register(0);

    return () => {
      closed = true;
      if (retryTimer !== null) {
        clearTimeout(retryTimer);
      }
      if (announceTimer.current !== null) {
        clearTimeout(announceTimer.current);
        announceTimer.current = null;
      }
      if (idRef.current !== null) {
        remote.unregister(idRef.current);
      }
      disconnect();
    };
  }, [active, announceSoon]);
}

// relayRemoteApi は、GraphQL でサーバーとやり取りする RemoteApi を返す。
function relayRemoteApi(environment: Environment): RemoteApi {
  return {
    register: async (state, key) => {
      const response = await mutate<useRemotePlayerRegisterMutation>(
        environment,
        graphql`
          mutation useRemotePlayerRegisterMutation($state: PlayerStateInput!, $key: String!) {
            registerPlayer(state: $state, key: $key) {
              id
            }
          }
        `,
        { state: toInput(state), key },
      );

      return response.registerPlayer.id;
    },
    update: async (id, state, announce) => {
      await mutate<useRemotePlayerUpdateMutation>(
        environment,
        graphql`
          mutation useRemotePlayerUpdateMutation(
            $id: ID!
            $state: PlayerStateInput!
            $announce: Boolean!
          ) {
            updatePlayer(id: $id, state: $state, announce: $announce) {
              id
            }
          }
        `,
        { id, state: toInput(state), announce },
      );
    },
    unregister: (id) => {
      void mutate<useRemotePlayerUnregisterMutation>(
        environment,
        graphql`
          mutation useRemotePlayerUnregisterMutation($id: ID!) {
            unregisterPlayer(id: $id)
          }
        `,
        { id },
      ).catch(() => {});
    },
    subscribe: (id, onCommand) => {
      // after に 0 を渡し、つなぎ直したときも、プレイヤーを登録した後に届いた操作をすべて受け取る (操作は 1 分残る)。
      // graphql-sse は、つなぎ直すときも最初の変数のまま購読し直すので、最後に受け取った ID は渡せない。渡し終えたものは呼ぶ側で飛ばす。
      const disposable = requestSubscription<useRemotePlayerCommandsSubscription>(environment, {
        subscription: graphql`
          subscription useRemotePlayerCommandsSubscription($id: ID!, $after: ID) {
            playerCommands(id: $id, after: $after) {
              id
              type
              position
              volume
              muted
              audio
              key
              serviceId
              recordingId
            }
          }
        `,
        variables: { id, after: '0' },
        onNext: (response) => {
          const command = response?.playerCommands;
          if (command != null) {
            onCommand({
              id: command.id,
              type: command.type as RemoteCommand['type'],
              position: command.position ?? null,
              volume: command.volume ?? null,
              muted: command.muted ?? null,
              audio: command.audio ?? null,
              key: command.key ?? null,
              serviceId: command.serviceId ?? null,
              recordingId: command.recordingId ?? null,
            });
          }
        },
        onError: () => {},
      });

      return () => disposable.dispose();
    },
  };
}

function toInput(state: RemoteState) {
  return {
    ...state,
    audios: state.audios.map((audio) => ({ id: audio.id, label: audio.label })),
    keyGroups: [...state.keyGroups],
  };
}
