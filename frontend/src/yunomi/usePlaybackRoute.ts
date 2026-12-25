import { useState } from 'react';

import {
  abandonDecodeInTab,
  audioOnlyHeight,
  autoQuality,
  capRoute,
  decodeStepDown,
  ladder,
  loadDecodeAbandoned,
  loadDecodeCap,
  loadNetworkCap,
  lowerDecodeCap,
  minCap,
  qualityHeight,
  routeQuality,
  saveNetworkCap,
} from './autoQuality';
import { detectCapabilities } from './capabilities';
import { audioOnlyBitrate, audioStep, type Step } from './networkQuality';
import { usePlayerTile } from './playerTile';
import { loadQuality, saveQuality } from './quality';
import {
  chooseRoute,
  decoded,
  original,
  qualities,
  remuxed,
  type PlaybackRoute,
  type Transcoding,
  type VideoFormat,
} from './route';
import { browserStorage } from './volume';

// usePlaybackRoute は、端末の能力と kyusu の有無と放送の映像の種類から再生の経路を決め、利用者が画質を選べるようにする (設計書 7.1)。
// 選んだ画質は端末ごとに保存し、次に開いたときも使う。「自動」(保存していないときも) なら、デコードが追いつかないときと、
// 回線が足りないときに段階を下げ、回線の余裕が戻れば上げる (#1513)。
// inheritCap は、ほかの画面で下げた段階の上限を、開いたときに引き継ぐか。段階を下げる画面 (ライブ、追っかけ再生、放送中の番組の
// タイムシフト) でだけ引き継ぎ、録画を終えた録画の再生では引き継がない。開いた後に変わっても (録画を終えたなど)、経路は変えない。
// 回線のための上限は、どの画面でも引き継ぐ。
// audioOnly は、回線のために音声だけ (kyusu の映像を送らない画質) まで下げてよいか。ライブを流している間だけ。
export function usePlaybackRoute(
  transcoding: Transcoding,
  format: VideoFormat,
  { inheritCap = true, audioOnly = false }: { inheritCap?: boolean; audioOnly?: boolean } = {},
): {
  route: PlaybackRoute;
  // choices は、画質のメニューに出す選択肢。選べる画質が 2 つ以上あれば、先頭に「自動」を置く。
  choices: string[];
  // quality は、メニューで選んでいるもの。「自動」なら autoQuality。再生できないときは null。
  quality: string | null;
  // current は、今の経路を表す画質の名前。音声だけなら audioStep。再生できないときは null。
  current: string | null;
  // currentCodec は、今の経路の映像のコーデック (kyusu の経路のみ。H264 か HEVC)。
  currentCodec: string | null;
  // automatic は、画質を自動で上げ下げしてよいか (利用者が手で選んでいないか)。
  automatic: boolean;
  // lowerAvailable は、今の段階より下の段階を選べるか。手で選んだ画質が重いときに「自動」を勧めるかに使う。
  lowerAvailable: boolean;
  // networkLadder は、回線のために動かしてよい段階を高い順に並べたもの。自動で選ぶ経路より上と、デコードが追いつかなかった段階より
  // 上は除く。音声だけにしてよければ、最後に音声だけの段階を置く。手で選んでいるときは、判定にだけ使うので、すべての段階のテーブル。
  networkLadder: Step[];
  setQuality: (quality: string) => void;
  // stepDownForDecode は、デコードが追いつかないときに 1 段階下げ、新しい段階の名前を返す。
  // その段階より上へは、タブを開いている間は上げない。手で選んでいるときと、下げる段階が無いときは null。
  stepDownForDecode: () => string | null;
  // setNetworkStep は、回線のために、段階を name (networkLadder の名前) にする。手で選んでいるときは何もしない。
  setNetworkStep: (name: string) => void;
  // abandonDecode は、ブラウザの中でデコードする経路が間に合わないときに、ほかの経路 (「自動」で選ぶ経路) へ移す。
  // タブを開いている間は、ほかの画面でも、この経路を選べなくする (戻しと打ち切りを繰り返すと、毎回映像が止まるため。#1516、#2164)。
  // 今の経路がブラウザの中でデコードする経路でないか、移す先の経路が無ければ、何もせずに false を返す。
  abandonDecode: () => boolean;
  // abandonRemux は、聞いている音声をブラウザの中での詰め替えでは鳴らせないときに、kyusu の経路へ移す。画面を開いている間は、
  // 詰め替えを選べなくする。今の経路が詰め替えでないか、移す先の経路が無ければ、何もせずに false を返す。
  abandonRemux: () => boolean;
} {
  // 端末の能力は、画面を開いている間は変わらないので、最初に一度だけ確認する。
  const [capabilities] = useState(() => detectCapabilities());
  // 並べた画面 (#2925) の枚は、画質と、回線とデコードのために下げた上限を、その枚の中だけで持ち、端末やタブに残さない。
  // 何枚も並べて回線やデコードが足りなくなっても、1 つの局を見るときの画質まで下げないためである。
  const tile = usePlayerTile() !== null;
  const [requested, setRequested] = useState(() => loadQuality(browserStorage()));
  const [cap, setCap] = useState(() => (inheritCap ? loadDecodeCap() : null));
  const [networkCap, setNetworkCap] = useState(() => loadNetworkCap());
  // decodeAbandoned は、ブラウザの中でデコードする経路が間に合わず、ほかの経路へ移したか。タブの中で持ち、保存はしない。
  const [decodeAbandoned, setDecodeAbandoned] = useState(() => loadDecodeAbandoned());
  // ブラウザの中でデコードする経路 (#1516) は、どの視聴の画面でも選ばせ、使える端末では「自動」で選ぶ (#2164)。
  // 間に合わずに移したあとは選択肢から外すので、手で選んでいても「自動」で選ぶ経路 (ブラウザの中での変換) になる。
  // 詰め替えをやめたことは、番組の音声によるので、ほかの画面には引き継がない。
  const [remuxAbandoned, setRemuxAbandoned] = useState(false);
  const options = { decode: !decodeAbandoned, remux: !remuxAbandoned };
  const available = qualities(capabilities, transcoding, format, options);
  const base = chooseRoute(capabilities, transcoding, undefined, format, options);
  const manual =
    requested !== undefined && requested !== autoQuality && available.includes(requested);
  // 段階のテーブルのオリジナルは、使う経路に合わせる。「自動」では自動で選ぶ経路にし、回線のために下げてから上げ戻すときも、
  // 同じ経路に戻す。手で選んでいるときは、選んだ経路にする。
  const top = manual ? (requested === decoded ? decoded : original) : routeQuality(base);
  const rungs = ladder(available, transcoding.presets, top === decoded ? decoded : original);
  // kyusu の H.264 の段階があれば、kyusu が動いていて、端末が HLS を再生できる。音声だけの画質も、kyusu で送る。
  const audioAvailable =
    audioOnly && rungs.some((rung) => rung.name !== original && rung.name !== decoded);
  const route = manual
    ? chooseRoute(capabilities, transcoding, requested, format, options)
    : capRoute(base, minCap(cap, networkCap), rungs, { audioOnly: audioAvailable });
  const current = routeQuality(route);
  const preset =
    route.kind === 'kyusu'
      ? transcoding.presets.find((candidate) => candidate.name === route.preset)
      : undefined;
  // 回線のために動かしてよい段階は、自動で選ぶ経路の高さと、デコードの上限の低い方まで。
  const baseName = routeQuality(base);
  const ceiling = minCap(baseName === null ? null : qualityHeight(baseName), cap);
  const allowed = rungs.filter((rung) => ceiling === null || rung.height <= ceiling);
  const networkLadder: Step[] = (manual ? rungs : allowed).map((rung) => ({
    name: rung.name,
    bitrate: rung.bitrate,
  }));
  // ブラウザの中で詰め替える経路 (BS4K) は段階のテーブルに載らないので、自動で選んだ経路がそれなら、テーブルの一番上に置く。
  if (!manual && cap === null && base.kind === 'remux') {
    // 放送のビットレートは、kyusu の映像を変換しない画質と同じ。
    const videoBitrate = transcoding.presets.find(
      (candidate) => candidate.passthrough,
    )?.videoBitrate;
    networkLadder.unshift({
      name: remuxed,
      bitrate: videoBitrate === undefined ? null : videoBitrate * 1_000 + audioOnlyBitrate,
    });
  }
  if (audioAvailable && !manual) {
    networkLadder.push({ name: audioStep, bitrate: audioOnlyBitrate });
  }

  return {
    route,
    choices: available.length >= 2 ? [autoQuality, ...available] : available,
    quality: current === null ? null : manual || available.length < 2 ? current : autoQuality,
    current,
    currentCodec: preset?.codec ?? null,
    automatic: !manual,
    lowerAvailable:
      available.length >= 2 && current !== null && decodeStepDown(current, rungs) !== null,
    networkLadder,
    setQuality: (quality) => {
      setRequested(quality);
      if (!tile) {
        saveQuality(browserStorage(), quality);
      }
    },
    stepDownForDecode: () => {
      if (manual || current === null) {
        return null;
      }
      const next = decodeStepDown(current, rungs);
      if (next === null) {
        return null;
      }
      if (tile) {
        setCap((current) => (current === null ? next.height : Math.min(current, next.height)));
      } else {
        lowerDecodeCap(next.height);
        setCap(loadDecodeCap());
      }

      return next.name;
    },
    setNetworkStep: (name) => {
      if (manual) {
        return;
      }
      const height = name === audioStep ? audioOnlyHeight : qualityHeight(name);
      if (height === null) {
        return;
      }
      // 動かしてよい段階の一番上 (自動で選ぶ経路か、デコードの上限) まで上げたら、上限を外す。
      const next = ceiling !== null && height >= ceiling ? null : height;
      if (!tile) {
        saveNetworkCap(next);
      }
      setNetworkCap(next);
    },
    abandonDecode: () => {
      // 移す先は、この経路を外して自動で選ぶ経路。「自動」ではこの経路を選ぶので、base では確認できない。
      const fallback = chooseRoute(capabilities, transcoding, undefined, format, { decode: false });
      if (route.kind !== 'decode' || fallback.kind === 'unavailable') {
        return false;
      }
      if (!tile) {
        abandonDecodeInTab();
      }
      setDecodeAbandoned(true);

      return true;
    },
    abandonRemux: () => {
      const fallback = chooseRoute(capabilities, transcoding, undefined, format, { remux: false });
      if (route.kind !== 'remux' || fallback.kind === 'unavailable') {
        return false;
      }
      setRemuxAbandoned(true);

      return true;
    },
  };
}
