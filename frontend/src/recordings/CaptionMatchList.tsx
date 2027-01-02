import { Link } from '@tanstack/react-router';

import type { HighlightKeyword } from '../futon';
import { formatDuration, type Gap } from '../yunomi/position';
import { CaptionLines } from './CaptionLines';
import { captionStartSeconds } from './captionMatches';
import type { RecordingListSearch } from './listSearch';

// CaptionMatch は、字幕の文で探したときに当たった字幕の 1 つ (tenban の RecordingCaptionMatch)。
export type CaptionMatch = {
  readonly source: string;
  readonly from: string;
  readonly text: string;
};

// CaptionMatchList は、録画の検索で当たった字幕の文と位置を並べる (#2215)。押すと、その場面から再生する。
// 録画のカードは全体が詳細へのリンクなので、リンクが入れ子にならないよう、カードの外に置く。
export function CaptionMatchList({
  recordingId,
  recordedFrom,
  gaps,
  matches,
  keywords,
  listSearch,
}: {
  recordingId: string;
  recordedFrom: string;
  gaps: readonly Gap[];
  matches: readonly CaptionMatch[];
  keywords: readonly HighlightKeyword[];
  listSearch: RecordingListSearch;
}) {
  return (
    <CaptionLines
      keywords={keywords}
      lines={matches.map((match) => {
        const seconds = captionStartSeconds(recordedFrom, gaps, match.from);

        return {
          key: `${match.source}:${match.from}`,
          position: formatDuration(seconds),
          text: match.text,
          auto: match.source === 'AUTO',
          link: (props) => (
            <Link
              {...props}
              to="/play/recording/$recordingId"
              params={{ recordingId }}
              search={{ t: seconds }}
              // 再生の画面の「戻る」でも、同じ絞り込みの一覧に戻す (#2146)。
              state={{ recordingsSearch: listSearch }}
            />
          ),
        };
      })}
    />
  );
}
