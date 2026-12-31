import {
  Alert,
  Button,
  Card,
  Checkbox,
  Code,
  Group,
  Modal,
  Progress,
  Stack,
  Table,
  Text,
} from '@mantine/core';
import { FilePen } from 'lucide-react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';

import { EmptyState, ProgramTitle, toHalfWidth, DataTable, CardTitle } from '../futon';
import { mutate } from '../settings/mutate';
import type {
  RecordingRenamesQuery,
  RecordingRenamesQuery$data,
} from './__generated__/RecordingRenamesQuery.graphql';
import type { RecordingRenamesMutation } from './__generated__/RecordingRenamesMutation.graphql';

const query = graphql`
  query RecordingRenamesQuery {
    recordingRenames {
      recording {
        id
        name
      }
      files {
        from
        to
      }
    }
  }
`;

type Rename = RecordingRenamesQuery$data['recordingRenames'][number];

// renameBatch は、1 回の renameRecordingFiles で送る録画の数 (サーバーの上限)。
const renameBatch = 100;

const renameMutation = graphql`
  mutation RecordingRenamesMutation($ids: [ID!]!) {
    renameRecordingFiles(ids: $ids) {
      renamed
      skipped
      failed
    }
  }
`;

// RecordingRenames は、ファイル名のテンプレートを変えた後に、既存の録画ファイルを今のテンプレートの名前に付け直す (設計書 4.7)。
// 元の名前と新しい名前の一覧を見せ、確認してから付け直す。
export function RecordingRenames() {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  const [found, setFound] = useState<readonly Rename[] | null>(null);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [searching, setSearching] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [progress, setProgress] = useState<{ done: number; total: number } | null>(null);
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);

  // busy は、付け直しているか、探しているか。どちらも終わると選択を決め直すので、その間は選ばせず、付け直させない。
  const busy = progress !== null || searching;

  // search は、付け直すと名前が変わる録画を探す。付け直した後に探し直すときは、結果の表示を残す (keepMessage)。
  const search = async (keepMessage = false) => {
    setSearching(true);
    setConfirming(false);
    if (!keepMessage) {
      setMessage(null);
    }
    try {
      const data = await fetchQuery<RecordingRenamesQuery>(
        environment,
        query,
        {},
        { fetchPolicy: 'network-only' },
      ).toPromise();
      const list = data?.recordingRenames ?? [];
      setFound(list);
      // 前の一覧で利用者が外した録画は、選び直さない。
      const unselected = new Set(
        (found ?? []).map((r) => r.recording.id).filter((id) => !selected.has(id)),
      );
      setSelected(new Set(list.map((r) => r.recording.id).filter((id) => !unselected.has(id))));
    } catch {
      setMessage({ ok: false, text: t('admin.rename.searchError') });
    } finally {
      setSearching(false);
    }
  };

  const toggle = (id: string, checked: boolean) =>
    setSelected((prev) => {
      const next = new Set(prev);
      if (checked) {
        next.add(id);
      } else {
        next.delete(id);
      }

      return next;
    });

  // run は、選んだ録画を、サーバーの上限ごとに分けて付け直し、進み具合を示す。
  const run = async () => {
    const ids = [...selected];
    const total = { renamed: 0, skipped: 0, failed: 0 };
    setConfirming(false);
    setProgress({ done: 0, total: ids.length });
    try {
      for (let next = 0; next < ids.length; next += renameBatch) {
        const batch = ids.slice(next, next + renameBatch);
        const { renameRecordingFiles: r } = await mutate<RecordingRenamesMutation>(
          environment,
          renameMutation,
          { ids: batch },
        );
        total.renamed += r.renamed;
        total.skipped += r.skipped;
        total.failed += r.failed;
        setProgress({ done: next + batch.length, total: ids.length });
      }
      setMessage({ ok: total.failed === 0, text: t('admin.rename.done', total) });
    } catch {
      setMessage({ ok: false, text: t('admin.rename.error') });
    } finally {
      setProgress(null);
      void search(true);
    }
  };

  return (
    <Card withBorder>
      <Stack gap="sm">
        <Group justify="space-between">
          <CardTitle icon={FilePen}>{t('admin.rename.title')}</CardTitle>
          <Button
            size="xs"
            variant="default"
            loading={searching}
            disabled={progress !== null}
            onClick={() => void search()}
          >
            {t('admin.rename.search')}
          </Button>
        </Group>
        <Text size="xs" c="dimmed">
          {t('admin.rename.description')}
        </Text>
        {message !== null && (
          <Alert color={message.ok ? 'teal' : 'red'} role={message.ok ? 'status' : 'alert'}>
            {message.text}
          </Alert>
        )}
        {progress !== null && (
          <Stack gap={4}>
            <Progress value={(progress.done / Math.max(progress.total, 1)) * 100} animated />
            <Text size="xs" c="dimmed">
              {t('admin.rename.progress', progress)}
            </Text>
          </Stack>
        )}
        {found !== null && found.length === 0 && (
          <EmptyState icon={FilePen} title={t('admin.rename.none')} noHint="no-action" />
        )}
        {found !== null && found.length > 0 && (
          <>
            <DataTable fz="xs" verticalSpacing={4}>
              <Table.Thead>
                <Table.Tr>
                  <Table.Th w={40} />
                  <Table.Th>{t('admin.rename.name')}</Table.Th>
                  <Table.Th>{t('admin.rename.files')}</Table.Th>
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {found.map((r) => (
                  <Table.Tr key={r.recording.id}>
                    <Table.Td>
                      <Checkbox
                        aria-label={t('admin.rename.select', {
                          name: toHalfWidth(r.recording.name),
                        })}
                        checked={selected.has(r.recording.id)}
                        disabled={busy}
                        onChange={(event) => toggle(r.recording.id, event.currentTarget.checked)}
                      />
                    </Table.Td>
                    <Table.Td>
                      <ProgramTitle name={r.recording.name} />
                    </Table.Td>
                    <Table.Td>
                      <Stack gap={2}>
                        {r.files.map((file) => (
                          <Text key={file.from} size="xs" style={{ wordBreak: 'break-all' }}>
                            <Code>{file.from}</Code> → <Code>{file.to}</Code>
                          </Text>
                        ))}
                      </Stack>
                    </Table.Td>
                  </Table.Tr>
                ))}
              </Table.Tbody>
            </DataTable>
            <Group justify="flex-end">
              <Button disabled={selected.size === 0 || busy} onClick={() => setConfirming(true)}>
                {t('admin.rename.run', { count: selected.size })}
              </Button>
            </Group>
          </>
        )}
      </Stack>
      <Modal
        opened={confirming}
        onClose={() => setConfirming(false)}
        title={t('admin.rename.confirmTitle')}
      >
        <Stack>
          <Text size="sm">{t('admin.rename.confirm', { count: selected.size })}</Text>
          <Group justify="flex-end">
            <Button variant="default" onClick={() => setConfirming(false)}>
              {t('admin.rename.cancel')}
            </Button>
            <Button onClick={() => void run()}>{t('admin.rename.confirmButton')}</Button>
          </Group>
        </Stack>
      </Modal>
    </Card>
  );
}
