import { Box, Group, Progress, Stack, Text, SimpleGrid } from '@mantine/core';
import { Camera, HardDrive } from 'lucide-react';
import { createFileRoute } from '@tanstack/react-router';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useRelayEnvironment } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';

import { AdminPage } from '../../admin/AdminPage';
import { DeletionCandidates } from '../../admin/DeletionCandidates';
import { useDataChanges } from '../../changes/DataChanges';
import { RefreshButton, useRefresh } from '../../admin/RefreshButton';
import { Section } from '../../admin/Section';
import { AutoSaveNumberInput, AutoSaveSelect } from '../../settings/AutoSaveFields';
import { useAutoSave } from '../../settings/useAutoSave';
import { EmptyState, formatBytes, useConfirm } from '../../futon';
import classes from './storage.module.css';
import { mutate } from '../../settings/mutate';
import { MissingRecordings } from '../../admin/MissingRecordings';
import { LibraryArtifacts } from '../../admin/LibraryArtifacts';
import { OrphanFiles } from '../../admin/OrphanFiles';
import { RecordingRenames } from '../../admin/RecordingRenames';
import type { storageCaptureMutation } from './__generated__/storageCaptureMutation.graphql';
import type {
  StoragePoolInput,
  storagePoolMutation,
} from './__generated__/storagePoolMutation.graphql';
import type { DeletionOrder, storageQuery } from './__generated__/storageQuery.graphql';

export const Route = createFileRoute('/admin/storage')({
  staticData: { narrow: true, settingsNav: true },
  component: StoragePage,
});

// StoragePage は、保存先プールを変え、録画とファイルを片付ける、管理者向けの画面 (設計書 5.6、10.3)。
function StoragePage() {
  const { t } = useTranslation();

  return (
    <AdminPage title={t('admin.storage.title')}>
      <StorageSettings />
    </AdminPage>
  );
}

const query = graphql`
  query storageQuery {
    systemStatus {
      pools {
        id
        path
        priority
        minFreeBytes
        deletionOrder
        freeBytes
        totalBytes
      }
    }
    systemSettings {
      captureMinFreeBytes
    }
  }
`;

function StorageSettings() {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  // ほかの管理者が変えたら、読み直す (#869)。
  const adminChanges = useDataChanges(['ADMIN']);
  const data = useLazyLoadQuery<storageQuery>(
    query,
    {},
    { fetchKey: `${adminChanges}`, fetchPolicy: 'store-and-network' },
  );
  // 「再読み込み」は、画面を出したまま読み直し、読み直している途中と失敗を示す (#2555)。
  const { refresh: refreshPools, state: refreshState } = useRefresh<storageQuery>(query, {}, data);
  // refreshes は、読み直した回数。削除候補も一緒に読み直すために数える。
  const [refreshes, setRefreshes] = useState(0);
  const refresh = () => {
    refreshPools();
    setRefreshes((n) => n + 1);
  };
  const { save } = useAutoSave();
  const { pools } = data.systemStatus;

  return (
    <Stack gap="md">
      {/* 空き容量は保存しなくても変わるので、読み直せるようにする。 */}
      <RefreshButton refresh={refresh} state={refreshState} />

      <Section icon={HardDrive} title={t('admin.system.pools')}>
        {pools.length === 0 ? (
          <EmptyState icon={HardDrive} title={t('admin.system.noPools')} noHint="no-action" />
        ) : (
          pools.map((pool) => (
            <PoolEditor
              key={pool.id}
              pool={pool}
              revision={`${adminChanges}:${refreshes}`}
              onSave={(input) =>
                save(async () => {
                  await mutate<storagePoolMutation>(
                    environment,
                    graphql`
                      mutation storagePoolMutation($id: String!, $input: StoragePoolInput!) {
                        updateStoragePool(id: $id, input: $input) {
                          id
                          priority
                          minFreeBytes
                          deletionOrder
                        }
                      }
                    `,
                    { id: pool.id, input },
                  );
                  refresh();
                })
              }
            />
          ))
        )}
      </Section>

      <Section icon={Camera} title={t('admin.storage.captures')}>
        <AutoSaveNumberInput
          size="xs"
          label={t('admin.storage.captureMinFree')}
          info={t('admin.storage.captureMinFreeDescription')}
          min={0}
          decimalScale={1}
          value={data.systemSettings.captureMinFreeBytes / bytesPerGB}
          onSave={(gb) =>
            save(async () => {
              await mutate<storageCaptureMutation>(
                environment,
                graphql`
                  mutation storageCaptureMutation($input: SystemSettingsInput!) {
                    updateSystemSettings(input: $input) {
                      captureMinFreeBytes
                    }
                  }
                `,
                { input: { captureMinFreeBytes: Math.round(gb * bytesPerGB) } },
              );
              refresh();
            })
          }
        />
      </Section>

      <MissingRecordings />
      <OrphanFiles />
      <LibraryArtifacts />
      <RecordingRenames />
    </Stack>
  );
}

const bytesPerGB = 1e9;

// PoolUsage は、保存先プールの使用率のバーと、容量の閾値の位置 (#477)。
// 使用量は、ファイルシステムの容量から、使える空き容量を引いたもの。root のために取っておく分も、使用量に含む。
function PoolUsage({ free, total, minFree }: { free: number; total: number; minFree: number }) {
  const { t } = useTranslation();
  const used = Math.max(0, total - free);
  const percent = (used / total) * 100;
  // 空き容量がこれを下回ると、録画を消す。バーの上では、使用量がこの位置を超えたところ。
  const threshold =
    minFree > 0 ? Math.max(0, Math.min(100, ((total - minFree) / total) * 100)) : null;
  // ふだんは、警告の琥珀色と見分けやすい灰色にする。閾値を下回ると録画を消し始めるので、問題が起きたときの赤にする (設計書 10.2)。
  const color = free < minFree ? 'red' : percent >= 90 ? 'amber' : 'gray';

  return (
    <Stack gap={2}>
      <Box pos="relative">
        <Progress
          value={percent}
          color={color}
          size="lg"
          aria-label={t('admin.system.poolUsageLabel')}
        />
        {threshold !== null && (
          <Box
            className={classes.threshold}
            style={{ left: `${threshold}%` }}
            title={t('admin.system.poolThreshold', { free: formatBytes(minFree) })}
          />
        )}
      </Box>
      <Text size="xs" c="dimmed">
        {t('admin.system.poolUsage', {
          used: formatBytes(used),
          total: formatBytes(total),
          percent: percent.toFixed(1),
        })}
        {threshold !== null &&
          ` ${t('admin.system.poolThreshold', { free: formatBytes(minFree) })}`}
      </Text>
    </Stack>
  );
}

// PoolEditor は、保存先プールの優先順位、容量の閾値、録画を消す順を変える。閾値は GB で入力する。
// 優先順位と閾値は、欄を離れたときか Enter で保存する (#1740)。ただし、閾値を今の空き容量より大きくすると、容量の管理が
// 次の確認 (数分ごと) で録画を消し始め、取り消せないので、すぐには保存せず、確認してから保存する。
// 確認は、欄の値と食い違わないよう、欄を書き換えるか、保存してある閾値がほかで変わったら取り下げる。
function PoolEditor({
  pool,
  revision,
  onSave,
}: {
  pool: {
    id: string;
    path: string;
    priority: number;
    minFreeBytes: number;
    deletionOrder: DeletionOrder;
    freeBytes: number | null | undefined;
    totalBytes: number | null | undefined;
  };
  revision: string;
  onSave: (input: StoragePoolInput) => Promise<boolean>;
}) {
  const { t } = useTranslation();
  const { confirm, dismiss, modal } = useConfirm();
  // 確認の間にほかの管理者が閾値を変えたら、欄は変わった値になるので、前に入れた値の確認は取り下げる。
  useEffect(() => {
    dismiss();
  }, [pool.minFreeBytes, dismiss]);
  // resetKey を変えると、閾値の欄を作り直し、保存してある値に戻す。確認してやめたときに使う。
  const [resetKey, setResetKey] = useState(0);
  const saveMinFree = (gb: number) => {
    const minFreeBytes = Math.round(gb * bytesPerGB);
    // 空き容量を測れていて、閾値を上げると空き容量が足りなくなるときは、確認する。
    if (
      pool.freeBytes != null &&
      minFreeBytes > pool.minFreeBytes &&
      minFreeBytes > pool.freeBytes
    ) {
      confirm({
        title: t('admin.system.poolMinFreeConfirmTitle'),
        message: t('admin.system.poolMinFreeConfirm', { free: formatBytes(minFreeBytes) }),
        confirmLabel: t('admin.system.poolMinFreeConfirmSave'),
        onConfirm: () => void onSave({ minFreeBytes }),
        onCancel: () => setResetKey((key) => key + 1),
      });

      return Promise.resolve(false);
    }

    return onSave({ minFreeBytes });
  };

  return (
    <Stack gap={4} data-pool={pool.id}>
      {modal}
      <Group gap="xs">
        <Text fw={700}>{pool.id}</Text>
        <Text size="xs" c="dimmed">
          {t('admin.system.poolPath', { path: pool.path })}
        </Text>
        <Text size="xs" c="dimmed">
          {pool.freeBytes == null
            ? t('admin.system.poolFreeUnknown')
            : t('admin.system.poolFree', { free: formatBytes(pool.freeBytes) })}
        </Text>
      </Group>
      {pool.freeBytes != null && pool.totalBytes != null && pool.totalBytes > 0 && (
        <PoolUsage free={pool.freeBytes} total={pool.totalBytes} minFree={pool.minFreeBytes} />
      )}
      <SimpleGrid cols={{ base: 1, sm: 2 }} spacing="md">
        <AutoSaveNumberInput
          size="xs"
          label={t('admin.system.poolPriority')}
          info={t('admin.system.poolPriorityDescription')}
          min={-1000}
          max={1000}
          allowDecimal={false}
          value={pool.priority}
          onSave={(priority) => onSave({ priority })}
        />
        <AutoSaveNumberInput
          key={resetKey}
          size="xs"
          label={t('admin.system.poolMinFree')}
          info={t('admin.system.poolMinFreeDescription')}
          min={0}
          decimalScale={1}
          value={pool.minFreeBytes / bytesPerGB}
          onSave={saveMinFree}
        />
        {pool.minFreeBytes > 0 && (
          <AutoSaveSelect
            size="xs"
            label={t('admin.system.poolDeletionOrder')}
            info={t('admin.system.poolDeletionOrderDescription')}
            data={[
              { value: 'OLDEST_FIRST', label: t('admin.system.poolDeletionOrderOldest') },
              { value: 'WATCHED_FIRST', label: t('admin.system.poolDeletionOrderWatched') },
            ]}
            value={pool.deletionOrder}
            onSave={(deletionOrder) =>
              onSave({
                deletionOrder: deletionOrder === 'WATCHED_FIRST' ? 'WATCHED_FIRST' : 'OLDEST_FIRST',
              })
            }
          />
        )}
      </SimpleGrid>
      {/* 閾値が 0 のプールでは、録画を自動で消さない。 */}
      {pool.minFreeBytes > 0 && (
        <DeletionCandidates poolId={pool.id} minFreeBytes={pool.minFreeBytes} revision={revision} />
      )}
    </Stack>
  );
}
