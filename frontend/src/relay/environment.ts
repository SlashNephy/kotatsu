import { createClient, type RequestParams } from 'graphql-sse';
import {
  Environment,
  Network,
  Observable,
  RecordSource,
  Store,
  type FetchFunction,
  type GraphQLResponse,
  type SubscribeFunction,
} from 'relay-runtime';

import { notifyClientOutdated } from './clientOutdated';
import { retryDelayMs, serverConnections } from './connection';
import { GraphQLRequestError } from './requestError';
import { isTransientStatus } from './transient';
import { withTransientRetry } from './withTransientRetry';

export { GraphQLRequestError } from './requestError';

// GraphQL のエンドポイント (設計書 9.1)。tenban と同じオリジンに置く。
const endpoint = '/internal/graphql';

// isUnauthenticated は、ログインしていないために拒否されたエラーかどうかを返す。
export function isUnauthenticated(error: unknown): boolean {
  return error instanceof GraphQLRequestError && error.code === 'UNAUTHENTICATED';
}

// GraphQLErrorDetails は、GraphQL のエラーの extensions のうち、画面が使うもの。
export type GraphQLErrorDetails = {
  // code は、エラーの種類 (REAUTHENTICATION_REQUIRED、BAD_USER_INPUT など)。
  code: string | undefined;
  // reason は、パスワードの規定に当たったときの理由 (too_weak など)。
  reason: string | undefined;
  // invalidKeywords は、条件のキーワードの行の誤り (#2545)。list は一覧の名前、index は送った行の中の位置。
  invalidKeywords: InvalidKeyword[];
};

// InvalidKeyword は、条件のキーワードの行の誤り (#2545)。
export type InvalidKeyword = {
  list: 'keywords' | 'excludeKeywords' | 'captionKeywords';
  index: number;
  reason: string;
};

type RelaySourceError = {
  source?: {
    errors?:
      | { extensions?: { code?: unknown; reason?: unknown; invalidKeywords?: unknown } }[]
      | null;
  };
};

// invalidKeywordsOf は、extensions.invalidKeywords を読む。形の違う項目は破棄する。
function invalidKeywordsOf(value: unknown): InvalidKeyword[] {
  if (!Array.isArray(value)) {
    return [];
  }

  return value.flatMap((item: unknown) => {
    const entry = item as { list?: unknown; index?: unknown; reason?: unknown } | null;
    const list = entry?.list;
    if (
      (list !== 'keywords' && list !== 'excludeKeywords' && list !== 'captionKeywords') ||
      typeof entry?.index !== 'number' ||
      typeof entry.reason !== 'string'
    ) {
      return [];
    }

    return [{ list, index: entry.index, reason: entry.reason }];
  });
}

// graphQLErrorDetails は、query や mutation が失敗したエラーから、最初の GraphQL のエラーの extensions を取り出す。
// Relay は、data のない応答を、source.errors に GraphQL のエラーを持つ Error にして投げる。
export function graphQLErrorDetails(error: unknown): GraphQLErrorDetails {
  if (error instanceof GraphQLRequestError) {
    return { code: error.code, reason: undefined, invalidKeywords: [] };
  }
  const extensions = (error as RelaySourceError | null)?.source?.errors?.[0]?.extensions;
  const text = (value: unknown) => (typeof value === 'string' ? value : undefined);

  return {
    code: text(extensions?.code),
    reason: text(extensions?.reason),
    invalidKeywords: invalidKeywordsOf(extensions?.invalidKeywords),
  };
}

type ErrorBody = {
  errors?: { message?: string; extensions?: { code?: string } }[];
};

// isJSONResponse は、応答が JSON かどうかを返す。
function isJSONResponse(response: Response): boolean {
  return (response.headers.get('Content-Type') ?? '').startsWith('application/json');
}

// requestErrorOf は、GraphQL の処理に入る前に拒否された応答 (401 など) や、JSON でない応答を、エラーコードを持つ GraphQLRequestError にする。
// 画面のバージョンが古くて拒否されたとき (CLIENT_OUTDATED) は、再読み込みするよう通知する (#2864)。
async function requestErrorOf(response: Response): Promise<GraphQLRequestError> {
  if (!isJSONResponse(response)) {
    return new GraphQLRequestError(
      `unexpected response (HTTP ${response.status})`,
      response.status,
      undefined,
    );
  }
  const body = (await response.json()) as ErrorBody;
  const first = body.errors?.[0];
  if (first?.extensions?.code === 'CLIENT_OUTDATED') {
    notifyClientOutdated();
  }

  return new GraphQLRequestError(
    first?.message ?? `HTTP ${response.status}`,
    response.status,
    first?.extensions?.code,
  );
}

// unavailableStatus は、DB が止まっていて答えられなかった query のエラーに付けるステータス。
const unavailableStatus = 503;

// fetchQuery は、query と mutation の ID (documentId) を、POST の JSON で送る。サーバーは本文を受け付けない (設計書 9.1、#2864)。
// tenban は、CSRF を防ぐため、GET と JSON でない POST を受け付けない (設計書 9.5)。
// GraphQL の処理の中で起きたエラーは 200 で返り、Relay がエラーとして扱う。
// それより前に拒否されたもの (401 など) と、JSON でない応答は、エラーコードを持つ GraphQLRequestError にする。
// DB が止まっていて答えられなかった query (UNAVAILABLE) も、200 で返るが、503 の GraphQLRequestError にする (#2814)。
// リバースプロキシが返す 503 と同じく、withTransientRetry が送り直し、ErrorBoundary がサーバーが戻ったときに読み直す。
export const fetchQuery: FetchFunction = async (
  operation,
  variables,
  _cacheConfig,
  _uploadables,
) => {
  const response = await fetch(endpoint, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
    body: JSON.stringify({ documentId: operation.id, variables }),
  });
  if (!response.ok || !isJSONResponse(response)) {
    throw await requestErrorOf(response);
  }

  const body = (await response.json()) as GraphQLResponse;
  if (operation.operationKind === 'query') {
    const unavailable = (body as ErrorBody).errors?.find(
      (error) => error.extensions?.code === 'UNAVAILABLE',
    );
    if (unavailable !== undefined) {
      throw new GraphQLRequestError(
        unavailable.message ?? 'unavailable',
        unavailableStatus,
        'UNAVAILABLE',
      );
    }
  }

  return body;
};

// subscribe は、subscription を graphql-sse で受け取る。tenban は、同じエンドポイントで SSE を返す。
// 接続が切れたら、上限なしにつなぎ直す。graphql-sse の既定 (5 回、約 30 秒) で諦めると、
// サーバーの再起動などの後、ページを読み込み直すまで変更が届かなくなるため (#503)。
// サーバーが購読を終えたとき (complete) も、切れたものとしてつなぎ直す (#2488)。
// tenban は、止まるときや、セッションを確認し直して切るときに、購読を complete で終える。
// graphql-sse は、complete で終えた購読をつなぎ直さないので、ここで購読し直す。
// つなぎ直している間は、serverConnections に通知し、ヘッダーにマークを出す。
// ただし、401 のように、つなぎ直しても変わらない応答が返ったら打ち切り、GraphQLRequestError で終える (#2338)。
// graphql-sse は、失敗した応答をすべてつなぎ直すので、fetchFn で応答を見て、次のつなぎ直しの前に retry で止める。
// 応答から作ったエラーを入れておく変数を subscription ごとに分けるため、クライアントも subscription ごとに作る。
export const subscribe = ((operation, variables) =>
  Observable.create<GraphQLResponse>((sink) => {
    const connection = serverConnections.track();
    // fatal は、つなぎ直しても変わらない応答から作ったエラー。
    let fatal: GraphQLRequestError | undefined;
    // disposed は、画面が購読をやめたかどうか。やめた後に届いた complete では、購読し直さない。
    let disposed = false;
    // restarts は、complete で終わってから続けて購読し直した回数。値が届いたら 0 に戻す。
    let restarts = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let dispose: (() => void) | undefined;
    const client = createClient({
      url: endpoint,
      credentials: 'same-origin',
      retryAttempts: Infinity,
      fetchFn: async (input: RequestInfo | URL, init?: RequestInit) => {
        const response = await fetch(input, init);
        if (!response.ok && !isTransientStatus(response.status)) {
          fatal = await requestErrorOf(response.clone()).catch(
            () => new GraphQLRequestError(`HTTP ${response.status}`, response.status, undefined),
          );
        }

        return response;
      },
      // graphql-sse は、retry が投げたエラーを、つなぎ直さずに subscription のエラーにする。
      retry: async (retries) => {
        if (fatal !== undefined) {
          throw fatal;
        }
        await new Promise((resolve) => setTimeout(resolve, retryDelayMs(retries, Math.random())));
      },
    });
    const start = () => {
      dispose = client.subscribe(
        // graphql-sse は、渡したものをそのまま JSON で送る。サーバーは query のあるリクエストを拒否するので、query を渡さない。
        { documentId: operation.id, variables } as unknown as RequestParams,
        {
          next: (value) => {
            restarts = 0;
            sink.next(value as GraphQLResponse);
          },
          error: (error) => {
            sink.error(error instanceof Error ? error : new Error(String(error)));
          },
          complete: () => {
            if (disposed) {
              return;
            }
            connection.reconnecting();
            timer = setTimeout(start, retryDelayMs(restarts, Math.random()));
            restarts++;
          },
        },
        {
          connecting: (reconnecting) => {
            if (reconnecting) {
              connection.reconnecting();
            }
          },
          connected: () => connection.connected(),
        },
      );
    };
    start();

    return () => {
      disposed = true;
      clearTimeout(timer);
      connection.release();
      dispose?.();
    };
  })) satisfies SubscribeFunction;

export function createEnvironment(): Environment {
  return new Environment({
    network: Network.create(withTransientRetry(fetchQuery), subscribe),
    store: new Store(new RecordSource()),
  });
}
