import { Alert, Anchor, Button, Divider, PinInput, Stack, Text, TextInput } from '@mantine/core';
import { createFileRoute, useNavigate } from '@tanstack/react-router';
import { ScanFace } from 'lucide-react';
import { useId, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';

import { AuthError, authApi, type SecondFactor as Method } from '../../auth/api';
import { AuthCard } from '../../auth/AuthCard';
import { afterLoginURL } from '../../auth/returnTo';
import { authErrorMessage } from '../../auth/messages';
import { passkeyAvailable, verifyWithPasskey } from '../../auth/passkey';

const allMethods: readonly Method[] = ['totp', 'passkey', 'recovery_code'];

type SecondFactorSearch = {
  // methods は、ユーザーが登録した第二要素。パスワードを検証した応答から受け取る。
  methods?: Method[];
};

export const Route = createFileRoute('/login/second-factor')({
  validateSearch: (search: Record<string, unknown>): SecondFactorSearch => {
    const methods = search['methods'];
    if (!Array.isArray(methods)) {
      return {};
    }

    const known = allMethods.filter((method) => methods.includes(method));

    // 知っている種類が 1 つもなければ、画面を直接開いたときと同じく、コードの入力を出す。
    return known.length > 0 ? { methods: known } : {};
  },
  component: SecondFactor,
});

// SecondFactor は、パスキー、認証アプリのコード、リカバリーコードのどれかで、ログインを完了させる画面。
function SecondFactor() {
  const { t } = useTranslation();
  // totpDescriptionId は、認証アプリのコードの説明の id。コードの欄の説明として結び付ける。
  const totpDescriptionId = useId();
  const navigate = useNavigate();
  // 画面を直接開いたときは、登録した第二要素が分からないので、コードの入力を出す。
  const { methods = ['totp', 'recovery_code'] } = Route.useSearch();
  const hasPasskey = methods.includes('passkey');
  const hasCode = methods.includes('totp') || methods.includes('recovery_code');
  // 使っていないリカバリーコードがなければ、サーバーは methods に recovery_code を入れない (#2341)。
  const hasRecoveryCode = methods.includes('recovery_code');
  const [useRecovery, setUseRecovery] = useState(false);
  const [code, setCode] = useState('');
  const [error, setError] = useState<string | null>(null);
  // passkeyError は、パスキーでの確認のエラー。コードの入力欄のエラーと分けて、ボタンの近くに出す。
  const [passkeyError, setPasskeyError] = useState<string | null>(null);
  // submitting は、返事を待っている方法。押したボタンだけにスピナーを出し、ほかは押せなくする。
  const [submitting, setSubmitting] = useState<'code' | 'passkey' | null>(null);

  // complete は、verify でログインを完了させる。待っているログインが切れていれば、パスワードの入力に戻す。
  const complete = async (
    method: 'code' | 'passkey',
    verify: () => Promise<unknown>,
    report: (message: string) => void,
  ) => {
    setSubmitting(method);
    setError(null);
    setPasskeyError(null);
    try {
      await verify();
      // セッションの Cookie が入ったので、画面を読み直して、ログイン後のデータを再取得する。
      window.location.assign(afterLoginURL());
    } catch (caught) {
      if (caught instanceof AuthError && caught.code === 'LOGIN_REQUIRED') {
        await navigate({ to: '/login' });

        return;
      }
      report(authErrorMessage(t, caught));
      setCode('');
    } finally {
      setSubmitting(null);
    }
  };

  const submit = (event: FormEvent) => {
    event.preventDefault();
    void complete(
      'code',
      () => (useRecovery ? authApi.recoveryCode(code.trim()) : authApi.totp(code)),
      setError,
    );
  };

  const verifyPasskey = () =>
    void complete(
      'passkey',
      () => verifyWithPasskey(authApi.beginPasskeySecondFactor, authApi.confirmPasskeySecondFactor),
      setPasskeyError,
    );

  return (
    <AuthCard title={t('auth.secondFactor.title')}>
      {hasPasskey && (
        <Stack gap="xs">
          <Text size="sm">{t('auth.secondFactor.passkeyDescription')}</Text>
          <Button
            loading={submitting === 'passkey'}
            disabled={!passkeyAvailable() || submitting !== null}
            onClick={verifyPasskey}
            leftSection={<ScanFace size={16} aria-hidden />}
          >
            {t('auth.secondFactor.passkey')}
          </Button>
          {!passkeyAvailable() && (
            <Text size="xs" c="dimmed">
              {t('auth.secondFactor.passkeyUnavailable')}
            </Text>
          )}
          {passkeyError !== null && (
            <Alert color="red" role="alert">
              {passkeyError}
            </Alert>
          )}
        </Stack>
      )}
      {hasPasskey && hasCode && <Divider label={t('auth.secondFactor.or')} />}
      {hasCode && (
        <form onSubmit={submit}>
          <Stack>
            {useRecovery ? (
              <Stack gap={4}>
                <Text size="sm" ta="center">
                  {t('auth.secondFactor.recoveryDescription')}
                </Text>
                <TextInput
                  label={t('auth.secondFactor.recoveryCode')}
                  value={code}
                  onChange={(e) => setCode(e.currentTarget.value)}
                  placeholder="xxxxx-xxxxx"
                  autoComplete="off"
                  required
                  my="md"
                />
              </Stack>
            ) : (
              <Stack gap={4}>
                <Text id={totpDescriptionId} size="sm" ta="center">
                  {t('auth.secondFactor.totpDescription')}
                </Text>
                <PinInput
                  aria-label={t('auth.secondFactor.totp')}
                  length={6}
                  type="number"
                  oneTimeCode
                  placeholder=""
                  my="md"
                  styles={{ root: { justifyContent: 'center' } }}
                  value={code}
                  onChange={setCode}
                  // 説明を、欄を包むグループの説明として結び付ける。欄へフォーカスを移すと、上の説明が読み上げられないため。
                  // 欄の aria-describedby は Mantine が上書きするので、グループに付ける。
                  aria-describedby={totpDescriptionId}
                  // 6 つの欄を見分けられるよう、何桁目かを名前にする。付けなければ、どの欄も Mantine の既定の「PinInput」になる。
                  getInputProps={(index) => ({
                    'aria-label': t('auth.secondFactor.totpDigit', { index: index + 1 }),
                  })}
                  // パスキーがなければ、この画面ですることはコードを打つことだけなので、最初の欄へフォーカスを移す (#2626)。
                  // oxlint-disable-next-line jsx-a11y/no-autofocus -- パスワードの直後にコードを打つ画面で、打つ欄が決まっているため
                  autoFocus={!hasPasskey}
                />
              </Stack>
            )}
            {error !== null && (
              <Alert color="red" role="alert">
                {error}
              </Alert>
            )}
            <Button
              type="submit"
              loading={submitting === 'code'}
              disabled={(useRecovery ? code.trim() === '' : code.length < 6) || submitting !== null}
            >
              {t('auth.secondFactor.submit')}
            </Button>
            {hasRecoveryCode && (
              <Anchor
                component="button"
                type="button"
                size="sm"
                style={{ alignSelf: 'center' }}
                onClick={() => {
                  setUseRecovery(!useRecovery);
                  setCode('');
                  setError(null);
                }}
              >
                {useRecovery
                  ? t('auth.secondFactor.useTOTP')
                  : t('auth.secondFactor.useRecoveryCode')}
              </Anchor>
            )}
          </Stack>
        </form>
      )}
    </AuthCard>
  );
}
