// 番組表で、矢印キーでフォーカスを移す先を決める (#2560)。描画から切り離し、カラムの番組と配置だけで計算する。

import type { ColumnLayout, ProgramTime } from './layout';

// GuidePosition は、番組表の中の番組の位置。column はカラムの番号、program はカラムの中の番組の番号。
export type GuidePosition = { column: number; program: number };

// ArrowKey は、フォーカスを移すキー。
export type ArrowKey = 'ArrowUp' | 'ArrowDown' | 'ArrowLeft' | 'ArrowRight';

type Column = { programs: readonly ProgramTime[]; layout: ColumnLayout };

// isArrowKey は、キーがフォーカスを移すキーかどうかを返す。
export function isArrowKey(key: string): key is ArrowKey {
  return key === 'ArrowUp' || key === 'ArrowDown' || key === 'ArrowLeft' || key === 'ArrowRight';
}

// programAt は、カラムの番組のうち、時刻 time に放送している番組の番号を返す。番組がなければ -1 を返す。
// 終わりは、描く終わりの時刻 (ColumnLayout の ends) と比較する。終了時刻が未定の番組は、endAt が開始の直後になっているためである。
// 重なる番組があれば、先に始まるほうを返す。その時刻に番組がなければ、その後で最初に始まる番組を、それもなければ最後の番組を返す。
export function programAt(column: Column, time: number): number {
  const { programs, layout } = column;
  let next = -1;
  for (let i = 0; i < programs.length; i++) {
    const start = programs[i]!.startAt;
    if (start <= time && time < layout.ends[i]!) {
      return i;
    }
    if (start > time) {
      next = i;
      break;
    }
  }

  return next === -1 ? programs.length - 1 : next;
}

// moveFocus は、位置 from の番組から、矢印キーで移る先を返す。移る先がなければ (番組表の端)、null を返す。
// 上下は、同じカラムの前と次の番組へ移る。左右は、隣のカラムで時刻 time に放送している番組 (programAt) へ移る。
// 番組が 1 つもないカラムは飛ばす。time は、左右に続けて移っても同じ時刻をたどるよう、呼び出し側が保つ。
export function moveFocus(
  columns: readonly Column[],
  from: GuidePosition,
  time: number,
  key: ArrowKey,
): GuidePosition | null {
  if (key === 'ArrowUp' || key === 'ArrowDown') {
    const program = from.program + (key === 'ArrowUp' ? -1 : 1);
    const count = columns[from.column]?.programs.length ?? 0;

    return program >= 0 && program < count ? { column: from.column, program } : null;
  }
  const step = key === 'ArrowLeft' ? -1 : 1;
  for (let column = from.column + step; column >= 0 && column < columns.length; column += step) {
    const program = programAt(columns[column]!, time);
    if (program >= 0) {
      return { column, program };
    }
  }

  return null;
}
