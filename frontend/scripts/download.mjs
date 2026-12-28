// ビルドに使うファイルを、外部のサーバーから取得する。
// 本番のイメージのビルド (Dockerfile) でも動くよう、Node.js の標準の機能だけを使う。
import { setTimeout as sleep } from 'node:timers/promises';

// 取得をやり直すまでの時間 (ミリ秒)。CI では同じアドレスから続けて取得するので、回数の制限 (429) に掛かることがある。
const retryDelays = [2_000, 5_000, 15_000, 30_000];
// サーバーが Retry-After で長い時間を返しても、CI の時間を使い切らないよう、これより長くは待たない。
const maxRetryDelay = 60_000;

const retryable = (status) => status === 408 || status === 429 || status >= 500;

// reasonOf は、失敗の理由を返す。複数のアドレスにつなげなかったエラーは本文が空なので、アドレスごとの理由を並べる。
const reasonOf = (error) => {
  if (error instanceof AggregateError) {
    return error.errors.map(reasonOf).join(', ');
  }

  return error instanceof Error ? error.message : String(error);
};

// download は、url のファイルを取得する。届かないか、サーバーが一時的なエラーを返したら、時間を空けてやり直す。
// 見つからない (404) など、やり直しても変わらないときは、すぐに失敗する。
export async function download(url) {
  for (let attempt = 0; ; attempt++) {
    let reason;
    let delay = retryDelays[attempt];
    try {
      const response = await fetch(url);
      if (response.ok) {
        return Buffer.from(await response.arrayBuffer());
      }
      reason = `${response.status} ${response.statusText}`;
      if (!retryable(response.status)) {
        delay = undefined;
      }
      const retryAfter = Number(response.headers.get('Retry-After'));
      if (delay !== undefined && retryAfter > 0) {
        delay = Math.min(Math.max(delay, retryAfter * 1_000), maxRetryDelay);
      }
    } catch (error) {
      // fetch のエラーの本文は「fetch failed」だけなので、接続できなかった理由は cause から取る。
      reason = reasonOf(
        error instanceof Error && error.cause instanceof Error ? error.cause : error,
      );
    }
    if (delay === undefined) {
      throw new Error(`failed to download ${url}: ${reason}`);
    }
    console.warn(`failed to download ${url}: ${reason}; retrying in ${delay / 1_000}s`);
    await sleep(delay);
  }
}
