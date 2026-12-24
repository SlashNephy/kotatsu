import { Alert, Anchor, Badge, Group, Stack, Table, Text, Skeleton } from '@mantine/core';
import { Antenna, CircleAlert, Container, Lock, ScanSearch, Server, Video } from 'lucide-react';
import { createFileRoute } from '@tanstack/react-router';
import { Suspense, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';

import { AdminPage } from '../../admin/AdminPage';
import { ActiveRecordings } from '../../admin/ActiveRecordings';
import { ChannelInspector } from '../../admin/ChannelInspector';
import { FailureCounts } from '../../admin/FailureCounts';
import { LineupChanges } from '../../admin/LineupChanges';
import { RefreshButton, useRefresh } from '../../admin/RefreshButton';
import { Section } from '../../admin/Section';
import { useDataChanges } from '../../changes/DataChanges';
import type { systemQuery, TunerServerKind } from './__generated__/systemQuery.graphql';
import { zonedFormat, DataTable } from '../../futon';

export const Route = createFileRoute('/admin/system')({
  staticData: { settingsNav: true },
  component: SystemPage,
});

const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
});

const formatTime = (time: string) => dateTimeFormat.format(Date.parse(time));

// tunerServerNames は、チューナーサーバーの種類の名前 (#1538)。製品の名前なので、言語によらず同じに書く。
const tunerServerNames: Record<TunerServerKind, string> = {
  MIRAKURUN: 'Mirakurun',
  MIRAKC: 'mirakc',
  MAHIRON: 'Mahiron',
  EDCB: 'EDCB',
  '%future added value': '-',
};

// SystemPage は、チューナーサーバー、チューナー、インスタンス、リースの状態を見る、管理者向けの画面 (設計書 10.3)。
// 本人確認はしない。録画の失敗の累計を 0 に戻す操作は、第三者に影響しない管理の操作なので、再認証も求めない (設計書 9.5)。保存先プールは、保存先の画面 (/admin/storage) で変える。
function SystemPage() {
  const { t } = useTranslation();

  return (
    <AdminPage title={t('admin.system.title')}>
      <SystemStatus />
    </AdminPage>
  );
}

const query = graphql`
  query systemQuery {
    version {
      version
      latestRelease {
        version
        url
        publishedAt
      }
    }
    systemStatus {
      instances {
        instanceId
        role
        address
        startedAt
        heartbeatAt
        alive
      }
      leases {
        name
        holderInstanceId
        generation
        expiresAt
        valid
      }
      tunerServer {
        kind
        version
        degraded
        degradedSince
        lastError
        clockSkewMs
        clockSkewed
        clockSkewThresholdMs
        checkedAt
        broadcastClockSkewMs
        broadcastClockSkewed
        broadcastClockCheckedAt
      }
      tuners {
        index
        name
        types
        available
        remote
        fault
      }
      recordingFailures {
        reason
        count
        lastFailedAt
        resetAt
      }
    }
  }
`;

function SystemStatus() {
  const { t } = useTranslation();
  // チューナーとチューナーサーバーの状態が変わったら、読み直す (#867)。
  const tunerChanges = useDataChanges(['TUNERS']);
  const data = useLazyLoadQuery<systemQuery>(
    query,
    {},
    { fetchKey: `${tunerChanges}`, fetchPolicy: 'store-and-network' },
  );
  // 「再読み込み」は、画面を出したまま読み直し、読み直している途中と失敗を示す (#2555)。
  const { refresh, state: refreshState } = useRefresh<systemQuery>(query, {}, data);
  const { systemStatus: status } = data;

  return (
    <Stack gap="md">
      <RefreshButton refresh={refresh} state={refreshState} />

      {/* 新しいリリースを確認する設定を入れていれば、新しいバージョンを通知する (#506)。 */}
      {data.version.latestRelease != null && (
        <Alert
          color="teal"
          title={t('admin.system.newRelease', { version: data.version.latestRelease.version })}
        >
          <Text size="sm">
            {t('admin.system.newReleaseBody', {
              current: data.version.version,
              published: formatTime(data.version.latestRelease.publishedAt),
            })}{' '}
            <Anchor href={data.version.latestRelease.url} target="_blank" rel="noopener noreferrer">
              {t('admin.system.newReleaseLink')}
            </Anchor>
          </Text>
        </Alert>
      )}

      {/* 衛星の局のラインナップが、チューナーサーバーと食い違ったという通知 (#1519)。 */}
      <Suspense fallback={null}>
        <LineupChanges />
      </Suspense>

      <Section icon={Server} title={t('admin.system.tunerServer')}>
        {status.tunerServer == null ? (
          <Text size="sm" c="dimmed">
            {t('admin.system.tunerServerUnchecked')}
          </Text>
        ) : (
          <Stack gap={4}>
            <Group gap="xs">
              <Badge color={status.tunerServer.degraded ? 'red' : 'teal'} variant="light">
                {status.tunerServer.degraded
                  ? t('admin.system.degraded')
                  : t('admin.system.healthy')}
              </Badge>
              {status.tunerServer.degradedSince != null && (
                <Text size="sm">
                  {t('admin.system.degradedSince', {
                    since: formatTime(status.tunerServer.degradedSince),
                  })}
                </Text>
              )}
            </Group>
            {/* 種類とバージョンは、接続できない間も、最後に分かったものを出す (#1538)。 */}
            {status.tunerServer.kind != null && (
              <Text size="sm">
                {status.tunerServer.version == null
                  ? t('admin.system.tunerServerKind', {
                      kind: tunerServerNames[status.tunerServer.kind],
                    })
                  : t('admin.system.tunerServerKindVersion', {
                      kind: tunerServerNames[status.tunerServer.kind],
                      version: status.tunerServer.version,
                    })}
              </Text>
            )}
            {status.tunerServer.lastError !== '' && (
              <Text size="sm" c="red">
                {t('admin.system.lastError', { error: status.tunerServer.lastError })}
              </Text>
            )}
            {/* EDCB は時計を返さないので、計測できないことを示す (#1532)。放送の時刻とのずれは、録画で計測する。 */}
            {status.tunerServer.kind === 'EDCB' && status.tunerServer.clockSkewMs == null && (
              <Text size="sm">{t('admin.system.clockSkewUnavailable')}</Text>
            )}
            {status.tunerServer.clockSkewMs != null && (
              // 閾値を超えたら、警告の色で、閾値とともに示す (#505)。
              <Text
                size="sm"
                c={status.tunerServer.clockSkewed ? 'amber' : undefined}
                fw={status.tunerServer.clockSkewed ? 700 : undefined}
              >
                {t(
                  status.tunerServer.clockSkewed
                    ? 'admin.system.clockSkewExceeded'
                    : 'admin.system.clockSkew',
                  {
                    ms: status.tunerServer.clockSkewMs,
                    threshold: status.tunerServer.clockSkewThresholdMs,
                  },
                )}
              </Text>
            )}
            {status.tunerServer.broadcastClockSkewMs != null &&
              status.tunerServer.broadcastClockCheckedAt != null && (
                // 録画している TS の TOT で計測した、放送の時刻との差 (#1309)。Date ヘッダーとの差とは別に示す。
                <Text
                  size="sm"
                  c={status.tunerServer.broadcastClockSkewed ? 'amber' : undefined}
                  fw={status.tunerServer.broadcastClockSkewed ? 700 : undefined}
                >
                  {t(
                    status.tunerServer.broadcastClockSkewed
                      ? 'admin.system.broadcastClockSkewExceeded'
                      : 'admin.system.broadcastClockSkew',
                    {
                      ms: status.tunerServer.broadcastClockSkewMs,
                      threshold: status.tunerServer.clockSkewThresholdMs,
                      at: formatTime(status.tunerServer.broadcastClockCheckedAt),
                    },
                  )}
                </Text>
              )}
            <Text size="xs" c="dimmed">
              {t('admin.system.checkedAt', { at: formatTime(status.tunerServer.checkedAt) })}
            </Text>
          </Stack>
        )}
      </Section>

      <Section icon={Antenna} title={t('admin.system.tuners')}>
        {status.tuners.length === 0 ? (
          <Text size="sm" c="dimmed">
            {t('admin.system.noTuners')}
          </Text>
        ) : (
          <ScrollingTable
            head={[
              t('admin.system.tunerIndex'),
              t('admin.system.tunerName'),
              t('admin.system.tunerTypes'),
              t('admin.system.tunerState'),
            ]}
            rows={status.tuners.map((tuner) => ({
              key: String(tuner.index),
              cells: [
                tuner.index,
                tuner.name,
                tuner.types.join(', '),
                <Group gap={4} key="state">
                  <Badge size="sm" variant="light" color={tuner.available ? 'teal' : 'gray'}>
                    {tuner.available
                      ? t('admin.system.tunerAvailable')
                      : t('admin.system.tunerUnavailable')}
                  </Badge>
                  {tuner.remote && (
                    <Badge size="sm" variant="light">
                      {t('admin.system.tunerRemote')}
                    </Badge>
                  )}
                  {tuner.fault && (
                    <Badge size="sm" variant="light" color="red">
                      {t('admin.system.tunerFault')}
                    </Badge>
                  )}
                </Group>,
              ],
            }))}
          />
        )}
      </Section>

      <Section icon={CircleAlert} title={t('admin.system.failures.title')}>
        <FailureCounts
          counts={status.recordingFailures}
          formatTime={formatTime}
          onReset={refresh}
        />
      </Section>

      <Section icon={Video} title={t('admin.system.activeRecordings')}>
        <Suspense fallback={<Skeleton h={96} />}>
          <ActiveRecordings />
        </Suspense>
      </Section>

      <Section icon={ScanSearch} title={t('admin.system.inspect.title')}>
        <Suspense fallback={<Skeleton h={96} />}>
          <ChannelInspector />
        </Suspense>
      </Section>

      <Section icon={Container} title={t('admin.system.instances')}>
        <ScrollingTable
          head={[
            t('admin.system.instanceRole'),
            t('admin.system.instanceId'),
            t('admin.system.instanceAddress'),
            t('admin.system.instanceStartedAt'),
            t('admin.system.instanceHeartbeatAt'),
            '',
          ]}
          rows={status.instances.map((instance) => ({
            key: `${instance.instanceId}/${instance.role}`,
            cells: [
              instance.role,
              <Text key="id" size="xs" ff="monospace">
                {instance.instanceId}
              </Text>,
              instance.address,
              formatTime(instance.startedAt),
              formatTime(instance.heartbeatAt),
              <Badge key="alive" size="sm" variant="light" color={instance.alive ? 'teal' : 'gray'}>
                {instance.alive ? t('admin.system.alive') : t('admin.system.stopped')}
              </Badge>,
            ],
          }))}
        />
      </Section>

      <Section icon={Lock} title={t('admin.system.leases')}>
        <ScrollingTable
          head={[
            t('admin.system.leaseName'),
            t('admin.system.leaseHolder'),
            t('admin.system.leaseGeneration'),
            t('admin.system.leaseExpiresAt'),
            '',
          ]}
          rows={status.leases.map((lease) => ({
            key: lease.name,
            cells: [
              lease.name,
              <Text key="holder" size="xs" ff="monospace">
                {lease.holderInstanceId}
              </Text>,
              lease.generation,
              formatTime(lease.expiresAt),
              <Badge key="valid" size="sm" variant="light" color={lease.valid ? 'teal' : 'gray'}>
                {lease.valid ? t('admin.system.valid') : t('admin.system.expired')}
              </Badge>,
            ],
          }))}
        />
      </Section>
    </Stack>
  );
}

// ScrollingTable は、狭い画面では横にスクロールするテーブル。
function ScrollingTable({
  head,
  rows,
}: {
  head: string[];
  rows: { key: string; cells: ReactNode[] }[];
}) {
  return (
    <Table.ScrollContainer minWidth={560}>
      <DataTable
        fz="sm"
        verticalSpacing={4}
        styles={{ td: { whiteSpace: 'nowrap' }, th: { whiteSpace: 'nowrap' } }}
      >
        <Table.Thead>
          <Table.Tr>
            {head.map((label, index) => (
              <Table.Th key={index}>{label}</Table.Th>
            ))}
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {rows.map((row) => (
            <Table.Tr key={row.key}>
              {row.cells.map((cell, index) => (
                <Table.Td key={index}>{cell}</Table.Td>
              ))}
            </Table.Tr>
          ))}
        </Table.Tbody>
      </DataTable>
    </Table.ScrollContainer>
  );
}
