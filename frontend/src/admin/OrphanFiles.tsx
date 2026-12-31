import { Alert, Button, Card, Checkbox, Group, Modal, Stack, Table, Text } from '@mantine/core';
import { FileX } from 'lucide-react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';

import { EmptyState, formatBytes, zonedFormat, DataTable, CardTitle } from '../futon';
import { mutate } from '../settings/mutate';
import type {
  OrphanFilesQuery,
  OrphanFilesQuery$data,
} from './__generated__/OrphanFilesQuery.graphql';
import type { OrphanFilesDeleteMutation } from './__generated__/OrphanFilesDeleteMutation.graphql';

const query = graphql`
  query OrphanFilesQuery {
    orphanFiles {
      poolId
      path
      segmentDir
      size
      modifiedAt
      foreignFiles
    }
  }
`;

const deleteMutation = graphql`
  mutation OrphanFilesDeleteMutation($files: [OrphanFileInput!]!) {
    deleteOrphanFiles(files: $files) {
      deleted
      skipped
    }
  }
`;

type Orphan = OrphanFilesQuery$data['orphanFiles'][number];

// deleteBatch は、1 回の deleteOrphanFiles で送るファイルの数 (サーバーの上限)。
const deleteBatch = 500;

const dateTimeFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// foreignShown は、ディレクトリを消せない理由に並べる、Kotatsu が作ったものでないファイルの名前の数。残りは件数だけを出す。
const foreignShown = 3;

// keyOf は、選んだファイルを保持しておくためのキー。プール (データディレクトリなら null) とパスと、生成ファイルのディレクトリかどうかで決まる。
const keyOf = (orphan: Orphan) => JSON.stringify([orphan.poolId, orphan.path, orphan.segmentDir]);

// OrphanFiles は、プールとデータディレクトリにあるのに DB に記録のないファイルを探し、確認してから消す (設計書 5.6)。
// 録画を消すのに失敗したときや、インポートをやり直したときに残るので、管理者が片付ける。
export function OrphanFiles() {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  const [found, setFound] = useState<readonly Orphan[] | null>(null);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [searching, setSearching] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);
  const [deleting, setDeleting] = useState(false);

  // search は、DB にないファイルを探す。消した後に探し直すときは、消した結果の表示を残す (keepMessage)。
  // 消すかどうかは一つずつ確認してほしいので、はじめは何も選ばない。
  const search = async (keepMessage = false) => {
    setSearching(true);
    if (!keepMessage) {
      setMessage(null);
    }
    try {
      const data = await fetchQuery<OrphanFilesQuery>(
        environment,
        query,
        {},
        { fetchPolicy: 'network-only' },
      ).toPromise();
      setFound(data?.orphanFiles ?? []);
      setSelected(new Set());
    } catch {
      setMessage({ ok: false, text: t('admin.orphan.searchError') });
    } finally {
      setSearching(false);
    }
  };

  const toggle = (key: string, checked: boolean) =>
    setSelected((prev) => {
      const next = new Set(prev);
      if (checked) {
        next.add(key);
      } else {
        next.delete(key);
      }

      return next;
    });

  const all = found ?? [];
  // Kotatsu が作ったものでないファイルが中にあるディレクトリは、人が置いたものを消さないよう、選べない (#3285)。
  const deletable = all.filter((orphan) => orphan.foreignFiles.length === 0);
  const allSelected = deletable.length > 0 && selected.size === deletable.length;
  const toggleAll = (checked: boolean) => setSelected(new Set(checked ? deletable.map(keyOf) : []));

  // run は、選んだファイルを、サーバーの上限 (1 回に 500 件) ごとに分けて消す。
  const run = async () => {
    const files = all
      .filter((orphan) => selected.has(keyOf(orphan)))
      .map(({ poolId, path, segmentDir }) => ({ poolId, path, segmentDir }));
    const total = { deleted: 0, skipped: 0 };
    setConfirming(false);
    setDeleting(true);
    try {
      for (let next = 0; next < files.length; next += deleteBatch) {
        const { deleteOrphanFiles: r } = await mutate<OrphanFilesDeleteMutation>(
          environment,
          deleteMutation,
          { files: files.slice(next, next + deleteBatch) },
        );
        total.deleted += r.deleted;
        total.skipped += r.skipped;
      }
      setMessage({ ok: true, text: t('admin.orphan.deleted', total) });
    } catch {
      setMessage({ ok: false, text: t('admin.orphan.deleteError') });
    } finally {
      setDeleting(false);
      void search(true);
    }
  };

  return (
    <Card withBorder>
      <Stack gap="sm">
        <Group justify="space-between">
          <CardTitle icon={FileX}>{t('admin.orphan.title')}</CardTitle>
          <Button size="xs" variant="default" loading={searching} onClick={() => void search()}>
            {t('admin.orphan.search')}
          </Button>
        </Group>
        <Text size="xs" c="dimmed">
          {t('admin.orphan.description')}
        </Text>
        {message !== null && (
          <Alert color={message.ok ? 'teal' : 'red'} role={message.ok ? 'status' : 'alert'}>
            {message.text}
          </Alert>
        )}
        {found !== null && found.length === 0 && (
          <EmptyState icon={FileX} title={t('admin.orphan.none')} noHint="no-action" />
        )}
        {found !== null && found.length > 0 && (
          <>
            <Table.ScrollContainer minWidth={560}>
              <DataTable fz="sm" verticalSpacing={4}>
                <Table.Thead>
                  <Table.Tr>
                    <Table.Th w={40}>
                      <Checkbox
                        aria-label={t('admin.orphan.selectAll')}
                        checked={allSelected}
                        disabled={deletable.length === 0}
                        indeterminate={selected.size > 0 && !allSelected}
                        onChange={(event) => toggleAll(event.currentTarget.checked)}
                      />
                    </Table.Th>
                    <Table.Th>{t('admin.orphan.path')}</Table.Th>
                    <Table.Th>{t('admin.orphan.size')}</Table.Th>
                    <Table.Th>{t('admin.orphan.modifiedAt')}</Table.Th>
                  </Table.Tr>
                </Table.Thead>
                <Table.Tbody>
                  {found.map((orphan) => {
                    const key = keyOf(orphan);
                    // データディレクトリはプールではないので、プールの ID の代わりに名前を出す。
                    const place = orphan.poolId ?? t('admin.orphan.dataDir');
                    const label = `${place}:${orphan.path}`;

                    return (
                      <Table.Tr key={key}>
                        <Table.Td>
                          <Checkbox
                            aria-label={t('admin.orphan.select', { name: label })}
                            checked={selected.has(key)}
                            disabled={orphan.foreignFiles.length > 0}
                            onChange={(event) => toggle(key, event.currentTarget.checked)}
                          />
                        </Table.Td>
                        <Table.Td style={{ wordBreak: 'break-all' }}>
                          <Text span size="xs" c="dimmed">
                            {place}:
                          </Text>
                          {orphan.path}
                          {orphan.segmentDir && (
                            <Text span size="xs" c="dimmed">
                              {' '}
                              {t('admin.orphan.segmentDir')}
                            </Text>
                          )}
                          {orphan.foreignFiles.length > 0 && (
                            <Text size="xs" c="dimmed">
                              {t(
                                orphan.foreignFiles.length > foreignShown
                                  ? 'admin.orphan.foreignFilesMore'
                                  : 'admin.orphan.foreignFiles',
                                {
                                  names: orphan.foreignFiles
                                    .slice(0, foreignShown)
                                    .join(t('admin.orphan.foreignSeparator')),
                                  rest: orphan.foreignFiles.length - foreignShown,
                                },
                              )}
                            </Text>
                          )}
                        </Table.Td>
                        <Table.Td style={{ whiteSpace: 'nowrap' }}>
                          {formatBytes(orphan.size)}
                        </Table.Td>
                        <Table.Td style={{ whiteSpace: 'nowrap' }}>
                          {dateTimeFormat.format(Date.parse(orphan.modifiedAt))}
                        </Table.Td>
                      </Table.Tr>
                    );
                  })}
                </Table.Tbody>
              </DataTable>
            </Table.ScrollContainer>
            <Group justify="flex-end">
              <Button
                color="red"
                disabled={selected.size === 0}
                loading={deleting}
                onClick={() => setConfirming(true)}
              >
                {t('admin.orphan.delete', { count: selected.size })}
              </Button>
            </Group>
          </>
        )}
      </Stack>
      <Modal
        opened={confirming}
        onClose={() => setConfirming(false)}
        title={t('admin.orphan.confirmTitle')}
      >
        <Stack>
          <Text size="sm">{t('admin.orphan.confirm', { count: selected.size })}</Text>
          <Group justify="flex-end">
            <Button variant="default" onClick={() => setConfirming(false)}>
              {t('admin.orphan.cancel')}
            </Button>
            <Button color="red" onClick={() => void run()}>
              {t('admin.orphan.confirmButton')}
            </Button>
          </Group>
        </Stack>
      </Modal>
    </Card>
  );
}
