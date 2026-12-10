import { useEffect, useRef } from 'react';
import { fetchQuery, graphql, useMutation, useRelayEnvironment } from 'react-relay';
import type { RecordSourceSelectorProxy } from 'relay-runtime';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import { isKeywordMuteMatch } from '../jikkyo/comments';

import { useDataChanges } from '../changes/DataChanges';
import type { usePlayerSettingsMutation } from './__generated__/usePlayerSettingsMutation.graphql';
import type { usePlayerSettingsQuery } from './__generated__/usePlayerSettingsQuery.graphql';
import type { CommentSettings, KeywordMuteMatch } from '../jikkyo/comments';
import type { SaveCallbacks } from '../settings/useAutoSave';

// settled は、mutation の結果を callbacks に渡す、commit の onCompleted と onError を返す。
// Relay は、GraphQL のエラーも onCompleted に渡すので、エラーがあれば失敗として渡す。
function settled(callbacks: SaveCallbacks | undefined) {
  return {
    onCompleted: (
      _response: unknown,
      errors: readonly { message: string }[] | null | undefined,
    ) => {
      if (errors != null && errors.length > 0) {
        callbacks?.onFailed?.(
          Object.assign(new Error(errors[0]?.message ?? 'GraphQL error'), { source: { errors } }),
        );

        return;
      }
      callbacks?.onSaved?.();
    },
    onError: (error: Error) => callbacks?.onFailed?.(error),
  };
}

const settingsQuery = graphql`
  query usePlayerSettingsQuery {
    systemSettings {
      jikkyoEnabled
      commentSources
    }
    playerSettings {
      jikkyoEnabled
      commentSources
      captionsEnabled
      comments {
        opacity
        speed
        scale
        showAll
        mutedKeywords {
          text
          match
        }
        mutedUsers
        mutedCommands
        mixOtherBroadcasts
      }
      captions {
        superimposeLive
        superimposeRecorded
        stroke
        backgroundOpacity
      }
    }
  }
`;

// linkUpdatedPlayerSettings は、playerSettings を、mutation が返した設定につなぎ替える。この mutation は、端末をまたいで同期する設定
// (preferences、#1862) を返さないので、つなぎ替える前の設定のものを引き継ぐ。引き継がないと、同期する設定を読む PreferencesSync が
// 読めなくなり、その後の変更をサーバーへ送らなくなる。
export function linkUpdatedPlayerSettings(store: RecordSourceSelectorProxy): void {
  const updated = store.getRootField('updatePlayerSettings');
  if (updated === null) {
    return;
  }
  const root = store.getRoot();
  const preferences = root.getLinkedRecord('playerSettings')?.getLinkedRecords('preferences');
  if (preferences != null && updated.getLinkedRecords('preferences') == null) {
    updated.setLinkedRecords(preferences, 'preferences');
  }
  root.setLinkedRecord(updated, 'playerSettings');
}

// CommentSource は、実況のコメントのソース (#1405)。
export type CommentSource = 'NX_JIKKYO' | 'NICOLOG';

type Settings = {
  jikkyoEnabled: boolean;
  commentSources: readonly CommentSource[];
  captionsEnabled: boolean;
};

// CommentSettingsInput は、実況のコメントの設定の変更。まるごと置き換える (#488)。
export type CommentSettingsInput = {
  opacity: number;
  speed: number;
  scale: number;
  showAll: boolean;
  mutedKeywords: { text: string; match: KeywordMuteMatch }[];
  mutedUsers: string[];
  mutedCommands: string[];
  mixOtherBroadcasts: boolean;
};

// CaptionSettings は、字幕の見た目と、文字スーパーを出すかどうかの設定 (#491)。
export type CaptionSettings = {
  superimposeLive: boolean;
  superimposeRecorded: boolean;
  stroke: boolean;
  // backgroundOpacity は、背景の不透明度 (0〜1)。null なら、放送の指定どおり。
  backgroundOpacity: number | null;
};

// usePlayerSettings は、端末をまたいで同期するプレイヤーの設定を返す (設計書 9.1)。
// ほかの端末で変えたら、viewerSettingsChanged で知らされて読み直す。
export function usePlayerSettings(): Settings & {
  // jikkyoAvailable は、管理者が実況を有効にしたかどうか。無効なら、実況の設定を出さない (設計書 7.4)。
  jikkyoAvailable: boolean;
  // availableCommentSources は、管理者がオプトインした実況のコメントのソース (#1405)。
  availableCommentSources: readonly CommentSource[];
  // 設定を変える関数は、保存の結果を callbacks で通知する。設定の画面で、保存の通知を出すのに使う (#1740)。
  setJikkyoEnabled: (enabled: boolean, callbacks?: SaveCallbacks) => void;
  // setCommentSources は、ユーザーがオプトインするソースを置き換える。
  setCommentSources: (sources: readonly CommentSource[], callbacks?: SaveCallbacks) => void;
  setCaptionsEnabled: (enabled: boolean, callbacks?: SaveCallbacks) => void;
  comments: CommentSettings;
  // setComments は、実況のコメントの設定を置き換える。
  setComments: (comments: CommentSettingsInput, callbacks?: SaveCallbacks) => void;
  // muteUser は、ユーザー ID をミュートの一覧に足す (#767)。足してあれば何もしない。
  muteUser: (userId: string) => void;
  captions: CaptionSettings;
  // setCaptions は、字幕の設定を置き換える。
  setCaptions: (captions: CaptionSettings, callbacks?: SaveCallbacks) => void;
} {
  const environment = useRelayEnvironment();
  const data = useLazyLoadQuery<usePlayerSettingsQuery>(
    settingsQuery,
    {},
    { fetchPolicy: 'store-or-network' },
  );
  const [commit] = useMutation<usePlayerSettingsMutation>(graphql`
    mutation usePlayerSettingsMutation($input: PlayerSettingsInput!) {
      updatePlayerSettings(input: $input) {
        jikkyoEnabled
        commentSources
        captionsEnabled
        comments {
          opacity
          speed
          scale
          showAll
          mutedKeywords {
            text
            match
          }
          mutedUsers
          mutedCommands
          mixOtherBroadcasts
        }
        captions {
          superimposeLive
          superimposeRecorded
          stroke
          backgroundOpacity
        }
      }
    }
  `);
  // ほかの端末で変えたら、読み直す。購読はヘッダーの DataChangesSubscriber が 1 本だけ持つ (#503)。
  // 開いたときは useLazyLoadQuery が読むので、開いた後に変わったときだけ読み直す。
  const changes = useDataChanges(['VIEWER_SETTINGS']);
  const seen = useRef(changes);
  useEffect(() => {
    if (changes === seen.current) {
      return;
    }
    seen.current = changes;
    void fetchQuery<usePlayerSettingsQuery>(
      environment,
      settingsQuery,
      {},
      { fetchPolicy: 'network-only' },
    )
      .toPromise()
      .catch(() => {});
  }, [environment, changes]);

  const settings = data.playerSettings;
  const update = (input: Partial<Settings>, callbacks?: SaveCallbacks) => {
    const next = {
      ...settings,
      ...input,
      comments: settings.comments,
      captions: settings.captions,
    };
    commit({
      variables: { input },
      ...settled(callbacks),
      // 切り替えはすぐに画面に出し、失敗したら元に戻す。
      optimisticResponse: { updatePlayerSettings: next },
      // 続けて切り替えたときに、前の切り替えを上書きしないよう、変えた項目だけを書く。
      optimisticUpdater: (store) => {
        const record = store.getRoot().getLinkedRecord('playerSettings');
        if (input.jikkyoEnabled !== undefined) {
          record?.setValue(input.jikkyoEnabled, 'jikkyoEnabled');
        }
        if (input.commentSources !== undefined) {
          record?.setValue([...input.commentSources], 'commentSources');
          record?.setValue(input.commentSources.includes('NX_JIKKYO'), 'jikkyoEnabled');
        }
        if (input.captionsEnabled !== undefined) {
          record?.setValue(input.captionsEnabled, 'captionsEnabled');
        }
      },
      updater: linkUpdatedPlayerSettings,
    });
  };

  const setComments = (comments: CommentSettingsInput, callbacks?: SaveCallbacks) => {
    commit({
      variables: { input: { comments } },
      // 変えた設定はすぐに画面に出し、失敗したら元に戻す。
      optimisticResponse: { updatePlayerSettings: { ...settings, comments } },
      ...settled(callbacks),
      updater: linkUpdatedPlayerSettings,
    });
  };

  const setCaptions = (captions: CaptionSettings, callbacks?: SaveCallbacks) => {
    commit({
      variables: { input: { captions } },
      // 変えた設定はすぐに画面に出し、失敗したら元に戻す。
      optimisticResponse: { updatePlayerSettings: { ...settings, captions } },
      ...settled(callbacks),
      updater: linkUpdatedPlayerSettings,
    });
  };

  const muteUser = (userId: string) => {
    const comments = settings.comments;
    if (comments.mutedUsers.includes(userId)) {
      return;
    }
    setComments({
      opacity: comments.opacity,
      speed: comments.speed,
      scale: comments.scale,
      showAll: comments.showAll,
      mutedKeywords: comments.mutedKeywords.flatMap(({ text, match }) =>
        isKeywordMuteMatch(match) ? [{ text, match }] : [],
      ),
      mutedUsers: [...comments.mutedUsers, userId],
      mutedCommands: [...comments.mutedCommands],
      mixOtherBroadcasts: comments.mixOtherBroadcasts,
    });
  };

  return {
    jikkyoAvailable: data.systemSettings.jikkyoEnabled,
    availableCommentSources: data.systemSettings.commentSources as readonly CommentSource[],
    commentSources: settings.commentSources as readonly CommentSource[],
    setCommentSources: (sources, callbacks) => update({ commentSources: sources }, callbacks),
    jikkyoEnabled: settings.jikkyoEnabled,
    captionsEnabled: settings.captionsEnabled,
    setJikkyoEnabled: (enabled, callbacks) => update({ jikkyoEnabled: enabled }, callbacks),
    setCaptionsEnabled: (enabled, callbacks) => update({ captionsEnabled: enabled }, callbacks),
    comments: settings.comments,
    setComments,
    muteUser,
    captions: {
      ...settings.captions,
      backgroundOpacity: settings.captions.backgroundOpacity ?? null,
    },
    setCaptions,
  };
}
