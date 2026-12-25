import { act, renderHook } from '@testing-library/react';
import { describe, expect, test, vi } from 'vite-plus/test';

import type { PlayerEvents, PlayerSnapshot } from './playerState';
import type { SleepChoice, SleepTimer } from './sleepTimer';
import { useProgramEndSleep } from './useProgramEndSleep';

type Program = NonNullable<PlayerSnapshot['program']>;

// open は、リレー先の番組 relayed へ移ってきた画面を開き、番組とスリープタイマーの選択を替える操作と、止めた回数を返す。
function open(choice: SleepChoice, relayed: string | null) {
  const fire = vi.fn();
  const listeners = new Set<(payload: never) => void>();
  const events: PlayerEvents = {
    subscribe: (_, listener) => {
      listeners.add(listener);

      return () => {
        listeners.delete(listener);
      };
    },
  };
  const { rerender } = renderHook(
    (props: { choice: SleepChoice }) =>
      useProgramEndSleep({ choice: props.choice, fire } as unknown as SleepTimer, events, {
        awaitsRelay: () => false,
        relayedProgramId: relayed,
      }),
    { initialProps: { choice } },
  );
  let previous: Program | null = null;

  return {
    fire,
    choose: (next: SleepChoice) => rerender({ choice: next }),
    // air は、放送中の番組を id に替える。番組がない時間帯は null。
    air: (id: string | null) => {
      const current = id === null ? null : ({ id, name: id } as Program);
      const payload = { previous, current } as never;
      act(() => {
        for (const listener of listeners) {
          listener(payload);
        }
      });
      previous = current;
    },
  };
}

describe('useProgramEndSleep', () => {
  test.each([
    { name: '前の番組からそのまま始まる', before: ['before', 'relayed'] },
    { name: '前の番組との間に、番組のない時間がある', before: ['before', null, 'relayed'] },
    { name: '移ったときにもう始まっている', before: ['relayed'] },
  ])('リレー先の番組が終わったら、1 回だけ止める ($name)', ({ before }) => {
    const { air, fire } = open('programEnd', 'relayed');

    for (const id of before) {
      air(id);
    }
    expect(fire).not.toHaveBeenCalled();
    air(null);

    expect(fire).toHaveBeenCalledTimes(1);
  });

  test('切ったまま移り、リレー先の後の番組で選んだら、次の番組がなくても、その番組の終わりに止める', () => {
    const { air, choose, fire } = open('off', 'relayed');

    air('relayed');
    air('last');
    choose('programEnd');
    air(null);

    expect(fire).toHaveBeenCalledTimes(1);
  });

  test('リレー先の番組が始まる前に選び直したら、見ている番組の終わりに止める', () => {
    const { air, choose, fire } = open('programEnd', 'relayed');

    air('before');
    choose('off');
    choose('programEnd');
    air(null);

    expect(fire).toHaveBeenCalledTimes(1);
  });
});
