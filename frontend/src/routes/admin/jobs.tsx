import {
  Alert,
  Anchor,
  Badge,
  Button,
  Card,
  Code,
  Group,
  Progress,
  ScrollArea,
  Stack,
  Table,
  Tabs,
  Text,
  UnstyledButton,
} from '@mantine/core';
import { ListChecks } from 'lucide-react';
import { createFileRoute, Link } from '@tanstack/react-router';
import { Fragment, startTransition, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, readInlineData, useRelayEnvironment } from 'react-relay';

import { AdminPage } from '../../admin/AdminPage';
import { useAction } from '../../admin/useAction';
import { EmptyState, zonedFormat, DataTable } from '../../futon';
import {
  jobKindLabel,
  jobStates,
  progressPercent,
  remainingLabel,
  type JobStateName,
} from '../../admin/jobs';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';
import { settingsErrorMessage } from '../../settings/errors';
import { mutate } from '../../settings/mutate';
import type { jobsCancelMutation } from './__generated__/jobsCancelMutation.graphql';
import type { jobsMoreQuery } from './__generated__/jobsMoreQuery.graphql';
import type { jobsRow$data, jobsRow$key } from './__generated__/jobsRow.graphql';
import type { jobsQuery, JobState } from './__generated__/jobsQuery.graphql';
import type { jobsRetryMutation } from './__generated__/jobsRetryMutation.graphql';

export const Route = createFileRoute('/admin/jobs')({
  staticData: { settingsNav: true },
  component: JobsPage,
});

// refreshInterval は、一覧と数を読み直す間隔 (ミリ秒)。River UI と同じく、動いている様子を追えるようにする。
const refreshInterval = 5_000;

const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
});

// JobsPage は、nekonote の River のジョブを、状態ごとに確認する管理者向けの画面 (#1279、設計書 6.1)。
// River UI の構成を模し、状態のタブと数、ジョブの一覧、ジョブを開いたときのエラーと操作を並べる。
function JobsPage() {
  const { t } = useTranslation();

  return (
    <AdminPage title={t('admin.jobs.title')}>
      <Jobs />
    </AdminPage>
  );
}

// pageSize は、一度に読むジョブの数。
const pageSize = 100;

// rowFragment は、一覧の 1 行に出すジョブの項目。先頭のページと続きのページで同じ項目を読む。
const rowFragment = graphql`
  fragment jobsRow on Job @inline {
    id
    kind
    state
    queue
    attempt
    maxAttempts
    createdAt
    scheduledAt
    attemptedAt
    finalizedAt
    retryable
    cancellable
    errors {
      at
      attempt
      message
    }
    recording {
      id
      name
    }
    progress {
      ratio
      remainingSeconds
    }
  }
`;

const query = graphql`
  query jobsQuery($state: JobState!, $first: Int!) {
    jobCounts {
      state
      count
    }
    jobs(state: $state, first: $first) {
      nodes {
        ...jobsRow
      }
      endCursor
    }
  }
`;

// moreQuery は、続きのページ (#2544)。
const moreQuery = graphql`
  query jobsMoreQuery($state: JobState!, $first: Int!, $after: String!) {
    jobs(state: $state, first: $first, after: $after) {
      nodes {
        ...jobsRow
      }
      endCursor
    }
  }
`;

type Row = jobsRow$data;

// More は、読んだ続きのページ。状態のタブごとに持ち、タブを替えたら破棄する。
type More = {
  state: JobStateName;
  // rows は、続きを読み始めたときの先頭のページと、読んだ続きのページの行。
  rows: Row[];
  endCursor: string | null;
};

function Jobs() {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  const [state, setState] = useState<JobStateName>('RUNNING');
  const [fetchKey, setFetchKey] = useState(0);
  const [opened, setOpened] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const { run, busy } = useAction();
  const data = useLazyLoadQuery<jobsQuery>(
    query,
    { state: state as JobState, first: pageSize },
    { fetchKey, fetchPolicy: 'store-and-network' },
  );
  const refresh = () => startTransition(() => setFetchKey((key) => key + 1));
  // more は、読んだ続きのページ (#2544)。続きを読んでいる間は、先頭が動いて続きと食い違わないよう、自動で読み直さない。
  const [more, setMore] = useState<More | null>(null);
  const [loadingMore, setLoadingMore] = useState(false);
  const [moreError, setMoreError] = useState(false);
  // moreRequest は、最後に始めた続きの読み込みの番号。タブを替えたときと最新に戻したときにも進め、古い読み込みの結果を破棄する。
  const moreRequest = useRef(0);
  // left は、再試行か取り消しで別の状態に移ったジョブ。読み込んだ続きに、移る前の行を出さない。続きを破棄したら忘れる。
  const left = useRef(new Set<string>());
  const currentMore = more?.state === state ? more : null;
  const paused = currentMore !== null;
  useEffect(() => {
    if (paused) {
      return undefined;
    }
    const timer = window.setInterval(refresh, refreshInterval);

    return () => window.clearInterval(timer);
  }, [paused]);
  const firstRows = data.jobs.nodes.map((node) => readInlineData<jobsRow$key>(rowFragment, node));
  // 行は、先頭のページの後ろに、読んだ続きの行を並べる。操作の後に先頭を読み直して重なった行は、先頭のページの行を使う。
  const firstIds = new Set(firstRows.map((row) => row.id));
  const rows =
    currentMore === null
      ? firstRows
      : [...firstRows, ...currentMore.rows.filter((row) => !firstIds.has(row.id))];
  const nextCursor = currentMore === null ? data.jobs.endCursor : currentMore.endCursor;
  // loadMore は、続きのページを読む。失敗したら、同じボタンで同じカーソルから読み直せる。
  const loadMore = async () => {
    if (nextCursor == null) {
      return;
    }
    const id = ++moreRequest.current;
    setLoadingMore(true);
    setMoreError(false);
    try {
      const page = await fetchQuery<jobsMoreQuery>(
        environment,
        moreQuery,
        { state: state as JobState, first: pageSize, after: nextCursor },
        { fetchPolicy: 'network-only' },
      ).toPromise();
      if (id !== moreRequest.current) {
        return;
      }
      if (page === undefined) {
        throw new Error('no data');
      }
      const next = page.jobs.nodes.map((node) => readInlineData<jobsRow$key>(rowFragment, node));
      setMore({
        state,
        rows: [...(currentMore?.rows ?? firstRows), ...next].filter(
          (row) => !left.current.has(row.id),
        ),
        endCursor: page.jobs.endCursor ?? null,
      });
    } catch {
      if (id === moreRequest.current) {
        setMoreError(true);
      }
    } finally {
      if (id === moreRequest.current) {
        setLoadingMore(false);
      }
    }
  };
  // discardMore は、読んだ続きと、読んでいる途中の続きを破棄する。
  const discardMore = () => {
    moreRequest.current++;
    left.current.clear();
    setMore(null);
    setMoreError(false);
    setLoadingMore(false);
  };
  // latest は、読んだ続きを破棄して先頭のページに戻り、自動で読み直すのを再開する。
  const latest = () => {
    discardMore();
    refresh();
  };
  // leave は、再試行か取り消しで別の状態に移ったジョブを、読んだ続きから外す。先頭のページは読み直せば外れるが、続きは読み直さない。
  const leave = (job: { id: string; state: string }) => {
    if (job.state !== state) {
      left.current.add(job.id);
      setMore((prev) =>
        prev === null ? null : { ...prev, rows: prev.rows.filter((row) => row.id !== job.id) },
      );
    }
  };
  const counts = new Map(data.jobCounts.map((count) => [count.state, count.count]));
  const fail = (caught: unknown) => setError(settingsErrorMessage(t, caught));
  const retry = (id: string) =>
    run(async () => {
      setError(null);
      const result = await mutate<jobsRetryMutation>(
        environment,
        graphql`
          mutation jobsRetryMutation($id: ID!) {
            retryJob(id: $id) {
              id
              state
            }
          }
        `,
        { id },
      );
      leave(result.retryJob);
      refresh();
    }, fail);
  const cancel = (id: string) =>
    run(async () => {
      setError(null);
      const result = await mutate<jobsCancelMutation>(
        environment,
        graphql`
          mutation jobsCancelMutation($id: ID!) {
            cancelJob(id: $id) {
              id
              state
            }
          }
        `,
        { id },
      );
      leave(result.cancelJob);
      refresh();
    }, fail);

  return (
    <Stack gap="md">
      <Text size="sm" c="dimmed">
        {t('admin.jobs.description')}
      </Text>
      {error !== null && (
        <Alert color="red" role="alert" withCloseButton onClose={() => setError(null)}>
          {error}
        </Alert>
      )}
      <Tabs
        value={state}
        onChange={(value) => {
          if (value !== null) {
            setOpened(null);
            // タブを替えたら、読んだ続きを破棄し、最初のページから読む。
            discardMore();
            startTransition(() => setState(value as JobStateName));
          }
        }}
      >
        <ScrollArea type="auto" offsetScrollbars>
          <Tabs.List style={{ flexWrap: 'nowrap' }}>
            {jobStates.map((name) => (
              <Tabs.Tab
                key={name}
                value={name}
                rightSection={
                  <Badge size="sm" variant="light" color="gray">
                    {counts.get(name) ?? 0}
                  </Badge>
                }
              >
                {t(`admin.jobs.states.${name}`)}
              </Tabs.Tab>
            ))}
          </Tabs.List>
        </ScrollArea>
      </Tabs>
      {rows.length === 0 ? (
        <EmptyState icon={ListChecks} title={t('admin.jobs.empty')} />
      ) : (
        <Card withBorder p={0}>
          <ScrollArea type="auto">
            <DataTable highlightOnHover verticalSpacing="xs" miw={860}>
              <Table.Thead>
                <Table.Tr>
                  <Table.Th>{t('admin.jobs.id')}</Table.Th>
                  <Table.Th>{t('admin.jobs.kind')}</Table.Th>
                  <Table.Th>{t('admin.jobs.target')}</Table.Th>
                  <Table.Th>{t('admin.jobs.progress')}</Table.Th>
                  <Table.Th>{t('admin.jobs.attempts')}</Table.Th>
                  <Table.Th>{t('admin.jobs.time')}</Table.Th>
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {rows.map((job) => {
                  const last = job.errors.at(-1);
                  const recording = job.recording;
                  const time = job.finalizedAt ?? job.attemptedAt ?? job.scheduledAt;

                  return (
                    <Fragment key={job.id}>
                      <Table.Tr
                        style={{ cursor: 'pointer' }}
                        onClick={() => setOpened(opened === job.id ? null : job.id)}
                      >
                        <Table.Td>
                          {/* 行は押して開けるが、フォーカスを受けない。キーボードで開けるよう、ID をボタンにする (#2533)。 */}
                          <UnstyledButton
                            aria-expanded={opened === job.id}
                            aria-controls={opened === job.id ? `job-detail-${job.id}` : undefined}
                            aria-label={t('admin.jobs.toggleDetail', { id: job.id })}
                            onClick={(event) => {
                              // 行の onClick でもう一度切り替えないようにする。
                              event.stopPropagation();
                              setOpened(opened === job.id ? null : job.id);
                            }}
                          >
                            <Code>{job.id}</Code>
                          </UnstyledButton>
                        </Table.Td>
                        <Table.Td>
                          <Stack gap={0}>
                            <Text size="sm">{jobKindLabel(t, job.kind)}</Text>
                            <Text size="xs" c="dimmed">
                              {job.kind} ・ {job.queue}
                            </Text>
                          </Stack>
                        </Table.Td>
                        <Table.Td>
                          {recording != null ? (
                            <Anchor
                              size="sm"
                              onClick={(event) => event.stopPropagation()}
                              renderRoot={(props) => (
                                <Link
                                  {...props}
                                  to="/recordings/$recordingId"
                                  params={{ recordingId: recording.id }}
                                />
                              )}
                            >
                              {recording.name}
                            </Anchor>
                          ) : (
                            <Text size="sm" c="dimmed">
                              -
                            </Text>
                          )}
                        </Table.Td>
                        <Table.Td>
                          {job.progress != null ? (
                            <Stack gap={2} miw={140}>
                              <Group gap="xs" wrap="nowrap">
                                <Progress
                                  value={progressPercent(job.progress.ratio)}
                                  size="sm"
                                  flex={1}
                                  aria-label={t('admin.jobs.progress')}
                                />
                                <Text size="xs" style={{ fontVariantNumeric: 'tabular-nums' }}>
                                  {progressPercent(job.progress.ratio)}%
                                </Text>
                              </Group>
                              <Text size="xs" c="dimmed">
                                {remainingLabel(t, job.progress.remainingSeconds)}
                              </Text>
                            </Stack>
                          ) : (
                            <Text size="sm" c="dimmed">
                              -
                            </Text>
                          )}
                        </Table.Td>
                        <Table.Td>
                          <Text size="sm">
                            {job.attempt} / {job.maxAttempts}
                          </Text>
                          {last !== undefined && (
                            <Text size="xs" c="red" lineClamp={1} maw={260}>
                              {last.message}
                            </Text>
                          )}
                        </Table.Td>
                        <Table.Td>
                          <Text size="sm">{dateTimeFormat.format(Date.parse(time))}</Text>
                        </Table.Td>
                      </Table.Tr>
                      {opened === job.id && (
                        <Table.Tr id={`job-detail-${job.id}`}>
                          <Table.Td colSpan={6}>
                            <Stack gap="xs">
                              <Text size="xs" c="dimmed">
                                {t('admin.jobs.times', {
                                  created: dateTimeFormat.format(Date.parse(job.createdAt)),
                                  scheduled: dateTimeFormat.format(Date.parse(job.scheduledAt)),
                                })}
                              </Text>
                              {job.errors.length === 0 ? (
                                <Text size="sm" c="dimmed">
                                  {t('admin.jobs.noErrors')}
                                </Text>
                              ) : (
                                job.errors.map((e) => (
                                  <Stack key={`${e.attempt}-${e.at}`} gap={2}>
                                    <Text size="xs" c="dimmed">
                                      {t('admin.jobs.errorAt', {
                                        attempt: e.attempt,
                                        at: dateTimeFormat.format(Date.parse(e.at)),
                                      })}
                                    </Text>
                                    <Code block style={{ whiteSpace: 'pre-wrap' }}>
                                      {e.message}
                                    </Code>
                                  </Stack>
                                ))
                              )}
                              <Group gap="xs">
                                <Button
                                  size="compact-sm"
                                  variant="default"
                                  disabled={!job.retryable || busy}
                                  onClick={() => retry(job.id)}
                                >
                                  {t('admin.jobs.retry')}
                                </Button>
                                <Button
                                  size="compact-sm"
                                  variant="default"
                                  color="red"
                                  disabled={!job.cancellable || busy}
                                  onClick={() => cancel(job.id)}
                                >
                                  {t('admin.jobs.cancel')}
                                </Button>
                                {!job.cancellable && job.finalizedAt == null && (
                                  <Text size="xs" c="dimmed">
                                    {t('admin.jobs.uncancellable')}
                                  </Text>
                                )}
                              </Group>
                            </Stack>
                          </Table.Td>
                        </Table.Tr>
                      )}
                    </Fragment>
                  );
                })}
              </Table.Tbody>
            </DataTable>
          </ScrollArea>
        </Card>
      )}
      {rows.length > 0 && (
        // 出している件数と、続きがあるかを示す (#2544)。
        <Stack gap="xs">
          <Group justify="space-between" wrap="wrap" gap="xs">
            <Text size="sm" c="dimmed">
              {t('admin.jobs.shown', {
                shown: rows.length,
                total: counts.get(state) ?? rows.length,
              })}
            </Text>
            <Group gap="xs">
              {paused && (
                <Button size="compact-sm" variant="subtle" onClick={latest}>
                  {t('admin.jobs.latest')}
                </Button>
              )}
              {nextCursor != null && (
                <Button
                  size="compact-sm"
                  variant="default"
                  loading={loadingMore}
                  onClick={() => void loadMore()}
                >
                  {t('admin.jobs.more')}
                </Button>
              )}
            </Group>
          </Group>
          {paused && (
            <Text size="xs" c="dimmed">
              {t('admin.jobs.paused')}
            </Text>
          )}
          {moreError && (
            <Alert color="red" role="alert">
              {t('admin.jobs.moreError')}
            </Alert>
          )}
        </Stack>
      )}
    </Stack>
  );
}
