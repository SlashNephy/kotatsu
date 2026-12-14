import { useLocation, useNavigate } from '@tanstack/react-router';
import { useEffect, useRef, useState } from 'react';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';

import { useDataChanges } from '../changes/DataChanges';
import {
  decideRelay,
  probeStream,
  type RelayProgram,
  type RelayTarget,
  relayWaitMs,
  watchedPrograms,
} from './eventRelay';
import { saveLiveResume } from './liveResume';
import { browserStorage } from './volume';
import type { useEventRelayQuery } from './__generated__/useEventRelayQuery.graphql';

declare module '@tanstack/react-router' {
  interface HistoryState {
    // liveRelayFrom は、イベントリレーで切り替える前に見ていたサービスと、引き継いだ番組 (#2791)。
    // 切り替えた先の画面で、切り替えたことと、元のサービスへ戻るボタンを出す。
    liveRelayFrom?: { id: string; name: string; programId: string };
    // liveRelayDismissed は、引き継ぎ先から元のサービスへ戻ったときの、引き継いだ番組。もう一度は切り替えない。
    liveRelayDismissed?: string;
  }
}

const relayQuery = graphql`
  query useEventRelayQuery($id: ID!, $from: Time!, $to: Time!) {
    guide(from: $from, to: $to, services: [$id]) {
      programs {
        id
        startAt
        endAt
        endUndecided
        relayedTo {
          service {
            id
            name
            streamUrl
          }
          program {
            startAt
          }
        }
      }
    }
  }
`;

// relayTickMs は、見ている時刻が番組の終わりを過ぎたかを確認する間隔。
const relayTickMs = 1_000;
// followedNoticeMs は、引き継ぎ先へ切り替えたことを出しておく時間。
export const followedNoticeMs = 30_000;

// RelayNotice は、イベントリレーの追従で、利用者に出す通知。
//   - waiting: 見ていた番組が終わり、引き継ぎ先の番組が EPG に出るのを待っている。
//   - switching: 引き継ぎ先を受信できるかを確認している。
//   - unavailable: 引き継ぎ先を受信できなかったので、元のサービスのまま再生を続けている。
//   - followed: 引き継ぎ先へ切り替えた。from は、元のサービス。
export type RelayNotice =
  | {
      readonly kind: 'waiting' | 'switching' | 'unavailable';
      readonly programId: string;
      readonly target: RelayTarget;
    }
  | { readonly kind: 'followed'; readonly from: { readonly id: string; readonly name: string } };

// EventRelay は、イベントリレーの追従の状態と操作。
export type EventRelay = {
  notice: RelayNotice | null;
  // switchTo は、通知の引き継ぎ先へ、受信できるかを確認せずに切り替える。利用者がボタンで選んだときに使う。
  switchTo: () => void;
  // goBack は、切り替える前に見ていたサービスへ戻る。
  goBack: () => void;
  dismiss: () => void;
};

// useEventRelay は、見ている番組がイベントリレーで別のサービスへ引き継がれたら、引き継ぎ先へ切り替える (設計書 7.1、#2791)。
//   - ライブの端を見ている間は、元のサービスで番組が終わった時点で切り替える。
//   - タイムシフトのバッファを見ている間は、再生している位置が番組の終わりに届いた時点で切り替える。引き継ぎ先のバッファに
//     同じ時刻があればその位置から続け、なければ引き継ぎ先のライブの端から見せる。
//   - 切り替える前に、引き継ぎ先を受信できるかを確認する。受信できなければ、元のサービスのまま再生を続け、通知を出す。
//   - 小さなプレイヤー (#1602) で見ている間は切り替えない。切り替えると、ほかの画面にいる利用者を視聴の画面へ引き戻すからである。
//     視聴の画面に戻ったときに、待つ時間の内なら切り替える。
// clock は、見ている放送時刻 (Unix ミリ秒)。bufferFrom は、タイムシフトのバッファの始まり。refreshAt が変わるたびに番組を読み直す。
export function useEventRelay({
  serviceId,
  serviceName,
  bufferFrom,
  refreshAt,
  behind,
  mini,
  clock,
}: {
  serviceId: string;
  serviceName: string;
  bufferFrom: string | null;
  refreshAt: number;
  behind: boolean;
  mini: boolean;
  clock: () => number;
}): EventRelay {
  const environment = useRelayEnvironment();
  const navigate = useNavigate();
  const relayFrom = useLocation({ select: (location) => location.state.liveRelayFrom });
  const dismissed = useLocation({ select: (location) => location.state.liveRelayDismissed });
  const epg = useDataChanges(['EPG']);
  const [programs, setPrograms] = useState<readonly RelayProgram[]>([]);
  const [notice, setNotice] = useState<RelayNotice | null>(() =>
    relayFrom === undefined ? null : { kind: 'followed', from: relayFrom },
  );
  // watched は、見ていた番組。handled は、切り替えの判断を済ませた番組。silenced は、利用者が待っている通知を閉じた番組。
  const watched = useRef(new Set<string>());
  const handled = useRef(new Set<string>(dismissed === undefined ? [] : [dismissed]));
  const silenced = useRef(new Set<string>());
  const clockRef = useRef(clock);
  const behindRef = useRef(behind);
  const miniRef = useRef(mini);
  useEffect(() => {
    clockRef.current = clock;
    behindRef.current = behind;
    miniRef.current = mini;
  });
  // mounted は、画面を開いているか。受信できるかの確認は数秒かかるので、その間に番組を読み直しても、結果を破棄せずに使う。
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;

    return () => {
      mounted.current = false;
    };
  }, []);

  // 見ているサービスの、バッファの始まり (なければ待つ時間の分だけ前) から今までの番組を読む。番組が終わったときと EPG が変わったときに
  // 読み直す。引き継ぎ先の番組は、移った時点で初めて EPG に出ることがあるので、EPG の変化で追いかける。
  useEffect(() => {
    const now = Date.now();
    const from = Math.min(bufferFrom === null ? now : Date.parse(bufferFrom), now - relayWaitMs);
    const subscription = fetchQuery<useEventRelayQuery>(
      environment,
      relayQuery,
      { id: serviceId, from: new Date(from).toISOString(), to: new Date(now).toISOString() },
      { fetchPolicy: 'network-only' },
    ).subscribe({
      next: (data) => setPrograms(data.guide[0]?.programs ?? []),
      // 読めなくても再生は続ける。次に読み直したときに追いかける。
      error: () => {},
    });

    return () => subscription.unsubscribe();
  }, [environment, serviceId, bufferFrom, refreshAt, epg]);

  // follow は、引き継ぎ先へ切り替える。バッファを見ていたら、引き継ぎ先でも同じ放送時刻から続けるよう、その時刻を保存する。
  const follow = (target: RelayTarget, programId: string) => {
    if (behindRef.current) {
      saveLiveResume(browserStorage(), target.service.id, clockRef.current(), Date.now());
    }
    void navigate({
      to: '/play/live/$serviceId',
      params: { serviceId: target.service.id },
      state: { liveRelayFrom: { id: serviceId, name: serviceName, programId } },
    });
  };
  const followRef = useRef(follow);
  useEffect(() => {
    followRef.current = follow;
  });

  const hasRelay = programs.some((program) => program.relayedTo.length > 0);
  useEffect(() => {
    if (!hasRelay) {
      return;
    }
    const tick = () => {
      const now = clockRef.current();
      for (const id of watchedPrograms(programs, now)) {
        watched.current.add(id);
      }
      const decision = decideRelay(programs, watched.current, handled.current, now);
      if (decision === null) {
        // 待つ時間を過ぎたら、待っている通知を消す。
        setNotice((prev) => (prev?.kind === 'waiting' ? null : prev));

        return;
      }
      if (miniRef.current) {
        return;
      }
      if (decision.kind === 'wait') {
        if (silenced.current.has(decision.programId)) {
          return;
        }
        setNotice((prev) =>
          prev?.kind === 'waiting' && prev.target.service.id === decision.target.service.id
            ? prev
            : { kind: 'waiting', programId: decision.programId, target: decision.target },
        );

        return;
      }
      handled.current.add(decision.programId);
      setNotice({ kind: 'switching', programId: decision.programId, target: decision.target });
      void probeStream(decision.target.service.streamUrl).then((ok) => {
        if (!mounted.current) {
          return;
        }
        if (ok) {
          followRef.current(decision.target, decision.programId);
        } else {
          setNotice({
            kind: 'unavailable',
            programId: decision.programId,
            target: decision.target,
          });
        }
      });
    };
    tick();
    const timer = setInterval(tick, relayTickMs);

    return () => clearInterval(timer);
  }, [programs, hasRelay]);

  // 切り替えたことの通知は、しばらくしたら消す。
  useEffect(() => {
    if (notice?.kind !== 'followed') {
      return;
    }
    const timer = setTimeout(() => setNotice(null), followedNoticeMs);

    return () => clearTimeout(timer);
  }, [notice]);

  return {
    notice,
    switchTo: () => {
      if (notice === null || notice.kind === 'followed') {
        return;
      }
      handled.current.add(notice.programId);
      follow(notice.target, notice.programId);
    },
    goBack: () => {
      if (relayFrom === undefined) {
        return;
      }
      void navigate({
        to: '/play/live/$serviceId',
        params: { serviceId: relayFrom.id },
        state: { liveRelayDismissed: relayFrom.programId },
      });
    },
    dismiss: () => {
      if (notice?.kind === 'waiting') {
        silenced.current.add(notice.programId);
      }
      setNotice(null);
    },
  };
}
