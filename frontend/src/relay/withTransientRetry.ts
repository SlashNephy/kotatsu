import { Observable, type FetchFunction, type GraphQLResponse } from 'relay-runtime';

import { retryDelayMs, serverConnections, type ConnectionTracker } from './connection';
import { GraphQLRequestError } from './requestError';
import { isTransientError } from './transient';

// maxRetries は、一時的な障害で送り直す回数の上限。retryDelayMs の間隔 (1 秒から倍々、30 秒まで) で、
// 合わせて 5 分ほど試す。サーバーの更新で Pod が入れ替わる間は、これで足りる。
// これを使い切っても通らなければ、本当の障害とみなして、エラーを画面に出す。
export const maxRetries = 12;

// maxMutationRetries は、mutation を送り直す回数の上限。合わせて 30〜45 秒ほど試す。
// 長く送り直すと、後から送った新しい値 (再生位置や設定) を、古い値で上書きするので、query より早くやめる。
export const maxMutationRetries = 5;

// isRetryable は、retries 回送り直した後の失敗 error を、もう一度送り直すかどうかを返す。
function isRetryable(operationKind: string, error: Error, retries: number): boolean {
  if (operationKind === 'query') {
    return retries < maxRetries && isTransientError(error);
  }

  return (
    retries < maxMutationRetries &&
    error instanceof GraphQLRequestError &&
    error.code === 'SERVER_OUTDATED'
  );
}

export type TransientRetryOptions = {
  tracker?: ConnectionTracker;
  random?: () => number;
  // online は、端末がネットワークにつながっているかを返す。既定は navigator.onLine。
  online?: () => boolean;
};

// withTransientRetry は、一時的な障害 (isTransientError) で失敗した query を、間をおいて送り直す FetchFunction を返す。
// 送り直している間、Relay からは応答を待っているように見えるので、画面は読み込み中のままで、エラーを出さない。
// 送り直している間は、tracker に通知し、ヘッダーにマークを出す。送り直して通ったら、tracker がサーバーが戻ったことを通知する。
// mutation は、同じ操作を 2 回行うおそれがあるので、SERVER_OUTDATED のほかは送り直さない。
// SERVER_OUTDATED は、サーバーの更新の途中で、まだ新しくなっていない tenban が、実行する前に返す (設計書 9.1、#2864)。
// 送り直せば、新しい tenban に届く。
// 端末がオフラインのときも送り直さない。送り直しても届かず、画面がオフラインの通知を出せないまま、読み込み中で止まるからである (#1200)。
export function withTransientRetry(
  fetchFn: FetchFunction,
  options: TransientRetryOptions = {},
): FetchFunction {
  const tracker = options.tracker ?? serverConnections;
  const random = options.random ?? Math.random;
  const online = options.online ?? (() => navigator.onLine);

  return (operation, variables, cacheConfig, uploadables) =>
    Observable.create<GraphQLResponse>((sink) => {
      // connection は、送り直し始めてから、通るか諦めるまでの間だけ持つ。
      let connection: ReturnType<ConnectionTracker['track']> | undefined;
      let timer: ReturnType<typeof setTimeout> | undefined;
      let subscription: { unsubscribe: () => void } | undefined;
      let disposed = false;
      let retries = 0;

      const start = () => {
        subscription = Observable.from(
          fetchFn(operation, variables, cacheConfig, uploadables),
        ).subscribe({
          next: (value) => {
            sink.next(value);
          },
          complete: () => {
            connection?.connected();
            connection?.release();
            sink.complete();
          },
          error: (error: Error) => {
            if (disposed) {
              return;
            }
            if (!isRetryable(operation.operationKind, error, retries) || !online()) {
              connection?.release();
              sink.error(error);

              return;
            }
            if (connection === undefined) {
              connection = tracker.track();
              connection.reconnecting();
            }
            timer = setTimeout(start, retryDelayMs(retries, random()));
            retries++;
          },
        });
      };
      start();

      return () => {
        disposed = true;
        clearTimeout(timer);
        connection?.release();
        subscription?.unsubscribe();
      };
    });
}
