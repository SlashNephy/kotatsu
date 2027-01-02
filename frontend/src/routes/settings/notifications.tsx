import { Card, Group, Stack, Switch, Table, Text } from '@mantine/core';
import { notifySaveFailed, useSaveNotice } from '../../settings/saveNotice';
import { useAutoSave } from '../../settings/useAutoSave';
import { BellRing, Smartphone } from 'lucide-react';
import { createFileRoute, Link } from '@tanstack/react-router';
import { Suspense, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation, useRelayEnvironment } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';
import {
  applyOptimisticMutation,
  type PayloadError,
  type RecordSourceSelectorProxy,
} from 'relay-runtime';

import {
  ErrorBoundary,
  PageLoader,
  useDocumentTitle,
  CardTitle,
  DataTable,
  InfoPopover,
  InfoSwitch,
  PageBreadcrumbs,
  PageTitle,
} from '../../futon';
import {
  currentSubscription,
  PushPermissionError,
  pushSupported,
  subscribe,
} from '../../notifications/push';
import { adminKinds, notificationKinds } from '../../notifications/kinds';
import { useDataChanges } from '../../changes/DataChanges';
import { WatchReminderSettings } from '../../watch/WatchReminderSettings';
import type { notificationsPreferenceMutation } from './__generated__/notificationsPreferenceMutation.graphql';
import type { notificationsSettingsQuery } from './__generated__/notificationsSettingsQuery.graphql';
import type { notificationsSubscribeMutation } from './__generated__/notificationsSubscribeMutation.graphql';
import type { notificationsUnsubscribeMutation } from './__generated__/notificationsUnsubscribeMutation.graphql';
import { LoadErrorAlert } from '../../relay/LoadErrorAlert';

export const Route = createFileRoute('/settings/notifications')({
  staticData: { narrow: true, settingsNav: true },
  component: NotificationSettingsPage,
});

// NotificationSettingsPage は、通知の受け取り方の設定 (設計書 6.2)。
function NotificationSettingsPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('notifications.title')]);

  return (
    <Stack gap="sm">
      {/* 広い画面では左の設定の一覧で移れるので、パンくずは隠す。 */}
      <PageBreadcrumbs
        hiddenFrom="md"
        items={[
          {
            label: t('nav.notifications'),
            renderRoot: (props) => <Link {...props} to="/notifications" />,
          },
          { label: t('notifications.settingsTitle') },
        ]}
      />
      <PageTitle>{t('notifications.settingsTitle')}</PageTitle>
      <ErrorBoundary fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}>
        <Suspense fallback={<PageLoader />}>
          <Settings />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

const preferenceMutation = graphql`
  mutation notificationsPreferenceMutation($input: NotificationPreferenceInput!) {
    updateNotificationPreference(input: $input) {
      kind
      inApp
      webPush
      ruleReservations
    }
  }
`;

function Settings() {
  const { t } = useTranslation();
  const [fetchKey, setFetchKey] = useState(0);
  // ほかの端末で設定を変えたら、読み直す (#503)。
  const viewerChanges = useDataChanges(['VIEWER_SETTINGS']);
  const data = useLazyLoadQuery<notificationsSettingsQuery>(
    graphql`
      query notificationsSettingsQuery {
        viewer {
          role
        }
        webPushPublicKey
        webPushSubscriptions {
          endpoint
        }
        notificationPreferences {
          kind
          inApp
          webPush
          ruleReservations
        }
        watchReminderSettings {
          minutesBefore
        }
      }
    `,
    {},
    { fetchKey: `${fetchKey}:${viewerChanges}`, fetchPolicy: 'store-and-network' },
  );
  const environment = useRelayEnvironment();
  const [updatePreference] = useMutation<notificationsPreferenceMutation>(preferenceMutation);
  const [subscribePush] = useMutation<notificationsSubscribeMutation>(graphql`
    mutation notificationsSubscribeMutation($input: WebPushSubscriptionInput!) {
      subscribeWebPush(input: $input) {
        endpoint
      }
    }
  `);
  const [unsubscribePush] = useMutation<notificationsUnsubscribeMutation>(graphql`
    mutation notificationsUnsubscribeMutation($endpoint: String!) {
      unsubscribeWebPush(endpoint: $endpoint)
    }
  `);
  // endpoint は、この端末の購読の送り先。購読していなければ null、まだ確認していなければ undefined。
  const [endpoint, setEndpoint] = useState<string | null | undefined>(undefined);
  const [busy, setBusy] = useState(false);
  // 変えたら、ほかの設定と同じ通知で伝える (#1740)。
  const notice = useSaveNotice();
  const { save } = useAutoSave();
  const supported = pushSupported();
  // permission は、このサイトの通知の許可。拒否していれば、購読できないので、スイッチの近くに許可し直す方法を出す (#2563)。
  const [permission, setPermission] = useState<NotificationPermission | null>(() =>
    supported ? Notification.permission : null,
  );
  const refresh = () => setFetchKey((key) => key + 1);

  // 許可は、Permissions API で読み、ブラウザのサイトの設定で変えたときも追う。読めないブラウザでは、上の値を使う。
  useEffect(() => {
    if (!supported || navigator.permissions === undefined) {
      return;
    }
    let status: PermissionStatus | null = null;
    let cancelled = false;
    const update = () => {
      if (status !== null) {
        setPermission(status.state === 'prompt' ? 'default' : status.state);
      }
    };
    void navigator.permissions.query({ name: 'notifications' }).then(
      (result) => {
        if (cancelled) {
          return;
        }
        status = result;
        update();
        status.addEventListener('change', update);
      },
      () => {},
    );

    return () => {
      cancelled = true;
      status?.removeEventListener('change', update);
    };
  }, [supported]);

  useEffect(() => {
    if (!supported) {
      return;
    }
    void currentSubscription().then(
      (subscription) => setEndpoint(subscription?.endpoint ?? null),
      () => setEndpoint(null),
    );
  }, [supported]);
  // この端末で購読していて、サーバーにも登録してあれば、受け取れる。
  const subscribed =
    endpoint != null &&
    data.webPushSubscriptions.some((subscription) => subscription.endpoint === endpoint);

  const toggle = async (next: boolean) => {
    setBusy(true);
    try {
      if (next) {
        const keys = await subscribe(data.webPushPublicKey);
        // 購読できたなら、許可されている。拒否の案内を消す。
        setPermission('granted');
        await new Promise<void>((resolve, reject) =>
          subscribePush({
            variables: { input: keys },
            onCompleted: () => resolve(),
            onError: reject,
          }),
        );
        setEndpoint(keys.endpoint);
      } else {
        const subscription = await currentSubscription();
        if (subscription !== null) {
          await new Promise<void>((resolve, reject) =>
            unsubscribePush({
              variables: { endpoint: subscription.endpoint },
              onCompleted: settle(resolve, reject),
              onError: reject,
            }),
          );
          await subscription.unsubscribe();
        }
        setEndpoint(null);
      }
      refresh();
      notice.saved();
    } catch (error) {
      // 許可されなかったのか、サーバーなどで失敗したのかで、案内を分ける (#2563)。
      if (error instanceof PushPermissionError) {
        setPermission(error.permission);
      } else if (next && Notification.permission === 'granted') {
        // 許可した後に、ブラウザの購読やサーバーで失敗した。許可の状態は、許可されたものにする。
        setPermission('granted');
      }
      notifySaveFailed(
        t('settings.autosave.failed'),
        !next
          ? t('notifications.unsubscribeError')
          : error instanceof PushPermissionError
            ? t(
                error.permission === 'denied'
                  ? 'notifications.permissionDenied'
                  : 'notifications.permissionDismissed',
              )
            : t('notifications.subscribeError'),
      );
    } finally {
      setBusy(false);
    }
  };

  return (
    <Stack gap="md">
      <Card withBorder>
        <Stack gap="xs">
          <CardTitle icon={Smartphone}>{t('notifications.webPush')}</CardTitle>
          {supported ? (
            <>
              <InfoSwitch
                name={t('notifications.thisDevice')}
                info={t('notifications.preferenceNote')}
                checked={subscribed}
                disabled={busy || endpoint === undefined}
                onChange={(event) => void toggle(event.currentTarget.checked)}
              />
              {/* 受け取れない理由は、押さなくても読めるように出しておく。 */}
              {permission === 'denied' && !subscribed && (
                <Text size="xs" c="dimmed">
                  {t('notifications.permissionDenied')}
                </Text>
              )}
            </>
          ) : (
            <Text size="sm" c="dimmed">
              {t('notifications.pushUnsupported')}
            </Text>
          )}
        </Stack>
      </Card>
      <WatchReminderSettings minutesBefore={data.watchReminderSettings.minutesBefore} />
      <Card withBorder>
        <Stack gap="xs">
          <Group gap={4} wrap="nowrap">
            <CardTitle icon={BellRing}>{t('notifications.kinds')}</CardTitle>
            <InfoPopover name={t('notifications.kinds')}>
              {t('notifications.recipientsNote')}
            </InfoPopover>
          </Group>
          <DataTable>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>{t('notifications.kindColumn')}</Table.Th>
                <Table.Th>{t('notifications.inApp')}</Table.Th>
                <Table.Th>{t('notifications.webPush')}</Table.Th>
                <Table.Th>{t('notifications.ruleReservations')}</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {data.notificationPreferences.map((preference) => {
                const kind = preference.kind as keyof typeof notificationKinds;
                const label = notificationKinds[kind];
                // 管理者にだけ届く種類は、ほかのユーザーには届かないので、設定にも出さない (#1517)。
                if (
                  label === undefined ||
                  (adminKinds.includes(kind) && data.viewer.role !== 'ADMIN')
                ) {
                  return null;
                }
                // NotificationPreference は ID を持たず、Relay が一覧の行と結び付けられないので、種類で探して書き換える。
                const set = (
                  change: Partial<{ inApp: boolean; webPush: boolean; ruleReservations: boolean }>,
                ) => {
                  const input = {
                    inApp: preference.inApp,
                    webPush: preference.webPush,
                    ruleReservations: preference.ruleReservations,
                    ...change,
                  };
                  const write = (store: RecordSourceSelectorProxy) => {
                    const row = store
                      .getRoot()
                      .getLinkedRecords('notificationPreferences')
                      ?.find((record) => record?.getValue('kind') === preference.kind);
                    row?.setValue(input.inApp, 'inApp');
                    row?.setValue(input.webPush, 'webPush');
                    row?.setValue(input.ruleReservations, 'ruleReservations');
                  };
                  const variables = { input: { kind: preference.kind, ...input } };
                  // 種類ごとに 3 つの値をまるごと送るので、前の保存を待ってから送る (設計書 10.2)。待つ間も、変えた値をすぐに画面に出し、
                  // 続けて変えたときは、その値に足して送る。
                  const shown = applyOptimisticMutation(environment, {
                    mutation: preferenceMutation,
                    variables,
                    optimisticUpdater: write,
                  });
                  void save(
                    () =>
                      new Promise<void>((resolve, reject) =>
                        updatePreference({
                          variables,
                          updater: write,
                          onCompleted: settle(resolve, (error) => {
                            // サーバーが拒否したときも updater は値を書くので、読み直して戻す。
                            refresh();
                            reject(error);
                          }),
                          onError: reject,
                        }),
                      ),
                  ).then(() => shown.dispose());
                };

                return (
                  <Table.Tr key={preference.kind}>
                    <Table.Td>
                      <Text size="sm">{t(label)}</Text>
                    </Table.Td>
                    <Table.Td>
                      <Switch
                        aria-label={`${t(label)} ${t('notifications.inApp')}`}
                        checked={preference.inApp}
                        onChange={(event) => set({ inApp: event.currentTarget.checked })}
                      />
                    </Table.Td>
                    <Table.Td>
                      <Switch
                        aria-label={`${t(label)} ${t('notifications.webPush')}`}
                        checked={preference.webPush}
                        onChange={(event) => set({ webPush: event.currentTarget.checked })}
                      />
                    </Table.Td>
                    <Table.Td>
                      {/* ルール予約の切り替えは、予約にまつわる通知でだけ意味がある。 */}
                      {reservationKinds.has(preference.kind) && (
                        <Switch
                          aria-label={`${t(label)} ${t('notifications.ruleReservations')}`}
                          checked={preference.ruleReservations}
                          onChange={(event) =>
                            set({ ruleReservations: event.currentTarget.checked })
                          }
                        />
                      )}
                    </Table.Td>
                  </Table.Tr>
                );
              })}
            </Table.Tbody>
          </DataTable>
        </Stack>
      </Card>
    </Stack>
  );
}

// reservationKinds は、予約にまつわる通知の種類。手動予約は予約したユーザーに、ルール予約はルールを作ったユーザーに届き、
// ルール予約の分を受け取るかどうかを切り替えられる (設計書 6.2)。
const reservationKinds = new Set<string>([
  'RECORDING_STARTED',
  'RECORDING_COMPLETED',
  'RECORDING_FAILED',
  'RERECORDING_AVAILABLE',
  'RESERVATION_CONFLICT',
]);

// settle は、Relay の mutation の結果を、Promise の成功と失敗にする。Relay は、GraphQL のエラーも onCompleted に渡す。
function settle(resolve: () => void, reject: (error: Error) => void) {
  return (_response: unknown, errors: readonly PayloadError[] | null | undefined) => {
    if (errors != null && errors.length > 0) {
      reject(
        Object.assign(new Error(errors[0]?.message ?? 'GraphQL error'), { source: { errors } }),
      );

      return;
    }
    resolve();
  };
}
