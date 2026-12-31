import { Badge, Button, Card, Group, Stack, Text } from '@mantine/core';
import { Blocks } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { graphql, type useRelayEnvironment } from 'react-relay';

import type { OAuthGrantsDeleteMutation } from './__generated__/OAuthGrantsDeleteMutation.graphql';
import { EmptyState, zonedFormat, CardTitle, useConfirm } from '../futon';
import { mutate } from './mutate';

const dateTimeFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

export type OAuthGrantItem = {
  id: string;
  clientId: string;
  clientName: string;
  scopes: readonly string[];
  createdAt: string;
  lastUsedAt: string | null | undefined;
};

type Props = {
  grants: readonly OAuthGrantItem[];
  onChanged: () => void;
  // run は、操作を行い、失敗したら onError を呼ぶ。取り消しは再認証を求めないので、再認証の画面は要らない。
  run: (operation: () => Promise<void>, onError: (error: unknown) => void) => void;
  fail: (error: unknown) => void;
  environment: ReturnType<typeof useRelayEnvironment>;
};

// clientHost は、クライアントの ID (メタデータの URL) のホストを返す。名前はクライアントが自分で名乗るので、ホストも並べて出す。
export function clientHost(clientId: string): string {
  try {
    return new URL(clientId).host;
  } catch {
    return clientId;
  }
}

// OAuthGrants は、連携中の MCP のクライアント (#965、設計書 9.9) の一覧と、取り消し。
// 取り消しは、権限を広げず、乗っ取られた後の被害を抑える操作なので、再認証を求めない。
export function OAuthGrants({ grants, onChanged, run, fail, environment }: Props) {
  const { t } = useTranslation();
  const { confirm, modal } = useConfirm();
  const revoke = (id: string) =>
    run(async () => {
      await mutate<OAuthGrantsDeleteMutation>(
        environment,
        graphql`
          mutation OAuthGrantsDeleteMutation($id: ID!) {
            deleteOAuthGrant(id: $id)
          }
        `,
        { id },
      );
      onChanged();
    }, fail);

  return (
    <Card withBorder>
      {modal}
      <Stack gap="xs">
        <CardTitle icon={Blocks}>{t('settings.account.oauthGrants')}</CardTitle>
        <Text size="sm" c="dimmed">
          {t('settings.account.oauthGrantsDescription')}
        </Text>
        {grants.length === 0 && (
          <EmptyState
            icon={Blocks}
            title={t('settings.account.noOAuthGrants')}
            noHint="no-action"
          />
        )}
        {grants.map((grant) => (
          <Group key={grant.id} justify="space-between" wrap="nowrap">
            <Stack gap={2} miw={0} flex={1}>
              <Group gap={6} wrap="nowrap" miw={0}>
                <Text size="sm" truncate>
                  {grant.clientName}
                </Text>
                <Text size="xs" c="dimmed" truncate>
                  {clientHost(grant.clientId)}
                </Text>
              </Group>
              <Group gap={4}>
                {grant.scopes.map((scope) => (
                  <Badge key={scope} size="xs" variant="light">
                    {t(scope === 'mcp:write' ? 'oauth.scopeWrite' : 'oauth.scopeRead')}
                  </Badge>
                ))}
              </Group>
              <Text size="xs" c="dimmed">
                {t('settings.account.oauthGrantTimes', {
                  created: dateTimeFormat.format(Date.parse(grant.createdAt)),
                  lastUsed:
                    grant.lastUsedAt == null
                      ? '-'
                      : dateTimeFormat.format(Date.parse(grant.lastUsedAt)),
                })}
              </Text>
            </Stack>
            <Button
              size="compact-sm"
              variant="default"
              color="red"
              flex="none"
              onClick={() =>
                confirm({
                  title: t('settings.account.revokeOAuthGrantTitle'),
                  message: t('settings.account.revokeOAuthGrantConfirm', {
                    name: grant.clientName,
                  }),
                  confirmLabel: t('settings.account.revokeOAuthGrant'),
                  onConfirm: () => revoke(grant.id),
                })
              }
            >
              {t('settings.account.revokeOAuthGrant')}
            </Button>
          </Group>
        ))}
      </Stack>
    </Card>
  );
}
