import { useLocation, useNavigate } from '@tanstack/react-router';
import { useEffect, useRef, useState } from 'react';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';

import { useDataChanges } from '../changes/DataChanges';
import {
  awaitsRelay,
  decideRelay,
  type RelayProgram,
  type RelayTarget,
  relayStartTimeoutMs,
  relayWaitMs,
  watchedPrograms,
} from './eventRelay';
import { saveLiveResume } from './liveResume';
import { browserStorage } from './volume';
import type { useEventRelayQuery } from './__generated__/useEventRelayQuery.graphql';

declare module '@tanstack/react-router' {
  interface HistoryState {
    // liveRelayFrom は、イベントリレーで切り替える前に見ていたサービスと、リレー元の番組 (#2791)。
    // 切り替えた先の画面で、再生が始まるかを見届け、始まらなければ元のサービスへ戻る。始まったら、元のサービスへ戻るボタンを出す。
    liveRelayFrom?: RelayFrom;
    // liveRelayDismissed は、リレー先から元のサービスへ戻ったときの、リレー元の番組。もう一度は切り替えない。
    liveRelayDismissed?: string;
    // liveRelayFailed は、リレー先で再生が始まらずに戻ってきたときの、リレー先のサービス。元のサービスで通知を出す。
    liveRelayFailed?: { id: string; name: string };
  }
}

// RelayFrom は、イベントリレーで切り替える前に見ていたサービスと、リレー元の番組。
type RelayFrom = { readonly id: string; readonly name: string; readonly programId: string };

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
          }
          program {
            id
            startAt
          }
        }
      }
    }
  }
`;

// relayTickMs は、見ている時刻が番組の終わりを過ぎたかを確認する間隔。
const relayTickMs = 1_000;
// followedNoticeMs は、リレー先へ切り替えたことを出しておく時間。
export const followedNoticeMs = 30_000;

// RelayNotice は、イベントリレーの追従で、利用者に出す通知。
//   - waiting: 見ていた番組が終わり、リレー先の番組が EPG に出るのを待っている。
//   - switching: リレー先へ移り、再生が始まるのを待っている。from は、元のサービス。
//   - followed: リレー先で再生が始まった。from は、元のサービス。
//   - unavailable: リレー先で再生が始まらなかったので、元のサービスへ戻った。to は、リレー先のサービス。
export type RelayNotice =
  | { readonly kind: 'waiting'; readonly programId: string; readonly target: RelayTarget }
  | { readonly kind: 'switching' | 'followed'; readonly from: RelayFrom }
  | { readonly kind: 'unavailable'; readonly to: { readonly id: string; readonly name: string } };

// EventRelay は、イベントリレーの追従の状態と操作。
export type EventRelay = {
  notice: RelayNotice | null;
  // switchTo は、通知のリレー先へ切り替える。利用者がボタンで選んだときに使う。
  switchTo: () => void;
  // goBack は、切り替える前に見ていたサービスへ戻る。
  goBack: () => void;
  dismiss: () => void;
  // awaits は、番組 programId が終わっても、続きを放送するリレー先へ自動で移るのを待っているか。
  awaits: (programId: string) => boolean;
  // started と failed は、プレイヤーが、再生を始めたことと、切れたことを通知する。
  started: () => void;
  failed: () => void;
};

// useEventRelay は、見ている番組がイベントリレーで別のサービスに移ったら、リレー先へ切り替える (設計書 7.1、#2791)。
//   - ライブの端を見ている間は、元のサービスで番組が終わった時点で切り替える。
//   - タイムシフトのバッファを見ている間は、再生している位置が番組の終わりに届いた時点で切り替える。リレー先のバッファに
//     同じ時刻があればその位置から続け、なければリレー先のライブの端から見せる。
//   - 先にリレー先へ移り、再生が始まらなければ (切れるか、relayStartTimeoutMs を過ぎたら)、元のサービスへ戻って通知を出す。
//     元のサービスのままリレー先を開いて確認すると、チューナーが埋まっているときに、元のサービスのチューナーを放せば受信できる
//     リレー先まで、受信できないと決めてしまうからである。
//   - 小さなプレイヤー (#1602) で見ている間は切り替えない。切り替えると、ほかの画面にいる利用者を視聴の画面へ引き戻すからである。
//     視聴の画面に戻ったときに、待つ時間の内なら切り替える。
// onFollow は、リレー先へ自動で移る直前に、移る先のサービスとリレー先の番組を渡す。onGiveUp は、リレー先で再生が始まらなかったときに、
// 元のサービスを渡す。false を返したら、元のサービスへ戻らない。
// clock は、見ている放送時刻 (Unix ミリ秒)。bufferFrom は、タイムシフトのバッファの始まり。refreshAt が変わるたびに番組を読み直す。
export function useEventRelay({
  serviceId,
  serviceName,
  bufferFrom,
  refreshAt,
  behind,
  mini,
  clock,
  onFollow,
  onGiveUp,
}: {
  serviceId: string;
  serviceName: string;
  bufferFrom: string | null;
  refreshAt: number;
  behind: boolean;
  mini: boolean;
  clock: () => number;
  onFollow: (to: { serviceId: string; programId: string | null }) => void;
  onGiveUp: (serviceId: string) => boolean;
}): EventRelay {
  const environment = useRelayEnvironment();
  const navigate = useNavigate();
  const relayFrom = useLocation({ select: (location) => location.state.liveRelayFrom });
  const liveRelayDismissed = useLocation({
    select: (location) => location.state.liveRelayDismissed,
  });
  // dismissed は、利用者がリレー先から戻った番組。小さなプレイヤーから戻ると、履歴の状態が消えるので、画面を開いたときの値を持ち続ける。
  const [dismissed] = useState(liveRelayDismissed);
  const relayFailed = useLocation({ select: (location) => location.state.liveRelayFailed });
  const epg = useDataChanges(['EPG']);
  const [programs, setPrograms] = useState<readonly RelayProgram[]>([]);
  const [notice, setNotice] = useState<RelayNotice | null>(() => {
    if (relayFrom !== undefined) {
      return { kind: 'switching', from: relayFrom };
    }
    if (relayFailed !== undefined) {
      return { kind: 'unavailable', to: relayFailed };
    }

    return null;
  });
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

  // 見ているサービスの、バッファの始まり (なければ待つ時間の分だけ前) から今までの番組を読む。番組が終わったときと EPG が変わったときに
  // 読み直す。リレー先の番組は、移った時点で初めて EPG に出ることがあるので、EPG の変化で追いかける。
  useEffect(() => {
    const now = Date.now();
    const from = Math.min(bufferFrom === null ? now : Date.parse(bufferFrom), now - relayWaitMs);
    const subscription = fetchQuery<useEventRelayQuery>(
      environment,
      relayQuery,
      // 始まったばかりの番組も含めるよう、先も読む。見ていたかと終わったかは、見ている時刻で決める。
      {
        id: serviceId,
        from: new Date(from).toISOString(),
        to: new Date(now + relayWaitMs).toISOString(),
      },
      { fetchPolicy: 'network-only' },
    ).subscribe({
      next: (data) => setPrograms(data.guide[0]?.programs ?? []),
      // 読めなくても再生は続ける。次に読み直したときに追いかける。
      error: () => {},
    });

    return () => subscription.unsubscribe();
  }, [environment, serviceId, bufferFrom, refreshAt, epg]);

  // tune は、サービス to へ移る。バッファを見ていたら、移った先でも同じ放送時刻から続けるよう、その時刻を保存する。
  // programId を渡したら、イベントリレーの追従として移り、移った先で再生が始まるかを見届ける。
  const tune = (to: { id: string }, programId: string | null) => {
    if (behindRef.current) {
      saveLiveResume(browserStorage(), to.id, clockRef.current(), Date.now());
    }
    void navigate({
      to: '/play/live/$serviceId',
      params: { serviceId: to.id },
      state:
        programId === null
          ? {}
          : { liveRelayFrom: { id: serviceId, name: serviceName, programId } },
    });
  };
  // follow は、リレー先の番組が始まったので、リレー先へ自動で移る。
  const follow = ({ service, program }: RelayTarget, programId: string) => {
    onFollow({ serviceId: service.id, programId: program?.id ?? null });
    tune(service, programId);
  };
  const followRef = useRef(follow);
  useEffect(() => {
    followRef.current = follow;
  });

  // リレー先は、番組の終わり際に EPG に出ることがあるので、リレー先の有無によらず、見ていた番組を記録し続ける。
  useEffect(() => {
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
      followRef.current(decision.target, decision.programId);
    };
    tick();
    const timer = setInterval(tick, relayTickMs);

    return () => clearInterval(timer);
  }, [programs]);

  // giveUp は、リレー先で再生が始まらなかったので、元のサービスへ戻る。小さなプレイヤーで見ていたら、ほかの画面から引き戻さず、
  // リレー先のまま、ふだんの切断の通知に任せる。
  const giveUp = () => {
    if (notice?.kind !== 'switching') {
      return;
    }
    // 切れたことを続けて通知されても、1 回だけ戻る。
    setNotice(null);
    if (miniRef.current || !onGiveUp(notice.from.id)) {
      return;
    }
    void navigate({
      to: '/play/live/$serviceId',
      params: { serviceId: notice.from.id },
      state: {
        liveRelayDismissed: notice.from.programId,
        liveRelayFailed: { id: serviceId, name: serviceName },
      },
    });
  };
  const giveUpRef = useRef(giveUp);
  useEffect(() => {
    giveUpRef.current = giveUp;
  });
  // リレー先へ移ってから relayStartTimeoutMs のうちに再生が始まらなければ、元のサービスへ戻る。
  const switching = notice?.kind === 'switching';
  useEffect(() => {
    if (!switching) {
      return;
    }
    const timer = setTimeout(() => giveUpRef.current(), relayStartTimeoutMs);

    return () => clearTimeout(timer);
  }, [switching]);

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
      if (notice?.kind === 'waiting') {
        handled.current.add(notice.programId);
        tune(notice.target.service, notice.programId);
      } else if (notice?.kind === 'unavailable') {
        // 利用者が選んだので、再生が始まらなくても戻らず、ふだんの切断の通知に任せる。
        tune(notice.to, null);
      }
    },
    // 小さなプレイヤーから戻ると、履歴の状態が消えるので、通知に持たせた元のサービスへ戻る。
    goBack: () => {
      if (notice?.kind !== 'followed') {
        return;
      }
      void navigate({
        to: '/play/live/$serviceId',
        params: { serviceId: notice.from.id },
        state: { liveRelayDismissed: notice.from.programId },
      });
    },
    dismiss: () => {
      if (notice?.kind === 'waiting') {
        silenced.current.add(notice.programId);
      }
      setNotice(null);
    },
    awaits: (programId) =>
      !mini && dismissed !== programId && awaitsRelay(programs, programId, clock()),
    started: () =>
      setNotice((prev) => (prev?.kind === 'switching' ? { ...prev, kind: 'followed' } : prev)),
    failed: () => giveUpRef.current(),
  };
}
