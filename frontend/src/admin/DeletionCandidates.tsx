import { Alert, Anchor, Button, Group, Stack, Text } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { Lock } from 'lucide-react';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';

import { useDataChanges } from '../changes/DataChanges';
import { formatBytes, ProgramTitle, SubTitle, toHalfWidth, zonedFormat } from '../futon';
import { mutate } from '../settings/mutate';
import type { DeletionCandidatesProtectMutation } from './__generated__/DeletionCandidatesProtectMutation.graphql';
import type {
  DeletionCandidatesQuery,
  DeletionCandidatesQuery$data,
} from './__generated__/DeletionCandidatesQuery.graphql';

const query = graphql`
  query DeletionCandidatesQuery($poolId: String!, $first: Int!) {
    deletionCandidates(poolId: $poolId, first: $first) {
      recording {
        id
        name
        recordedFrom
      }
      size
    }
  }
`;

const protectMutation = graphql`
  mutation DeletionCandidatesProtectMutation($id: ID!) {
    setRecordingProtected(id: $id, protected: true) {
      id
      protected
    }
  }
`;

type Candidate = DeletionCandidatesQuery$data['deletionCandidates'][number];

// Loaded は、読み終えた候補。limit は、そのときに出すことにしていた件数で、続きを読み終えるまでは前の件数のまま出す。
type Loaded = { candidates: readonly Candidate[]; limit: number; hasMore: boolean };

// collapsed は、はじめに出す件数。step は、「もっと見る」で増やす件数。
const collapsed = 3;
const step = 10;
// maxCandidates は、一度に読める件数 (サーバーの上限)。
const maxCandidates = 50;

const dateTimeFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: 'numeric',
  minute: '2-digit',
  hourCycle: 'h23',
});

// DeletionCandidates は、プールの空き容量が閾値を下回ったときに消す録画を、消す順に出し、その場で保護できるようにする (設計書 5.6、#3274)。
// 録画ファイルを 1 件ずつ確認するので、遅いプールで画面全体を待たせないよう、プールの一覧とは分けて読む。
// revision は、画面が読み直すたびに変わる値。
export function DeletionCandidates({
  poolId,
  minFreeBytes,
  revision,
}: {
  poolId: string;
  minFreeBytes: number;
  revision: string;
}) {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  const changes = useDataChanges(['RECORDINGS']);
  const [loaded, setLoaded] = useState<Loaded | null>(null);
  const [limit, setLimit] = useState(collapsed);
  const [failed, setFailed] = useState<'load' | 'protect' | null>(null);
  const [protecting, setProtecting] = useState<string | null>(null);
  // reloads は、保護した後と、続きを読めずにもう一度試すときに増やす。
  const [reloads, setReloads] = useState(0);

  useEffect(() => {
    // 続きがあるかを知るため、出す件数より 1 件多く読む。
    const subscription = fetchQuery<DeletionCandidatesQuery>(
      environment,
      query,
      { poolId, first: Math.min(limit + 1, maxCandidates) },
      { fetchPolicy: 'network-only' },
    ).subscribe({
      next: (data) => {
        setLoaded({
          candidates: data.deletionCandidates,
          limit,
          hasMore: data.deletionCandidates.length > limit,
        });
        setFailed((prev) => (prev === 'load' ? null : prev));
      },
      error: () => setFailed('load'),
    });

    return () => subscription.unsubscribe();
  }, [environment, poolId, minFreeBytes, limit, revision, changes, reloads]);

  const protect = async (id: string) => {
    setProtecting(id);
    setFailed(null);
    try {
      await mutate<DeletionCandidatesProtectMutation>(environment, protectMutation, { id });
      setLoaded(
        (prev) =>
          prev && { ...prev, candidates: prev.candidates.filter((c) => c.recording.id !== id) },
      );
      setReloads((n) => n + 1);
    } catch {
      setFailed('protect');
    } finally {
      setProtecting(null);
    }
  };

  const showMore = () => {
    if (loaded !== null && limit > loaded.limit) {
      // 前に続きを読めなかったので、同じ件数でもう一度読む。
      setFailed(null);
      setReloads((n) => n + 1);

      return;
    }
    setLimit(Math.min(limit + step, maxCandidates));
  };

  return (
    <Stack gap={6} mt="xs">
      <SubTitle>{t('admin.deletionCandidates.title')}</SubTitle>
      <Text size="xs" c="dimmed">
        {t('admin.deletionCandidates.description', { free: formatBytes(minFreeBytes) })}
      </Text>
      {failed !== null && (
        <Alert color="red" role="alert">
          {t(
            failed === 'load'
              ? 'admin.deletionCandidates.loadError'
              : 'admin.deletionCandidates.protectError',
          )}
        </Alert>
      )}
      {loaded === null && failed === null && (
        <Text size="sm" c="dimmed">
          {t('admin.deletionCandidates.loading')}
        </Text>
      )}
      {loaded !== null && loaded.candidates.length === 0 && (
        <Text size="sm">{t('admin.deletionCandidates.none')}</Text>
      )}
      {loaded !== null && loaded.candidates.length > 0 && (
        <Stack
          component="ol"
          gap={6}
          m={0}
          p={0}
          style={{ listStyle: 'none' }}
          aria-label={t('admin.deletionCandidates.title')}
        >
          {loaded.candidates.slice(0, loaded.limit).map(({ recording, size }, i) => (
            <Group key={recording.id} component="li" gap="xs" wrap="nowrap">
              <Text size="sm" c="dimmed" miw={20} ta="right" aria-hidden>
                {i + 1}
              </Text>
              <Stack gap={0} flex={1} miw={0}>
                <Anchor
                  size="sm"
                  truncate
                  renderRoot={(props) => (
                    <Link
                      {...props}
                      to="/recordings/$recordingId"
                      params={{ recordingId: recording.id }}
                    />
                  )}
                >
                  <ProgramTitle name={recording.name} />
                </Anchor>
                <Text size="xs" c="dimmed">
                  {t('admin.deletionCandidates.detail', {
                    at: dateTimeFormat.format(Date.parse(recording.recordedFrom)),
                    // 狭い画面で、数と単位の間で折り返さないようにする。
                    size: formatBytes(size).replace(' ', '\u00a0'),
                  })}
                </Text>
              </Stack>
              <Button
                size="compact-xs"
                variant="default"
                leftSection={<Lock size={12} aria-hidden />}
                aria-label={t('admin.deletionCandidates.protectLabel', {
                  name: toHalfWidth(recording.name),
                })}
                loading={protecting === recording.id}
                disabled={protecting !== null}
                onClick={() => void protect(recording.id)}
              >
                {t('admin.deletionCandidates.protect')}
              </Button>
            </Group>
          ))}
        </Stack>
      )}
      {loaded?.hasMore === true && (
        <Group>
          <Button
            size="compact-sm"
            variant="subtle"
            loading={limit > loaded.limit && failed !== 'load'}
            onClick={showMore}
          >
            {t('admin.deletionCandidates.more')}
          </Button>
        </Group>
      )}
    </Stack>
  );
}
