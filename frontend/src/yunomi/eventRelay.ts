// eventRelay は、ライブ視聴で、イベントリレーに追従してリレー先へ切り替えるかを決める (設計書 7.1、#2791)。

// relayWaitMs は、見ていた番組が終わってから、リレー先の番組が EPG に出るのを待つ時間 (付録A)。
// リレー先の番組は、移った時点で初めて EPG に出ることがある。過ぎたら、追いかけるのをやめる。
export const relayWaitMs = 10 * 60_000;

// RelayTarget は、リレー先。program は、リレー先の番組。まだ EPG になければ null。
export type RelayTarget = {
  readonly service: { readonly id: string; readonly name: string };
  readonly program: { readonly id: string; readonly startAt: string } | null | undefined;
};

// RelayProgram は、リレー先を持ちうる、見ているサービスの番組。
export type RelayProgram = {
  readonly id: string;
  readonly startAt: string;
  readonly endAt: string;
  readonly endUndecided: boolean;
  readonly relayedTo: readonly RelayTarget[];
};

// RelayDecision は、リレー先への切り替えの判断。
//   - follow: リレー先の番組が始まっているので、切り替える。
//   - wait: 見ていた番組は終わったが、リレー先の番組がまだ EPG にないか、始まっていない。
export type RelayDecision =
  | { readonly kind: 'follow'; readonly programId: string; readonly target: RelayTarget }
  | { readonly kind: 'wait'; readonly programId: string; readonly target: RelayTarget };

// watchedPrograms は、時刻 clock (Unix ミリ秒) に放送している番組の ID を返す。
// 見ていた番組だけを追いかけ、終わった後に開いた画面では切り替えないよう、見ていた番組を保存しておくのに使う。
export function watchedPrograms(programs: readonly RelayProgram[], clock: number): string[] {
  return programs
    .filter(
      (program) =>
        Date.parse(program.startAt) <= clock &&
        (program.endUndecided || clock < Date.parse(program.endAt)),
    )
    .map((program) => program.id);
}

// decideRelay は、見ていた番組 (watched) のうち、時刻 clock までに終わってリレー先を持つものについて、切り替えの判断を返す。
// 判断を済ませた番組 (handled) と、終わってから relayWaitMs を過ぎた番組は除く。どれもなければ null。
// リレー先が複数あれば、上流の並びで、番組が始まっている最初のリレー先に切り替える。
export function decideRelay(
  programs: readonly RelayProgram[],
  watched: ReadonlySet<string>,
  handled: ReadonlySet<string>,
  clock: number,
): RelayDecision | null {
  for (const program of programs) {
    if (
      !watched.has(program.id) ||
      handled.has(program.id) ||
      program.endUndecided ||
      program.relayedTo.length === 0
    ) {
      continue;
    }
    const end = Date.parse(program.endAt);
    if (clock < end || clock - end > relayWaitMs) {
      continue;
    }
    const started = program.relayedTo.find(
      (target) => target.program != null && Date.parse(target.program.startAt) <= clock,
    );
    if (started !== undefined) {
      return { kind: 'follow', programId: program.id, target: started };
    }
    const [first] = program.relayedTo;
    if (first !== undefined) {
      return { kind: 'wait', programId: program.id, target: first };
    }
  }

  return null;
}

// awaitsRelay は、番組 programId が終わっても、時刻 clock (Unix ミリ秒) に、続きを放送するリレー先へ移るのを待っているかを返す。
export function awaitsRelay(
  programs: readonly RelayProgram[],
  programId: string,
  clock: number,
): boolean {
  return programs.some(
    (program) =>
      program.id === programId &&
      program.relayedTo.length > 0 &&
      (program.endUndecided || clock - Date.parse(program.endAt) <= relayWaitMs),
  );
}

// relayStartTimeoutMs は、リレー先へ移ってから、再生が始まるのを待つ時間の上限 (付録A)。過ぎたら元のサービスへ戻る。
// EDCB では、チューナーを開いてから TS を受け取れるまでに、数秒かかることがある。
export const relayStartTimeoutMs = 15_000;
