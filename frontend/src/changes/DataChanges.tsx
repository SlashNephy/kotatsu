import { createContext, useContext, useEffect, useReducer, useState, type ReactNode } from 'react';
import { graphql, useRelayEnvironment, useSubscription } from 'react-relay';

import { noticeViewer } from '../auth/viewerSwitch';
import { isUnauthenticated } from '../relay/environment';
import type { DataChangesSubscription } from './__generated__/DataChangesSubscription.graphql';
import {
  applyChange,
  changeKey,
  initialChangeState,
  type ChangeChannel,
  type ChangeState,
} from './dataChanges';

type Context = {
  state: ChangeState;
  dispatch: (change: { channel: ChangeChannel; version: number }) => void;
  // unread は、未読の通知の数 (設計書 6.2)。分からない間 (つなぐ前や切れたとき) は null。
  unread: number | null;
  setUnread: (unread: number | null) => void;
  // drains は、tenban から、止める前につなぎ直してほしいと知らされた回数 (#1085)。
  drains: number;
  addDrain: () => void;
  // scrambled は、最後に届いた、ライブのサービスがスクランブルされたまま届くと決めた通知 (#1517)。まだなければ null。
  scrambled: LiveScrambled | null;
  setScrambled: (scrambled: LiveScrambled) => void;
  // sessionChecks は、購読がログインしていないために拒否され、ログインの状態を確認し直すことにした回数 (#2338)。
  sessionChecks: number;
  addSessionCheck: () => void;
};

// LiveScrambled は、ライブのサービス service が、decidedAt にスクランブルされたまま届くと決めた通知。
export type LiveScrambled = { service: string; decidedAt: string };

const DataChangesContext = createContext<Context>({
  state: initialChangeState,
  dispatch: () => {},
  unread: null,
  setUnread: () => {},
  drains: 0,
  addDrain: () => {},
  scrambled: null,
  setScrambled: () => {},
  sessionChecks: 0,
  addSessionCheck: () => {},
});

// DataChangesProvider は、データの変更を、画面に配信する (#503)。購読は DataChangesSubscriber が行う。
// ログインしてから購読するので、購読とは分けて、画面全体を包む。
export function DataChangesProvider({ children }: { children: ReactNode }) {
  const [state, dispatch] = useReducer(applyChange, initialChangeState);
  const [unread, setUnread] = useState<number | null>(null);
  const [drains, setDrains] = useState(0);
  const [scrambled, setScrambled] = useState<LiveScrambled | null>(null);
  const [sessionChecks, setSessionChecks] = useState(0);
  // 購読を作り直さないよう、変わらない関数にする。React Compiler がメモ化するので、useCallback は使わない (#1684)。
  const addDrain = () => setDrains((n) => n + 1);
  const addSessionCheck = () => setSessionChecks((n) => n + 1);
  const value = {
    state,
    dispatch,
    unread,
    setUnread,
    drains,
    addDrain,
    scrambled,
    setScrambled,
    sessionChecks,
    addSessionCheck,
  };

  return <DataChangesContext.Provider value={value}>{children}</DataChangesContext.Provider>;
}

// useDataChangeDispatch は、届いた変更を DataChangesProvider に渡す関数を返す。
export function useDataChangeDispatch(): Context['dispatch'] {
  return useContext(DataChangesContext).dispatch;
}

// useUnreadNotificationCount は、未読の通知の数を返す。分からない間は null。
export function useUnreadNotificationCount(): number | null {
  return useContext(DataChangesContext).unread;
}

// useStreamsDrains は、tenban から、止める前につなぎ直してほしいと知らされた回数を返す (#1085)。
// プレイヤーは、これが増えたら、新しい接続を張ってから切り替える。
export function useStreamsDrains(): number {
  return useContext(DataChangesContext).drains;
}

// useLiveScrambledDispatch は、ライブのサービスがスクランブルされたまま届くと決めた通知を、DataChangesProvider に渡す関数を返す。
export function useLiveScrambledDispatch(): Context['setScrambled'] {
  return useContext(DataChangesContext).setScrambled;
}

// useLiveScrambledEvent は、最後に届いた、ライブのサービスがスクランブルされたまま届くと決めた通知を返す (#1517)。
// 通知ごとに新しい値になるので、プレイヤーは、変わったら自分のサービスかを確認する。
export function useLiveScrambledEvent(): LiveScrambled | null {
  return useContext(DataChangesContext).scrambled;
}

// useSessionChecks は、購読がログインしていないために拒否され、ログインの状態を確認し直すことにした回数を返す (#2338)。
// 自分のユーザーを読むクエリは、これが増えたら、ストアの値を使わずにサーバーから読み直す。
// セッションが切れていれば、query が 401 で失敗したときと同じく、ログインしていないときの画面になる。
export function useSessionChecks(): number {
  return useContext(DataChangesContext).sessionChecks;
}

// DataChangesSubscriber は、ログイン中のユーザーへの通知を購読し、DataChangesProvider に渡す。ログインしている間だけ置く。
// データの変更、ログイン中のユーザーの設定 (通知の設定、番組表ビュー、プレイヤーの設定、第二要素、パスキー、セッション) のバージョン、
// 未読の通知の数、ライブのサービスがスクランブルされたまま届くと決めた通知を、1 つの接続でまとめて受け取る。HTTP/1.1 では、ブラウザが同じホストに同時に開く接続は 6 本までなので、
// 映像やデータ放送の接続のために、購読の接続の数を抑える。
// ログインしていないために拒否されたら、ログインの状態を確認し直す。確認してまだログインしていれば、購読し直す。
export function DataChangesSubscriber() {
  const { sessionChecks } = useContext(DataChangesContext);

  return <ViewerEventsSubscriber key={sessionChecks} />;
}

function ViewerEventsSubscriber() {
  const environment = useRelayEnvironment();
  const { dispatch, setUnread, addDrain, setScrambled, addSessionCheck } =
    useContext(DataChangesContext);
  const config = {
    subscription: graphql`
      subscription DataChangesSubscription {
        viewerEvents {
          viewerId
          dataChange {
            channel
            version
          }
          viewerSettingsVersion
          unreadNotificationCount
          streamsDraining
          liveStreamScrambled {
            service
            decidedAt
          }
        }
      }
    `,
    variables: {},
    onNext: (response: DataChangesSubscription['response'] | null | undefined) => {
      const event = response?.viewerEvents;
      if (!event) {
        return;
      }
      // つなぎ直す間に、別のユーザーでログインしていたら、このタブを読み直す (#3326)。
      if (event.viewerId != null) {
        noticeViewer(environment, event.viewerId);
      }
      const change = event.dataChange;
      // 新しい種類がサーバーに足されても、知らない種類は無視する。
      if (change && change.channel !== '%future added value') {
        dispatch({ channel: change.channel, version: change.version });
      }
      if (event.viewerSettingsVersion != null) {
        dispatch({ channel: 'VIEWER_SETTINGS', version: event.viewerSettingsVersion });
      }
      if (event.unreadNotificationCount != null) {
        setUnread(event.unreadNotificationCount);
      }
      if (event.streamsDraining === true) {
        addDrain();
      }
      if (event.liveStreamScrambled) {
        setScrambled({ ...event.liveStreamScrambled });
      }
    },
    // 切れても、画面は今の内容のまま使える。つなぎ直したときに、切れている間の変更を数える。未読の数は分からなくなる。
    // ログインしていないために拒否されたときは、つなぎ直さずに終わっているので、ログインの状態を確認し直す。
    onError: (error: Error) => {
      setUnread(null);
      if (isUnauthenticated(error)) {
        addSessionCheck();
      }
    },
  };
  useSubscription<DataChangesSubscription>(config);

  return null;
}

// settleMs は、変更が続けて届いたときに、読み直すのを待つ時間。EPG の同期などで続けて届いても、まとめて 1 回だけ読み直す。
export const settleMs = 2000;

// useDataChanges は、channels のどれかが変わるたびに変わる値を返す。useLazyLoadQuery の fetchKey に混ぜて、画面を読み直す。
// 変わってから settleMs の間、次の変更が届かなくなってから値を変える。
export function useDataChanges(channels: readonly ChangeChannel[]): number {
  const { state } = useContext(DataChangesContext);
  const key = changeKey(state, channels);
  const [settled, setSettled] = useState(key);
  useEffect(() => {
    if (key === settled) {
      return;
    }
    const timer = setTimeout(() => setSettled(key), settleMs);

    return () => clearTimeout(timer);
  }, [key, settled]);

  return settled;
}
