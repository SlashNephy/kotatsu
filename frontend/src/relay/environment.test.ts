import type { RequestParameters } from 'relay-runtime';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { notifications, notificationsStore } from '@mantine/notifications';

import timeZoneQuery from '../futon/__generated__/timeZoneQuery.graphql';
import { resetClientOutdated } from './clientOutdated';
import { serverConnections } from './connection';
import {
  fetchQuery,
  graphQLErrorDetails,
  GraphQLRequestError,
  isUnauthenticated,
  subscribe,
} from './environment';
import { requestBody } from './requestBody';
import { isTransientError } from './transient';

const operation = {
  id: 'viewer-id',
  text: null,
  name: 'viewer',
  operationKind: 'query',
} as RequestParameters;

// fetchQueryOf は、操作 params を、変数なしで送る。
async function fetchQueryOf(params: RequestParameters) {
  return fetchQuery(params, {}, {}, undefined);
}

function respond(status: number, contentType: string, body: string) {
  const fetchMock = vi.fn(
    async () => new Response(body, { status, headers: { 'Content-Type': contentType } }),
  );
  vi.stubGlobal('fetch', fetchMock);

  return fetchMock;
}

afterEach(() => {
  notifications.clean();
  resetClientOutdated();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe('fetchQuery', () => {
  test('POST の JSON で送り、Cookie を付け、応答をそのまま返す', async () => {
    const fetchMock = respond(200, 'application/json', '{"data":{"viewer":{"id":"VXNlcjox"}}}');

    await expect(fetchQuery(operation, { first: 1 }, {}, undefined)).resolves.toEqual({
      data: { viewer: { id: 'VXNlcjox' } },
    });
    expect(fetchMock).toHaveBeenCalledWith('/internal/graphql', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
      body: JSON.stringify({ documentId: 'viewer-id', variables: { first: 1 } }),
    });
  });

  test.each([
    {
      name: 'ログインしていない',
      status: 401,
      contentType: 'application/json',
      body: '{"errors":[{"message":"login required","extensions":{"code":"UNAUTHENTICATED"}}]}',
      want: {
        message: 'login required',
        status: 401,
        code: 'UNAUTHENTICATED',
        unauthenticated: true,
      },
    },
    {
      name: 'JSON でない、リバースプロキシのエラー',
      status: 502,
      contentType: 'text/html',
      body: '<html>Bad Gateway</html>',
      want: {
        message: 'unexpected response (HTTP 502)',
        status: 502,
        code: undefined,
        unauthenticated: false,
      },
    },
    {
      name: 'エラーコードのない拒否',
      status: 415,
      contentType: 'application/json',
      body: '{}',
      want: { message: 'HTTP 415', status: 415, code: undefined, unauthenticated: false },
    },
  ])('$name応答は、GraphQLRequestError にする', async ({ status, contentType, body, want }) => {
    respond(status, contentType, body);

    const error: unknown = await Promise.resolve(fetchQuery(operation, {}, {}, undefined)).catch(
      (e: unknown) => e,
    );
    expect(error).toBeInstanceOf(GraphQLRequestError);
    expect(error).toMatchObject({ message: want.message, status: want.status, code: want.code });
    expect(isUnauthenticated(error)).toBe(want.unauthenticated);
  });
});

describe('DB が止まっている間の応答 (#2814)', () => {
  const body =
    '{"data":null,"errors":[{"message":"the database is unavailable","extensions":{"code":"UNAVAILABLE"}}]}';

  test('query は、送り直せば通る失敗にする', async () => {
    respond(200, 'application/json', body);

    const error: unknown = await fetchQueryOf(operation).catch((caught: unknown) => caught);

    expect(error).toBeInstanceOf(GraphQLRequestError);
    expect(isTransientError(error)).toBe(true);
    expect(graphQLErrorDetails(error).code).toBe('UNAVAILABLE');
  });

  test('mutation は、送り直さないよう、応答をそのまま返す', async () => {
    respond(200, 'application/json', body);

    await expect(
      fetchQueryOf({ ...operation, operationKind: 'mutation' } as RequestParameters),
    ).resolves.toEqual(JSON.parse(body));
  });
});

const outdated = () =>
  new Response(
    '{"errors":[{"message":"the persisted query is not available","extensions":{"code":"CLIENT_OUTDATED"}}]}',
    { status: 400, headers: { 'Content-Type': 'application/json' } },
  );
const shown = () => notificationsStore.getState().notifications.map((item) => item.id);

describe('画面のバージョンが古いときの応答 (#2864)', () => {
  test('再読み込みを促す通知を 1 つだけ出し、閉じたら 10 分は出さない', async () => {
    vi.useFakeTimers();
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => outdated()),
    );

    const error: unknown = await fetchQueryOf(operation).catch((caught: unknown) => caught);
    await fetchQueryOf(operation).catch(() => undefined);
    expect(graphQLErrorDetails(error).code).toBe('CLIENT_OUTDATED');
    expect(isTransientError(error)).toBe(false);
    expect(shown()).toEqual(['client-outdated']);

    notificationsStore.getState().notifications[0]?.onClose?.({ message: null });
    notifications.hide('client-outdated');
    await fetchQueryOf(operation).catch(() => undefined);
    expect(shown()).toEqual([]);

    vi.setSystemTime(Date.now() + 10 * 60_000);
    await fetchQueryOf(operation).catch(() => undefined);
    expect(shown()).toEqual(['client-outdated']);
  });
});

test('Relay を通さずに送る要求も、ID だけを送る', () => {
  const body = JSON.parse(requestBody(timeZoneQuery, { first: 1 })) as Record<string, unknown>;

  expect(body).toEqual({
    documentId: expect.stringMatching(/^[0-9a-f]{64}$/),
    variables: { first: 1 },
  });
});

describe('graphQLErrorDetails', () => {
  // relayError は、Relay が data のない応答から作るエラーと同じ形のもの。
  function relayError(errors: unknown) {
    return Object.assign(new Error('No data returned'), { source: { errors } });
  }

  test.each([
    {
      name: 'Relay のエラーから、最初の GraphQL のエラーの code と reason を取り出す',
      error: relayError([
        { message: 'weak', extensions: { code: 'BAD_USER_INPUT', reason: 'too_weak' } },
        { message: 'other', extensions: { code: 'INTERNAL' } },
      ]),
      want: { code: 'BAD_USER_INPUT', reason: 'too_weak', invalidKeywords: [] },
    },
    {
      name: 'reason のないエラー',
      error: relayError([{ message: 'reauth', extensions: { code: 'REAUTHENTICATION_REQUIRED' } }]),
      want: { code: 'REAUTHENTICATION_REQUIRED', reason: undefined, invalidKeywords: [] },
    },
    {
      name: 'GraphQL の処理に入る前に拒否されたエラー',
      error: new GraphQLRequestError('unauthenticated', 401, 'UNAUTHENTICATED'),
      want: { code: 'UNAUTHENTICATED', reason: undefined, invalidKeywords: [] },
    },
    {
      name: '文字列でない extensions は使わない',
      error: relayError([{ message: 'x', extensions: { code: 1, reason: null } }]),
      want: { code: undefined, reason: undefined, invalidKeywords: [] },
    },
    {
      name: 'GraphQL のエラーでないもの',
      error: new TypeError('Failed to fetch'),
      want: { code: undefined, reason: undefined, invalidKeywords: [] },
    },
    {
      name: '条件のキーワードの行の誤りを取り出し、形の違う項目は破棄する (#2545)',
      error: relayError([
        {
          message: 'invalid conditions',
          extensions: {
            code: 'BAD_USER_INPUT',
            invalidKeywords: [
              { list: 'keywords', index: 1, reason: 'missing closing ]' },
              { list: 'excludeKeywords', index: 0, reason: 'missing closing )' },
              { list: 'other', index: 0, reason: 'x' },
              { list: 'keywords', index: '2', reason: 'x' },
              { list: 'keywords', index: 3 },
              null,
            ],
          },
        },
      ]),
      want: {
        code: 'BAD_USER_INPUT',
        reason: undefined,
        invalidKeywords: [
          { list: 'keywords', index: 1, reason: 'missing closing ]' },
          { list: 'excludeKeywords', index: 0, reason: 'missing closing )' },
        ],
      },
    },
    {
      name: 'invalidKeywords が配列でなければ使わない',
      error: relayError([
        { message: 'x', extensions: { code: 'BAD_USER_INPUT', invalidKeywords: {} } },
      ]),
      want: { code: 'BAD_USER_INPUT', reason: undefined, invalidKeywords: [] },
    },
    {
      name: 'errors が null',
      error: relayError(null),
      want: { code: undefined, reason: undefined, invalidKeywords: [] },
    },
  ])('$name', ({ error, want }) => {
    expect(graphQLErrorDetails(error)).toEqual(want);
  });
});

describe('subscribe', () => {
  const subscription = {
    id: 'viewer-events-id',
    text: null,
    name: 'viewerEvents',
    operationKind: 'subscription',
  } as RequestParameters;

  const unauthenticated = () =>
    new Response(
      '{"errors":[{"message":"login required","extensions":{"code":"UNAUTHENTICATED"}}]}',
      { status: 401, headers: { 'Content-Type': 'application/json' } },
    );
  const unavailable = () =>
    new Response('<html>Service Unavailable</html>', {
      status: 503,
      headers: { 'Content-Type': 'text/html' },
    });

  const notFound = () =>
    new Response('404 page not found', { status: 404, headers: { 'Content-Type': 'text/plain' } });

  // start は、subscription を始め、届いたエラーと、fetch を呼んだ回数を返す。
  function start(responses: (() => Response)[]) {
    const fetchMock = vi.fn(async () => (responses.shift() ?? unauthenticated)());
    vi.stubGlobal('fetch', fetchMock);
    const result: { error: unknown } = { error: undefined };
    const subscriptionHandle = subscribe(subscription, {}).subscribe({
      error: (error: unknown) => {
        result.error = error;
      },
    });

    return { fetchMock, result, unsubscribe: () => subscriptionHandle.unsubscribe() };
  }

  test.each([
    {
      name: '最初の接続が 401 なら、つなぎ直さずに、ログインしていないエラーで終える',
      responses: [unauthenticated],
      wantFetches: 1,
      wantUnauthenticated: true,
    },
    {
      name: '一時的な障害でつなぎ直している間に 401 が返ったら、そこで打ち切る',
      responses: [unavailable, unauthenticated],
      wantFetches: 2,
      wantUnauthenticated: true,
    },
    {
      name: 'JSON でない 404 も、つなぎ直しても変わらないので打ち切る',
      responses: [notFound],
      wantFetches: 1,
      wantUnauthenticated: false,
    },
  ])('$name', async ({ responses, wantFetches, wantUnauthenticated }) => {
    vi.useFakeTimers();
    const { fetchMock, result, unsubscribe } = start(responses);

    // つなぎ直しの間隔の上限より長く待っても、打ち切った後は fetch を呼ばない。
    await vi.advanceTimersByTimeAsync(5 * 60_000);

    expect(fetchMock).toHaveBeenCalledTimes(wantFetches);
    expect(result.error).toBeInstanceOf(GraphQLRequestError);
    expect(isUnauthenticated(result.error)).toBe(wantUnauthenticated);
    expect(serverConnections.isReconnecting()).toBe(false);
    unsubscribe();
  });

  test('ID だけを送る', async () => {
    const { fetchMock, unsubscribe } = start([unauthenticated]);

    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalled());

    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(JSON.parse(init.body as string)).toEqual({
      documentId: 'viewer-events-id',
      variables: {},
    });
    unsubscribe();
  });

  test('画面のバージョンが古ければ、つなぎ直さずに、再読み込みを促す (#2864)', async () => {
    vi.useFakeTimers();
    const { fetchMock, result } = start([outdated]);

    await vi.advanceTimersByTimeAsync(60_000);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(graphQLErrorDetails(result.error).code).toBe('CLIENT_OUTDATED');
    expect(shown()).toEqual(['client-outdated']);
  });

  test('一時的な障害 (503) なら、つなぎ直し続ける', async () => {
    vi.useFakeTimers();
    const { fetchMock, result, unsubscribe } = start([unavailable, unavailable, unavailable]);

    await vi.advanceTimersByTimeAsync(60_000);

    // 3 回の 503 の後の 4 回目は 401 で、そこで打ち切る。
    expect(fetchMock).toHaveBeenCalledTimes(4);
    expect(isUnauthenticated(result.error)).toBe(true);
    unsubscribe();
  });

  // completed は、値を 1 つ送ってから、購読を complete で終える SSE の応答 (tenban が止まるときなど)。
  const completed = (count: number) => () =>
    new Response(
      `event: next\ndata: {"data":{"viewerEvents":{"unreadNotificationCount":${count}}}}\n\nevent: complete\n\n`,
      { status: 200, headers: { 'Content-Type': 'text/event-stream' } },
    );

  test('サーバーが購読を complete で終えたら、購読し直し、サーバーが戻ったことを通知する (#2488)', async () => {
    vi.useFakeTimers();
    const fetchMock = vi
      .fn<() => Promise<Response>>()
      .mockImplementationOnce(async () => completed(1)())
      .mockImplementationOnce(async () => unavailable())
      .mockImplementation(async () => completed(2)());
    vi.stubGlobal('fetch', fetchMock);
    const values: unknown[] = [];
    const recoveriesBefore = serverConnections.recoveries();
    const handle = subscribe(subscription, {}).subscribe({
      next: (value) => {
        values.push(value);
      },
    });

    await vi.advanceTimersByTimeAsync(10_000);

    // 1 回目は complete で終わり、2 回目は 503 で、3 回目でつながる。
    expect(fetchMock.mock.calls.length).toBeGreaterThanOrEqual(3);
    expect(values).toContainEqual({ data: { viewerEvents: { unreadNotificationCount: 1 } } });
    expect(values).toContainEqual({ data: { viewerEvents: { unreadNotificationCount: 2 } } });
    expect(serverConnections.recoveries()).toBeGreaterThan(recoveriesBefore);
    handle.unsubscribe();
    expect(serverConnections.isReconnecting()).toBe(false);
  });

  test('complete で終わった後の購読し直しで 401 が返ったら、そこで打ち切る', async () => {
    vi.useFakeTimers();
    const { fetchMock, result, unsubscribe } = start([completed(1), unauthenticated]);

    await vi.advanceTimersByTimeAsync(5 * 60_000);

    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(isUnauthenticated(result.error)).toBe(true);
    expect(serverConnections.isReconnecting()).toBe(false);
    unsubscribe();
  });

  test('購読をやめた後は complete で終わっていても購読し直さない', async () => {
    vi.useFakeTimers();
    const fetchMock = vi.fn(async () => completed(1)());
    vi.stubGlobal('fetch', fetchMock);
    const handle = subscribe(subscription, {}).subscribe({});
    await vi.advanceTimersByTimeAsync(0);
    handle.unsubscribe();

    await vi.advanceTimersByTimeAsync(5 * 60_000);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(serverConnections.isReconnecting()).toBe(false);
  });
});
