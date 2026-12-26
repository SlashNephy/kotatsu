import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { Suspense, type ReactNode } from 'react';
import { RelayEnvironmentProvider } from 'react-relay';
import {
  commitMutation,
  createOperationDescriptor,
  Environment,
  Network,
  Observable,
  RecordSource,
  Store,
  type GraphQLResponse,
} from 'relay-runtime';
import { afterEach, describe, expect, test, vi } from 'vitest';

import PreferencesSyncQueryNode from '../settings/__generated__/PreferencesSyncQuery.graphql';
import { createTestEnvironment } from '../test/route';
import usePlayerSettingsMutationNode, {
  type usePlayerSettingsMutation,
} from './__generated__/usePlayerSettingsMutation.graphql';
import { linkUpdatedPlayerSettings, usePlayerSettings } from './usePlayerSettings';

afterEach(cleanup);

const comments = {
  opacity: 1,
  speed: 1,
  scale: 1,
  showAll: false,
  mutedKeywords: [],
  mutedUsers: [],
  mutedCommands: [],
  mixOtherBroadcasts: false,
};
const captions = {
  superimposeLive: true,
  superimposeRecorded: true,
  stroke: true,
  backgroundOpacity: null,
};

// environment は、mutation に response を返す Relay の環境を作る。
function environment(response: GraphQLResponse) {
  return new Environment({
    network: Network.create(() => Observable.from(response)),
    store: new Store(new RecordSource()),
  });
}

describe('linkUpdatedPlayerSettings', () => {
  // 実況を切り替えるなど、プレイヤーの設定を変えた後も、端末をまたいで同期する設定 (#1862) を読めることを確認する。
  // 読めなくなると、PreferencesSync が落ち、その後の設定の変更をサーバーへ送らなくなる。
  test('プレイヤーの設定を変えても、同期する設定を引き継ぐ', async () => {
    const env = environment({
      data: {
        updatePlayerSettings: {
          jikkyoEnabled: false,
          commentSources: [],
          captionsEnabled: true,
          comments,
          captions,
        },
      },
    });
    const preferences = [{ key: 'kotatsu.player.keymap', value: '{}' }];
    const query = createOperationDescriptor(PreferencesSyncQueryNode, {});
    const viewer = { id: 'VXNlcjox' };
    env.commitPayload(query, { viewer, playerSettings: { preferences } });

    await new Promise<void>((resolve, reject) => {
      commitMutation<usePlayerSettingsMutation>(env, {
        mutation: usePlayerSettingsMutationNode,
        variables: { input: { jikkyoEnabled: false } },
        updater: linkUpdatedPlayerSettings,
        onCompleted: () => resolve(),
        onError: reject,
      });
    });

    const snapshot = env.lookup(query.fragment);
    expect(snapshot.isMissingData).toBe(false);
    expect(snapshot.data).toEqual({ viewer, playerSettings: { preferences } });
  });
});

describe('usePlayerSettings の保存 (設計書 10.2)', () => {
  const playerSettings = {
    jikkyoEnabled: false,
    commentSources: [],
    captionsEnabled: true,
    comments,
    captions,
  };

  // setup は、フックを描き、保存の応答を answers の関数を呼ぶまで待たせる。sent は、サーバーに送った変更。
  async function setup() {
    const sent: unknown[] = [];
    const answers: ((response: GraphQLResponse | Error) => void)[] = [];
    const relay = createTestEnvironment((request, variables) => {
      if (request.name !== 'usePlayerSettingsMutation') {
        return {
          data: { systemSettings: { jikkyoEnabled: false, commentSources: [] }, playerSettings },
        };
      }
      sent.push(variables.input);

      return new Promise<GraphQLResponse | Error>((resolve) => {
        answers.push(resolve);
      });
    });
    const wrapper = ({ children }: { children: ReactNode }) => (
      <RelayEnvironmentProvider environment={relay}>
        <Suspense fallback={null}>{children}</Suspense>
      </RelayEnvironmentProvider>
    );
    const { result } = renderHook(() => usePlayerSettings(), { wrapper });
    await waitFor(() => expect(result.current).not.toBeNull());

    return { sent, answers, result };
  }

  test('続けて変えたら、前の保存が終わるのを待ち、前に変えた値も含めて送る', async () => {
    const { sent, answers, result } = await setup();

    await act(async () =>
      result.current.setCaptions({ ...result.current.captions, stroke: false }),
    );
    await act(async () =>
      result.current.setCaptions({ ...result.current.captions, superimposeLive: false }),
    );

    // 前の保存を待つ間は送らないが、変えた値はすぐに出す。
    const latest = { ...captions, stroke: false, superimposeLive: false };
    expect(sent).toEqual([{ captions: { ...captions, stroke: false } }]);
    expect(result.current.captions).toEqual(latest);

    await act(async () =>
      answers[0]?.({
        data: {
          updatePlayerSettings: { ...playerSettings, captions: { ...captions, stroke: false } },
        },
      }),
    );

    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]).toEqual({ captions: latest });
    expect(result.current.captions).toEqual(latest);
  });

  test('前の保存に失敗したら、変える前の値に戻し、次の保存は送る', async () => {
    const { sent, answers, result } = await setup();
    const onFailed = vi.fn();
    const onSaved = vi.fn();

    await act(async () => result.current.setCaptionsEnabled(false, { onFailed }));
    await act(async () => result.current.setJikkyoEnabled(true, { onSaved }));
    expect(sent).toEqual([{ captionsEnabled: false }]);

    await act(async () => answers[0]?.(new Error('failed')));

    await waitFor(() => expect(sent).toHaveLength(2));
    expect(onFailed).toHaveBeenCalledTimes(1);
    expect(result.current.captionsEnabled).toBe(true);
    expect(result.current.jikkyoEnabled).toBe(true);
    expect(sent[1]).toEqual({ jikkyoEnabled: true });

    await act(async () =>
      answers[1]?.({ data: { updatePlayerSettings: { ...playerSettings, jikkyoEnabled: true } } }),
    );
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    expect(result.current.jikkyoEnabled).toBe(true);
  });
});
