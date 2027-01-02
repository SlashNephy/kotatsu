// 字幕の場面の一覧 (設計書 6.6、#3277) を、番組ごとにまとめる計算。

// sceneLimit は、1 つの録画かチャンクの 1 つの種類の字幕で、字幕キーワードごとに残す場面の数の上限 (設計書 付録 A)。
const sceneLimit = 20;

type GroupedScene = {
  readonly source: string;
  readonly keyword: { readonly id: string };
  readonly recording?: { readonly id: string } | null;
  readonly timeshiftProgram?: {
    readonly startAt: string;
    readonly service: { readonly id: string };
  } | null;
};

// SceneGroup は、1 つの録画か、タイムシフトの 1 つの番組の場面。
export type SceneGroup<S> = {
  key: string;
  scenes: [S, ...S[]];
};

function groupKey(scene: GroupedScene): string | null {
  if (scene.recording != null) {
    return scene.recording.id;
  }
  if (scene.timeshiftProgram != null) {
    return `${scene.timeshiftProgram.service.id}:${scene.timeshiftProgram.startAt}`;
  }

  return null;
}

// groupScenes は、場面を録画か番組ごとにまとめる。まとまりも、その中の場面も、渡した順 (放送の新しい順) のままにする。
// 同じ時間に別の放送局で流れた場面は交互に並ぶので、隣り合わなくてもまとめる。録画も番組もない場面は再生できないので除く。
export function groupScenes<S extends GroupedScene>(scenes: readonly S[]): SceneGroup<S>[] {
  const groups = new Map<string, SceneGroup<S>>();
  for (const scene of scenes) {
    const key = groupKey(scene);
    if (key === null) {
      continue;
    }
    const group = groups.get(key);
    if (group === undefined) {
      groups.set(key, { key, scenes: [scene] });
    } else {
      group.scenes.push(scene);
    }
  }

  return [...groups.values()];
}

// scenesLimited は、録画の場面が、残す数の上限に達した字幕キーワードを含むかどうかを返す。続きの場面は残していないので、
// 先頭の分だけを出していることを示すのに使う。タイムシフトの上限は短いチャンクごとなので、番組の単位では判定しない。
export function scenesLimited(scenes: readonly GroupedScene[]): boolean {
  const counts = new Map<string, number>();
  for (const scene of scenes) {
    if (scene.recording == null) {
      continue;
    }
    const key = `${scene.keyword.id}:${scene.source}`;
    const count = (counts.get(key) ?? 0) + 1;
    if (count >= sceneLimit) {
      return true;
    }
    counts.set(key, count);
  }

  return false;
}
