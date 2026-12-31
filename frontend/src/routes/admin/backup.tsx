import { ActionIcon, Alert, Button, Card, Code, Group, Stack, Text, Textarea } from '@mantine/core';
import { createFileRoute } from '@tanstack/react-router';
import { Trash2, CalendarClock, DatabaseBackup, KeyRound } from 'lucide-react';
import { startTransition, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useRelayEnvironment } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';

import { useDataChanges } from '../../changes/DataChanges';
import { AdminPage } from '../../admin/AdminPage';
import { UpdatedAt } from '../../admin/UpdatedAt';
import { EmptyState, formatBytes, zonedFormat, CardTitle, useConfirm } from '../../futon';
import { AutoSaveNumberInput } from '../../settings/AutoSaveFields';
import { mutate } from '../../settings/mutate';
import { useAutoSave } from '../../settings/useAutoSave';
import type { backupAddRecipientMutation } from './__generated__/backupAddRecipientMutation.graphql';
import type { backupMutation } from './__generated__/backupMutation.graphql';
import type { backupQuery } from './__generated__/backupQuery.graphql';
import type { backupRemoveRecipientMutation } from './__generated__/backupRemoveRecipientMutation.graphql';
import type { backupRunMutation } from './__generated__/backupRunMutation.graphql';

export const Route = createFileRoute('/admin/backup')({
  staticData: { narrow: true, settingsNav: true },
  component: BackupPage,
});

// BackupPage は、DB とキャプチャを定期にバックアップする機能の、公開鍵と間隔と世代の数を変え、最後の結果を見る、
// 管理者向けの画面 (設計書 10.3、11.4、#1926)。出力先のディレクトリは、設定ファイルで決める (設計書 11.2)。
function BackupPage() {
  const { t } = useTranslation();

  return (
    <AdminPage title={t('admin.backup.title')}>
      <BackupSettings />
    </AdminPage>
  );
}

const query = graphql`
  query backupQuery {
    backup {
      settings {
        recipients
        intervalHours
        generations
        updatedAt
      }
      latestRun {
        manual
        startedAt
        finishedAt
        fileName
        size
        error
      }
    }
  }
`;

const dateTimeFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// agePublicKey は、age の公開鍵の形 (Bech32 の age1...)。最後の確認はサーバーが行う。
// 耐量子の公開鍵 (ML-KEM-768 と X25519 の組み合わせ) は age1pq1... になる。age-keygen 1.4 は既定でこちらを作る。
const agePublicKey = /^age1(pq1)?[02-9ac-hj-np-z]+$/;

// shortKey は、一覧に出す公開鍵を、先頭と末尾だけに縮める。耐量子の公開鍵は 2000 字ほどあり、そのままでは一覧が埋まる。
function shortKey(key: string): string {
  return key.length > 80 ? `${key.slice(0, 32)}…${key.slice(-16)}` : key;
}

function BackupSettings() {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  const [fetchKey, setFetchKey] = useState(0);
  // ほかの管理者が変えたときと、nekonote がバックアップを終えたときに、読み直す (#869)。
  const adminChanges = useDataChanges(['ADMIN']);
  const data = useLazyLoadQuery<backupQuery>(
    query,
    {},
    { fetchKey: `${fetchKey}:${adminChanges}`, fetchPolicy: 'store-and-network' },
  );
  const { save } = useAutoSave();
  const { settings, latestRun } = data.backup;
  const [key, setKey] = useState('');
  // requestedAfter は、今すぐバックアップするよう頼んだときの、最後の結果の時刻。結果が変わるまで、頼んだことを出す。
  // 頼んでいなければ undefined。まだバックアップしたことがなければ null。
  const [requestedAfter, setRequestedAfter] = useState<string | null | undefined>(undefined);
  const lastFinishedAt = latestRun?.finishedAt ?? null;
  const requested = requestedAfter !== undefined && requestedAfter === lastFinishedAt;
  const keyValid = agePublicKey.test(key) && !settings.recipients.includes(key);
  const reload = () => startTransition(() => setFetchKey((value) => value + 1));

  // saveSettings は、変えた項目だけを保存する (#1740)。省いた項目は、サーバーが変えない。
  const saveSettings = (input: backupMutation['variables']['input']) =>
    save(async () => {
      await mutate<backupMutation>(
        environment,
        graphql`
          mutation backupMutation($input: BackupSettingsInput!) {
            updateBackupSettings(input: $input) {
              settings {
                updatedAt
              }
            }
          }
        `,
        { input },
      );
      reload();
    });

  const { confirm, modal } = useConfirm();

  // add と remove は、足す公開鍵か消す公開鍵だけを送る。一覧を送ると、ほかの管理者が同時に足した公開鍵を消してしまう。
  const add = () => {
    if (!keyValid) {
      return;
    }
    void save(async () => {
      await mutate<backupAddRecipientMutation>(
        environment,
        graphql`
          mutation backupAddRecipientMutation($recipient: String!) {
            addBackupRecipient(recipient: $recipient) {
              settings {
                updatedAt
              }
            }
          }
        `,
        { recipient: key },
      );
      reload();
    }).then((ok) => {
      // 足せなかったら、入れた値を残し、やり直せるようにする。
      if (ok) {
        setKey('');
      }
    });
  };

  const remove = (recipient: string) =>
    void save(async () => {
      await mutate<backupRemoveRecipientMutation>(
        environment,
        graphql`
          mutation backupRemoveRecipientMutation($recipient: String!) {
            removeBackupRecipient(recipient: $recipient) {
              settings {
                updatedAt
              }
            }
          }
        `,
        { recipient },
      );
      reload();
    });

  const run = () => {
    const before = lastFinishedAt;
    void save(async () => {
      await mutate<backupRunMutation>(
        environment,
        graphql`
          mutation backupRunMutation {
            runBackup {
              settings {
                updatedAt
              }
            }
          }
        `,
        {},
      );
      setRequestedAfter(before);
    });
  };

  return (
    <Stack gap="md">
      {modal}
      <Card withBorder>
        <Stack gap="xs">
          <CardTitle icon={DatabaseBackup}>{t('admin.backup.latest')}</CardTitle>
          {latestRun == null ? (
            <Text size="sm" c="dimmed">
              {t('admin.backup.never')}
            </Text>
          ) : (
            // 狭い画面でも失敗の理由とファイル名を全文読めるよう、Alert の本文を縮められるようにし、折り返す (#2539)。
            <Alert
              color={latestRun.error == null ? 'teal' : 'red'}
              p="xs"
              styles={{ body: { minWidth: 0 } }}
            >
              <Stack gap={4}>
                <Text size="sm">
                  {t(latestRun.error == null ? 'admin.backup.succeeded' : 'admin.backup.failed', {
                    at: dateTimeFormat.format(Date.parse(latestRun.finishedAt)),
                    kind: t(latestRun.manual ? 'admin.backup.manual' : 'admin.backup.scheduled'),
                  })}
                </Text>
                {latestRun.fileName != null && (
                  <Text size="xs" style={{ overflowWrap: 'anywhere' }}>
                    {t('admin.backup.file', {
                      name: latestRun.fileName,
                      size: formatBytes(latestRun.size ?? 0),
                    })}
                  </Text>
                )}
                {latestRun.error != null && (
                  <Code block style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>
                    {latestRun.error}
                  </Code>
                )}
              </Stack>
            </Alert>
          )}
          <Group gap="xs">
            <Button
              size="xs"
              variant="default"
              disabled={settings.recipients.length === 0}
              onClick={run}
            >
              {t('admin.backup.run')}
            </Button>
            <Text size="xs" c="dimmed">
              {settings.recipients.length === 0
                ? t('admin.backup.runNeedsKey')
                : requested
                  ? t('admin.backup.runRequested')
                  : null}
            </Text>
          </Group>
        </Stack>
      </Card>

      <Card withBorder>
        <Stack gap="xs">
          <CardTitle icon={KeyRound}>{t('admin.backup.recipients')}</CardTitle>
          <Text size="sm" c="dimmed">
            {t('admin.backup.recipientsHelp')}
          </Text>
          <Group gap="xs" align="flex-end">
            {/* 耐量子の公開鍵は 2000 字ほどあるので、複数の行で見せる。公開鍵に空白はないので、折り返しをコピーした改行は除く。 */}
            <Textarea
              size="xs"
              w={640}
              maw="100%"
              rows={3}
              ff="monospace"
              label={t('admin.backup.recipientLabel')}
              placeholder="age1..."
              value={key}
              error={
                key !== '' && !agePublicKey.test(key) ? t('admin.backup.recipientInvalid') : null
              }
              onChange={(event) => setKey(event.currentTarget.value.replace(/\s+/g, ''))}
              onKeyDown={(event) => {
                if (event.key === 'Enter') {
                  event.preventDefault();
                  add();
                }
              }}
            />
            <Button size="xs" variant="default" disabled={!keyValid} onClick={add}>
              {t('admin.backup.add')}
            </Button>
          </Group>
          {settings.recipients.length === 0 ? (
            <EmptyState icon={KeyRound} title={t('admin.backup.noRecipients')} noHint="add-form" />
          ) : (
            settings.recipients.map((recipient) => (
              <Group key={recipient} gap="xs" wrap="nowrap">
                <Code fz="xs" title={recipient} style={{ overflowWrap: 'anywhere' }}>
                  {shortKey(recipient)}
                </Code>
                <ActionIcon
                  variant="subtle"
                  color="red"
                  aria-label={t('admin.backup.remove')}
                  onClick={() =>
                    confirm({
                      title: t('admin.backup.removeTitle'),
                      message: t(
                        settings.recipients.length === 1
                          ? 'admin.backup.removeLastConfirm'
                          : 'admin.backup.removeConfirm',
                        { key: shortKey(recipient) },
                      ),
                      confirmLabel: t('admin.backup.remove'),
                      onConfirm: () => remove(recipient),
                    })
                  }
                >
                  <Trash2 size={18} aria-hidden />
                </ActionIcon>
              </Group>
            ))
          )}
        </Stack>
      </Card>

      <Card withBorder>
        <Stack gap="xs">
          <CardTitle icon={CalendarClock}>{t('admin.backup.schedule')}</CardTitle>
          <Text size="sm" c="dimmed">
            {t('admin.backup.scheduleHelp')}
          </Text>
          <AutoSaveNumberInput
            size="xs"
            label={t('admin.backup.intervalHours')}
            min={1}
            max={720}
            allowDecimal={false}
            allowNegative={false}
            value={settings.intervalHours}
            onSave={(intervalHours) => saveSettings({ intervalHours })}
          />
          <AutoSaveNumberInput
            size="xs"
            label={t('admin.backup.generations')}
            min={1}
            max={365}
            allowDecimal={false}
            allowNegative={false}
            value={settings.generations}
            onSave={(generations) => saveSettings({ generations })}
          />
        </Stack>
      </Card>

      <UpdatedAt updatedAt={settings.updatedAt} />
    </Stack>
  );
}
