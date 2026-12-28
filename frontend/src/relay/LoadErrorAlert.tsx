import { Alert, Anchor, Button, Group, Text } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { useTranslation } from 'react-i18next';

import { rememberReturnTo } from '../auth/returnTo';
import { graphQLErrorDetails, isUnauthenticated } from './environment';

type Props = {
  error: Error;
  // retry は、同じ条件で読み込みを 1 回送り直す。ErrorBoundary の fallback が渡す (#2555)。
  // 省けば、再試行を置かない (同じ操作をもう一度押せば読み直せる画面など)。
  retry?: () => void;
  // message は、通信やサーバーの失敗のときに示す文。省けば、汎用の文を示す。
  message?: string;
  // reason は、消した録画のリンクを開いたときのように、読み直しても直らない失敗の理由。渡すと、再試行を置かない。
  reason?: string | undefined;
  // rememberReturn は、ログインの後に今の URL へ戻すとき。共有された再生の URL を、ログインしていない端末で開いたときに使う。
  rememberReturn?: boolean;
};

// LoadErrorAlert は、一覧などの読み込みの失敗を示し、同じ条件で読み直す「再試行」を置く (#2555)。
// ログインしていなければ、読み直しても通らないので、再試行ではなくログインへのリンクを示す。
// 画面のバージョンが古いときも同じく、再試行ではなくページの再読み込みを置く (#2864)。
export function LoadErrorAlert({ error, retry, message, reason, rememberReturn = false }: Props) {
  const { t } = useTranslation();
  if (isUnauthenticated(error)) {
    return (
      <Alert color="amber" role="alert">
        <Anchor
          component={Link}
          to="/login"
          onClick={
            rememberReturn
              ? () => rememberReturnTo(window.location.pathname + window.location.search)
              : undefined
          }
        >
          {t('guide.signedOut')}
        </Anchor>
      </Alert>
    );
  }

  if (graphQLErrorDetails(error).code === 'CLIENT_OUTDATED') {
    return (
      <Alert color="amber" role="alert">
        <Group justify="space-between" gap="sm">
          <Text size="sm">{t('clientOutdated.title')}</Text>
          <Button size="xs" variant="default" onClick={() => window.location.reload()}>
            {t('clientOutdated.reload')}
          </Button>
        </Group>
      </Alert>
    );
  }

  return (
    <Alert color="amber" role="alert">
      <Group justify="space-between" gap="sm">
        <Text size="sm">{reason ?? message ?? t('viewer.error')}</Text>
        {retry !== undefined && reason === undefined && (
          <Button size="xs" variant="default" onClick={retry}>
            {t('viewer.retry')}
          </Button>
        )}
      </Group>
    </Alert>
  );
}
