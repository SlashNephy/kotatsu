import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import {
  Environment,
  Network,
  Observable,
  RecordSource,
  Store,
  type GraphQLResponse,
} from 'relay-runtime';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { authApi } from '../../auth/api';
import { documentText } from '../../demo/documents';
import { createRootValue } from '../../demo/data';
import { createEventHub } from '../../demo/events';
import { createExecutor } from '../../demo/executor';
import { renderRoute } from '../../test/route';
import { Route } from './integrations';

beforeEach(() => {
  // OIDC を使わず、直近に認証したことにして、再認証を求めずに画面を出す。
  vi.spyOn(authApi, 'oidcStatus').mockRejectedValue(new Error('offline'));
  vi.spyOn(authApi, 'reauthenticationStatus').mockResolvedValue({ recent: true } as never);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// HeldSave は、待たせている全体の設定の保存。sources は送った実況のソースの一覧。
type HeldSave = {
  sources: string[];
  succeed: () => void;
  fail: () => void;
};

// createHoldingEnvironment は、デモのデータを返し、全体の設定の保存だけは、成功か失敗かを決めるまで応答を待たせる Relay の環境を作る。
// 保存に成功させたら、デモのデータにも書き込む。reloads.hold を true にすると、それからの読み直しには応答せず、数だけを数える。
function createHoldingEnvironment() {
  const executor = createExecutor(createRootValue(createEventHub(), Date.now()));
  const saves: HeldSave[] = [];
  const reloads = { hold: false, count: 0 };
  const environment = new Environment({
    network: Network.create((request, variables) =>
      Observable.create<GraphQLResponse>((sink) => {
        const run = () =>
          executor.execute(documentText(request), variables).then(
            (result) => {
              sink.next(result as GraphQLResponse);
              sink.complete();
            },
            (error: unknown) =>
              sink.error(error instanceof Error ? error : new Error(String(error))),
          );
        if (request.name === 'integrationsSystemSettingsMutation') {
          const input = variables['input'] as { commentSources: string[] };
          saves.push({
            sources: input.commentSources,
            succeed: () => void run(),
            fail: () => sink.error(new Error('failed')),
          });

          return;
        }
        if (reloads.hold) {
          reloads.count += 1;

          return;
        }
        void run();
      }),
    ),
    store: new Store(new RecordSource()),
  });

  return { environment, saves, reloads };
}

// sourceSwitch は、実況のソースの切り替えを返す。デモでは、ニコニコ実況が有効で、NICOLOG が無効。
// 切り替えのラベルは説明の文を含むので、先頭で探す。
async function sourceSwitch(label: 'ニコニコ実況を使う' | 'NICOLOG のコメントを使う') {
  return screen.findByLabelText<HTMLInputElement>(new RegExp(`^${label}`));
}

// held は、index 番目の保存が送られるまで待って返す。
async function held(saves: HeldSave[], index: number): Promise<HeldSave> {
  await waitFor(() => expect(saves.length).toBeGreaterThan(index));

  return saves[index] as HeldSave;
}

describe('実況のソースの切り替え (#2340)', () => {
  test('保存できなかった切り替えは、後の保存で送らない', async () => {
    const { environment, saves } = createHoldingEnvironment();
    await renderRoute(Route, '/admin/integrations', '/admin/integrations', environment);

    fireEvent.click(await sourceSwitch('NICOLOG のコメントを使う'));
    const first = await held(saves, 0);
    expect(first.sources).toEqual(['NX_JIKKYO', 'NICOLOG']);
    fireEvent.click(await sourceSwitch('ニコニコ実況を使う'));

    act(() => first.fail());
    const second = await held(saves, 1);

    expect(second.sources).toEqual([]);
    await waitFor(async () =>
      expect((await sourceSwitch('NICOLOG のコメントを使う')).checked).toBe(false),
    );
  });

  test('保存できなかった後に同じソースを切り替え直したら、後の切り替えを送る', async () => {
    const { environment, saves } = createHoldingEnvironment();
    await renderRoute(Route, '/admin/integrations', '/admin/integrations', environment);

    fireEvent.click(await sourceSwitch('NICOLOG のコメントを使う'));
    const first = await held(saves, 0);
    fireEvent.click(await sourceSwitch('NICOLOG のコメントを使う'));
    fireEvent.click(await sourceSwitch('NICOLOG のコメントを使う'));

    act(() => first.fail());
    const second = await held(saves, 1);
    expect(second.sources).toEqual(['NX_JIKKYO']);
    act(() => second.succeed());
    const third = await held(saves, 2);

    expect(third.sources).toEqual(['NX_JIKKYO', 'NICOLOG']);
  });

  test('保存した後、読み直しが届く前に切り替えても、前の切り替えを元に戻さない', async () => {
    const { environment, saves, reloads } = createHoldingEnvironment();
    await renderRoute(Route, '/admin/integrations', '/admin/integrations', environment);

    fireEvent.click(await sourceSwitch('NICOLOG のコメントを使う'));
    const first = await held(saves, 0);
    reloads.hold = true;
    act(() => first.succeed());
    await waitFor(() => expect(reloads.count).toBeGreaterThan(0));
    fireEvent.click(await sourceSwitch('ニコニコ実況を使う'));
    const second = await held(saves, 1);

    expect(second.sources).toEqual(['NICOLOG']);
  });

  test('保存には、それより後の切り替えを含めない', async () => {
    const { environment, saves } = createHoldingEnvironment();
    await renderRoute(Route, '/admin/integrations', '/admin/integrations', environment);

    fireEvent.click(await sourceSwitch('NICOLOG のコメントを使う'));
    const first = await held(saves, 0);
    fireEvent.click(await sourceSwitch('ニコニコ実況を使う'));
    fireEvent.click(await sourceSwitch('NICOLOG のコメントを使う'));

    act(() => first.succeed());
    const second = await held(saves, 1);

    // 3 件目の保存に失敗したら NICOLOG は有効に戻るので、2 件目で NICOLOG を外さない。
    expect(second.sources).toEqual(['NICOLOG']);
  });
});
