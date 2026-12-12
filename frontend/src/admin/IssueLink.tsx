import { Anchor, Group } from '@mantine/core';
import { ExternalLink } from 'lucide-react';
import { useTranslation } from 'react-i18next';

// issueUrls は、連携の設定で入れるクライアントやトークンを、それぞれのサービスで発行する画面。
export const issueUrls = {
  annictApp: 'https://annict.com/oauth/applications',
  annictToken: 'https://annict.com/settings/apps',
  anilistApp: 'https://anilist.co/settings/developer',
  simklApp: 'https://simkl.com/settings/developer/',
  tmdbToken: 'https://www.themoviedb.org/settings/api',
  googleClient: 'https://console.developers.google.com/auth/clients',
} as const;

// IssueLink は、クライアントやトークンを発行する、サービス name の画面へのリンク。新しいタブで開く。
export function IssueLink({ name, href }: { name: string; href: string }) {
  const { t } = useTranslation();

  return (
    <Anchor href={href} target="_blank" rel="noopener noreferrer" size="xs">
      <Group gap={4} component="span" wrap="nowrap">
        {t('admin.integrations.issueLink', { name })}
        <ExternalLink size={12} aria-hidden />
      </Group>
    </Anchor>
  );
}
