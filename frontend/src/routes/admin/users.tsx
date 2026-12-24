import {
  Badge,
  Button,
  Card,
  Group,
  PasswordInput,
  Select,
  Stack,
  Text,
  TextInput,
  ActionIcon,
  Menu,
} from '@mantine/core';
import {
  UserPlus,
  Pencil,
  KeyRound,
  CircleCheck,
  Ban,
  Trash2,
  EllipsisVertical,
} from 'lucide-react';
import { createFileRoute } from '@tanstack/react-router';
import { startTransition, useEffect, useRef, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useRelayEnvironment } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';

import { useDataChanges } from '../../changes/DataChanges';
import { AdminPage } from '../../admin/AdminPage';
import { maxNameLength, nameError, type NameError } from '../../auth/nameError';
import { authApi, type OIDCStatus } from '../../auth/api';
import {
  formatBytes,
  PasswordStrength,
  usePasswordStrength,
  zonedFormat,
  CardTitle,
} from '../../futon';
import { AutoSaveSelect, AutoSaveTextInput } from '../../settings/AutoSaveFields';
import { notifySaved, useSaveNotice } from '../../settings/saveNotice';
import { useAutoSave } from '../../settings/useAutoSave';
import { mutate } from '../../settings/mutate';
import { reauthMethods, useReauthGate } from '../../settings/useReauthGate';
import { SudoGate } from '../../settings/SudoGate';
import type { Role, usersCreateMutation } from './__generated__/usersCreateMutation.graphql';
import type { usersDeleteMutation } from './__generated__/usersDeleteMutation.graphql';
import type { usersDisableMutation } from './__generated__/usersDisableMutation.graphql';
import type { usersEnableMutation } from './__generated__/usersEnableMutation.graphql';
import type { usersQuery } from './__generated__/usersQuery.graphql';
import type { usersResetPasswordMutation } from './__generated__/usersResetPasswordMutation.graphql';
import type {
  UpdateUserInput,
  usersUpdateMutation,
} from './__generated__/usersUpdateMutation.graphql';

const oidcDisabled: OIDCStatus = { enabled: false, displayName: '', linked: false };
const path = '/admin/users';

export const Route = createFileRoute('/admin/users')({
  staticData: { narrow: true, settingsNav: true },
  // IdP での再認証を出すかを確認する。確認できなくても、ほかの方法で再認証できる。
  loader: () => authApi.oidcStatus().catch(() => oidcDisabled),
  component: UsersPage,
});

const dateFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
});

const roles = ['ADMIN', 'MEMBER', 'VIEWER'] as const satisfies readonly Role[];

// UsersPage は、ユーザーを作り、表示名とロールを変え、無効にする、管理者向けの画面 (設計書 9.7、10.3)。
function UsersPage() {
  const { t } = useTranslation();

  return (
    <AdminPage title={t('admin.users.title')}>
      <Users />
    </AdminPage>
  );
}

const query = graphql`
  query usersQuery {
    viewer {
      id
    }
    users {
      id
      username
      displayName
      role
      disabled
      createdAt
      captureUsage {
        count
        bytes
      }
    }
    secondFactors {
      totp
      remainingRecoveryCodes
    }
    passkeys {
      id
    }
  }
`;

function Users() {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  const oidc = Route.useLoaderData();
  // fetchKey を変えると、読み直す。読み直す間も画面を出したままにするため、transition の中で変える。
  const [fetchKey, setFetchKey] = useState(0);
  // ほかの管理者が変えたら、読み直す (#869)。
  const adminChanges = useDataChanges(['ADMIN']);
  const data = useLazyLoadQuery<usersQuery>(
    query,
    {},
    { fetchKey: `${fetchKey}:${adminChanges}`, fetchPolicy: 'store-and-network' },
  );
  const refresh = () => startTransition(() => setFetchKey((key) => key + 1));
  const methods = reauthMethods(data.secondFactors, data.passkeys, oidc);
  const gate = useReauthGate(methods, path);
  const notice = useSaveNotice();
  const { save } = useAutoSave();
  // fail と succeed は、ユーザーを作る、消すなどの操作の結果を、設定の保存と同じ形式で通知する (#1740)。
  const fail = (caught: unknown) => notice.failed(caught);
  const succeed = (text: string) => {
    notifySaved(text);
    refresh();
  };

  return (
    <Stack gap="md">
      {gate.modal}
      <SudoGate methods={methods} returnTo={path}>
        <Card withBorder>
          <Stack gap="xs">
            {data.users.map((user) => (
              <UserRow
                key={user.id}
                user={user}
                self={user.id === data.viewer.id}
                onUpdate={(input) =>
                  save(() =>
                    gate.save(async () => {
                      await mutate<usersUpdateMutation>(
                        environment,
                        graphql`
                          mutation usersUpdateMutation($id: ID!, $input: UpdateUserInput!) {
                            updateUser(id: $id, input: $input) {
                              id
                              displayName
                              role
                            }
                          }
                        `,
                        { id: user.id, input },
                      );
                      refresh();
                    }),
                  )
                }
                onToggle={() =>
                  gate.run(async () => {
                    if (user.disabled) {
                      await mutate<usersEnableMutation>(
                        environment,
                        graphql`
                          mutation usersEnableMutation($id: ID!) {
                            enableUser(id: $id) {
                              id
                              disabled
                            }
                          }
                        `,
                        { id: user.id },
                      );
                    } else {
                      await mutate<usersDisableMutation>(
                        environment,
                        graphql`
                          mutation usersDisableMutation($id: ID!) {
                            disableUser(id: $id) {
                              id
                              disabled
                            }
                          }
                        `,
                        { id: user.id },
                      );
                    }
                    succeed(t('admin.saved'));
                  }, fail)
                }
                onDelete={(onDone) =>
                  gate.run(async () => {
                    await mutate<usersDeleteMutation>(
                      environment,
                      graphql`
                        mutation usersDeleteMutation($id: ID!) {
                          deleteUser(id: $id)
                        }
                      `,
                      { id: user.id },
                    );
                    onDone();
                    succeed(t('admin.users.deleted', { username: user.username }));
                  }, fail)
                }
                onResetPassword={(password, onDone) =>
                  gate.run(async () => {
                    await mutate<usersResetPasswordMutation>(
                      environment,
                      graphql`
                        mutation usersResetPasswordMutation($id: ID!, $password: String!) {
                          resetUserPassword(id: $id, password: $password) {
                            id
                          }
                        }
                      `,
                      { id: user.id, password },
                    );
                    onDone();
                    succeed(t('admin.users.passwordReset', { username: user.username }));
                  }, fail)
                }
              />
            ))}
          </Stack>
        </Card>

        <CreateUser
          onCreate={(input, onDone) =>
            gate.run(async () => {
              const response = await mutate<usersCreateMutation>(
                environment,
                graphql`
                  mutation usersCreateMutation($input: CreateUserInput!) {
                    createUser(input: $input) {
                      id
                      username
                    }
                  }
                `,
                { input },
              );
              onDone();
              succeed(t('admin.users.created', { username: response.createUser.username }));
            }, fail)
          }
        />
      </SudoGate>
    </Stack>
  );
}

type UserItem = {
  id: string;
  username: string;
  displayName: string;
  role: Role;
  disabled: boolean;
  createdAt: string;
  captureUsage: { readonly count: number; readonly bytes: number } | null | undefined;
};

function useRoleOptions() {
  const { t } = useTranslation();

  return roles.map((role) => ({ value: role, label: t(`admin.users.roles.${role}`) }));
}

// UserRow は、ユーザー 1 人の行。表示名とロールの変更、無効と有効の切り替え、パスワードの設定し直し、削除ができる。
// 自分自身は、無効にも削除にもできないので、ボタンを出さない。自分のアカウントは、セキュリティの設定から消す。
function UserRow({
  user,
  self,
  onUpdate,
  onToggle,
  onDelete,
  onResetPassword,
}: {
  user: UserItem;
  self: boolean;
  onUpdate: (input: UpdateUserInput) => Promise<boolean>;
  onToggle: () => void;
  onDelete: (onDone: () => void) => void;
  onResetPassword: (password: string, onDone: () => void) => void;
}) {
  const { t } = useTranslation();
  const roleOptions = useRoleOptions();
  const [mode, setMode] = useState<'view' | 'edit' | 'password' | 'delete'>('view');
  const [password, setPassword] = useState('');
  const strength = usePasswordStrength(password, [user.username, user.displayName]);
  const [confirmation, setConfirmation] = useState('');
  // ボタンの並びと入力のフォームを入れ替えると、押したボタンが消え、フォーカスが body に落ちる (#2549)。
  // 開いたら最初の入力へ、閉じたら開いたボタン (メニューから開いたときはメニューのボタン) へ、フォーカスを移す。
  const row = useRef<HTMLDivElement | null>(null);
  const openedBy = useRef<'edit' | 'password' | 'delete' | null>(null);
  const moved = useRef(false);
  const open = (next: 'edit' | 'password' | 'delete') => {
    openedBy.current = next;
    moved.current = true;
    setMode(next);
  };
  useEffect(() => {
    if (!moved.current) {
      return;
    }
    moved.current = false;
    const target =
      mode === 'view'
        ? row.current?.querySelector<HTMLElement>(
            `[data-open="${openedBy.current === 'edit' ? 'edit' : 'menu'}"]`,
          )
        : row.current?.querySelector<HTMLElement>('input');
    target?.focus();
  }, [mode]);
  // close は、入力を破棄して、行を閉じる。やめたときと、保存したときに使う。
  const close = () => {
    setPassword('');
    setConfirmation('');
    moved.current = true;
    setMode('view');
  };
  // サーバーが新しいロールを足したときは、名前をそのまま出す。
  const knownRole = roles.find((known) => known === user.role);

  return (
    <Stack gap={4} data-user={user.username} ref={row}>
      <Group justify="space-between" wrap="nowrap" align="flex-start">
        <Stack gap={0} miw={0} flex={1}>
          <Group gap="xs">
            <Text fw={700} truncate>
              {user.displayName}
            </Text>
            <Text size="sm" c="dimmed">
              @{user.username}
            </Text>
            <Badge size="sm" variant="light" color={user.role === 'ADMIN' ? 'orange' : 'gray'}>
              {knownRole === undefined ? user.role : t(`admin.users.roles.${knownRole}`)}
            </Badge>
            {self && (
              <Badge size="sm" variant="outline">
                {t('admin.users.you')}
              </Badge>
            )}
            {user.disabled && (
              <Badge size="sm" variant="light" color="red">
                {t('admin.users.disabled')}
              </Badge>
            )}
          </Group>
          <Text size="xs" c="dimmed">
            {t('admin.users.createdAt', { at: dateFormat.format(Date.parse(user.createdAt)) })}
          </Text>
          {user.captureUsage != null && user.captureUsage.count > 0 && (
            <Text size="xs" c="dimmed">
              {t('admin.users.captureUsage', {
                count: user.captureUsage.count,
                size: formatBytes(user.captureUsage.bytes),
              })}
            </Text>
          )}
        </Stack>
        {mode === 'view' && (
          <Group gap="xs" justify="flex-end" flex="none" wrap="nowrap">
            <Button
              leftSection={<Pencil size={12} aria-hidden />}
              size="compact-sm"
              variant="default"
              data-open="edit"
              onClick={() => open('edit')}
            >
              {t('admin.users.edit')}
            </Button>
            {/* めったに使わない操作は、メニューにまとめる。 */}
            <Menu position="bottom-end" withinPortal>
              <Menu.Target>
                <ActionIcon
                  variant="subtle"
                  color="gray"
                  data-open="menu"
                  aria-label={t('admin.users.menu', { name: user.displayName })}
                >
                  <EllipsisVertical size={18} aria-hidden />
                </ActionIcon>
              </Menu.Target>
              <Menu.Dropdown>
                <Menu.Item
                  leftSection={<KeyRound size={16} aria-hidden />}
                  onClick={() => open('password')}
                >
                  {t('admin.users.resetPassword')}
                </Menu.Item>
                {!self && (
                  <Menu.Item
                    leftSection={
                      user.disabled ? (
                        <CircleCheck size={16} aria-hidden />
                      ) : (
                        <Ban size={16} aria-hidden />
                      )
                    }
                    onClick={onToggle}
                  >
                    {user.disabled ? t('admin.users.enable') : t('admin.users.disable')}
                  </Menu.Item>
                )}
                {!self && (
                  <Menu.Item
                    color="red"
                    leftSection={<Trash2 size={16} aria-hidden />}
                    onClick={() => open('delete')}
                  >
                    {t('admin.users.delete')}
                  </Menu.Item>
                )}
              </Menu.Dropdown>
            </Menu>
          </Group>
        )}
      </Group>
      {/* 表示名は欄を離れたときか Enter で、ロールは選んだらすぐ保存する (#1740)。 */}
      {mode === 'edit' && (
        <Group gap="xs" align="flex-start">
          <AutoSaveTextInput
            size="xs"
            label={t('admin.users.displayName')}
            required
            value={user.displayName}
            onSave={(displayName) => onUpdate({ displayName })}
          />
          <AutoSaveSelect
            size="xs"
            w={140}
            label={t('admin.users.role')}
            data={roleOptions}
            value={user.role}
            onSave={(value) => {
              const role = roles.find((known) => known === value);

              return role === undefined ? Promise.resolve(false) : onUpdate({ role });
            }}
          />
          <Button size="compact-sm" variant="default" mt={22} onClick={close}>
            {t('admin.users.close')}
          </Button>
        </Group>
      )}
      {mode === 'delete' && (
        <Stack gap={4}>
          <Text size="sm">{t('admin.users.deleteHelp', { username: user.username })}</Text>
          <Group gap="xs" align="flex-end">
            <TextInput
              size="xs"
              style={{ flex: '1 1 240px' }}
              label={t('admin.users.deleteConfirm', { username: user.username })}
              autoComplete="off"
              value={confirmation}
              onChange={(event) => setConfirmation(event.currentTarget.value)}
            />
            <Button
              size="compact-sm"
              color="red"
              disabled={confirmation !== user.username}
              onClick={() => onDelete(close)}
            >
              {t('admin.users.delete')}
            </Button>
            <Button size="compact-sm" variant="subtle" onClick={close}>
              {t('admin.users.cancel')}
            </Button>
          </Group>
        </Stack>
      )}
      {mode === 'password' && (
        <Stack gap={4}>
          <Group gap="xs" align="flex-end">
            <PasswordInput
              size="xs"
              style={{ flex: '1 1 240px' }}
              label={t('admin.users.newPassword')}
              autoComplete="new-password"
              value={password}
              onChange={(event) => setPassword(event.currentTarget.value)}
            />
            <Button
              size="compact-sm"
              disabled={!strength.acceptable}
              onClick={() => onResetPassword(password, close)}
            >
              {t('admin.save')}
            </Button>
            <Button size="compact-sm" variant="subtle" onClick={close}>
              {t('admin.users.cancel')}
            </Button>
          </Group>
          <PasswordStrength strength={strength.strength} />
        </Stack>
      )}
    </Stack>
  );
}

// CreateUser は、ユーザーを作るフォーム。パスワードを省くと、パスワードを持たないユーザーにする。
function CreateUser({
  onCreate,
}: {
  onCreate: (
    input: { username: string; displayName: string; role: Role; password: string | null },
    onDone: () => void,
  ) => void;
}) {
  const { t } = useTranslation();
  const roleOptions = useRoleOptions();
  const [username, setUsername] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [role, setRole] = useState<Role>('MEMBER');
  const [password, setPassword] = useState('');
  const strength = usePasswordStrength(password, [username, displayName]);
  // 前後の空白は、送るときに取り除く。
  const usernameError = nameError(username.trim());
  const displayNameError = nameError(displayName.trim());
  const describeNameError = (error: NameError | null) =>
    error === null ? undefined : t(`auth.nameError.${error}`, { max: maxNameLength });
  const canSubmit =
    username.trim() !== '' &&
    usernameError === null &&
    displayNameError === null &&
    (password === '' || strength.acceptable);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    // 空白だけのユーザー名は、required を通っても送らない。
    if (!canSubmit) {
      return;
    }
    onCreate(
      {
        username: username.trim(),
        displayName: displayName.trim() || username.trim(),
        role,
        password: password === '' ? null : password,
      },
      () => {
        setUsername('');
        setDisplayName('');
        setRole('MEMBER');
        setPassword('');
      },
    );
  };

  return (
    <Card withBorder>
      <form onSubmit={submit}>
        <Stack gap="xs">
          <CardTitle icon={UserPlus}>{t('admin.users.create')}</CardTitle>
          <Group gap="xs" align="flex-start">
            <TextInput
              size="xs"
              flex="1 1 12em"
              label={t('admin.users.username')}
              required
              autoComplete="off"
              value={username}
              error={describeNameError(usernameError)}
              onChange={(event) => setUsername(event.currentTarget.value)}
            />
            <TextInput
              size="xs"
              flex="1 1 12em"
              label={t('admin.users.displayName')}
              placeholder={username}
              value={displayName}
              error={describeNameError(displayNameError)}
              onChange={(event) => setDisplayName(event.currentTarget.value)}
            />
            <Select
              size="xs"
              flex="1 1 10em"
              label={t('admin.users.role')}
              data={roleOptions}
              value={role}
              allowDeselect={false}
              onChange={(value) => value !== null && setRole(value as Role)}
            />
          </Group>
          <Text size="xs" c="dimmed">
            {t('admin.users.roleHelp')}
          </Text>
          <PasswordInput
            size="xs"
            label={t('admin.users.password')}
            description={t('admin.users.passwordHelp')}
            autoComplete="new-password"
            value={password}
            onChange={(event) => setPassword(event.currentTarget.value)}
          />
          <PasswordStrength strength={strength.strength} />
          <Group>
            <Button type="submit" size="compact-sm" disabled={!canSubmit}>
              {t('admin.users.create')}
            </Button>
          </Group>
        </Stack>
      </form>
    </Card>
  );
}
