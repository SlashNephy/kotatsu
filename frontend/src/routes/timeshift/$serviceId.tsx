import { Alert, Anchor, Badge, Box, Button, Group, Modal, Paper, Stack, Text } from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { CircleDot, History } from 'lucide-react';
import { Suspense, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';

import {
  EmptyState,
  ErrorBoundary,
  PageLoader,
  ProgramTitle,
  useDocumentTitle,
  zonedFormat,
  PageBreadcrumbs,
  PageTitle,
} from '../../futon';
import { ServiceLabel } from '../../guide/ServiceLabel';
import { graphQLErrorDetails } from '../../relay/environment';
import type { ServiceIdTimeshiftPromoteMutation } from './__generated__/ServiceIdTimeshiftPromoteMutation.graphql';
import type { ServiceIdTimeshiftQuery } from './__generated__/ServiceIdTimeshiftQuery.graphql';
import { readableParams } from '../../futon/readableId';
import rowLink from '../../futon/rowLink.module.css';
import { RecordingStateBadge } from '../../recordings/RecordingStateBadge';
import { LoadErrorAlert } from '../../relay/LoadErrorAlert';
import { CaptionSearchButton } from '../../timeshift/CaptionSearchButton';

export const Route = createFileRoute('/timeshift/$serviceId')({
  // URL には素の ID を出し、画面には GraphQL の ID を渡す (#1346)。
  params: readableParams('serviceId', 'Service'),
  component: TimeshiftPage,
});

const startFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
const endFormat = zonedFormat({ hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });

// TimeshiftPage は、サービスのタイムシフトのバッファにある番組の一覧 (設計書 5.7)。押すと、その番組を頭から再生する。
// 予約を作れるユーザーは、番組を録画に昇格できる。
function TimeshiftPage() {
  const { t } = useTranslation();
  const { serviceId } = Route.useParams();

  return (
    <Stack gap="sm">
      <PageBreadcrumbs
        items={[
          { label: t('nav.live'), renderRoot: (props) => <Link {...props} to="/live" /> },
          {
            label: t('live.watch'),
            renderRoot: (props) => (
              <Link {...props} to="/play/live/$serviceId" params={{ serviceId }} />
            ),
          },
          { label: t('timeshift.title') },
        ]}
      />
      {/* 同じルートのまま別のサービスへ移ったときは、前のサービスのエラーを残さず読み直す (#1453)。 */}
      <ErrorBoundary
        resetKey={serviceId}
        fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}
      >
        <Suspense fallback={<PageLoader />}>
          <ProgramList serviceId={serviceId} />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

function ProgramList({ serviceId }: { serviceId: string }) {
  const { t } = useTranslation();
  const { viewer, node } = useLazyLoadQuery<ServiceIdTimeshiftQuery>(
    graphql`
      query ServiceIdTimeshiftQuery($id: ID!) {
        viewer {
          role
        }
        node(id: $id) {
          __typename
          ... on Service {
            name
            logoUrl
            timeshiftPrograms {
              name
              startAt
              endAt
              fromStart
              promoting
            }
          }
        }
      }
    `,
    { id: serviceId },
    // バッファは刻々と伸び、古い番組は破棄されるので、開くたびに読み直す。
    { fetchPolicy: 'store-and-network' },
  );
  useDocumentTitle([t('timeshift.title')]);
  if (node?.__typename !== 'Service') {
    return <Alert color="amber">{t('live.notFound')}</Alert>;
  }
  // 新しい番組を上に並べる。
  const programs = [...node.timeshiftPrograms].reverse();
  // 録画への昇格は、予約を作れるユーザーだけができる。
  const canPromote = viewer.role !== 'VIEWER';

  return (
    <Stack gap="sm">
      <Stack gap={4}>
        <Group justify="space-between">
          <PageTitle>{t('timeshift.title')}</PageTitle>
          {programs.length > 0 && <CaptionSearchButton service={serviceId} />}
        </Group>
        <Text size="sm" fw={700}>
          <ServiceLabel name={node.name} logoUrl={node.logoUrl} />
        </Text>
      </Stack>
      {programs.length === 0 ? (
        <EmptyState icon={History} title={t('timeshift.empty')} hint={t('timeshift.emptyHint')} />
      ) : (
        programs.map((program) => (
          <Paper key={program.startAt} withBorder p="sm" className={rowLink.row}>
            <Group justify="space-between" wrap="nowrap" gap="sm">
              <Stack gap={2} style={{ minWidth: 0 }}>
                <Text size="sm" c="dimmed">
                  {t('range', {
                    from: startFormat.format(Date.parse(program.startAt)),
                    to:
                      program.endAt == null
                        ? t('timeshift.onAir')
                        : endFormat.format(Date.parse(program.endAt)),
                  })}
                </Text>
                <Group gap="xs" wrap="wrap">
                  <Text fw={700}>
                    {/* 行のどこを押しても、再生の画面を開く。 */}
                    <Link
                      to="/play/timeshift/$serviceId"
                      params={{ serviceId }}
                      search={{ program: program.startAt }}
                      className={rowLink.link}
                    >
                      {program.name === '' ? (
                        t('timeshift.untitled')
                      ) : (
                        <ProgramTitle name={program.name} />
                      )}
                    </Link>
                  </Text>
                  {/* 番組の先頭から録れていないときは、残っているところから再生する。 */}
                  {!program.fromStart && (
                    <Badge size="sm" variant="light" color="gray">
                      {t('timeshift.partial')}
                    </Badge>
                  )}
                </Group>
              </Stack>
              {canPromote && (
                <Box className={rowLink.control} style={{ flexShrink: 0 }}>
                  <PromoteButton
                    serviceId={serviceId}
                    name={program.name}
                    startAt={program.startAt}
                    onAir={program.endAt == null}
                    promoting={program.promoting}
                  />
                </Box>
              )}
            </Group>
          </Paper>
        ))
      )}
    </Stack>
  );
}

// PromoteButton は、番組を録画に昇格するボタン (設計書 5.7)。放送中の番組は番組予約を作り、放送の終わった番組は
// バッファから録画として出力する。どちらも録画や予約が増えるので、押したら確認する。
// 昇格したら、ボタンの代わりに、予約したことか、録画として出力している途中であることを出す。
function PromoteButton({
  serviceId,
  name,
  startAt,
  onAir,
  promoting,
}: {
  serviceId: string;
  name: string;
  startAt: string;
  onAir: boolean;
  promoting: boolean;
}) {
  const { t } = useTranslation();
  const [commit, inFlight] = useMutation<ServiceIdTimeshiftPromoteMutation>(graphql`
    mutation ServiceIdTimeshiftPromoteMutation($serviceId: ID!, $startAt: Time!) {
      promoteTimeshiftProgram(serviceId: $serviceId, startAt: $startAt) {
        recording {
          id
        }
        reservation {
          id
        }
      }
    }
  `);
  const [result, setResult] = useState<'promoting' | 'reserved' | null>(null);
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState(false);
  if (result === 'reserved') {
    return (
      <Anchor size="sm" renderRoot={(props) => <Link {...props} to="/reservations" />}>
        {t('timeshift.reserved')}
      </Anchor>
    );
  }
  if (promoting || result === 'promoting') {
    // 出力している間、録画は録画中なので、ほかの画面と同じマークで出す。
    return <RecordingStateBadge state="RECORDING" size="sm" />;
  }
  const promote = () => {
    setError(false);
    commit({
      variables: { serviceId, startAt },
      onCompleted: (response, errors) => {
        if (errors != null && errors.length > 0) {
          setError(true);

          return;
        }
        setResult(response.promoteTimeshiftProgram.reservation != null ? 'reserved' : 'promoting');
      },
      // 同じ番組をほかで昇格していれば、出力している途中として出す。
      onError: (cause) =>
        graphQLErrorDetails(cause).code === 'CONFLICT' ? setResult('promoting') : setError(true),
    });
  };

  return (
    <>
      <Button
        size="compact-sm"
        variant="default"
        leftSection={<CircleDot size={12} aria-hidden />}
        onClick={() => {
          setError(false);
          setConfirming(true);
        }}
      >
        {t('timeshift.promote')}
      </Button>
      <Modal
        opened={confirming}
        onClose={() => setConfirming(false)}
        title={t('timeshift.promote')}
      >
        <Stack>
          <Text size="sm" fw={700}>
            {name === '' ? t('timeshift.untitled') : <ProgramTitle name={name} />}
          </Text>
          <Text size="sm" c="dimmed">
            {onAir ? t('timeshift.promoteOnAirDescription') : t('timeshift.promoteDescription')}
          </Text>
          {error && (
            <Alert color="red" role="alert">
              {t('timeshift.promoteError')}
            </Alert>
          )}
          <Group justify="flex-end">
            <Button variant="default" onClick={() => setConfirming(false)}>
              {t('reservations.cancel')}
            </Button>
            <Button loading={inFlight} onClick={promote}>
              {t('timeshift.promote')}
            </Button>
          </Group>
        </Stack>
      </Modal>
    </>
  );
}
