import { Alert } from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { startTransition, Suspense, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';
import { LoadErrorAlert } from '../../../relay/LoadErrorAlert';
import { useBackgroundRefetch } from '../../../relay/useBackgroundRefetch';
import { useLazyLoadQuery } from '../../../relay/useLazyLoadQuery';

import { ErrorBoundary, PageLoader, PageBreadcrumbs } from '../../../futon';
import { graphQLErrorDetails } from '../../../relay/environment';
import type { ServiceIdLiveQuery } from './__generated__/ServiceIdLiveQuery.graphql';
import type { ServiceIdRecordingsQuery } from './__generated__/ServiceIdRecordingsQuery.graphql';
import { PlayerFallback } from '../../../yunomi/PlayerFallback';
import { useHostedWatch, useWatchMini } from '../../../yunomi/WatchHost';
import { WatchPage } from '../../../yunomi/WatchLayout';
import { readableParams } from '../../../futon/readableId';
import { LivePlayer } from '../../../yunomi/LivePlayer';
import type { RelayedSleep } from '../../../yunomi/useProgramEndSleep';

export const Route = createFileRoute('/play/live/$serviceId')({
  // URL には素の ID を出し、画面には GraphQL の ID を渡す (#1346)。
  params: readableParams('serviceId', 'Service'),
  // 右のカラムを置くので、本文の幅の上限を外し、WatchLayout で映像が画面の高さに収まる幅までにする。
  staticData: { fluid: true },
  component: LiveServicePage,
});

const recordingsQuery = graphql`
  query ServiceIdRecordingsQuery {
    recordings(first: 20, filter: { states: [RECORDING] }) {
      edges {
        node {
          name
          recordedFrom
          service {
            name
            logoUrl
          }
        }
      }
    }
  }
`;

// liveQuery は、ライブ視聴の画面が読む、サービスと放送中の番組。番組が変わったときなどに、裏でも読み直す (#2814)。
const liveQuery = graphql`
  query ServiceIdLiveQuery($id: ID!, $from: Time!, $to: Time!) {
    node(id: $id) {
      __typename
      ... on Service {
        name
        logoUrl
        streamUrl
        videoFormat
        jikkyoChannelId
        jikkyo {
          id
          name
        }
        # タイムシフトのバッファにある番組の一覧を、メニューから開けるかを知る (設計書 5.7)。
        timeshiftPrograms {
          startAt
        }
        # タイムシフトのバッファの範囲。ライブ視聴から、過去へシークするのに使う (設計書 5.7)。
        timeshiftBuffer {
          from
          gaps {
            from
            to
            removedSeconds
          }
          streamUrl
          hlsUrl
        }
      }
    }
    guide(from: $from, to: $to, services: [$id]) {
      programs {
        id
        name
        description
        extended {
          heading
          text
        }
        startAt
        endAt
        endUndecided
        audios {
          componentType
          languages
          samplingRate
        }
      }
    }
    transcoding {
      available
      presets {
        name
        codec
        passthrough
        videoBitrate
      }
    }
    # データ放送の文書の双方向の通信を、tenban に中継させるか (#501)。
    systemSettings {
      dataBroadcastIpEnabled
      # 外部プレイヤー用の URL は、管理者が有効にしているときだけ発行できる (#1755)。
      externalPlayerUrlsEnabled
      # 視聴している間だけ録るなら、バッファができるのを待って読み直す (#1408)。
      timeshiftWhileWatching
    }
    # OS のメディア操作の前と次で移る局と、データ放送の選局で移る先と、数字キーで選ぶ局を検索する、番組表と同じ並びのサービス (#493、#440、#2923)。
    services {
      id
      name
      networkId
      serviceId
      remoteControlKeyId
      channelType {
        type
      }
    }
  }
`;

// LiveServicePage は、サービスをライブ視聴する画面。ブラウザの中で変換するか、kyusu の HLS で再生する (設計書 7.1)。
// 画面は、アプリのルート要素に描く (#1602)。
function LiveServicePage() {
  const { serviceId } = Route.useParams();

  return useHostedWatch(<LiveServiceWatch serviceId={serviceId} />);
}

// LiveServiceWatch は、サービス serviceId のライブ視聴の画面の内容。
function LiveServiceWatch({ serviceId }: { serviceId: string }) {
  const { t } = useTranslation();
  // 小さなプレイヤー (#1602) では、戻るリンクを出さず、映像だけにする。
  const mini = useWatchMini();
  // 放送中の番組を出すので、画面を開いた時刻を、待たない親で決める。
  const [range, setRange] = useState(() => liveRange(Date.now()));
  // relayedSleep は、イベントリレーでサービスを移るときに、移った先でも続けるスリープタイマーの選択。プレイヤーはサービスごとに作り直すので、
  // ここで持つ。履歴の状態に持たせると、再読み込みや、履歴で戻ったときにも、前の選択で動き出す。
  const [relayedSleep, setRelayedSleep] = useState<RelayedSleep | null>(null);
  // relayedRange は、イベントリレーで移ったサービスで、最初に番組を読む時間帯。前のサービスで決めた range のままでは、
  // もう終わった番組を、見ている番組とみなすことがある。
  const [relayedRange, setRelayedRange] = useState<{ serviceId: string; range: LiveRange } | null>(
    null,
  );

  return (
    <WatchPage
      header={
        mini ? undefined : (
          <PageBreadcrumbs
            items={[
              { label: t('nav.live'), renderRoot: (props) => <Link {...props} to="/live" /> },
              { label: t('live.watch') },
            ]}
          />
        )
      }
    >
      {/* 同じルートのまま別のサービスへ移ったときは、前のサービスのエラーを残さず読み直す (#1453)。 */}
      <ErrorBoundary
        resetKey={serviceId}
        fallback={(error, retry) => (
          <PlayerFallback>
            {graphQLErrorDetails(error).code === 'NOT_FOUND' ? (
              <Alert color="amber">{t('live.notFound')}</Alert>
            ) : (
              <LoadErrorAlert error={error} retry={retry} />
            )}
          </PlayerFallback>
        )}
      >
        <Suspense fallback={<PageLoader />}>
          <Live
            key={serviceId}
            serviceId={serviceId}
            range={relayedRange?.serviceId === serviceId ? relayedRange.range : range}
            onRange={(next) => {
              setRange(next);
              setRelayedRange(null);
            }}
            relayedSleep={relayedSleep}
            onRelaySleep={(sleep) => {
              setRelayedSleep(sleep);
              if (sleep !== null) {
                setRelayedRange({ serviceId: sleep.serviceId, range: liveRange(Date.now()) });
              }
            }}
          />
        </Suspense>
      </ErrorBoundary>
    </WatchPage>
  );
}

// LiveRange は、番組を読む時間帯。now は、それを決めた時刻。
type LiveRange = { now: number; from: string; to: string };

// liveRange は、now から、次の番組まで読める時間帯。放送中の番組と、その次の番組を取得するのに使う (#438)。
function liveRange(now: number): LiveRange {
  return {
    now,
    from: new Date(now).toISOString(),
    to: new Date(now + liveLookahead).toISOString(),
  };
}

// liveLookahead は、次の番組を探す、いまからの時間。
const liveLookahead = 6 * 3_600_000;

// Live は、サービスと放送中の番組を読み、ライブ視聴のプレイヤーに渡す。
function Live({
  serviceId,
  range,
  onRange,
  relayedSleep,
  onRelaySleep,
}: {
  serviceId: string;
  range: LiveRange;
  // onRange は、読み直した時間帯を渡す。
  onRange: (range: LiveRange) => void;
  relayedSleep: RelayedSleep | null;
  onRelaySleep: (sleep: RelayedSleep | null) => void;
}) {
  const environment = useRelayEnvironment();
  const data = useLazyLoadQuery<ServiceIdLiveQuery>(liveQuery, {
    id: serviceId,
    from: range.from,
    to: range.to,
  });
  // 番組が終わったら、次の番組を読み直す。読み直す間も、読み直せないとき (サーバーの更新の間など) も、再生は続ける (#2814)。
  const refresh = useBackgroundRefetch<ServiceIdLiveQuery>(liveQuery, () => {
    const next = liveRange(Date.now());

    return {
      variables: { id: serviceId, from: next.from, to: next.to },
      onLoaded: () => startTransition(() => onRange(next)),
    };
  });

  return (
    <LivePlayer
      source={{
        serviceId,
        data,
        range,
        onProgramEnd: refresh,
        relayedSleep,
        onRelaySleep,
        // 切れたときに、チューナーを使っている録画を、理由として示すために読む。
        fetchRecordings: () =>
          fetchQuery<ServiceIdRecordingsQuery>(
            environment,
            recordingsQuery,
            {},
            { fetchPolicy: 'network-only' },
          )
            .toPromise()
            .then(
              (result) =>
                result?.recordings.edges.map((edge) => ({
                  name: edge.node.name,
                  recordedFrom: edge.node.recordedFrom,
                  serviceName: edge.node.service.name,
                })) ?? [],
            ),
      }}
    />
  );
}
