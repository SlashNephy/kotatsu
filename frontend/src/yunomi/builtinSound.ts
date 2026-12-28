import { broadcastGain } from './dataBroadcastAudio';
import type { PlayerMedia } from './playerMedia';
import { existingAudioContext, sharedAudioContext } from './sharedAudioContext';

// 字幕と文字スーパーが指示する内蔵音 (速報チャイムなど) を鳴らす (#2922、設計書 7.4)。
// 番号の割り当ては、ARIB TR-B14 の受信機の内蔵音の割り当て (第三編 第2部 3.3.5) による。0〜4 は速報チャイム 1〜5、5〜12 は
// ボタン操作音 1〜8、13 はアラート音で、14 と 15 は割り当てがない。音そのものは規格に定めがなく、受信機ごとに決めるので、
// Kotatsu の音を、ここで発振器から合成して作る。
// - 速報チャイムは、鐘のように鳴って余韻を残す音で、番号ごとに旋律を変えて聞き分けられるようにする。
// - ボタン操作音は、放送の音を邪魔しないよう、短い音にし、高さと動きで聞き分けられるようにする。
// - アラート音は、2 つの高さを交互に鳴らし、ほかの音と取り違えないようにする。

// Timbre は、音色。bell は余韻を残して消える鐘の音、beep は短く消える電子音、buzz は倍音の多い警告の音。
export type Timbre = 'bell' | 'beep' | 'buzz';

// Note は、合成する音の 1 つ。start と duration は秒、frequency は Hz。glideTo があれば、鳴らす間にその高さまで滑らせる。
export type Note = {
  frequency: number;
  start: number;
  duration: number;
  timbre: Timbre;
  glideTo?: number;
};

// 音の高さ (Hz)。平均律で、A4 を 440 Hz とする。
const G5 = 784;
const C6 = 1047;
const E6 = 1319;
const G6 = 1568;
const A6 = 1760;
const C7 = 2093;

// chime は、鐘の音を、interval 秒ずつずらして frequencies の順に鳴らす。最後の音は長く残す。
function chime(frequencies: readonly number[], interval: number): Note[] {
  return frequencies.map((frequency, i) => ({
    frequency,
    start: i * interval,
    duration: i === frequencies.length - 1 ? 1.6 : 1.0,
    timbre: 'bell',
  }));
}

// beeps は、短い電子音を interval 秒ずつずらして鳴らす。
function beeps(frequencies: readonly number[], duration: number, interval: number): Note[] {
  return frequencies.map((frequency, i) => ({
    frequency,
    start: i * interval,
    duration,
    timbre: 'beep',
  }));
}

// sounds は、内蔵音の番号ごとの音。
const sounds: readonly (readonly Note[])[] = [
  // 速報チャイム 1: 2 音で下がる。
  chime([E6, C6], 0.3),
  // 速報チャイム 2: 3 音で上がる。
  chime([C6, E6, G6], 0.25),
  // 速報チャイム 3: 4 音で上がる。
  chime([G5, C6, E6, G6], 0.25),
  // 速報チャイム 4: 4 音で下がる。
  chime([G6, E6, C6, G5], 0.25),
  // 速報チャイム 5: 2 音を 2 回繰り返し、急ぎを伝える。
  chime([E6, C6, E6, C6], 0.2),
  // ボタン操作音 1: 高い 1 音。
  beeps([A6], 0.05, 0),
  // ボタン操作音 2: 2 音で上がる。
  beeps([C6, G6], 0.05, 0.06),
  // ボタン操作音 3: 2 音で下がる。
  beeps([G6, C6], 0.05, 0.06),
  // ボタン操作音 4: ごく短い、クリックのような音。
  beeps([C7], 0.025, 0),
  // ボタン操作音 5: 滑らかに上がる。
  [{ frequency: C6, glideTo: C7, start: 0, duration: 0.09, timbre: 'beep' }],
  // ボタン操作音 6: 滑らかに下がる。
  [{ frequency: C7, glideTo: C6, start: 0, duration: 0.09, timbre: 'beep' }],
  // ボタン操作音 7: 3 音で駆け上がる。
  beeps([C6, E6, G6], 0.04, 0.05),
  // ボタン操作音 8: 低いブザー。
  [{ frequency: 220, start: 0, duration: 0.18, timbre: 'buzz' }],
  // アラート音: 2 つの高さを交互に 3 回ずつ鳴らす。
  [988, 740, 988, 740, 988, 740].map((frequency, i) => ({
    frequency,
    start: i * 0.2,
    duration: 0.16,
    timbre: 'buzz' as const,
  })),
];

// builtinSoundNotes は、内蔵音の番号 sound の、合成する音の並びを返す。割り当てのない番号なら空にする。
export function builtinSoundNotes(sound: number): readonly Note[] {
  if (!Number.isInteger(sound)) {
    return [];
  }

  return sounds[sound] ?? [];
}

// partials は、音色ごとの倍音 (基音に対する周波数の比と、強さ)。bell は、鐘らしく、整数倍でない倍音を少し混ぜる。
const partials: Record<Timbre, readonly (readonly [number, number])[]> = {
  bell: [
    [1, 1],
    [2, 0.35],
    [3, 0.12],
    [4.2, 0.06],
  ],
  beep: [[1, 1]],
  buzz: [
    [1, 1],
    [3, 0.33],
    [5, 0.2],
    [7, 0.14],
  ],
};

// peakGain は、合成した音の大きさの上限。発振器の音をそのまま鳴らすと、放送の音より大きく聞こえるので抑える。
const peakGain = 0.25;

// scheduleBuiltinSound は、内蔵音 sound を、context の時刻 at から destination に鳴らすよう予約する。volume は 0〜1。
// 鳴らす音がなければ false を返す。再生にも、試し聞きのファイルを作るのにも使う。
export function scheduleBuiltinSound(
  context: BaseAudioContext,
  destination: AudioNode,
  sound: number,
  at: number,
  volume: number,
): boolean {
  const notes = builtinSoundNotes(sound);
  if (notes.length === 0 || volume <= 0) {
    return false;
  }
  for (const note of notes) {
    const start = at + note.start;
    const end = start + note.duration;
    const harmonics = partials[note.timbre];
    // 倍音を足しても上限を超えないよう、強さの和で割る。
    const total = harmonics.reduce((sum, [, level]) => sum + level, 0);
    const gain = context.createGain();
    const peak = (peakGain * volume) / total;
    // 立ち上がりと消え方を付け、プツッという音を出さない。bell と beep は鳴らした直後から消えていき、buzz は鳴らす間は保つ。
    gain.gain.setValueAtTime(0, start);
    gain.gain.linearRampToValueAtTime(peak, start + 0.005);
    if (note.timbre === 'buzz') {
      gain.gain.setValueAtTime(peak, end - 0.02);
      gain.gain.linearRampToValueAtTime(0, end);
    } else {
      gain.gain.exponentialRampToValueAtTime(0.0001, end);
    }
    gain.connect(destination);
    for (const [ratio, level] of harmonics) {
      const oscillator = context.createOscillator();
      oscillator.type = 'sine';
      oscillator.frequency.setValueAtTime(note.frequency * ratio, start);
      if (note.glideTo !== undefined) {
        oscillator.frequency.exponentialRampToValueAtTime(note.glideTo * ratio, end);
      }
      const partial = context.createGain();
      partial.gain.value = level;
      oscillator.connect(partial);
      partial.connect(gain);
      oscillator.start(start);
      oscillator.stop(end);
    }
  }

  return true;
}

// BuiltinSoundPlayer は、内蔵音を鳴らす。
export type BuiltinSoundPlayer = {
  play: (sound: number) => void;
  close: () => void;
};

// createBuiltinSoundPlayer は、内蔵音を、media の音量とミュートに合わせて鳴らす部品を作る。データ放送の効果音 (#439) と同じく、
// ミュートしていれば鳴らさない。ブラウザの自動再生の制限で、AudioContext は利用者の操作の中でしか動き出さないので、
// ページでの最初のクリックかキーの押下で作って動かす。内蔵音は字幕の時刻に届き、操作の中ではないからである。
// 字幕の部品は、選局したりつなぎ直したりするたびに作り直すので、動かした AudioContext は、プレイヤーの音と同じものを使い回す。
// 利用者がもう操作したページで作ったときは、次の操作を待たずに動かす。
// 動いていない間に届いた内蔵音は、後でまとめて鳴らないよう、残さずに破棄する。Web Audio API のない環境では、何も鳴らさない。
export function createBuiltinSoundPlayer(
  media: Pick<PlayerMedia, 'volume' | 'muted'>,
): BuiltinSoundPlayer {
  // output は、この部品が鳴らす音の出口。片付けるときに切り離し、鳴っている途中の音を止める。
  let output: GainNode | null = null;
  const unlock = () => {
    if (typeof AudioContext === 'undefined') {
      return;
    }
    const context = sharedAudioContext();
    if (context.state !== 'running') {
      void context.resume().catch(() => {});
    }
  };
  window.addEventListener('pointerdown', unlock, true);
  window.addEventListener('keydown', unlock, true);
  if (navigator.userActivation?.hasBeenActive === true) {
    unlock();
  }

  return {
    play: (sound) => {
      const context = existingAudioContext();
      if (context === null || context.state !== 'running') {
        return;
      }
      if (output === null) {
        output = context.createGain();
        output.connect(context.destination);
      }
      scheduleBuiltinSound(context, output, sound, context.currentTime, broadcastGain(media));
    },
    close: () => {
      window.removeEventListener('pointerdown', unlock, true);
      window.removeEventListener('keydown', unlock, true);
      output?.disconnect();
      output = null;
    },
  };
}
