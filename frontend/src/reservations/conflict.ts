// 競合の比較の画面 (#2568、設計書 4.5) で使う計算。

// Draft は、保存する前の、予約 1 件への変更。saved は、優先度を変える前の、保存してある優先度。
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

// withoutPriorities は、予約 ids の優先度の変更を外した下書きを返す。一部だけ保存できたときに、保存できた変更を外すのに使う。
export function withoutPriorities(drafts: Drafts, ids: readonly string[]): Drafts {
  return ids.reduce((rest, id) => {
    const { priority: _, saved: __, ...others } = rest[id] ?? {};

    return replace(rest, id, others);
  }, drafts);
}

// withoutDrafts は、予約 ids への変更をすべて外した下書きを返す。
export function withoutDrafts(drafts: Drafts, ids: readonly string[]): Drafts {
  return ids.reduce((rest, id) => replace(rest, id, {}), drafts);
}

// hasDrafts は、まだ保存していない変更があるかどうかを返す。
export function hasDrafts(drafts: Drafts): boolean {
  return Object.keys(drafts).length > 0;
}

// Ranked は、優先度を比較する予約 1 件。saved は、保存してある優先度。
export type Ranked = { readonly id: string; readonly saved: number; readonly recording: boolean };

// minPriority と maxPriority は、予約の優先度の範囲 (設計書 4.7)。
const minPriority = -10;
const maxPriority = 10;

// withPreferred は、予約 id の優先度を、entries のほかの予約のどれよりも高くした下書きを返す (設計書 4.5)。
// 既に最も高ければ、drafts をそのまま返す。ほかの予約が上限にあるときは、その予約の順を保ったまま、要る分だけ下げる。
// 録画中の予約はチューナーを譲らず、無効にした予約は割り当てないので、どちらとも比較しない。
export function withPreferred(drafts: Drafts, entries: readonly Ranked[], id: string): Drafts {
  const target = entries.find((entry) => entry.id === id);
  if (target === undefined) {
    return drafts;
  }
  const priorityOf = (entry: Ranked) => drafts[entry.id]?.priority ?? entry.saved;
  const rivals = entries.filter(
    (entry) => entry.id !== id && !entry.recording && drafts[entry.id]?.disabled !== true,
  );
  const highest = Math.max(...rivals.map(priorityOf));
  if (priorityOf(target) > highest) {
    return drafts;
  }

  let next = withPriority(drafts, id, Math.min(highest + 1, maxPriority), target.saved);
  // 上限の予約があれば、優先度の高い順に 1 つ下の空きへ詰める。空きに収まったら、それより低い予約は変えない。
  let limit = maxPriority - 1;
  for (const priority of [...new Set(rivals.map(priorityOf))].sort((a, b) => b - a)) {
    const lowered = Math.max(Math.min(priority, limit), minPriority);
    limit = lowered - 1;
    if (lowered === priority) {
      continue;
    }
    for (const rival of rivals.filter((entry) => priorityOf(entry) === priority)) {
      next = withPriority(next, rival.id, lowered, rival.saved);
    }
  }

  return next;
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

// tickSteps は、時間軸の区切りの間隔の候補。
const tickSteps = [quarter, 2 * quarter, 4 * quarter, 12 * quarter, 24 * quarter];

// ticksOf は、axis の中の区切りの時刻を返す。狭い画面でも時刻の文字が重ならないよう、6 つまでに分かれる間隔にする。
export function ticksOf(axis: Span): number[] {
  const length = axis.end - axis.start;
  const step = tickSteps.find((candidate) => length / candidate <= 6) ?? 96 * quarter;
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

// overlapPeak は、target の中で spans が最も多く重なる時間帯と、そこで重なる区間の番号を返す。同じ数なら、早い時間帯を返す。
export function overlapPeak(
  target: Span,
  spans: readonly Span[],
): { span: Span; members: number[] } {
  const inside = spans
    .flatMap((span) => [span.start, span.end])
    .filter((time) => time > target.start && time < target.end);
  const edges = [...new Set([target.start, ...inside, target.end])].sort((a, b) => a - b);
  let peak: { span: Span; members: number[] } = { span: target, members: [] };
  for (const [i, start] of edges.slice(0, -1).entries()) {
    const end = edges[i + 1] ?? target.end;
    const members = spans.flatMap((span, n) => (span.start < end && start < span.end ? [n] : []));
    if (members.length > peak.members.length) {
      peak = { span: { start, end }, members };
    }
  }

  return peak;
}
