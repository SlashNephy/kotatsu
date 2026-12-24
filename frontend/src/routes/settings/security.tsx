import {
  Alert,
  Button,
  Card,
  Code,
  Fieldset,
  Group,
  PinInput,
  SimpleGrid,
  Stack,
  Text,
  TextInput,
  Title,
  Menu,
} from '@mantine/core';
import { LockKeyhole, LogIn, ScanFace, ShieldCheck, RefreshCw, Trash2, Pencil } from 'lucide-react';
import { createFileRoute, Link } from '@tanstack/react-router';
import { Suspense, startTransition, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useRelayEnvironment } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';
import { TotpSecret } from '../../auth/TotpSecret';

import { authApi, type OIDCStatus } from '../../auth/api';
import { settingsErrorMessage } from '../../settings/errors';
import { PasskeyCancelledError, passkeyAvailable, registerPasskey } from '../../auth/passkey';
import { ApiTokens } from '../../settings/ApiTokens';
import { CalendarFeed } from '../../settings/CalendarFeed';
import { IptvFeed } from '../../settings/IptvFeed';
import {
  ErrorBoundary,
  PageLoader,
  useDocumentTitle,
  PageBreadcrumbs,
  CardTitle,
  MoreMenu,
  clearActionNotice,
  notifyActionFailed,
  useConfirm,
} from '../../futon';
import { mutate } from '../../settings/mutate';
import { reauthMethods, useReauthGate } from '../../settings/useReauthGate';
import { SudoCheck, SudoGate } from '../../settings/SudoGate';
import { DeleteAccount } from '../../settings/DeleteAccount';
import type { securityBeginTotpMutation } from './__generated__/securityBeginTotpMutation.graphql';
import type { securityConfirmTotpMutation } from './__generated__/securityConfirmTotpMutation.graphql';
import type { securityDeletePasskeyMutation } from './__generated__/securityDeletePasskeyMutation.graphql';
import type { securityDeleteTotpMutation } from './__generated__/securityDeleteTotpMutation.graphql';
import type { securityQuery } from './__generated__/securityQuery.graphql';
import type { securityRegenerateMutation } from './__generated__/securityRegenerateMutation.graphql';
import type { securityRenamePasskeyMutation } from './__generated__/securityRenamePasskeyMutation.graphql';
import { zonedFormat } from '../../futon';
import { useDataChanges } from '../../changes/DataChanges';
import { LoadErrorAlert } from '../../relay/LoadErrorAlert';

// IdP での再認証か紐付けに失敗して戻ってきたときの理由 (error=oidc_link_taken など) は、useReauthGate が出す。
type SecuritySearch = {
  // linked は、IdP との紐付けを終えて戻ってきたときに oidc になる。
  linked?: 'oidc';
};

const oidcDisabled: OIDCStatus = { enabled: false, displayName: '', linked: false };
const path = '/settings/security';

export const Route = createFileRoute('/settings/security')({
  staticData: { narrow: true, settingsNav: true },
  validateSearch: (search: Record<string, unknown>): SecuritySearch =>
    search['linked'] === 'oidc' ? { linked: 'oidc' } : {},
  // IdP での再認証と紐付けを出すかを確認する。確認できなくても、ほかの方法で再認証できる。
  loader: () => authApi.oidcStatus().catch(() => oidcDisabled),
  component: SecurityPage,
});

const dateTimeFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// SecurityPage は、ログイン中のユーザーの、本人確認の手段と、ほかから使うための手段の設定 (設計書 10.3、#980)。
// パスワード、認証アプリ、パスキー、IdP との紐付け、API トークンを扱う。
function SecurityPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('settings.pages.security.title')]);

  return (
    <Stack gap="md">
      {/* 広い画面では左の設定の一覧で移れるので、パンくずは隠す。 */}
      <PageBreadcrumbs
        hiddenFrom="md"
        items={[
          { label: t('nav.settings'), renderRoot: (props) => <Link {...props} to="/settings" /> },
          { label: t('settings.pages.security.title') },
        ]}
      />
      <Title order={2}>{t('settings.pages.security.title')}</Title>
      <ErrorBoundary fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}>
        <SudoCheck>
          <Suspense fallback={<PageLoader />}>
            <Security />
          </Suspense>
        </SudoCheck>
      </ErrorBoundary>
    </Stack>
  );
}

const query = graphql`
  query securityQuery {
    viewer {
      username
    }
    secondFactors {
      totp
      remainingRecoveryCodes
    }
    passkeys {
      id
      name
      createdAt
      lastUsedAt
    }
    calendarFeed {
      createdAt
      lastUsedAt
    }
    iptvFeed {
      createdAt
      lastUsedAt
    }
    # IPTV のクライアント用の URL は、管理者が有効にしているときだけ発行できる (#1755)。
    systemSettings {
      iptvFeedsEnabled
      # API トークンは、管理者が EPGStation 互換の API を有効にしているときだけ発行できる (#1769)。
      epgstationApiEnabled
    }
    apiTokens {
      id
      name
      createdAt
      lastUsedAt
    }
  }
`;

function Security() {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  const oidc = Route.useLoaderData();
  const search = Route.useSearch();
  // fetchKey を変えると、読み直す。登録や削除の後に、一覧を新しくするのに使う。
  // 読み直す間も画面を出したままにして、作り直したリカバリーコードなどの表示を消さないよう、transition の中で変える。
  const [fetchKey, setFetchKey] = useState(0);
  // ほかの端末で設定を変えたら、読み直す (#503)。
  const viewerChanges = useDataChanges(['VIEWER_SETTINGS']);
  const data = useLazyLoadQuery<securityQuery>(
    query,
    {},
    { fetchKey: `${fetchKey}:${viewerChanges}`, fetchPolicy: 'store-and-network' },
  );
  const refresh = () => startTransition(() => setFetchKey((key) => key + 1));
  const methods = reauthMethods(data.secondFactors, data.passkeys, oidc);
  const gate = useReauthGate(methods, path);
  const [linked, setLinked] = useState(search.linked === 'oidc');
  const fail = (caught: unknown) => notifyActionFailed(settingsErrorMessage(t, caught));
  // run は、前の操作のエラーを消してから、操作を行う。
  const run: Run = (operation, onError, onCancel, onWaiting) => {
    clearActionNotice();
    gate.run(operation, onError, onCancel, onWaiting);
  };

  return (
    <Stack gap="md">
      {gate.modal}
      <SudoGate methods={methods} returnTo={path}>
        {linked && (
          <Alert color="teal" role="status" withCloseButton onClose={() => setLinked(false)}>
            {t('settings.account.oidcLinked', { name: oidc.displayName })}
          </Alert>
        )}

        <Card withBorder>
          <Group justify="space-between" wrap="wrap">
            <CardTitle icon={LockKeyhole}>{t('auth.password')}</CardTitle>
            <Button
              variant="default"
              size="xs"
              renderRoot={(props) => <Link {...props} to="/settings/password" />}
            >
              {t('viewer.changePassword')}
            </Button>
          </Group>
        </Card>

        {/* 操作の途中は、ほかのボタンを押せないようにする。 */}
        <Fieldset variant="unstyled" disabled={gate.busy} p={0} m={0} miw={0}>
          <Stack gap="md">
            <TwoFactor
              totp={data.secondFactors.totp}
              remaining={data.secondFactors.remainingRecoveryCodes}
              onChanged={refresh}
              run={run}
              fail={fail}
              environment={environment}
            />

            <Passkeys
              passkeys={data.passkeys}
              onChanged={refresh}
              run={run}
              fail={fail}
              environment={environment}
            />

            <ApiTokens
              tokens={data.apiTokens}
              enabled={data.systemSettings.epgstationApiEnabled}
              onChanged={refresh}
              run={run}
              fail={fail}
              environment={environment}
            />

            <CalendarFeed
              feed={data.calendarFeed}
              onChanged={refresh}
              run={run}
              fail={fail}
              environment={environment}
            />

            <IptvFeed
              feed={data.iptvFeed}
              enabled={data.systemSettings.iptvFeedsEnabled}
              onChanged={refresh}
              run={run}
              fail={fail}
              environment={environment}
            />

            {/* 紐付いていないときだけ出す。紐付けを外す操作は、パスワードもパスキーもないユーザーを締め出しかねないので設けない。 */}
            {oidc.enabled && !oidc.linked && (
              <OIDCLink displayName={oidc.displayName} run={run} fail={fail} />
            )}
          </Stack>
        </Fieldset>

        <DeleteAccount username={data.viewer.username} run={run} fail={fail} />
      </SudoGate>
    </Stack>
  );
}

type Run = ReturnType<typeof useReauthGate>['run'];

// OIDCLink は、ログイン中のユーザーを IdP のユーザーと紐付ける (設計書 9.4)。再認証してから、IdP へ送り出す。
// IdP から戻ると、この画面に linked=oidc か error=<理由> が付く。
function OIDCLink({
  displayName,
  run,
  fail,
}: {
  displayName: string;
  run: Run;
  fail: (error: unknown) => void;
}) {
  const { t } = useTranslation();
  const link = () =>
    run(async () => {
      const { authorizationUrl } = await authApi.beginOIDCLink(path);
      window.location.assign(authorizationUrl);
    }, fail);

  return (
    <Card withBorder>
      <Stack gap="xs">
        <CardTitle icon={LogIn}>{t('settings.account.oidc', { name: displayName })}</CardTitle>
        <Text size="sm">{t('settings.account.oidcDescription', { name: displayName })}</Text>
        <Group gap="xs">
          <Button size="compact-sm" onClick={link}>
            {t('settings.account.oidcLink', { name: displayName })}
          </Button>
        </Group>
      </Stack>
    </Card>
  );
}

type SectionProps = {
  onChanged: () => void;
  run: Run;
  fail: (error: unknown) => void;
  environment: ReturnType<typeof useRelayEnvironment>;
};

// TwoFactor は、認証アプリ (TOTP) とリカバリーコード。登録と削除、リカバリーコードの作り直しは、再認証してから行う。
function TwoFactor({
  totp,
  remaining,
  onChanged,
  run,
  fail,
  environment,
}: SectionProps & { totp: boolean; remaining: number }) {
  const { t } = useTranslation();
  const [enrollment, setEnrollment] = useState<{ secret: string; uri: string } | null>(null);
  const [code, setCode] = useState('');
  const [codes, setCodes] = useState<readonly string[] | null>(null);

  const begin = () =>
    run(async () => {
      const response = await mutate<securityBeginTotpMutation>(
        environment,
        graphql`
          mutation securityBeginTotpMutation {
            beginTotpEnrollment {
              secret
              uri
            }
          }
        `,
        {},
      );
      setEnrollment(response.beginTotpEnrollment);
      setCode('');
      setCodes(null);
    }, fail);
  const confirm = () =>
    run(async () => {
      const response = await mutate<securityConfirmTotpMutation>(
        environment,
        graphql`
          mutation securityConfirmTotpMutation($code: String!) {
            confirmTotpEnrollment(code: $code) {
              codes
            }
          }
        `,
        { code },
      );
      setEnrollment(null);
      setCodes(response.confirmTotpEnrollment.codes);
      onChanged();
    }, fail);
  const remove = () =>
    run(async () => {
      await mutate<securityDeleteTotpMutation>(
        environment,
        graphql`
          mutation securityDeleteTotpMutation {
            deleteTotp {
              totp
            }
          }
        `,
        {},
      );
      // 認証アプリの登録を消すと、リカバリーコードも使えなくなるので、表示していたものを消す。
      setCodes(null);
      onChanged();
    }, fail);
  const { confirm: ask, modal } = useConfirm();
  const regenerate = () =>
    run(async () => {
      const response = await mutate<securityRegenerateMutation>(
        environment,
        graphql`
          mutation securityRegenerateMutation {
            regenerateRecoveryCodes {
              codes
            }
          }
        `,
        {},
      );
      setCodes(response.regenerateRecoveryCodes.codes);
      onChanged();
    }, fail);

  return (
    <Card withBorder>
      {modal}
      <Stack gap="xs">
        <CardTitle icon={ShieldCheck}>{t('settings.account.twoFactor')}</CardTitle>
        <Text size="sm">
          {totp
            ? t('settings.account.totpEnabled', { count: remaining })
            : t('settings.account.totpDisabled')}
        </Text>
        <Group gap="xs">
          {totp ? (
            <>
              <Button
                leftSection={<RefreshCw size={12} aria-hidden />}
                size="compact-sm"
                variant="default"
                onClick={regenerate}
              >
                {t('settings.account.regenerate')}
              </Button>
              <Button
                leftSection={<Trash2 size={12} aria-hidden />}
                size="compact-sm"
                variant="default"
                color="red"
                onClick={() =>
                  ask({
                    title: t('settings.account.deleteTotp'),
                    message: t('settings.account.deleteTotpConfirm'),
                    confirmLabel: t('settings.account.delete'),
                    onConfirm: remove,
                  })
                }
              >
                {t('settings.account.deleteTotp')}
              </Button>
            </>
          ) : (
            enrollment === null && (
              <Button size="compact-sm" onClick={begin}>
                {t('settings.account.enrollTotp')}
              </Button>
            )
          )}
        </Group>
        {enrollment !== null && (
          <Stack gap="xs">
            <Text size="sm">{t('auth.enroll.description')}</Text>
            <TotpSecret uri={enrollment.uri} secret={enrollment.secret} />
            <PinInput
              styles={{ root: { justifyContent: 'center' } }}
              length={6}
              type="number"
              oneTimeCode
              value={code}
              onChange={setCode}
              aria-label={t('auth.enroll.code')}
            />
            <Group gap="xs">
              <Button size="compact-sm" disabled={code.length !== 6} onClick={confirm}>
                {t('settings.account.confirmTotp')}
              </Button>
              <Button size="compact-sm" variant="subtle" onClick={() => setEnrollment(null)}>
                {t('settings.password.cancel')}
              </Button>
            </Group>
          </Stack>
        )}
        {codes !== null && (
          <Alert color="amber" title={t('settings.account.recoveryCodes')}>
            <Text size="sm">{t('settings.account.recoveryCodesNote')}</Text>
            <SimpleGrid cols={2} spacing={4} mt="xs">
              {codes.map((recoveryCode) => (
                <Code key={recoveryCode}>{recoveryCode}</Code>
              ))}
            </SimpleGrid>
          </Alert>
        )}
      </Stack>
    </Card>
  );
}

type PasskeyItem = {
  id: string;
  name: string;
  createdAt: string;
  lastUsedAt: string | null | undefined;
};

// Passkeys は、パスキーの一覧と、名前の変更、削除、登録。削除と登録は、再認証してから行う。
function Passkeys({
  passkeys,
  onChanged,
  run,
  fail,
  environment,
}: SectionProps & { passkeys: readonly PasskeyItem[] }) {
  const { t } = useTranslation();
  const [name, setName] = useState('');
  const [editing, setEditing] = useState<{ id: string; name: string } | null>(null);
  const { confirm, modal } = useConfirm();
  const available = passkeyAvailable();

  const remove = (id: string) =>
    run(async () => {
      await mutate<securityDeletePasskeyMutation>(
        environment,
        graphql`
          mutation securityDeletePasskeyMutation($id: ID!) {
            deletePasskey(id: $id)
          }
        `,
        { id },
      );
      onChanged();
    }, fail);

  const add = () =>
    run(
      async () => {
        await registerPasskey(name.trim());
        setName('');
        onChanged();
      },
      (caught) => {
        // オーセンティケーターの画面を閉じただけなら、何も示さない。
        if (!(caught instanceof PasskeyCancelledError)) {
          fail(caught);
        }
      },
    );

  return (
    <Card withBorder>
      {modal}
      <Stack gap="xs">
        <CardTitle icon={ScanFace}>{t('settings.account.passkeys')}</CardTitle>
        {passkeys.length === 0 && (
          <Text size="sm" c="dimmed">
            {t('settings.account.noPasskeys')}
          </Text>
        )}
        {passkeys.map((passkey) => (
          <Group key={passkey.id} justify="space-between" wrap="nowrap">
            {editing?.id === passkey.id ? (
              <TextInput
                size="xs"
                miw={0}
                flex={1}
                aria-label={t('settings.account.passkeyName')}
                value={editing.name}
                onChange={(event) =>
                  setEditing({ id: passkey.id, name: event.currentTarget.value })
                }
              />
            ) : (
              <Stack gap={0} miw={0} flex={1}>
                <Text size="sm" truncate>
                  {passkey.name}
                </Text>
                <Text size="xs" c="dimmed">
                  {t('settings.account.passkeyTimes', {
                    created: dateTimeFormat.format(Date.parse(passkey.createdAt)),
                    lastUsed:
                      passkey.lastUsedAt == null
                        ? '-'
                        : dateTimeFormat.format(Date.parse(passkey.lastUsedAt)),
                  })}
                </Text>
              </Stack>
            )}
            <Group gap="xs" wrap="nowrap" flex="none">
              {editing?.id === passkey.id ? (
                <Button
                  size="compact-sm"
                  disabled={editing.name.trim() === ''}
                  onClick={() =>
                    run(async () => {
                      await mutate<securityRenamePasskeyMutation>(
                        environment,
                        graphql`
                          mutation securityRenamePasskeyMutation($id: ID!, $name: String!) {
                            renamePasskey(id: $id, name: $name) {
                              id
                              name
                            }
                          }
                        `,
                        { id: passkey.id, name: editing.name.trim() },
                      );
                      setEditing(null);
                      onChanged();
                    }, fail)
                  }
                >
                  {t('settings.account.save')}
                </Button>
              ) : null}
              {editing?.id === passkey.id ? (
                <Button size="compact-sm" variant="subtle" onClick={() => setEditing(null)}>
                  {t('settings.password.cancel')}
                </Button>
              ) : (
                <MoreMenu name={passkey.name}>
                  <Menu.Item
                    leftSection={<Pencil size={16} aria-hidden />}
                    onClick={() => setEditing({ id: passkey.id, name: passkey.name })}
                  >
                    {t('settings.account.rename')}
                  </Menu.Item>
                  <Menu.Item
                    color="red"
                    leftSection={<Trash2 size={16} aria-hidden />}
                    onClick={() =>
                      confirm({
                        title: t('settings.account.deletePasskeyTitle'),
                        message: t('settings.account.deletePasskeyConfirm', { name: passkey.name }),
                        confirmLabel: t('settings.account.delete'),
                        onConfirm: () => remove(passkey.id),
                      })
                    }
                  >
                    {t('settings.account.delete')}
                  </Menu.Item>
                </MoreMenu>
              )}
            </Group>
          </Group>
        ))}
        {available ? (
          <Group gap="xs" align="flex-end">
            <TextInput
              size="xs"
              label={t('settings.account.newPasskeyName')}
              placeholder={t('settings.account.newPasskeyPlaceholder')}
              value={name}
              onChange={(event) => setName(event.currentTarget.value)}
            />
            <Button size="compact-sm" disabled={name.trim() === ''} onClick={add}>
              {t('settings.account.addPasskey')}
            </Button>
          </Group>
        ) : (
          <Text size="xs" c="dimmed">
            {t('settings.account.passkeyUnavailable')}
          </Text>
        )}
      </Stack>
    </Card>
  );
}
