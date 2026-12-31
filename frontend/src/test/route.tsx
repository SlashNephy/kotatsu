import { MantineProvider } from '@mantine/core';
import { Notifications } from '@mantine/notifications';
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  Outlet,
  RouterProvider,
  type AnyRoute,
} from '@tanstack/react-router';
import { act, render } from '@testing-library/react';
import { Suspense, type ReactNode } from 'react';
import { RelayEnvironmentProvider } from 'react-relay';
import {
  Environment,
  Network,
  Observable,
  RecordSource,
  Store,
  type GraphQLResponse,
  type RequestParameters,
  type Variables,
} from 'relay-runtime';

import '../i18n';
import { theme } from '../futon/theme';
import type { DemoRoot } from '../demo';
import { documentText } from '../demo/documents';
import { createRootValue } from '../demo/data';
import { createEventHub } from '../demo/events';
import { createExecutor } from '../demo/executor';
import { WatchHost, WatchHostProvider } from '../yunomi/WatchHost';

// Respond は、画面が送った GraphQL の操作に応える。undefined を返すと、応答を返さず待たせる。
// Promise を返すと、それが決まったときに応える。応答の順序を入れ替えるテストに使う。
export type Respond = (
  request: RequestParameters,
  variables: Variables,
) => GraphQLResponse | Error | Promise<GraphQLResponse | Error> | undefined;

// createTestEnvironment は、respond で応える Relay の環境を作る。
export function createTestEnvironment(respond: Respond): Environment {
  return new Environment({
    network: Network.create((request, variables) =>
      Observable.create((sink) => {
        const reply = (result: GraphQLResponse | Error) => {
          if (result instanceof Error) {
            sink.error(result);

            return;
          }
          sink.next(result);
          sink.complete();
        };
        const result = respond(request, variables);
        if (result === undefined) {
          return;
        }
        if (result instanceof Promise) {
          void result.then(reply, (error: unknown) =>
            reply(error instanceof Error ? error : new Error(String(error))),
          );

          return;
        }
        reply(result);
      }),
    ),
    store: new Store(new RecordSource()),
  });
}

// DemoOptions は、createDemoEnvironment の設定。now は、デモの番組表を作る時刻 (ミリ秒)。
// hold が true を返した操作には、応答を返さず待たせる。
export type DemoOptions = {
  now?: number;
  hold?: (request: RequestParameters, variables: Variables) => boolean;
};

// createDemoEnvironment は、デモ (src/demo) のデータを返す Relay の環境を作る。overrides のフィールドは、デモの値より優先する。
// overrides が関数なら、デモの既定の応答を受け取り、差し替えるフィールドを返す。
// スキーマは tenban と同じ schema.graphql なので、画面が送る query をそのまま検証できる。
export function createDemoEnvironment(
  overrides: object | ((root: DemoRoot) => object) = {},
  { now = Date.now(), hold }: DemoOptions = {},
): Environment {
  const root = createRootValue(createEventHub(), now) as DemoRoot;
  const executor = createExecutor({
    ...root,
    ...(typeof overrides === 'function' ? overrides(root) : overrides),
  });

  return new Environment({
    network: Network.create((request, variables) =>
      Observable.create<GraphQLResponse>((sink) => {
        if (hold?.(request, variables) === true) {
          return;
        }
        executor.execute(documentText(request), variables).then(
          (result) => {
            sink.next(result as GraphQLResponse);
            sink.complete();
          },
          (error: unknown) => sink.error(error instanceof Error ? error : new Error(String(error))),
        );
      }),
    ),
    store: new Store(new RecordSource()),
  });
}

// renderWithRouter は、ルーターの中で使う部品 (Link や useNavigate を使うもの) を、本物のルーターの / に描く。
// 読み込み中の部品は、Suspense で「読み込み中」を出して待つ。
export async function renderWithRouter(node: ReactNode, environment: Environment, url = '/') {
  const root = createRootRoute({
    component: () => <Suspense fallback={<p>読み込み中</p>}>{node}</Suspense>,
  });

  return mount(root, url, environment);
}

// renderRoute は、ファイルのルート route を、アプリの枠 (__root) を除いて、本物のルーターで url に描く。ルートを読み終えるまで待つ。
// id は createFileRoute に渡したパス。routeTree.gen.ts と同じく、ルートの ID (Route.useParams などが引く) をそれにして、root の直下に付ける。
// ID の末尾の _ は、親のレイアウトに入れないためのマークなので、パスからは除く。
export async function renderRoute(
  route: AnyRoute,
  id: string,
  url: string,
  environment: Environment,
) {
  // 視聴の画面は、アプリと同じく、ルートの隣の別のコンテナーで描く (#1602)。
  const root = createRootRoute({
    component: () => (
      <WatchHostProvider>
        <Outlet />
        <WatchHost />
      </WatchHostProvider>
    ),
  });
  // ルートのモジュールの Route をそのまま書き換える。テストのファイルはそれぞれ別にモジュールを読むので、ほかのテストには残らない。
  route.update({
    id,
    path: id.replace(/_(?=\/|$)/g, ''),
    getParentRoute: () => root,
  } as never);
  return mount(root.addChildren([route]), url, environment);
}

// renderRoutes は、renderRoute と同じく、ファイルのルートを並べて url に描く。画面の間を移る操作を確認するのに使う。
// routes は、ルートと、createFileRoute に渡したパスの組。
export async function renderRoutes(
  routes: readonly (readonly [AnyRoute, string])[],
  url: string,
  environment: Environment,
) {
  const root = createRootRoute({
    component: () => (
      <WatchHostProvider>
        <Outlet />
        <WatchHost />
      </WatchHostProvider>
    ),
  });
  for (const [route, id] of routes) {
    route.update({
      id,
      path: id.replace(/_(?=\/|$)/g, ''),
      getParentRoute: () => root,
    } as never);
  }

  return mount(root.addChildren(routes.map(([route]) => route)), url, environment);
}

// mount は、routeTree のルーターを url で描き、ルートを読み終えるまで待つ。
async function mount(routeTree: AnyRoute, url: string, environment: Environment) {
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: [url] }),
  });
  // env="test" は、Mantine の動きの遷移とポータルを止め、開いたメニューをすぐに描く。
  const result = render(
    <MantineProvider env="test" theme={theme}>
      <Notifications />
      <RelayEnvironmentProvider environment={environment}>
        <RouterProvider router={router} />
      </RelayEnvironmentProvider>
    </MantineProvider>,
  );
  await act(() => router.load());

  return { router, ...result };
}

// createFailingEnvironment は、変数に failing を含む操作を失敗させ、ほかの操作は応答を返さず待たせる Relay の環境を作る。
// エラーの後に別の対象へ移ったとき、エラーの表示を消して読み直すかを検証するのに使う。requested は、送られた操作の変数 (JSON)。
export function createFailingEnvironment(failing: string) {
  const requested: string[] = [];
  const environment = createTestEnvironment((_, variables) => {
    const text = JSON.stringify(variables);
    requested.push(text);

    return text.includes(failing) ? new Error('failed') : undefined;
  });

  return { environment, requested };
}
