import { broadcastGain } from './dataBroadcastAudio';
import type { PlayerMedia } from './playerMedia';

// 字幕と文字スーパーが指示する内蔵音 (ARIB TR-B14 の速報チャイム、ボタン操作音、アラート音) を鳴らす (#2922)。
// 受信機に組み込む音は規格に波形がなく、ほかのソフトの音源は素材の利用規約で同梱できないので、発振器で合成する。
// 番号と音の対応は、TVTest のプラグイン TVCaption3 に合わせる (0〜4 は速報チャイム 1〜5、5〜12 はボタン操作音 1〜8、13 はアラート音)。

// Tone は、合成する音の 1 つ。start と duration は秒、frequency は Hz。
export type Tone = { frequency: number; start: number; duration: number; wave: OscillatorType };

// chimes は、速報チャイム 1〜5 の音の高さ。高い音から始め、聞き分けられるよう、高さと数と並びを変える。
const chimes: readonly (readonly number[])[] = [
  [1319, 988],
  [1175, 988, 784],
  [1568, 1319, 1047],
  [1760, 1319, 1760, 1319],
  [2093, 1568, 1319, 1047],
];

// buttons は、ボタン操作音 1〜8 の音の高さ。
const buttons: readonly number[] = [1000, 1200, 1500, 800, 2000, 1300, 900, 1700];

// builtinSoundTones は、内蔵音の番号 sound の、合成する音の並びを返す。知らない番号なら空にする。
export function builtinSoundTones(sound: number): Tone[] {
  if (!Number.isInteger(sound)) {
    return [];
  }
  const chime = chimes[sound];
  if (chime !== undefined) {
    return chime.map((frequency, i) => ({
      frequency,
      start: i * 0.25,
      duration: 0.6,
      wave: 'sine',
    }));
  }
  const button = buttons[sound - chimes.length];
  if (sound >= chimes.length && button !== undefined) {
    return [{ frequency: button, start: 0, duration: 0.08, wave: 'square' }];
  }
  if (sound === chimes.length + buttons.length) {
    // アラート音は、短い高い音を 3 回鳴らす。
    return [0, 0.2, 0.4].map((start) => ({
      frequency: 2000,
      start,
      duration: 0.12,
      wave: 'square',
    }));
  }

  return [];
}

// peakGain は、合成した音の大きさの上限。正弦波や矩形波をそのまま鳴らすと、放送の音より大きく聞こえるので抑える。
const peakGain = 0.25;

// BuiltinSoundPlayer は、内蔵音を鳴らす。
export type BuiltinSoundPlayer = {
  play: (sound: number) => void;
  close: () => void;
};

// createBuiltinSoundPlayer は、内蔵音を、media の音量とミュートに合わせて鳴らす部品を作る。データ放送の効果音 (#439) と同じく、
// ミュートしていれば鳴らさない。ブラウザの自動再生の制限で、AudioContext は利用者の操作の中でしか動き出さないので、
// ページでの最初のクリックかキーの押下で作って動かす。内蔵音は字幕の時刻に届き、操作の中ではないからである。
// 動いていない間に届いた内蔵音は、後でまとめて鳴らないよう、残さずに破棄する。Web Audio API のない環境では、何も鳴らさない。
export function createBuiltinSoundPlayer(
  media: Pick<PlayerMedia, 'volume' | 'muted'>,
): BuiltinSoundPlayer {
  let context: AudioContext | null = null;
  const unlock = () => {
    if (typeof AudioContext === 'undefined') {
      return;
    }
    context ??= new AudioContext();
    if (context.state !== 'running') {
      void context.resume().catch(() => {});
    }
  };
  window.addEventListener('pointerdown', unlock, true);
  window.addEventListener('keydown', unlock, true);

  return {
    play: (sound) => {
      const volume = broadcastGain(media);
      const tones = builtinSoundTones(sound);
      if (volume === 0 || tones.length === 0 || context === null || context.state !== 'running') {
        return;
      }
      const now = context.currentTime;
      for (const tone of tones) {
        const oscillator = context.createOscillator();
        oscillator.type = tone.wave;
        oscillator.frequency.value = tone.frequency;
        const gain = context.createGain();
        const start = now + tone.start;
        const end = start + tone.duration;
        // 立ち上がりと減衰を付け、プツッという音を出さない。
        gain.gain.setValueAtTime(0, start);
        gain.gain.linearRampToValueAtTime(peakGain * volume, start + 0.01);
        gain.gain.exponentialRampToValueAtTime(0.0001, end);
        oscillator.connect(gain);
        gain.connect(context.destination);
        oscillator.start(start);
        oscillator.stop(end);
      }
    },
    close: () => {
      window.removeEventListener('pointerdown', unlock, true);
      window.removeEventListener('keydown', unlock, true);
      void context?.close().catch(() => {});
      context = null;
    },
  };
}
