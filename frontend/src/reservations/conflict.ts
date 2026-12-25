// 競合の比較の画面 (#2568、設計書 4.5) で使う計算。

// Draft は、保存する前の、予約 1 件への変更。saved は、優先度を変える前の、保存してある優先度。
// 一部だけ保存できたときは、保存できた予約の priority と saved が同じになる (withSaved)。
export type Draft = {
  readonly priority?: number;
  readonly saved?: number;
  readonly disabled?: boolean;
};

// Drafts は、予約の ID ごとの、保存する前の変更。
export type Drafts = Readonly<Record<string, Draft>>;

// ConflictChange は、試算のクエリに渡す変更 (ReservationConflictChange)。
export type ConflictChange = { reservation: string; priority?: number; enabled?: boolean };

// withPriority は、予約 id の優先度を priority にした下書きを返す。shown は、いま画面に出している優先度で、
// 優先度の下書きがなければ保存してある値と同じなので、それを下書きに持たせる。保存してある値に戻したら、優先度の変更を外す。
export function withPriority(drafts: Drafts, id: string, priority: number, shown: number): Drafts {
  const { priority: _, saved, ...rest } = drafts[id] ?? {};
  const original = saved ?? shown;

  return replace(drafts, id, priority === original ? rest : { ...rest, priority, saved: original });
}

// withDisabled は、予約 id を無効にするかどうかを変えた下書きを返す。
export function withDisabled(drafts: Drafts, id: string, disabled: boolean): Drafts {
  const { disabled: _, ...rest } = drafts[id] ?? {};

  return replace(drafts, id, disabled ? { ...rest, disabled: true } : rest);
}

// withSaved は、予約 ids の優先度を保存できたことを、下書きに反映する。保存した優先度を元の値にするので、保存する前の優先度に戻すと、
// 戻す変更が下書きに残る。試算に渡す変更は変わらない。
export function withSaved(drafts: Drafts, ids: readonly string[]): Drafts {
  return Object.fromEntries(
    Object.entries(drafts).map(([id, draft]) => [
      id,
      ids.includes(id) && draft.priority !== undefined
        ? { ...draft, saved: draft.priority }
        : draft,
    ]),
  );
}

// unsavedPriority は、下書きのうち、これから保存する優先度を返す。優先度を変えていないか、保存済みか、予約を無効にするなら undefined。
export function unsavedPriority(draft: Draft | undefined): number | undefined {
  return draft === undefined || draft.disabled === true || draft.priority === draft.saved
    ? undefined
    : draft.priority;
}

// hasUnsaved は、まだ保存していない変更があるかどうかを返す。
export function hasUnsaved(drafts: Drafts): boolean {
  return Object.values(drafts).some(
    (draft) => draft.disabled === true || unsavedPriority(draft) !== undefined,
  );
}

function replace(drafts: Drafts, id: string, draft: Draft): Drafts {
  const { [id]: _, ...others } = drafts;

  return Object.keys(draft).length === 0 ? others : { ...others, [id]: draft };
}

// toChanges は、下書きを試算のクエリに渡す変更にする。同じ下書きからは同じ変数を作るよう、予約の ID の順に並べる。
export function toChanges(drafts: Drafts): ConflictChange[] {
  return Object.keys(drafts)
    .sort()
    .map((id) => {
      const draft = drafts[id] ?? {};

      return {
        reservation: id,
        ...(draft.priority !== undefined ? { priority: draft.priority } : {}),
        ...(draft.disabled === true ? { enabled: false } : {}),
      };
    });
}

// Span は、時刻 (ミリ秒) の区間 [start, end)。
export type Span = { readonly start: number; readonly end: number };

const quarter = 15 * 60_000;

// axisOf は、spans をすべて含み、15 分の区切りに広げた区間を返す。spans が空なら null。
export function axisOf(spans: readonly Span[]): Span | null {
  if (spans.length === 0) {
    return null;
  }
  const start = Math.min(...spans.map((s) => s.start));
  const end = Math.max(...spans.map((s) => s.end));

  return {
    start: Math.floor(start / quarter) * quarter,
    end: Math.max(
      Math.ceil(end / quarter) * quarter,
      Math.floor(start / quarter) * quarter + quarter,
    ),
  };
}

// ticksOf は、axis の中の区切りの時刻を返す。区切りが多すぎないよう、1 時間までの区間では 15 分ごと、4 時間までは 30 分ごと、
// それより長い区間では 1 時間ごとにする。
export function ticksOf(axis: Span): number[] {
  const step =
    axis.end - axis.start > 4 * 3_600_000
      ? 3_600_000
      : axis.end - axis.start > 3_600_000
        ? 30 * 60_000
        : quarter;
  const ticks: number[] = [];
  for (let t = Math.ceil(axis.start / step) * step; t <= axis.end; t += step) {
    ticks.push(t);
  }

  return ticks;
}

// position は、axis の中で span が占める位置を、左端と幅の百分率で返す。axis の外は切る。
export function position(axis: Span, span: Span): { left: number; width: number } {
  const length = axis.end - axis.start;
  const start = Math.min(Math.max(span.start, axis.start), axis.end);
  const end = Math.min(Math.max(span.end, axis.start), axis.end);

  return { left: ((start - axis.start) / length) * 100, width: ((end - start) / length) * 100 };
}

// cutParts は、録画したい区間 full のうち、録画する予定の区間 planned から外れる部分 (削られる部分) を返す。
export function cutParts(full: Span, planned: Span): Span[] {
  const parts: Span[] = [];
  if (planned.start > full.start) {
    parts.push({ start: full.start, end: Math.min(planned.start, full.end) });
  }
  if (planned.end < full.end) {
    parts.push({ start: Math.max(planned.end, full.start), end: full.end });
  }

  return parts.filter((p) => p.end > p.start);
}

// stackRows は、同じ行 (チューナー) に置く区間を重ならないよう縦にずらし、区間ごとの位置の番号と、位置の数を返す。
// 同じチャンネルで 1 本のチューナーを共有する予約は、時間が重なっても同じチューナーに置かれる。
export function stackRows(spans: readonly Span[]): { rows: number[]; count: number } {
  const order = spans
    .map((_, i) => i)
    .sort((a, b) => (spans[a]?.start ?? 0) - (spans[b]?.start ?? 0));
  const ends: number[] = [];
  const rows: number[] = spans.map(() => 0);
  for (const i of order) {
    const span = spans[i];
    if (span === undefined) {
      continue;
    }
    let row = ends.findIndex((end) => end <= span.start);
    if (row === -1) {
      row = ends.length;
      ends.push(span.end);
    } else {
      ends[row] = span.end;
    }
    rows[i] = row;
  }

  return { rows, count: Math.max(ends.length, 1) };
}

// severity は、割り当ての状態の悪さ。録画が欠ける見込みが大きいほど大きい。
export function severity(state: string): number {
  return state === 'CONFLICT' ? 2 : state === 'PARTIAL' ? 1 : 0;
}
