import { Code, Image, Stack, Text } from '@mantine/core';
import { useTranslation } from 'react-i18next';
import { renderSVG } from 'uqr';

// TotpSecret は、認証アプリに登録する QR コードと、読み取れないときに手で入れるキー。ログイン時の登録とセキュリティの設定で、同じ見た目にする。
export function TotpSecret({ uri, secret }: { uri: string; secret: string }) {
  const { t } = useTranslation();

  return (
    <>
      <Image
        src={`data:image/svg+xml;charset=utf-8,${encodeURIComponent(renderSVG(uri))}`}
        alt={t('auth.enroll.qr')}
        w={200}
        h={200}
        mx="auto"
        bg="white"
        p="xs"
        radius="md"
      />
      <Stack gap={4}>
        <Text size="sm">{t('auth.enroll.secret')}</Text>
        <Code block>{secret.match(/.{1,4}/g)?.join(' ')}</Code>
      </Stack>
    </>
  );
}
