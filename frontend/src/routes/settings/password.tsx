import { Alert, Anchor, Button, PasswordInput, Stack, Text } from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { Suspense, useEffect, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';

import { authApi, type OIDCStatus } from '../../auth/api';
import { AuthCard } from '../../auth/AuthCard';
import { oidcErrorMessage } from '../../auth/messages';
import { Reauthenticate } from '../../auth/Reauthenticate';
import { ErrorBoundary, PageLoader, PasswordStrength, usePasswordStrength } from '../../futon';
import { graphQLErrorDetails, isUnauthenticated } from '../../relay/environment';
import type { passwordChangeMutation } from './__generated__/passwordChangeMutation.graphql';
import type { passwordViewerQuery } from './__generated__/passwordViewerQuery.graphql';

type PasswordSearch = {
  // error は、IdP での再認証に失敗して戻ってきたときの理由 (oidc_denied など)。
  error?: string;
};

const oidcDisabled: OIDCStatus = { enabled: false, displayName: '', linked: false };

const passwordReasons = ['too_short', 'too_long', 'blocklisted', 'breached', 'too_weak'] as const;

const path = '/settings/password';

export const Route = createFileRoute('/settings/password')({
  validateSearch: (search: Record<string, unknown>): PasswordSearch =>
    typeof search['error'] === 'string' && search['error'] !== '' ? { error: search['error'] } : {},
  // IdP での再認証を出すかを確認する。確認できなくても、ほかの方法で再認証できる。
  loader: () => authApi.oidcStatus().catch(() => oidcDisabled),
  component: ChangePasswordPage,
});

// ChangePasswordPage は、ログイン中のユーザーのパスワードを変える画面 (設計書 9.3)。
// パスワードを持たないユーザー (OIDC やパスキーだけで使う) なら、パスワードを設定する。
function ChangePasswordPage() {
  const { t } = useTranslation();

  return (
    <AuthCard title={t('settings.password.title')}>
      <ErrorBoundary
        fallback={(error) =>
          isUnauthenticated(error) ? (
            <Alert color="amber">
              <Anchor component={Link} to="/login">
                {t('settings.password.signedOut')}
              </Anchor>
            </Alert>
          ) : (
            <Alert color="amber">{t('viewer.error')}</Alert>
          )
        }
      >
        <Suspense fallback={<PageLoader />}>
          <ChangePassword />
        </Suspense>
      </ErrorBoundary>
    </AuthCard>
  );
}

function ChangePassword() {
  const { t } = useTranslation();
  const { error: oidcError } = Route.useSearch();
  const oidc = Route.useLoaderData();
  const data = useLazyLoadQuery<passwordViewerQuery>(
    graphql`
      query passwordViewerQuery {
        viewer {
          username
          displayName
        }
        secondFactors {
          totp
          remainingRecoveryCodes
        }
        passkeys {
          id
        }
      }
    `,
    {},
    // 再認証の後に、登録した第二要素が変わっていることがあるので、毎回再取得する。前に読んだものがあれば、それを出しながら再取得する。
    { fetchPolicy: 'store-and-network' },
  );
  const [commit, inFlight] = useMutation<passwordChangeMutation>(graphql`
    mutation passwordChangeMutation($password: String!) {
      changePassword(password: $password)
    }
  `);
  const [password, setPassword] = useState('');
  const strength = usePasswordStrength(password, [data.viewer.username, data.viewer.displayName]);
  const [error, setError] = useState<string | null>(
    oidcError === undefined ? null : oidcErrorMessage(t, oidcError),
  );
  const [done, setDone] = useState(false);
  // checking は、開いたときに、再認証が要るかを確認している途中かどうか。
  const [checking, setChecking] = useState(true);
  // reauthentication は、出している再認証の画面。出していなければ null。
  // resend は、再認証を終えたら変更を送り直すパスワード。変えようとして再認証を求められたときだけ持つ。
  const [reauthentication, setReauthentication] = useState<{ resend?: string } | null>(null);
  // ほかの重要な操作のある画面の SudoGate と同じく、開いたときに、必要なら再認証させる (#981)。
  // IdP で再認証すると、ページを離れ、入れたパスワードが消えるため。この画面は全体がカードなので、カードを重ねる
  // SudoGate ではなく、フォームの代わりに再認証の画面を出す。
  // 確認が済むまでは、フォームを出さない。入力の途中で再認証の画面に替わると、残りの文字が欄に入らず、
  // 途中までのパスワードを設定するおそれがあるため。
  // 確認できなくても、入力は始めさせる。必要なら、変えるときに再認証を求められる。
  useEffect(() => {
    let active = true;
    authApi
      .reauthenticationStatus()
      .then(
        ({ recent }) => {
          if (active && !recent) {
            setReauthentication({});
          }
        },
        () => undefined,
      )
      .finally(() => {
        if (active) {
          setChecking(false);
        }
      });

    return () => {
      active = false;
    };
  }, []);

  // change は、パスワードを value に変える。再認証を求められたら、終えた後に、欄の値ではなく同じ value を送り直す。
  const change = (value: string) => {
    setError(null);
    setDone(false);
    commit({
      variables: { password: value },
      onCompleted: () => {
        setDone(true);
        setPassword('');
      },
      onError: (caught) => {
        const details = graphQLErrorDetails(caught);
        if (details.code === 'REAUTHENTICATION_REQUIRED') {
          setReauthentication({ resend: value });

          return;
        }
        const reason = passwordReasons.find((known) => known === details.reason);
        if (details.code === 'BAD_USER_INPUT' && reason !== undefined) {
          setError(t(`password.rejected.${reason}`));
        } else if (details.code === 'UNAUTHENTICATED') {
          // 画面を開いている間に、セッションが切れた。
          setError(t('auth.errors.UNAUTHENTICATED'));
        } else {
          setError(t('auth.errors.unknown'));
        }
      },
    });
  };

  const submit = (event: FormEvent) => {
    event.preventDefault();
    change(password);
  };

  if (checking) {
    return <PageLoader />;
  }

  if (reauthentication !== null) {
    return (
      <Stack>
        {/* IdP での再認証に失敗して戻ってきたときの理由。 */}
        {error !== null && (
          <Alert color="red" role="alert">
            {error}
          </Alert>
        )}
        <Reauthenticate
          methods={{
            totp: data.secondFactors.totp,
            recoveryCode: data.secondFactors.remainingRecoveryCodes > 0,
            passkey: data.passkeys.length > 0,
            oidc,
          }}
          returnTo={path}
          // 変えようとして再認証を求められたときは、押したときのパスワードで、もう一度変更を試みる。
          // 開いたときの再認証なら、入力に進む。
          onDone={() => {
            setReauthentication(null);
            setError(null);
            if (reauthentication.resend !== undefined) {
              change(reauthentication.resend);
            }
          }}
        />
        <Anchor
          component="button"
          type="button"
          size="sm"
          onClick={() => setReauthentication(null)}
        >
          {t('settings.password.cancel')}
        </Anchor>
      </Stack>
    );
  }

  return (
    <form onSubmit={submit}>
      <Stack>
        <Text size="sm" c="dimmed">
          {t('settings.password.description')}
        </Text>
        {/* パスワードマネージャーが、どのアカウントのパスワードかを判断できるよう、ユーザー名を渡す。 */}
        <input
          type="text"
          name="username"
          autoComplete="username"
          value={data.viewer.username}
          readOnly
          hidden
        />
        <PasswordInput
          label={t('settings.password.new')}
          value={password}
          onChange={(e) => setPassword(e.currentTarget.value)}
          required
          autoComplete="new-password"
        />
        <PasswordStrength strength={strength.strength} />
        {error !== null && (
          <Alert color="red" role="alert">
            {error}
          </Alert>
        )}
        {done && (
          <Alert color="teal" role="status">
            {t('settings.password.done')}
          </Alert>
        )}
        <Button type="submit" loading={inFlight} disabled={!strength.acceptable}>
          {t('settings.password.submit')}
        </Button>
        <Anchor component={Link} to="/" size="sm">
          {t('notFound.back')}
        </Anchor>
      </Stack>
    </form>
  );
}
