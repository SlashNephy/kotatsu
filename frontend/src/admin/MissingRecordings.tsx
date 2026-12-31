import { Alert, Button, Card, Checkbox, Group, Modal, Stack, Table, Text } from '@mantine/core';
import { FileQuestionMark } from 'lucide-react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';

import { EmptyState, ProgramTitle, toHalfWidth, DataTable, CardTitle } from '../futon';
import { mutate } from '../settings/mutate';
import type {
  MissingRecordingsQuery,
  MissingRecordingsQuery$data,
} from './__generated__/MissingRecordingsQuery.graphql';
import type { MissingRecordingsCleanUpMutation } from './__generated__/MissingRecordingsCleanUpMutation.graphql';
import { zonedFormat } from '../futon';

const query = graphql`
  query MissingRecordingsQuery {
    missingRecordings {
      recording {
        id
        name
        recordedFrom
        protected
      }
      segments
      missingSegments
      deletesRecording
    }
    missingRecordingsUnavailablePools
  }
`;

const cleanUpMutation = graphql`
  mutation MissingRecordingsCleanUpMutation($ids: [ID!]!) {
    cleanUpMissingRecordings(ids: $ids) {
      deletedRecordings
      prunedSegments
      skipped
    }
  }
`;

type Missing = MissingRecordingsQuery$data['missingRecordings'][number];

// cleanUpBatch は、1 回の cleanUpMissingRecordings で送る録画の数 (サーバーの上限)。
const cleanUpBatch = 500;

const dateTimeFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// MissingRecordings は、セグメントのファイルが見つからない録画を探し、確認してから DB から消す (設計書 5.6)。
// ファイルを Kotatsu を通さずに消すと、録画の一覧に残り続けるので、管理者が片付ける。
export function MissingRecordings() {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  const [found, setFound] = useState<readonly Missing[] | null>(null);
  // unavailable は、ディレクトリが空か開けないので、見つからない録画を探せなかったプールの ID。
  const [unavailable, setUnavailable] = useState<readonly string[]>([]);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [searching, setSearching] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);
  const [cleaning, setCleaning] = useState(false);

  // busy は、消しているか、探しているか。どちらも終わると選択を決め直すので、その間は選ばせず、消させない。
  const busy = cleaning || searching;

  // search は、ファイルの見つからない録画を探す。消した後に探し直すときは、消した結果の表示を残す (keepMessage)。
  const search = async (keepMessage = false) => {
    setSearching(true);
    setConfirming(false);
    if (!keepMessage) {
      setMessage(null);
    }
    try {
      const data = await fetchQuery<MissingRecordingsQuery>(
        environment,
        query,
        {},
        { fetchPolicy: 'network-only' },
      ).toPromise();
      const list = data?.missingRecordings ?? [];
      setFound(list);
      setUnavailable(data?.missingRecordingsUnavailablePools ?? []);
      // 保護した録画は消さないので、はじめから選ばない。前の一覧で利用者が外した録画も、選び直さない。
      const unselected = new Set(
        (found ?? [])
          .filter((m) => !m.recording.protected && !selected.has(m.recording.id))
          .map((m) => m.recording.id),
      );
      setSelected(
        new Set(
          list
            .filter((m) => !m.recording.protected && !unselected.has(m.recording.id))
            .map((m) => m.recording.id),
        ),
      );
    } catch {
      setMessage({ ok: false, text: t('admin.missing.searchError') });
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

  // run は、選んだ録画を、サーバーの上限 (1 回に 500 件) ごとに分けて消す。
  const run = async () => {
    const ids = [...selected];
    const total = { deleted: 0, pruned: 0, skipped: 0 };
    setConfirming(false);
    setCleaning(true);
    try {
      for (let next = 0; next < ids.length; next += cleanUpBatch) {
        const { cleanUpMissingRecordings: r } = await mutate<MissingRecordingsCleanUpMutation>(
          environment,
          cleanUpMutation,
          { ids: ids.slice(next, next + cleanUpBatch) },
        );
        total.deleted += r.deletedRecordings;
        total.pruned += r.prunedSegments;
        total.skipped += r.skipped;
      }
      setMessage({ ok: true, text: t('admin.missing.cleaned', total) });
    } catch {
      setMessage({ ok: false, text: t('admin.missing.cleanUpError') });
    } finally {
      setCleaning(false);
      void search(true);
    }
  };

  return (
    <Card withBorder>
      <Stack gap="sm">
        <Group justify="space-between">
          <CardTitle icon={FileQuestionMark}>{t('admin.missing.title')}</CardTitle>
          <Button
            size="xs"
            variant="default"
            loading={searching}
            disabled={cleaning}
            onClick={() => void search()}
          >
            {t('admin.missing.search')}
          </Button>
        </Group>
        <Text size="xs" c="dimmed">
          {t('admin.missing.description')}
        </Text>
        {message !== null && (
          <Alert color={message.ok ? 'teal' : 'red'} role={message.ok ? 'status' : 'alert'}>
            {message.text}
          </Alert>
        )}
        {unavailable.length > 0 && (
          <Alert
            color="amber"
            role="alert"
            title={t('admin.missing.unavailableTitle', { pools: unavailable.join(', ') })}
          >
            {t('admin.missing.unavailable')}
          </Alert>
        )}
        {found !== null && found.length === 0 && (
          <EmptyState
            icon={FileQuestionMark}
            title={t(unavailable.length > 0 ? 'admin.missing.noneInOthers' : 'admin.missing.none')}
            noHint="no-action"
          />
        )}
        {found !== null && found.length > 0 && (
          <>
            <DataTable fz="sm" verticalSpacing={4}>
              <Table.Thead>
                <Table.Tr>
                  <Table.Th w={40} />
                  <Table.Th>{t('admin.missing.name')}</Table.Th>
                  <Table.Th>{t('admin.missing.recordedFrom')}</Table.Th>
                  <Table.Th>{t('admin.missing.segments')}</Table.Th>
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {found.map((m) => (
                  <Table.Tr key={m.recording.id}>
                    <Table.Td>
                      <Checkbox
                        aria-label={t('admin.missing.select', {
                          name: toHalfWidth(m.recording.name),
                        })}
                        checked={selected.has(m.recording.id)}
                        disabled={m.recording.protected || busy}
                        onChange={(event) => toggle(m.recording.id, event.currentTarget.checked)}
                      />
                    </Table.Td>
                    <Table.Td>
                      <ProgramTitle name={m.recording.name} />
                      {m.recording.protected && (
                        <Text span size="xs" c="dimmed">
                          {' '}
                          {t('admin.missing.protected')}
                        </Text>
                      )}
                    </Table.Td>
                    <Table.Td>
                      {dateTimeFormat.format(Date.parse(m.recording.recordedFrom))}
                    </Table.Td>
                    <Table.Td>
                      {m.missingSegments === m.segments
                        ? t(
                            m.deletesRecording
                              ? 'admin.missing.allMissing'
                              : 'admin.missing.allMissingKept',
                          )
                        : t('admin.missing.someMissing', {
                            missing: m.missingSegments,
                            segments: m.segments,
                          })}
                    </Table.Td>
                  </Table.Tr>
                ))}
              </Table.Tbody>
            </DataTable>
            <Group justify="flex-end">
              <Button
                color="red"
                disabled={selected.size === 0 || busy}
                loading={cleaning}
                onClick={() => setConfirming(true)}
              >
                {t('admin.missing.cleanUp', { count: selected.size })}
              </Button>
            </Group>
          </>
        )}
      </Stack>
      <Modal
        opened={confirming}
        onClose={() => setConfirming(false)}
        title={t('admin.missing.confirmTitle')}
      >
        <Stack>
          <Text size="sm">{t('admin.missing.confirm', { count: selected.size })}</Text>
          <Group justify="flex-end">
            <Button variant="default" onClick={() => setConfirming(false)}>
              {t('admin.missing.cancel')}
            </Button>
            <Button color="red" onClick={() => void run()}>
              {t('admin.missing.confirmButton')}
            </Button>
          </Group>
        </Stack>
      </Modal>
    </Card>
  );
}
