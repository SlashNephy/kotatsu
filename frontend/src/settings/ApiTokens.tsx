import {
  Alert,
  Button,
  Card,
  Code,
  CopyButton,
  Group,
  Stack,
  Text,
  TextInput,
} from '@mantine/core';
import { Check, Copy, KeyRound } from 'lucide-react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, type useRelayEnvironment } from 'react-relay';

import type { ApiTokensCreateMutation } from './__generated__/ApiTokensCreateMutation.graphql';
import type { ApiTokensDeleteMutation } from './__generated__/ApiTokensDeleteMutation.graphql';
import { EmptyState, zonedFormat, CardTitle, useConfirm } from '../futon';
import { mutate } from './mutate';
import type { useReauthGate } from './useReauthGate';

const dateTimeFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

export type ApiTokenItem = {
  id: string;
  name: string;
  createdAt: string;
  lastUsedAt: string | null | undefined;
};

type Props = {
  tokens: readonly ApiTokenItem[];
  // enabled は、管理者が EPGStation 互換の API を有効にしているかどうか (#1769)。
  enabled: boolean;
  onChanged: () => void;
  run: ReturnType<typeof useReauthGate>['run'];
  fail: (error: unknown) => void;
  environment: ReturnType<typeof useRelayEnvironment>;
};

// ApiTokens は、読み取り専用の API トークン (#431、設計書 9.8) の一覧と、発行、取り消し。
// 発行は、そのユーザーとして読むことを許すので、再認証してから行う。トークンそのものは、発行した直後にだけ出す。
// 管理者が API を無効にしている間は発行させない (#1769)。発行済みのトークンがあれば、使えないことを示し、取り消しだけを許す。
export function ApiTokens({ tokens, enabled, onChanged, run, fail, environment }: Props) {
  const { t } = useTranslation();
  const { confirm, modal } = useConfirm();
  const [name, setName] = useState('');
  // issued は、発行したばかりのトークン。
  const [issued, setIssued] = useState<{ id: string; token: string } | null>(null);

  const create = () =>
    run(async () => {
      const response = await mutate<ApiTokensCreateMutation>(
        environment,
        graphql`
          mutation ApiTokensCreateMutation($name: String!) {
            createApiToken(name: $name) {
              token
              apiToken {
                id
              }
            }
          }
        `,
        { name: name.trim() },
      );
      const { token, apiToken } = response.createApiToken;
      setIssued({ id: apiToken.id, token });
      setName('');
      onChanged();
    }, fail);

  const revoke = (id: string) =>
    run(async () => {
      await mutate<ApiTokensDeleteMutation>(
        environment,
        graphql`
          mutation ApiTokensDeleteMutation($id: ID!) {
            deleteApiToken(id: $id)
          }
        `,
        { id },
      );
      // 取り消したトークンを出したままにしない。ほかのトークンを取り消したときは、二度と出せないので残す。
      setIssued((current) => (current?.id === id ? null : current));
      onChanged();
    }, fail);

  if (!enabled && tokens.length === 0 && issued === null) {
    return null;
  }

  return (
    <Card withBorder>
      {modal}
      <Stack gap="xs">
        <CardTitle icon={KeyRound}>{t('settings.account.apiTokens')}</CardTitle>
        <Text size="sm" c="dimmed">
          {t('settings.account.apiTokensDescription')}
        </Text>
        {!enabled && (
          <Alert color="gray" role="status">
            {t('settings.account.apiTokensDisabled')}
          </Alert>
        )}
        {enabled && (
          <Group gap="xs" align="flex-end">
            <TextInput
              size="xs"
              label={t('settings.account.newApiTokenName')}
              placeholder={t('settings.account.newApiTokenPlaceholder')}
              maxLength={64}
              value={name}
              onChange={(event) => setName(event.currentTarget.value)}
            />
            <Button size="compact-sm" disabled={name.trim() === ''} onClick={create}>
              {t('settings.account.createApiToken')}
            </Button>
          </Group>
        )}
        {issued !== null && (
          <Alert color="teal" role="status" withCloseButton onClose={() => setIssued(null)}>
            <Stack gap={4}>
              <Text size="sm">{t('settings.account.apiTokenIssued')}</Text>
              <Group gap="xs" wrap="nowrap">
                <Code miw={0} style={{ overflowWrap: 'anywhere' }}>
                  {issued.token}
                </Code>
                <CopyButton value={issued.token}>
                  {({ copied, copy }) => (
                    <Button
                      size="compact-sm"
                      variant="default"
                      flex="none"
                      leftSection={
                        copied ? <Check size={14} aria-hidden /> : <Copy size={14} aria-hidden />
                      }
                      onClick={copy}
                    >
                      {copied ? t('settings.account.copied') : t('settings.account.copy')}
                    </Button>
                  )}
                </CopyButton>
              </Group>
            </Stack>
          </Alert>
        )}
        {tokens.length === 0 && (
          <EmptyState icon={KeyRound} title={t('settings.account.noApiTokens')} />
        )}
        {tokens.map((token) => (
          <Group key={token.id} justify="space-between" wrap="nowrap">
            <Stack gap={0} miw={0} flex={1}>
              <Text size="sm" truncate>
                {token.name}
              </Text>
              <Text size="xs" c="dimmed">
                {t('settings.account.apiTokenTimes', {
                  created: dateTimeFormat.format(Date.parse(token.createdAt)),
                  lastUsed:
                    token.lastUsedAt == null
                      ? '-'
                      : dateTimeFormat.format(Date.parse(token.lastUsedAt)),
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
                  title: t('settings.account.revokeApiTokenTitle'),
                  message: t('settings.account.revokeApiTokenConfirm', { name: token.name }),
                  confirmLabel: t('settings.account.revokeApiToken'),
                  onConfirm: () => revoke(token.id),
                })
              }
            >
              {t('settings.account.revokeApiToken')}
            </Button>
          </Group>
        ))}
      </Stack>
    </Card>
  );
}
