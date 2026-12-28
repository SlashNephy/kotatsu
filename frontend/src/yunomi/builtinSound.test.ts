import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import {
  builtinSoundNotes,
  createBuiltinSoundPlayer,
  scheduleBuiltinSound,
  type BuiltinSoundPlayer,
} from './builtinSound';

// shared は、プレイヤーの音と同じ AudioContext。作るまでは null。create は、テストごとに決める、その作り方。
const shared = vi.hoisted(() => ({
  context: null as AudioContext | null,
  create: (): AudioContext => {
    throw new Error('not prepared');
  },
}));
vi.mock('./sharedAudioContext', () => ({
  sharedAudioContext: () => (shared.context ??= shared.create()),
  existingAudioContext: () => shared.context,
}));

// end は、音の並び notes が鳴り終わる時刻 (秒) を返す。
function end(notes: ReturnType<typeof builtinSoundNotes>): number {
  return Math.max(...notes.map((note) => note.start + note.duration));
}

describe('builtinSoundNotes', () => {
  test('ARIB TR-B14 で割り当てのある 0〜13 は、どれも鳴らす', () => {
    for (let sound = 0; sound <= 13; sound++) {
      expect(builtinSoundNotes(sound).length, `内蔵音 ${sound}`).toBeGreaterThan(0);
    }
  });

  test.each([
    { name: '割り当てのない 14', sound: 14 },
    { name: '割り当てのない 15', sound: 15 },
    { name: '負の番号', sound: -1 },
    { name: '整数でない番号', sound: 0.5 },
    { name: 'ボタン操作音の間の整数でない番号', sound: 5.5 },
  ])('$name は、鳴らさない', ({ sound }) => {
    expect(builtinSoundNotes(sound)).toEqual([]);
  });

  test('速報チャイム 1〜5 は、聞き分けられるよう、どれも違う旋律にする', () => {
    const melodies = [0, 1, 2, 3, 4].map((sound) =>
      JSON.stringify(builtinSoundNotes(sound).map((note) => [note.frequency, note.start])),
    );
    expect(new Set(melodies).size).toBe(5);
  });

  test('ボタン操作音 1〜8 は、聞き分けられるよう、どれも違う音にする', () => {
    const patterns = [5, 6, 7, 8, 9, 10, 11, 12].map((sound) =>
      JSON.stringify(builtinSoundNotes(sound)),
    );
    expect(new Set(patterns).size).toBe(8);
  });

  test('ボタン操作音は、放送の音を邪魔しないよう、0.2 秒以内に鳴り終える', () => {
    for (const sound of [5, 6, 7, 8, 9, 10, 11, 12]) {
      expect(end(builtinSoundNotes(sound)), `内蔵音 ${sound}`).toBeLessThanOrEqual(0.2);
    }
  });

  test('どの音も、2.5 秒以内に鳴り終える', () => {
    for (let sound = 0; sound <= 13; sound++) {
      expect(end(builtinSoundNotes(sound)), `内蔵音 ${sound}`).toBeLessThanOrEqual(2.5);
    }
  });
});

describe('scheduleBuiltinSound', () => {
  // fakeContext は、作った発振器を数える AudioContext の偽物。
  function fakeContext() {
    const oscillators: number[] = [];
    const param = () => ({
      value: 0,
      setValueAtTime: () => {},
      linearRampToValueAtTime: () => {},
      exponentialRampToValueAtTime: () => {},
    });
    const context = {
      createGain: () => ({ gain: param(), connect: () => {} }),
      createOscillator: () => {
        oscillators.push(0);

        return {
          type: 'sine',
          frequency: param(),
          connect: () => {},
          start: () => {},
          stop: () => {},
        };
      },
    } as unknown as BaseAudioContext;

    return { context, oscillators };
  }

  test('音量が 0 (ミュート) なら、何も鳴らさない', () => {
    const { context, oscillators } = fakeContext();

    expect(scheduleBuiltinSound(context, {} as AudioNode, 0, 0, 0)).toBe(false);
    expect(oscillators).toHaveLength(0);
  });

  test('割り当てのない番号は、何も鳴らさない', () => {
    const { context, oscillators } = fakeContext();

    expect(scheduleBuiltinSound(context, {} as AudioNode, 14, 0, 1)).toBe(false);
    expect(oscillators).toHaveLength(0);
  });

  test('鳴らす音があれば、発振器を作って予約する', () => {
    const { context, oscillators } = fakeContext();

    expect(scheduleBuiltinSound(context, {} as AudioNode, 0, 0, 0.5)).toBe(true);
    expect(oscillators.length).toBeGreaterThan(0);
  });
});

describe('createBuiltinSoundPlayer', () => {
  // oscillators は、鳴らすために作った発振器の数。
  let oscillators = 0;
  const players: BuiltinSoundPlayer[] = [];

  // open は、内蔵音を鳴らす部品を作る。
  const open = () => {
    const player = createBuiltinSoundPlayer({ volume: 1, muted: false });
    players.push(player);

    return player;
  };
  // sounds は、速報チャイムを鳴らそうとして、実際に鳴らしたかを返す。
  const sounds = (player: BuiltinSoundPlayer) => {
    const before = oscillators;
    player.play(0);

    return oscillators > before;
  };
  // activate は、利用者がページをもう操作したことにする。
  const activate = () =>
    Object.defineProperty(navigator, 'userActivation', {
      configurable: true,
      value: { hasBeenActive: true, isActive: false },
    });

  beforeEach(() => {
    oscillators = 0;
    vi.stubGlobal('AudioContext', class {});
    shared.context = null;
    // 止まったまま作り、resume を呼ぶと動く AudioContext にする。
    shared.create = () => {
      const param = () => ({
        value: 0,
        setValueAtTime: () => {},
        linearRampToValueAtTime: () => {},
        exponentialRampToValueAtTime: () => {},
      });
      const context = {
        state: 'suspended',
        currentTime: 0,
        destination: {},
        resume: () => {
          context.state = 'running';

          return Promise.resolve();
        },
        createGain: () => ({ gain: param(), connect: () => {}, disconnect: () => {} }),
        createOscillator: () => {
          oscillators++;

          return { frequency: param(), connect: () => {}, start: () => {}, stop: () => {} };
        },
      };

      return context as unknown as AudioContext;
    };
  });
  afterEach(() => {
    for (const player of players.splice(0)) {
      player.close();
    }
    Reflect.deleteProperty(navigator, 'userActivation');
    vi.unstubAllGlobals();
  });

  test('利用者がページを操作するまでは鳴らさず、操作したら鳴らす', () => {
    const player = open();
    expect(sounds(player)).toBe(false);

    window.dispatchEvent(new Event('pointerdown'));

    expect(sounds(player)).toBe(true);
  });

  test('一度操作したページでは、部品を作り直しても、次の操作を待たずに鳴らす', () => {
    const first = open();
    window.dispatchEvent(new Event('pointerdown'));
    first.close();

    expect(sounds(open())).toBe(true);
  });

  test('ほかの画面で操作してから開いたときも、次の操作を待たずに鳴らす', () => {
    activate();

    expect(sounds(open())).toBe(true);
  });
});
