import { useEffect, useEffectEvent, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';

import { startedAutoCaptions, type AutoCaption } from './AutoCaptionOverlay';
import { CaptionHistory } from './CaptionHistory';
import {
  insertRecordedCaption,
  maxCaptions,
  normalizeCaption,
  type CaptionEntry,
} from './captionHistory';
import { useDRCSReplacements } from './useDRCSReplacements';
import { watchCommentsHeight } from './WatchLayout';

// 録画、タイムシフト、ライブラリのファイルの再生で、字幕の履歴 (#450) を扱う機能の部品 (#2244)。字幕が出たときの再生位置で並べ、
// 行を押すとその位置へ移る。今出ている字幕の文は、キャプチャに書き込む (#458)。

// RecordedCaptions は、useRecordedCaptions が返す、字幕の履歴の口。
export type RecordedCaptions = {
  // onCaptionText は、プレイヤーが字幕の文を出したときに呼ぶ。
  onCaptionText: (text: string) => void;
  // currentCaption は、今出ている字幕の文。出ていなければ null。
  currentCaption: () => string | null;
  // tab は、右の欄に出す字幕の履歴のタブ。label は、行に添える時刻、onSelect は、行を押したときの移り先。
  // auto は、放送の字幕の代わりに並べる自動生成の字幕。放送の字幕を並べるなら null。lead は、一覧の先頭に置くもの。
  tab: (
    label: (entry: CaptionEntry) => string,
    onSelect: (entry: CaptionEntry) => void,
    auto: readonly CaptionEntry[] | null,
    lead?: React.ReactNode,
  ) => { value: string; label: string; content: React.ReactNode };
};

// useRecordedCaptions は、字幕の履歴を用意する。currentPosition は、字幕が出たときの再生位置を読む。
// server が false なら、字幕の外字の置き換えのテーブルをサーバーから読まない。
export function useRecordedCaptions(
  currentPosition: () => number,
  server = true,
): RecordedCaptions {
  const { t } = useTranslation();
  const [entries, setEntries] = useState<readonly CaptionEntry[]>([]);
  const current = useRef<string | null>(null);
  // 字幕の外字を置き換えるテーブルを読む (#825)。
  const drcs = useDRCSReplacements(server);

  return {
    onCaptionText: (text) => {
      const normalized = normalizeCaption(text);
      current.current = normalized === '' ? null : normalized;
      const at = currentPosition();
      setEntries((list) => insertRecordedCaption(list, at, text));
    },
    currentCaption: () => current.current,
    tab: (label, onSelect, auto, lead) => ({
      value: 'captions',
      label: t('captionHistory.tab'),
      content: (
        <CaptionHistory
          // 種類を切り替えたら作り直し、新しい字幕の行を見せ直す。
          key={auto === null ? 'broadcast' : 'auto'}
          entries={auto ?? entries}
          label={label}
          onSelect={onSelect}
          lead={lead}
          // 外字は放送の字幕にだけ出る。
          canRegisterDRCS={auto === null && drcs.canRegister}
          height={watchCommentsHeight}
        />
      ),
    }),
  };
}

// autoCaptionTickMs は、自動生成の字幕の履歴に、次の字幕を足すかを確認する間隔。
const autoCaptionTickMs = 250;

// autoCaptionEntries は、自動生成の字幕のうち、始まりから started 件目までを、履歴の行にする。放送の字幕と同じ数までにし、新しいほうを残す。
export function autoCaptionEntries(
  captions: readonly AutoCaption[],
  started: number,
): CaptionEntry[] {
  const first = Math.max(started - maxCaptions, 0);

  return captions
    .slice(first, started)
    .map((caption, index) => ({ key: first + index, at: caption.from, text: caption.text }));
}

// useAutoCaptionEntries は、自動生成の字幕のうち、再生の位置までに始まったものを、履歴の行として返す (#2835)。
// 放送の字幕と違い、全部の字幕が先に分かっているので、途中から再生しても、それまでの字幕を並べられる。
// shown でなければ、位置を追わずに null を返す。
export function useAutoCaptionEntries(
  captions: readonly AutoCaption[],
  currentPosition: () => number,
  shown: boolean,
): readonly CaptionEntry[] | null {
  const [started, setStarted] = useState(0);
  const update = useEffectEvent(() => setStarted(startedAutoCaptions(captions, currentPosition())));
  useEffect(() => {
    if (!shown) {
      return;
    }
    // 選んだ直後に、それまでの字幕を並べる。
    const first = setTimeout(() => update(), 0);
    const timer = setInterval(() => update(), autoCaptionTickMs);

    return () => {
      clearTimeout(first);
      clearInterval(timer);
    };
  }, [shown]);

  return shown ? autoCaptionEntries(captions, started) : null;
}
