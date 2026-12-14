// eventRelay は、ライブ視聴で、イベントリレーの引き継ぎ先へ切り替えるかを決める (設計書 7.1、#2791)。

// relayWaitMs は、見ていた番組が終わってから、引き継ぎ先の番組が EPG に出るのを待つ時間 (付録A)。
// 引き継ぎ先の番組は、移った時点で初めて EPG に出ることがある。過ぎたら、追いかけるのをやめる。
export const relayWaitMs = 10 * 60_000;

// RelayTarget は、イベントリレーの引き継ぎ先。program は、引き継ぎ先の番組。まだ EPG になければ null。
export type RelayTarget = {
  readonly service: { readonly id: string; readonly name: string; readonly streamUrl: string };
  readonly program: { readonly startAt: string } | null | undefined;
};

// RelayProgram は、引き継ぎ先を持ちうる、見ているサービスの番組。
export type RelayProgram = {
  readonly id: string;
  readonly startAt: string;
  readonly endAt: string;
  readonly endUndecided: boolean;
  readonly relayedTo: readonly RelayTarget[];
};

// RelayDecision は、引き継ぎ先への切り替えの判断。
//   - follow: 引き継ぎ先の番組が始まっているので、切り替える。
//   - wait: 見ていた番組は終わったが、引き継ぎ先の番組がまだ EPG にないか、始まっていない。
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

// decideRelay は、見ていた番組 (watched) のうち、時刻 clock までに終わって引き継ぎ先を持つものについて、切り替えの判断を返す。
// 判断を済ませた番組 (handled) と、終わってから relayWaitMs を過ぎた番組は除く。どれもなければ null。
// 引き継ぎ先が複数あれば、上流の並びで、番組が始まっている最初の引き継ぎ先に切り替える。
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

// probeTimeoutMs は、引き継ぎ先を受信できるかを確認するときに、最初のデータを待つ時間の上限。
// EDCB では、チューナーを開いてから TS を受け取れるまでに、数秒かかることがある。
export const probeTimeoutMs = 15_000;

// probeStream は、ライブの配信 url を開き、最初のデータが届くかで、そのサービスを受信できるかを確認する。
// 確認したら閉じて、チューナーを放す。チューナーに空きがなければ、tenban は 503 を返す。
// signal で止めたら、受信できないものとして返す。
export async function probeStream(
  url: string,
  fetcher: typeof fetch = fetch,
  signal?: AbortSignal,
): Promise<boolean> {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), probeTimeoutMs);
  const stop = () => controller.abort();
  signal?.addEventListener('abort', stop);
  try {
    const response = await fetcher(url, { signal: controller.signal });
    if (!response.ok || response.body === null) {
      return false;
    }
    const { done } = await response.body.getReader().read();

    return !done;
  } catch {
    return false;
  } finally {
    clearTimeout(timer);
    signal?.removeEventListener('abort', stop);
    controller.abort();
  }
}
