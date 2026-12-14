import { Alert, Anchor, Group, Stack, Text, Title } from '@mantine/core';
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router';
import { CalendarX2 } from 'lucide-react';
import { Suspense, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';

import { useDataChanges } from '../../changes/DataChanges';
import type { ChangeChannel } from '../../changes/dataChanges';
import {
  EmptyState,
  ErrorBoundary,
  PageLoader,
  toHalfWidth,
  useDocumentTitle,
  zonedFormat,
  PageBreadcrumbs,
} from '../../futon';
import { channelWeekColumns, channelWeekDays, type ChannelDay } from '../../guide/channelWeek';
import { GuideGrid } from '../../guide/GuideGrid';
import { useExtendedHours } from '../../guide/hourNotation';
import { broadcastDay, dateOf } from '../../guide/layout';
import { ProgramDetail } from '../../guide/ProgramDetail';
import { ServiceLabel } from '../../guide/ServiceLabel';
import { isUnauthenticated } from '../../relay/environment';
import type { channelServiceIdGuideQuery } from './__generated__/channelServiceIdGuideQuery.graphql';
import { readableParams } from '../../futon/readableId';

type ChannelSearch = {
  // program は、詳細を開いている番組の ID。
  program?: string;
};

export const Route = createFileRoute('/guide/channel/$serviceId')({
  // URL には素の ID を出し、画面には GraphQL の ID を渡す (#1346)。
  params: readableParams('serviceId', 'Service'),
  validateSearch: (search: Record<string, unknown>): ChannelSearch =>
    typeof search['program'] === 'string' && search['program'] !== ''
      ? { program: search['program'] }
      : {},
  component: ChannelGuidePage,
  staticData: { fluid: true },
});

// channelGuideChannels は、変わったら番組表を再取得するデータの種類。番組表の画面と同じにする。
const channelGuideChannels: readonly ChangeChannel[] = ['EPG', 'RESERVATIONS', 'VIEWER_SETTINGS'];

const dayFormat = zonedFormat({ month: 'numeric', day: 'numeric', weekday: 'short' });

// ChannelGuidePage は、1 つのチャンネルの 8 日分を、日付をカラムにして並べる番組表 (#482、設計書 10.3)。
function ChannelGuidePage() {
  const { t } = useTranslation();
  const { serviceId } = Route.useParams();

  return (
    <Stack gap="sm">
      <PageBreadcrumbs
        items={[
          { label: t('nav.guide'), renderRoot: (props) => <Link {...props} to="/guide" /> },
          { label: t('guide.channel.title') },
        ]}
      />
      {/* 同じルートのまま別のチャンネルへ移ったときは、前のチャンネルのエラーを残さず読み直す (#1453)。 */}
      <ErrorBoundary
        resetKey={serviceId}
        fallback={(error) =>
          isUnauthenticated(error) ? (
            <Alert color="amber">
              <Anchor component={Link} to="/login">
                {t('guide.signedOut')}
              </Anchor>
            </Alert>
          ) : (
            <Alert color="amber">{t('viewer.error')}</Alert>
          )
        }
      >
        <Suspense fallback={<PageLoader />}>
          <ChannelGuide />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

function ChannelGuide() {
  const { t } = useTranslation();
  const { serviceId } = Route.useParams();
  const search = Route.useSearch();
  const navigate = useNavigate({ from: '/guide/channel/$serviceId' });
  const [now] = useState(Date.now);
  const today = broadcastDay(now);
  const changes = useDataChanges(channelGuideChannels);
  let weekEnd = today.from;
  for (let i = 0; i < channelWeekDays; i++) {
    weekEnd = broadcastDay(weekEnd).to;
  }
  const days = { from: today.from, to: weekEnd };
  const data = useLazyLoadQuery<channelServiceIdGuideQuery>(
    graphql`
      query channelServiceIdGuideQuery($from: Time!, $to: Time!, $services: [ID!]) {
        guide(from: $from, to: $to, services: $services) {
          service {
            id
            name
            logoUrl
            channelType {
              type
            }
          }
          programs {
            id
            startAt
            endAt
            endUndecided
            name
            genres {
              lv1
              lv2
            }
            reservation {
              id
              enabled
            }
            watchReserved
            recorded
          }
        }
      }
    `,
    {
      from: new Date(days.from).toISOString(),
      to: new Date(days.to).toISOString(),
      services: [serviceId],
    },
    { fetchKey: changes, fetchPolicy: changes === 0 ? 'store-or-network' : 'store-and-network' },
  );
  const row = data.guide[0];
  const columns: ChannelDay[] =
    row === undefined
      ? []
      : channelWeekColumns(
          now,
          row.service.id,
          (from) => dayFormat.format(from),
          row.programs.map((program) => ({
            id: program.id,
            startAt: Date.parse(program.startAt),
            endAt: Date.parse(program.endAt),
            endUndecided: program.endUndecided,
            name: program.name,
            genre: program.genres[0],
            // サブチャンネルでも、1 つのチャンネルだけを出すので、番組名を出す。
            shared: false,
            reserved: program.reservation?.enabled === true,
            watchReserved: program.watchReserved,
            recorded: program.recorded,
          })),
        );
  const [extendedHours] = useExtendedHours();
  useDocumentTitle(
    row === undefined ? [] : [toHalfWidth(row.service.name), t('guide.channel.title')],
  );
  if (row === undefined) {
    return <Alert color="amber">{t('guide.channel.notFound')}</Alert>;
  }
  const type = row.service.channelType.type;

  return (
    <>
      <Group gap="xs" align="baseline">
        <Title order={2}>
          <ServiceLabel name={row.service.name} logoUrl={row.service.logoUrl ?? null} />
        </Title>
        <Text c="dimmed" size="sm">
          {t('guide.channel.title')}
        </Text>
      </Group>
      {columns.every((column) => column.programs.length === 0) ? (
        <EmptyState icon={CalendarX2} title={t('guide.empty')} hint={t('guide.emptyHint')} />
      ) : (
        <GuideGrid
          window={today}
          columns={columns}
          // 今日のカラムだけがいまの時刻を含むので、線は引かない。
          now={0}
          scrollTime={now}
          extendedHours={extendedHours}
          // 日付の見出しを押すと、その日の番組表を開く。
          renderHeader={(column) => {
            const day = columns.find((candidate) => candidate.id === column.id);

            return (
              <Anchor
                size="sm"
                fw={700}
                c="inherit"
                underline="hover"
                renderRoot={(props) => (
                  <Link
                    {...props}
                    to="/guide"
                    search={{ date: dateOf(day?.from ?? today.from), type }}
                  />
                )}
                style={{ display: 'block', lineHeight: '36px', paddingInline: 6 }}
              >
                {column.name}
              </Anchor>
            );
          }}
          onSelect={(program) => void navigate({ search: { program } })}
        />
      )}
      <ProgramDetail programId={search.program} onClose={() => void navigate({ search: {} })} />
    </>
  );
}
