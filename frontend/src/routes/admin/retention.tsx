import { Alert, Card, Stack, Title } from '@mantine/core';
import { createFileRoute } from '@tanstack/react-router';
import { startTransition, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useRelayEnvironment } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';

import { useDataChanges } from '../../changes/DataChanges';
import { AdminPage } from '../../admin/AdminPage';
import { UpdatedAt } from '../../admin/UpdatedAt';
import { AutoSaveNumberInput } from '../../settings/AutoSaveFields';
import { useAutoSave } from '../../settings/useAutoSave';
import { mutate } from '../../settings/mutate';
import type { retentionMutation } from './__generated__/retentionMutation.graphql';
import type { retentionQuery } from './__generated__/retentionQuery.graphql';

export const Route = createFileRoute('/admin/retention')({
  staticData: { narrow: true, settingsNav: true },
  component: RetentionPage,
});

// RetentionPage は、過去の番組と画面内の通知と録画の再生位置と監査ログを残す日数を変える、管理者向けの画面 (設計書 10.3、11.2)。
function RetentionPage() {
  const { t } = useTranslation();

  return (
    <AdminPage title={t('admin.retention.title')}>
      <RetentionSettings />
    </AdminPage>
  );
}

const query = graphql`
  query retentionQuery {
    viewer {
      role
    }
    systemSettings {
      archiveRetentionDays
      notificationRetentionDays
      watchProgressRetentionDays
      networkActivityRetentionDays
      auditRetentionDays
      auditClientInfoRetentionDays
      updatedAt
    }
  }
`;

function RetentionSettings() {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  // fetchKey を変えると、読み直す。読み直す間も画面を出したままにするため、transition の中で変える。
  const [fetchKey, setFetchKey] = useState(0);
  // ほかの管理者が変えたら、読み直す (#869)。
  const adminChanges = useDataChanges(['ADMIN']);
  const data = useLazyLoadQuery<retentionQuery>(
    query,
    {},
    { fetchKey: `${fetchKey}:${adminChanges}`, fetchPolicy: 'store-and-network' },
  );
  const { save } = useAutoSave();
  const settings = data.systemSettings;
  // saveSettings は、変えた項目だけを保存する (#1740)。省いた項目は、サーバーが変えない。
  const saveSettings = (input: retentionMutation['variables']['input']) =>
    save(async () => {
      await mutate<retentionMutation>(
        environment,
        graphql`
          mutation retentionMutation($input: SystemSettingsInput!) {
            updateSystemSettings(input: $input) {
              updatedAt
            }
          }
        `,
        { input },
      );
      startTransition(() => setFetchKey((key) => key + 1));
    });

  // システム設定は全員が読めるので、サーバーは問い合わせを拒否しない。管理者でない人には、AdminPage と同じく、管理者だけが使える画面であることを示す (設計書 9.7)。
  if (data.viewer.role !== 'ADMIN') {
    return <Alert color="amber">{t('admin.forbidden')}</Alert>;
  }

  // 日数の欄は、欄を離れたときか Enter で、その欄だけを保存する (#1740)。
  return (
    <Stack gap="md">
      <Card withBorder>
        <Stack gap="xs">
          <Title order={3} size="h5">
            {t('admin.settings.archive')}
          </Title>
          <AutoSaveNumberInput
            size="xs"
            styles={{ wrapper: { maxWidth: 480 } }}
            label={t('admin.settings.archiveRetentionDays')}
            description={t('admin.settings.archiveRetentionHelp')}
            min={0}
            allowDecimal={false}
            value={settings.archiveRetentionDays}
            onSave={(archiveRetentionDays) => saveSettings({ archiveRetentionDays })}
          />
        </Stack>
      </Card>

      <Card withBorder>
        <Stack gap="xs">
          <Title order={3} size="h5">
            {t('admin.settings.notifications')}
          </Title>
          <AutoSaveNumberInput
            size="xs"
            styles={{ wrapper: { maxWidth: 480 } }}
            label={t('admin.settings.notificationRetentionDays')}
            description={t('admin.settings.notificationRetentionHelp')}
            min={0}
            allowDecimal={false}
            value={settings.notificationRetentionDays}
            onSave={(notificationRetentionDays) => saveSettings({ notificationRetentionDays })}
          />
        </Stack>
      </Card>

      <Card withBorder>
        <Stack gap="xs">
          <Title order={3} size="h5">
            {t('admin.settings.watchProgress')}
          </Title>
          <AutoSaveNumberInput
            size="xs"
            styles={{ wrapper: { maxWidth: 480 } }}
            label={t('admin.settings.watchProgressRetentionDays')}
            description={t('admin.settings.watchProgressRetentionHelp')}
            min={0}
            allowDecimal={false}
            value={settings.watchProgressRetentionDays}
            onSave={(watchProgressRetentionDays) => saveSettings({ watchProgressRetentionDays })}
          />
        </Stack>
      </Card>

      <Card withBorder>
        <Stack gap="xs">
          <Title order={3} size="h5">
            {t('admin.settings.networkActivity')}
          </Title>
          <AutoSaveNumberInput
            size="xs"
            styles={{ wrapper: { maxWidth: 480 } }}
            label={t('admin.settings.networkActivityRetentionDays')}
            description={t('admin.settings.networkActivityRetentionHelp')}
            min={1}
            allowDecimal={false}
            value={settings.networkActivityRetentionDays}
            onSave={(networkActivityRetentionDays) =>
              saveSettings({ networkActivityRetentionDays })
            }
          />
        </Stack>
      </Card>

      {/* 監査ログと、その送信元の IP アドレスと User-Agent (#1869)。ほかの記録と違い、無期限にはできない (設計書 8.5)。 */}
      <Card withBorder>
        <Stack gap="xs">
          <Title order={3} size="h5">
            {t('admin.settings.audit')}
          </Title>
          <AutoSaveNumberInput
            size="xs"
            styles={{ wrapper: { maxWidth: 480 } }}
            label={t('admin.settings.auditRetentionDays')}
            description={t('admin.settings.auditRetentionHelp')}
            min={1}
            max={3650}
            allowDecimal={false}
            allowNegative={false}
            value={settings.auditRetentionDays}
            onSave={(auditRetentionDays) => saveSettings({ auditRetentionDays })}
          />
          <AutoSaveNumberInput
            size="xs"
            styles={{ wrapper: { maxWidth: 480 } }}
            label={t('admin.settings.auditClientInfoRetentionDays')}
            description={t('admin.settings.auditClientInfoRetentionHelp')}
            min={1}
            max={3650}
            allowDecimal={false}
            allowNegative={false}
            value={settings.auditClientInfoRetentionDays}
            onSave={(auditClientInfoRetentionDays) =>
              saveSettings({ auditClientInfoRetentionDays })
            }
          />
        </Stack>
      </Card>

      <UpdatedAt updatedAt={settings.updatedAt} />
    </Stack>
  );
}
