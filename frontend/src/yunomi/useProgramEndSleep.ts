import { useEffect, useInsertionEffect, useRef } from 'react';

import { type PlayerEvents, usePlayerEvent } from './playerState';
import type { SleepSelection, SleepTimer } from './sleepTimer';

// RelayedSleep は、イベントリレーで画面を移るときに、移った先でも続けるスリープタイマーの選択。
// programId は、リレー先の番組。元のサービスへ戻るときは null。
export type RelayedSleep = SleepSelection & {
  readonly serviceId: string;
  readonly programId: string | null;
};

// checkIntervalMs は、リレー先へ移るのを待っている間に、まだ待つかを確認する間隔。
const checkIntervalMs = 1_000;

// useProgramEndSleep は、スリープタイマーの「この番組が終わったら止める」を選んでいるときに、番組が終わったら止める (設計書 7.5)。
//   - イベントリレーする番組は、リレー先で続くので、終わっても、リレー先へ移るのを待つ間 (awaitsRelay) は止めない。
//     移らないまま待つのをやめたら、止める。
//   - リレー先へ移った直後は、番組表の更新が追いつかず、リレー先の番組 (relayedProgramId) より前の番組が見えることがある。
//     リレー先の番組に変わっただけなら、止めない。
export function useProgramEndSleep(
  sleep: SleepTimer,
  events: PlayerEvents,
  {
    awaitsRelay,
    relayedProgramId,
  }: { awaitsRelay: (programId: string) => boolean; relayedProgramId: string | null },
): void {
  // ended は、終わったが、リレー先へ移るのを待っている番組。
  const ended = useRef<string | null>(null);
  // relayed は、これから始まるのを待っているリレー先の番組。始まったか、選択を替えたら null にする。
  const relayed = useRef(relayedProgramId);
  const check = () => {
    if (ended.current === null || awaitsRelay(ended.current)) {
      return;
    }
    ended.current = null;
    sleep.fire();
  };
  const checkRef = useRef(check);
  useInsertionEffect(() => {
    checkRef.current = check;
  });

  const enabled = sleep.choice === 'programEnd';
  usePlayerEvent(events, 'programChanged', ({ previous, current }) => {
    const waiting = relayed.current;
    if (previous?.id === waiting || current?.id === waiting) {
      relayed.current = null;
    }
    // 番組名だけが変わったとき (延長戦の表記が足されたときなど) は、同じ番組の途中なので止めない。
    if (!enabled || previous === null || previous.id === current?.id) {
      return;
    }
    if (
      waiting !== null &&
      previous.id !== waiting &&
      (current === null || current.id === waiting)
    ) {
      return;
    }
    // 待っている間に次の番組も終わったときは、待っている番組を替えない。
    ended.current ??= previous.id;
    check();
  });

  useEffect(() => {
    if (!enabled) {
      relayed.current = null;

      return;
    }
    const timer = setInterval(() => checkRef.current(), checkIntervalMs);

    return () => {
      clearInterval(timer);
      ended.current = null;
    };
  }, [enabled]);
}
