import { ActionIcon, Group, AspectRatio, Center, Loader } from '@mantine/core';
import { X } from 'lucide-react';
import { startTransition, Suspense, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';

import { ErrorBoundary } from '../futon';
import { LoadErrorAlert } from '../relay/LoadErrorAlert';
import { useBackgroundRefetch } from '../relay/useBackgroundRefetch';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import type { LiveTileQuery } from './__generated__/LiveTileQuery.graphql';
import type { LiveTileRecordingsQuery } from './__generated__/LiveTileRecordingsQuery.graphql';
import classes from './LiveTile.module.css';
import { LivePlayer } from './LivePlayer';
import { PlayerFallback } from './PlayerFallback';
import { PlayerTileContext } from './playerTile';
import { useReleaseFullscreen } from './windowFill';

// recordingsQuery は、視聴が切れたときに、理由として示す録画中の録画。ライブ視聴の画面と同じものを読む。
const recordingsQuery = graphql`
  query LiveTileRecordingsQuery {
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

// liveQuery は、1 枚が読む、サービスと放送中の番組。ライブ視聴の画面 (routes/play/live/$serviceId.tsx) と同じものを読む。
// LivePlayer が読む値なので、ライブ視聴の画面のクエリを変えたら、ここも変える。
const liveQuery = graphql`
  query LiveTileQuery($id: ID!, $from: Time!, $to: Time!) {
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

// lookahead は、次の番組を探す、いまからの時間。ライブ視聴の画面と同じにする。
const lookahead = 6 * 3_600_000;

type Range = { now: number; from: string; to: string };

const rangeAt = (now: number): Range => ({
  now,
  from: new Date(now).toISOString(),
  to: new Date(now + lookahead).toISOString(),
});

// LiveTile は、並べた画面 (#2925、設計書 7.5) の 1 枚。サービス serviceId をライブ視聴する。
// active なら、音とキーの操作を受け持つ。押すと onActivate を呼び、アクティブにする。局を替えると onTune を呼ぶ。
export function LiveTile({
  serviceId,
  active,
  onActivate,
  onTune,
  onRemove,
}: {
  serviceId: string;
  active: boolean;
  onActivate: () => void;
  onTune: (serviceId: string) => void;
  onRemove: () => void;
}) {
  const { t } = useTranslation();
  // frame は、枚の外枠。局を替えてプレイヤーを作り直しても残るので、全画面にするのはこの要素にする。
  const [frame, setFrame] = useState<HTMLDivElement | null>(null);
  useReleaseFullscreen();
  // activating は、アクティブでない枚を押したかどうか。押した枚をアクティブにするだけにし、その押下では、操作バーのボタンなどを押さない。
  // 押すとすぐアクティブになり音が戻るので、続く click で消音のボタンなどが効くと、意図と逆に切り替わるからである。
  const activating = useRef(false);
  // isToolbar は、枚の上の、枚を外すボタンなどへの操作かどうか。外す操作で、先にその枚をアクティブにしない。
  const isToolbar = (target: EventTarget) =>
    target instanceof Element && target.closest('[data-tile-toolbar]') !== null;
  // isAlert は、切断や読み込みのエラーの通知への操作かどうか。つなぎ直すボタンなどは、切り替えでなく、
  // アクティブになってから効いても逆に働かないので、アクティブでない枚でも 1 回で効かせる。
  const isAlert = (target: EventTarget) =>
    target instanceof Element && target.closest('[role="alert"]') !== null;

  return (
    <div
      ref={setFrame}
      className={classes.tile}
      role="group"
      // 音を出している枚は枠の色で示すので、読み上げには名前で伝える。
      aria-label={active ? t('live.multi.active') : t('live.multi.inactive')}
      data-testid="live-tile"
      data-active={active || undefined}
      // 映像を押したら、その枚をアクティブにする。
      onPointerDownCapture={(event) => {
        activating.current = !active && !isToolbar(event.target);
        if (activating.current) {
          onActivate();
        }
      }}
      onClickCapture={(event) => {
        if (activating.current) {
          activating.current = false;
          if (isAlert(event.target)) {
            return;
          }
          event.stopPropagation();
          event.preventDefault();
        }
      }}
      // キーで枚の中に移ったときも、その枚をアクティブにする。続くキーの操作は、アクティブにした後に効く。
      onFocusCapture={(event) => {
        if (!active && !isToolbar(event.target)) {
          onActivate();
        }
      }}
    >
      <Group justify="flex-end" gap={4} className={classes.toolbar} data-tile-toolbar>
        <ActionIcon
          size="sm"
          variant="subtle"
          color="gray"
          aria-label={t('live.multi.remove')}
          onClick={onRemove}
        >
          <X size={14} />
        </ActionIcon>
      </Group>
      <PlayerTileContext.Provider value={{ active, tune: onTune, fullscreenTarget: frame }}>
        {/* 局を替えたら、前の局のエラーと時間帯を残さず、読み直す。 */}
        <TileContent key={serviceId} serviceId={serviceId} />
      </PlayerTileContext.Provider>
    </div>
  );
}

// TileContent は、局を読み、プレイヤーを描く部分。局を替えたら作り直す。
function TileContent({ serviceId }: { serviceId: string }) {
  const { t } = useTranslation();
  // 放送中の番組を出すので、番組を読む時間帯は、待たない親で決める。読み込みの間に子は描き直されて state を失うので、
  // 子で決めると、読むたびに時刻が変わり、読み直し続ける。
  const [range, setRange] = useState(() => rangeAt(Date.now()));

  return (
    <ErrorBoundary
      fallback={(error, retry) => (
        <PlayerFallback>
          <LoadErrorAlert error={error} retry={retry} />
        </PlayerFallback>
      )}
    >
      {/* 読み込みの間も、映像と同じ大きさの枠を取り、下の枚を動かさない。 */}
      <Suspense
        fallback={
          <AspectRatio ratio={16 / 9}>
            <Center>
              <Loader aria-label={t('viewer.loading')} />
            </Center>
          </AspectRatio>
        }
      >
        <Tile serviceId={serviceId} range={range} onRange={setRange} />
      </Suspense>
    </ErrorBoundary>
  );
}

// Tile は、サービスと放送中の番組を読み、ライブ視聴のプレイヤーに渡す。
function Tile({
  serviceId,
  range,
  onRange,
}: {
  serviceId: string;
  range: Range;
  // onRange は、読み直した時間帯を渡す。
  onRange: (range: Range) => void;
}) {
  const environment = useRelayEnvironment();
  const data = useLazyLoadQuery<LiveTileQuery>(liveQuery, {
    id: serviceId,
    from: range.from,
    to: range.to,
  });
  // 番組が終わったら、次の番組を読み直す。読み直す間も、再生は続ける (#2814)。
  const refresh = useBackgroundRefetch<LiveTileQuery>(liveQuery, () => {
    const next = rangeAt(Date.now());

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
        fetchRecordings: () =>
          fetchQuery<LiveTileRecordingsQuery>(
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
