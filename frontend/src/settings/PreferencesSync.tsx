import { notifications } from '@mantine/notifications';
import { useEffect } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';

import { useDataChanges } from '../changes/DataChanges';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import type { PreferencesSyncMutation } from './__generated__/PreferencesSyncMutation.graphql';
import type { PreferencesSyncQuery } from './__generated__/PreferencesSyncQuery.graphql';
import {
  applyServerPreferences,
  registerPreferenceGaveUpListener,
  registerPreferenceUploader,
} from './syncedPreferences';

// syncGaveUpNoticeId は、同期をあきらめたことを伝える通知の ID。続けてあきらめても、通知を積まない。
const syncGaveUpNoticeId = 'settings-sync-gave-up';

// PreferencesSync は、端末をまたいで同期する設定を、サーバーと揃える (#1862)。ログインしている間に 1 つだけ置く。何も描かない。
// ほかの端末で変えたら、viewerSettingsChanged で知らされて読み直す。
export function PreferencesSync() {
  const { t } = useTranslation();
  const changes = useDataChanges(['VIEWER_SETTINGS']);
  const data = useLazyLoadQuery<PreferencesSyncQuery>(
    graphql`
      query PreferencesSyncQuery {
        viewer {
          id
        }
        playerSettings {
          preferences {
            key
            value
          }
        }
      }
    `,
    {},
    { fetchKey: changes, fetchPolicy: 'store-and-network' },
  );
  const [commit] = useMutation<PreferencesSyncMutation>(graphql`
    mutation PreferencesSyncMutation($input: PlayerSettingsInput!) {
      updatePlayerSettings(input: $input) {
        preferences {
          key
          value
        }
      }
    }
  `);

  const user = data.viewer.id;

  // 送り直しても送れずにあきらめたときだけ、ほかの端末に反映できなかったと通知する (#2529)。途中の失敗は出さない。
  // この端末では変えた値を使い続けているので、閉じるまで残すだけにし、操作は求めない。
  useEffect(
    () =>
      registerPreferenceGaveUpListener(() =>
        notifications.show({
          id: syncGaveUpNoticeId,
          title: t('settings.sync.gaveUpTitle'),
          message: t('settings.sync.gaveUpMessage'),
          color: 'red',
          autoClose: false,
          role: 'alert',
        }),
      ),
    [t],
  );

  useEffect(
    () =>
      registerPreferenceUploader((preferences, done) => {
        commit({
          variables: { input: { preferences } },
          // 送れなくても、この端末の値はそのまま使う。送れなかったことを伝え、少し待ってからか、次に開いたときに送り直す (#2529)。
          onCompleted: (_response, errors) => done(errors == null || errors.length === 0),
          onError: () => done(false),
        });
      }, user),
    [commit, user],
  );

  const preferences = data.playerSettings.preferences;
  useEffect(() => {
    let storage: Storage | null = null;
    try {
      storage = window.localStorage;
    } catch {
      return;
    }
    applyServerPreferences(preferences, storage);
  }, [preferences]);

  return null;
}
