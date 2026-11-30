// ライブ視聴と録画の再生が切れたときの、つなぎ直す間隔と、切れた理由の判断 (設計書 7.2)。

// immediateRetryCooldownMs は、通知を出さずにすぐつなぎ直してから、次にまたすぐつなぎ直せるまでの時間 (#1083)。
// つないではすぐ切れる、を繰り返すときは、通知を出して間隔を延ばすほうに回す。
const immediateRetryCooldownMs = 30_000;

// canRetryImmediately は、前にすぐつなぎ直した時刻 (lastAt、なければ null) から、今 (now) すぐつなぎ直してよいかを返す。
export function canRetryImmediately(lastAt: number | null, now: number): boolean {
  return lastAt === null || now - lastAt >= immediateRetryCooldownMs;
}

// reconnectDelays は、つなぎ直すまでの秒。5、10、20、40 秒と延ばし、その後は 60 秒ごとに試す。
const reconnectDelays = [5, 10, 20, 40, 60];

// reconnectDelay は、attempt 回目 (0 から) につなぎ直すまでの秒を返す。
export function reconnectDelay(attempt: number): number {
  return reconnectDelays[Math.min(Math.max(attempt, 0), reconnectDelays.length - 1)]!;
}

// recentRecordingWindowMs は、視聴が切れた前後で、録画が始まったとみなす時間の幅。
// 録画は開始の少し前にチューナーを確保するので、切れた時刻の前後に幅を持たせる。
const recentRecordingWindowMs = 3 * 60_000;

// RecordingInProgress は、録画中の録画。
export type RecordingInProgress = { name: string; recordedFrom: string };

// recordingsThatTookTuner は、視聴が切れた時刻 (disconnectedAt) の前後に始まった録画を返す。
// 録画は視聴より高い優先度でチューナーを確保するので、そのときに始まった録画が、チューナーを奪ったとみなす。
export function recordingsThatTookTuner<T extends RecordingInProgress>(
  recordings: readonly T[],
  disconnectedAt: number,
): T[] {
  return recordings.filter(
    (recording) =>
      Math.abs(Date.parse(recording.recordedFrom) - disconnectedAt) <= recentRecordingWindowMs,
  );
}

// endedEarlyMarginSec は、録画の配信が終わったときに、受け取った映像の終わりが録画の終わりからこれより手前なら、途中で切れたとみなす秒。
const endedEarlyMarginSec = 10;

// endedEarly は、録画の配信が終わったとき、受け取った映像の終わり (bufferedEnd、録画の始まりからの秒) が、
// 録画の長さ (duration) に届いていなければ、途中で切れたとみなす (#1083)。tenban を止めると、配信はきれいに終わるので、
// 終わりまで流したのか、途中で切れたのかを、受け取った位置で見分ける。
export function endedEarly(bufferedEnd: number, duration: number): boolean {
  return bufferedEnd < duration - endedEarlyMarginSec;
}

// playableTailSeconds は、ブラウザの中で変換する録画を、終わりからこれより近い位置から読み始めないための秒 (#1576)。
// 終わりの直前から読むと、届く TS に MPEG-2 のフレームが 1 つもなく、変換のプレイヤーがエラー (no MPEG-2 pictures) を出す。
// CM の区間が録画の終わりまで続くと、CM を飛ばした先がそこになる。放送の GOP は 0.5 秒ほどなので、その数倍を残す。
export const playableTailSeconds = 2;

// playableStart は、録画の長さ duration (秒) のうち、位置 seconds から読み始めるとき、映像が入るよう、
// 終わりから playableTailSeconds より近ければ、その手前から読む位置を返す。
export function playableStart(seconds: number, duration: number): number {
  return Math.max(Math.min(seconds, duration - playableTailSeconds), 0);
}

// brokenMediaSkipSeconds は、映像の要素が復号に失敗して止まったとき、読み直す位置を進める秒。放送の I フレームの間隔 (約 0.5 秒) にし、
// 位置の手前の I フレームから流す配信で、次の I フレームから流させる。飛ばす映像と音声をなるべく短くするため、1 回では I フレーム 1 つ分だけ進める。
export const brokenMediaSkipSeconds = 0.5;

// brokenMediaMaxAttempts は、飛び越えた先でまた止まったときに、さらに進めて読み直す回数の上限。
// ブラウザは再生している位置より先 (1 秒ほどまで) の音声を復号に渡したときに失敗するので、止まった位置から I フレーム 1 つ分進めても、
// まだ壊れた所の手前から流すことがある。そのときは飛び越えた先から、さらに I フレーム 1 つ分ずつ進める。上限は合わせて 3 秒分にする。
export const brokenMediaMaxAttempts = 6;

// BrokenMediaSkip は、同じ壊れた所を続けて飛び越えたもの。from は最初に止まった位置、to は最後に飛び越えた先の位置、
// attempts は飛び越えた回数。
export type BrokenMediaSkip = { from: number; to: number; attempts: number };

// skipBrokenMedia は、映像の要素が復号に失敗して止まったときに、壊れた所を飛び越えて読み直す位置を返す。
// last は、前に飛び越えたもの。止まった位置が last の最初に止まった位置から飛び越えた先までの間なら、同じ壊れた所の手前から
// 流しているので、前に飛び越えた先から進める。続けて brokenMediaMaxAttempts 回飛び越えても止まり続けるなら、null を返す。
// 間の外 (先へ進んだ所や、戻るシークをした先) で止まったなら、別の壊れた所なので、止まった位置から進める。
// 飛び越えるたびに位置は進むので、30 秒に 1 回の制限 (canRetryImmediately) は掛けない。録り直しの切れ目が続いても止めないためである。
export function skipBrokenMedia(
  position: number,
  last: BrokenMediaSkip | null,
): BrokenMediaSkip | null {
  if (last === null || position < last.from || position > last.to) {
    return { from: position, to: position + brokenMediaSkipSeconds, attempts: 1 };
  }
  if (last.attempts >= brokenMediaMaxAttempts) {
    return null;
  }

  return { from: last.from, to: last.to + brokenMediaSkipSeconds, attempts: last.attempts + 1 };
}
