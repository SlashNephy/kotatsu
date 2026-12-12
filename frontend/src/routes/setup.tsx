import {
  Alert,
  Button,
  Checkbox,
  PasswordInput,
  ScrollArea,
  Stack,
  TextInput,
} from '@mantine/core';
import { createFileRoute, redirect, useNavigate } from '@tanstack/react-router';
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';

import { Disclaimer } from '../about/Disclaimer';
import { authApi } from '../auth/api';
import { AuthCard } from '../auth/AuthCard';
import { authErrorMessage } from '../auth/messages';
import { CredentialTextInput, PasswordStrength, usePasswordStrength } from '../futon';

// maxNameLength は、ユーザー名と表示名の上限 (文字数)。サーバーの maxUsernameLength、maxDisplayNameLength と同じ。
const maxNameLength = 64;

type NameError = 'surroundingSpace' | 'tooLong' | 'control';

// nameError は、サーバー (validName) が拒否する名前なら、その理由を返す。空の名前は、ボタンを押せなくするだけで、理由を出さない。
function nameError(name: string): NameError | null {
  if (name === '') {
    return null;
  }
  if (name.trim() !== name) {
    return 'surroundingSpace';
  }
  // サーバーと同じく、コードポイント (Go の rune) で数える。
  if (Array.from(name).length > maxNameLength) {
    return 'tooLong';
  }
  if (/\p{Cc}/u.test(name)) {
    return 'control';
  }

  return null;
}

export const Route = createFileRoute('/setup')({
  // 管理者を作り終えていれば、ホームへ移る。ホームが、ログインしていなければログインの画面へ移す。
  // 確認できなければ、画面を出す。作れるかどうかは、送ったときにサーバーが決める。
  beforeLoad: async () => {
    const status = await authApi.setupStatus().catch(() => null);
    if (status?.required === false) {
      throw redirect({ to: '/', replace: true });
    }
  },
  component: Setup,
});

// Setup は、最初の管理者を作る画面 (設計書 9.2)。免責事項に同意しなければ、管理者を作らない (#1712)。
function Setup() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [token, setToken] = useState('');
  const [username, setUsername] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [password, setPassword] = useState('');
  const [acceptDisclaimer, setAcceptDisclaimer] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const strength = usePasswordStrength(password, [username, displayName]);
  const usernameError = nameError(username);
  const displayNameError = nameError(displayName);
  // 必須の項目のどれかが空のとき、サーバーが拒否する名前のとき、パスワードが弱すぎるとき、
  // 免責事項に同意していないときは、送れないようにする。
  const canSubmit =
    token.trim() !== '' &&
    username !== '' &&
    usernameError === null &&
    displayName !== '' &&
    displayNameError === null &&
    strength.acceptable &&
    acceptDisclaimer;
  const describeNameError = (error: NameError | null) =>
    error === null ? undefined : t(`auth.nameError.${error}`, { max: maxNameLength });

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setSubmitting(true);
    setError(null);
    try {
      await authApi.setup({
        token: token.trim(),
        username,
        displayName,
        password,
        acceptDisclaimer,
      });
      await navigate({ to: '/login', search: { setup: true } });
    } catch (caught) {
      setError(authErrorMessage(t, caught));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <AuthCard title={t('auth.setup.title')} description={t('auth.setup.description')}>
      <form onSubmit={(event) => void submit(event)}>
        <Stack>
          <TextInput
            label={t('auth.setup.token')}
            value={token}
            onChange={(e) => setToken(e.currentTarget.value)}
            required
            autoComplete="off"
          />
          <CredentialTextInput
            label={t('auth.username')}
            value={username}
            onChange={(e) => setUsername(e.currentTarget.value)}
            error={describeNameError(usernameError)}
            required
            autoComplete="username"
          />
          <TextInput
            label={t('auth.displayName')}
            value={displayName}
            onChange={(e) => setDisplayName(e.currentTarget.value)}
            error={describeNameError(displayNameError)}
            required
          />
          <PasswordInput
            label={t('auth.password')}
            value={password}
            onChange={(e) => setPassword(e.currentTarget.value)}
            required
            autoComplete="new-password"
          />
          <PasswordStrength strength={strength.strength} />
          <ScrollArea.Autosize mah={240} type="auto">
            <Disclaimer />
          </ScrollArea.Autosize>
          <Checkbox
            label={t('auth.setup.acceptDisclaimer')}
            checked={acceptDisclaimer}
            onChange={(e) => setAcceptDisclaimer(e.currentTarget.checked)}
            required
          />
          {error !== null && (
            <Alert color="red" role="alert">
              {error}
            </Alert>
          )}
          <Button type="submit" loading={submitting} disabled={!canSubmit}>
            {t('auth.setup.submit')}
          </Button>
        </Stack>
      </form>
    </AuthCard>
  );
}
