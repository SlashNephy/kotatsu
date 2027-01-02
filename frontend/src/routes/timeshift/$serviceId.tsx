import { Alert, Badge, Box, Group, Paper, Stack, Text } from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { History } from 'lucide-react';
import { Suspense } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';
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
import type { ServiceIdTimeshiftQuery } from './__generated__/ServiceIdTimeshiftQuery.graphql';
import { readableParams } from '../../futon/readableId';
import rowLink from '../../futon/rowLink.module.css';
import { LoadErrorAlert } from '../../relay/LoadErrorAlert';
import { CaptionSearchButton } from '../../timeshift/CaptionSearchButton';
import { PromoteButton } from '../../timeshift/PromoteButton';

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
