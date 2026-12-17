import {
  Observable,
  type FetchFunction,
  type GraphQLResponse,
  type RequestParameters,
} from 'relay-runtime';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { createConnectionTracker } from './connection';
import { GraphQLRequestError } from './requestError';
import { maxMutationRetries, maxRetries, withTransientRetry } from './withTransientRetry';

function operation(operationKind: 'query' | 'mutation'): RequestParameters {
  return { text: '', name: 'test', operationKind } as RequestParameters;
}

const ok: GraphQLResponse = { data: { viewer: null } };
const unavailable = () => new GraphQLRequestError('unexpected response (HTTP 503)', 503, undefined);

// fetcher は、results を順に返す FetchFunction と、呼ばれた回数を返す。
function fetcher(results: Array<GraphQLResponse | Error>) {
  const fetchFn = vi.fn<FetchFunction>(() => {
    const result = results.shift();
    if (result === undefined) {
      throw new Error('no more results');
    }

    return Observable.create((sink) => {
      if (result instanceof Error) {
        sink.error(result);
      } else {
        sink.next(result);
        sink.complete();
      }
    });
  });

  return fetchFn;
}

// run は、FetchFunction を購読し、届いた値とエラーを集める。
function run(fetchFn: FetchFunction, kind: 'query' | 'mutation' = 'query') {
  const got: { values: GraphQLResponse[]; error: Error | undefined; completed: boolean } = {
    values: [],
    error: undefined,
    completed: false,
  };
  const subscription = Observable.from(fetchFn(operation(kind), {}, {}, undefined)).subscribe({
    next: (value) => got.values.push(value),
    error: (error: Error) => {
      got.error = error;
    },
    complete: () => {
      got.completed = true;
    },
  });

  return { got, subscription };
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe('withTransientRetry', () => {
  test('一時的な障害で失敗した query は、間をおいて送り直し、通ればエラーを出さずに応答を返す', async () => {
    const tracker = createConnectionTracker();
    const fetchFn = fetcher([unavailable(), unavailable(), ok]);
    const { got } = run(withTransientRetry(fetchFn, { tracker, random: () => 0 }));

    // 送り直している間は、つなぎ直している接続として数え、エラーを出さない。
    expect(got.error).toBeUndefined();
    expect(tracker.isReconnecting()).toBe(true);

    await vi.runAllTimersAsync();

    expect(fetchFn).toHaveBeenCalledTimes(3);
    expect(got).toEqual({ values: [ok], error: undefined, completed: true });
    expect(tracker.isReconnecting()).toBe(false);
    // 送り直して通ったので、サーバーが戻ったと通知する。
    expect(tracker.recoveries()).toBe(1);
  });

  test('一度で通った query は、サーバーが戻ったとは通知しない', () => {
    const tracker = createConnectionTracker();
    const { got } = run(withTransientRetry(fetcher([ok]), { tracker }));

    expect(got.completed).toBe(true);
    expect(tracker.recoveries()).toBe(0);
  });

  test('送り直す回数の上限を使い切ったら、最後のエラーを返し、つなぎ直している接続から外す', async () => {
    const tracker = createConnectionTracker();
    const last = unavailable();
    const fetchFn = fetcher([...Array.from({ length: maxRetries }, unavailable), last]);
    const { got } = run(withTransientRetry(fetchFn, { tracker, random: () => 0 }));

    await vi.runAllTimersAsync();

    expect(fetchFn).toHaveBeenCalledTimes(maxRetries + 1);
    expect(got.error).toBe(last);
    expect(tracker.isReconnecting()).toBe(false);
    expect(tracker.recoveries()).toBe(0);
  });

  test.each([
    {
      name: '送り直しても変わらないエラー',
      kind: 'query' as const,
      error: new GraphQLRequestError('unauthenticated', 401, 'UNAUTHENTICATED'),
    },
    {
      name: 'mutation (同じ操作を 2 回行わないため)',
      kind: 'mutation' as const,
      error: unavailable(),
    },
  ])('$name は、送り直さずにエラーを返す', ({ kind, error }) => {
    const tracker = createConnectionTracker();
    const fetchFn = fetcher([error]);
    const { got } = run(withTransientRetry(fetchFn, { tracker }), kind);

    expect(fetchFn).toHaveBeenCalledTimes(1);
    expect(got.error).toBe(error);
    expect(tracker.isReconnecting()).toBe(false);
  });

  const serverOutdated = () =>
    new GraphQLRequestError('the persisted query requires a newer server', 503, 'SERVER_OUTDATED');

  test('サーバーの更新の途中で、実行する前に拒否された mutation は、送り直す (#2864)', async () => {
    const tracker = createConnectionTracker();
    const fetchFn = fetcher([serverOutdated(), serverOutdated(), ok]);
    const { got } = run(withTransientRetry(fetchFn, { tracker, random: () => 0 }), 'mutation');

    await vi.runAllTimersAsync();

    expect(fetchFn).toHaveBeenCalledTimes(3);
    expect(got).toEqual({ values: [ok], error: undefined, completed: true });
  });

  test('送り直した mutation が、実行されたか分からない失敗になったら、そこでやめる', async () => {
    const last = unavailable();
    const fetchFn = fetcher([serverOutdated(), last, ok]);
    const { got } = run(
      withTransientRetry(fetchFn, { tracker: createConnectionTracker(), random: () => 0 }),
      'mutation',
    );

    await vi.runAllTimersAsync();

    expect(fetchFn).toHaveBeenCalledTimes(2);
    expect(got.error).toBe(last);
  });

  test('mutation を送り直す回数には、query より少ない上限がある', async () => {
    const fetchFn = fetcher(Array.from({ length: maxMutationRetries + 2 }, serverOutdated));
    const { got } = run(
      withTransientRetry(fetchFn, { tracker: createConnectionTracker(), random: () => 0 }),
      'mutation',
    );

    await vi.runAllTimersAsync();

    expect(fetchFn).toHaveBeenCalledTimes(maxMutationRetries + 1);
    expect(got.error).toBeInstanceOf(GraphQLRequestError);
  });

  test('送り直すのを待っている間にやめたら、送り直さず、つなぎ直している接続から外す', async () => {
    const tracker = createConnectionTracker();
    const fetchFn = fetcher([unavailable(), ok]);
    const { got, subscription } = run(withTransientRetry(fetchFn, { tracker }));

    subscription.unsubscribe();
    await vi.runAllTimersAsync();

    expect(fetchFn).toHaveBeenCalledTimes(1);
    expect(got.values).toEqual([]);
    expect(tracker.isReconnecting()).toBe(false);
  });
  test('端末がオフラインなら、一時的な障害でも送り直さずにエラーを出す (#1200)', () => {
    const tracker = createConnectionTracker();
    const offline = new TypeError('Failed to fetch');
    const fetchFn = fetcher([offline]);
    const { got } = run(
      withTransientRetry(fetchFn, { tracker, random: () => 0, online: () => false }),
    );

    expect(got.error).toBe(offline);
    expect(fetchFn).toHaveBeenCalledTimes(1);
    expect(tracker.isReconnecting()).toBe(false);
  });
  test('送り直している間にオフラインになったら、それ以上は送り直さずにエラーを出す (#1200)', async () => {
    const tracker = createConnectionTracker();
    const fetchFn = fetcher([unavailable(), unavailable(), ok]);
    let online = true;
    const { got } = run(
      withTransientRetry(fetchFn, { tracker, random: () => 0, online: () => online }),
    );
    expect(tracker.isReconnecting()).toBe(true);

    online = false;
    await vi.runAllTimersAsync();

    expect(got.error).toBeInstanceOf(GraphQLRequestError);
    expect(fetchFn).toHaveBeenCalledTimes(2);
    expect(tracker.isReconnecting()).toBe(false);
  });
});
