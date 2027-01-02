import { Anchor } from '@mantine/core';
import { createFileRoute, Link, Navigate } from '@tanstack/react-router';
import { CaptionsOff } from 'lucide-react';
import { Suspense } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';

import { EmptyState, ErrorBoundary, PageLoader, useDocumentTitle } from '../../../futon';
import { readableParams } from '../../../futon/readableId';
import { captionStartSeconds } from '../../../recordings/captionMatches';
import { LoadErrorAlert } from '../../../relay/LoadErrorAlert';
import { useLazyLoadQuery } from '../../../relay/useLazyLoadQuery';
import { rfc3339 } from '../../../yunomi/route';
import type { ServiceIdPlayAtQuery } from './__generated__/ServiceIdPlayAtQuery.graphql';

// PlayAtSearch は、URL のクエリ。at は、再生を始める放送の時刻 (RFC 3339)。
type PlayAtSearch = { at: string };

export const Route = createFileRoute('/play/at/$serviceId')({
  // URL には素の ID を出し、画面には GraphQL の ID を渡す (#1346)。
  params: readableParams('serviceId', 'Service'),
  validateSearch: (search: Record<string, unknown>): PlayAtSearch => ({
    at: typeof search.at === 'string' ? search.at : '',
  }),
  component: PlayAtPage,
});

// PlayAtPage は、サービスの放送を時刻 at から再生する画面 (設計書 6.6)。字幕キーワードの通知から開く。
// 通知した後に、バッファが消えて録画だけが残ったり、番組の始まりが変わったりするので、開いたときに再生する先を探す。
function PlayAtPage() {
  const { serviceId } = Route.useParams();
  const { at } = Route.useSearch();

  return (
    <ErrorBoundary
      resetKey={`${serviceId}:${at}`}
      fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} rememberReturn />}
    >
      <Suspense fallback={<PageLoader />}>
        {!rfc3339.test(at) || Number.isNaN(Date.parse(at)) ? (
          <Unplayable reason="invalid" />
        ) : (
          <PlayAt serviceId={serviceId} at={at} />
        )}
      </Suspense>
    </ErrorBoundary>
  );
}

// PlayAt は、録画かタイムシフトの再生の画面へ移る。「戻る」でこの画面に戻って、また移ることのないよう、履歴を置き換える。
function PlayAt({ serviceId, at }: { serviceId: string; at: string }) {
  const { broadcastPlayback } = useLazyLoadQuery<ServiceIdPlayAtQuery>(
    graphql`
      query ServiceIdPlayAtQuery($serviceId: ID!, $at: Time!) {
        broadcastPlayback(serviceId: $serviceId, at: $at) {
          recording {
            id
            recordedFrom
            gaps {
              from
              to
              removedSeconds
            }
          }
          timeshiftProgram {
            startAt
          }
        }
      }
    `,
    { serviceId, at },
    // 前に開いたときから、録画やバッファが変わっていることがある。
    { fetchPolicy: 'network-only' },
  );
  const { recording, timeshiftProgram } = broadcastPlayback;
  if (recording != null) {
    return (
      <Navigate
        replace
        to="/play/recording/$recordingId"
        params={{ recordingId: recording.id }}
        search={{ t: captionStartSeconds(recording.recordedFrom, recording.gaps, at) }}
      />
    );
  }
  if (timeshiftProgram != null) {
    return (
      <Navigate
        replace
        to="/play/timeshift/$serviceId"
        params={{ serviceId }}
        search={{
          program: timeshiftProgram.startAt,
          // t は番組の始まりからの放送の秒なので、途切れた分は詰めない。
          t: captionStartSeconds(timeshiftProgram.startAt, [], at),
        }}
      />
    );
  }

  return <Unplayable reason="gone" />;
}

// Unplayable は、再生できないことと、ほかの場面を選べる画面へのリンク。reason は、どこにも残っていないか、時刻を読めないか。
function Unplayable({ reason }: { reason: 'gone' | 'invalid' }) {
  const { t } = useTranslation();
  useDocumentTitle([t(`playAt.${reason}`)]);

  return (
    <EmptyState
      icon={CaptionsOff}
      title={t(`playAt.${reason}`)}
      hint={
        <>
          {t(`playAt.${reason}Hint`)}{' '}
          <Anchor component={Link} to="/caption-keywords" size="sm">
            {t('playAt.scenes')}
          </Anchor>
        </>
      }
    />
  );
}
