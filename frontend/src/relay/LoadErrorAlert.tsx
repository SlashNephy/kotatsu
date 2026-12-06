import { Alert, Anchor, Button, Group, Text } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { useTranslation } from 'react-i18next';

import { isUnauthenticated } from './environment';

type Props = {
  error: Error;
  // retry は、同じ条件で読み込みを 1 回送り直す。ErrorBoundary の fallback が渡す (#2555)。
  // 省けば、再試行を置かない (同じ操作をもう一度押せば読み直せる画面など)。
  retry?: () => void;
  // message は、通信やサーバーの失敗のときに示す文。省けば、汎用の文を示す。
  message?: string;
};

// LoadErrorAlert は、一覧などの読み込みの失敗を示し、同じ条件で読み直す「再試行」を置く (#2555)。
// ログインしていなければ、読み直しても通らないので、再試行ではなくログインへのリンクを示す。
export function LoadErrorAlert({ error, retry, message }: Props) {
  const { t } = useTranslation();
  if (isUnauthenticated(error)) {
    return (
      <Alert color="amber" role="alert">
        <Anchor component={Link} to="/login">
          {t('guide.signedOut')}
        </Anchor>
      </Alert>
    );
  }

  return (
    <Alert color="amber" role="alert">
      <Group justify="space-between" gap="sm">
        <Text size="sm">{message ?? t('viewer.error')}</Text>
        {retry !== undefined && (
          <Button size="xs" variant="default" onClick={retry}>
            {t('viewer.retry')}
          </Button>
        )}
      </Group>
    </Alert>
  );
}
