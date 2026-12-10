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
import { describe, expect, test } from 'vitest';

import PreferencesSyncQueryNode from '../settings/__generated__/PreferencesSyncQuery.graphql';
import usePlayerSettingsMutationNode, {
  type usePlayerSettingsMutation,
} from './__generated__/usePlayerSettingsMutation.graphql';
import { linkUpdatedPlayerSettings } from './usePlayerSettings';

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
  // 実況を切り替えるなど、プレイヤーの設定を変えた後も、端末をまたいで同期する設定 (#1862) を読めることを確かめる。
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
    env.commitPayload(query, { playerSettings: { preferences } });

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
    expect(snapshot.data).toEqual({ playerSettings: { preferences } });
  });
});
