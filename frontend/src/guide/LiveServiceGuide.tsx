import { Center, Loader } from '@mantine/core';
import { startTransition, Suspense, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';

import { useDataChanges } from '../changes/DataChanges';
import type { ChangeChannel } from '../changes/dataChanges';
import { ErrorBoundary, nextWakeAt, useWakeAt } from '../futon';
import { LoadErrorAlert } from '../relay/LoadErrorAlert';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import type { LiveServiceGuideQuery } from './__generated__/LiveServiceGuideQuery.graphql';
import { ProgramDetail } from './ProgramDetail';
import { ServiceGuideRows } from './ServiceGuideRows';

// guideChannels は、番組表に関わるデータの種類。変わったら、読み直す。
const guideChannels: readonly ChangeChannel[] = ['EPG'];

// guideHours は、今から先に出す時間。
const guideHours = 24;

// maxWaitMs は、時刻で読み直すまでに待つ最大の時間。放送中の番組がないときに、番組が始まるのに気づくのに使う。
const maxWaitMs = 10 * 60_000;

type Range = { now: number; from: string; to: string };

function guideRange(now: number): Range {
  return {
    now,
    from: new Date(now).toISOString(),
    to: new Date(now + guideHours * 3_600_000).toISOString(),
  };
}

// LiveServiceGuide は、ライブ視聴の画面の右のカラムの枠に置く、見ているサービスの番組表 (設計書 7.5)。
// 放送中の番組から先の 24 時間を、時刻の順に縦に並べる。押すと、番組表と同じく番組の詳細を開き、そこから予約できる。
// 時間帯は待たない親で決める。読み込みの間も映像を先に出す。
// 読み込めなくても映像を消さないよう、失敗は枠の中に示す (#2814)。
export function LiveServiceGuide({
  serviceId,
  height,
}: {
  serviceId: string;
  // height は、一覧の高さ。CSS の長さで渡す。
  height: string | number;
}) {
  const [range, setRange] = useState(() => guideRange(Date.now()));
  const refresh = () => startTransition(() => setRange(guideRange(Date.now())));
  // opened は、詳細を開いている番組の ID。
  // 詳細は一覧の読み込みを待つ境界の外に置く。中に置くと、ライブ視聴の画面で一覧が読み込み中のまま出なかった (原因は突き止めていない)。
  const [opened, setOpened] = useState<string | undefined>(undefined);

  return (
    <>
      <ErrorBoundary
        resetKey={serviceId}
        fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}
      >
        <Suspense
          fallback={
            <Center h={height}>
              <Loader size="sm" />
            </Center>
          }
        >
          {/* 局を替えたら一覧を作り直し、放送中の番組までスクロールし直す。 */}
          <ServiceGuide
            key={serviceId}
            serviceId={serviceId}
            range={range}
            height={height}
            onExpire={refresh}
            onSelect={setOpened}
          />
        </Suspense>
      </ErrorBoundary>
      {/* 映像を見ながら選ぶので、詳細を開いても背景を暗くしない。 */}
      <ProgramDetail programId={opened} onClose={() => setOpened(undefined)} dimmed={false} />
    </>
  );
}

function ServiceGuide({
  serviceId,
  range,
  height,
  onExpire,
  onSelect,
}: {
  serviceId: string;
  range: Range;
  height: string | number;
  onExpire: () => void;
  // onSelect は、番組を押したときに、その番組の ID で呼ぶ。
  onSelect: (programId: string) => void;
}) {
  const { t } = useTranslation();
  const changes = useDataChanges(guideChannels);
  const data = useLazyLoadQuery<LiveServiceGuideQuery>(
    graphql`
      query LiveServiceGuideQuery($from: Time!, $to: Time!, $services: [ID!]) {
        guide(from: $from, to: $to, services: $services) {
          programs {
            startAt
            endAt
            endUndecided
            ...ServiceGuideRows_programs
          }
        }
      }
    `,
    { from: range.from, to: range.to, services: [serviceId] },
    { fetchKey: changes, fetchPolicy: 'store-and-network' },
  );
  const programs = data.guide[0]?.programs ?? [];
  // 放送中の番組が終わったら読み直し、放送中の帯を次の番組へ移す。読み直す間も一覧を出したままにする。
  useWakeAt(
    nextWakeAt(
      programs.map((program) => program.endAt),
      range.now,
      maxWaitMs,
    ),
    onExpire,
  );

  return (
    <ServiceGuideRows
      programs={programs}
      marked={(index) => isAiring(programs, index, range.now)}
      onSelect={onSelect}
      height={height}
      empty={t('live.guide.empty')}
    />
  );
}

type AiringProgram = {
  readonly startAt: string;
  readonly endAt: string;
  readonly endUndecided: boolean;
};

// isAiring は、時刻の順に並べた programs の index 番目の番組を、now に放送しているかを返す。
// 終わりが未定の番組は、endAt が始まりと同じなので、次の番組が始まるまでを放送中とみなす。
export function isAiring(programs: readonly AiringProgram[], index: number, now: number): boolean {
  const program = programs[index];
  if (program === undefined || Date.parse(program.startAt) > now) {
    return false;
  }
  if (!program.endUndecided) {
    return now < Date.parse(program.endAt);
  }
  const next = programs[index + 1];

  return next === undefined || now < Date.parse(next.startAt);
}
