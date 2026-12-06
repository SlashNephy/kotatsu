// 録画の一覧の、放送日の期間の絞り込み。入力は表示のタイムゾーン (設計書 8.1) の日付 (YYYY-MM-DD) で、
// API には日時で渡す。画面の日時と同じタイムゾーンで日を区切るので、端末のタイムゾーンによらない (#2557)。

import { fromWallClock } from '../futon/timeZone';

// broadcastRange は、from から to までの放送日 (両端を含む) を、API の since と until にする。
// until は、to の翌日の 0 時 (含まない)。空の日付は、その側を区切らない。
export function broadcastRange(from: string, to: string): { since?: string; until?: string } {
  const range: { since?: string; until?: string } = {};
  const since = zonedMidnight(from, 0);
  if (since !== null) {
    range.since = since.toISOString();
  }
  const until = zonedMidnight(to, 1);
  if (until !== null) {
    range.until = until.toISOString();
  }

  return range;
}

// zonedMidnight は、日付 (YYYY-MM-DD) の days 日後の、表示のタイムゾーンの 0 時を返す。日付でなければ null を返す。
// 夏時間で 1 日が 23 時間や 25 時間になる日があるので、24 時間を足さずに、日付を進めてから 0 時を求める。
function zonedMidnight(date: string, days: number): Date | null {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(date);
  if (match === null) {
    return null;
  }

  return new Date(
    fromWallClock(Date.UTC(Number(match[1]), Number(match[2]) - 1, Number(match[3]) + days)),
  );
}
