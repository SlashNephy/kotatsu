import { Center, Loader } from '@mantine/core';
import { Suspense, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';

import { useDataChanges } from '../changes/DataChanges';
import type { ChangeChannel } from '../changes/dataChanges';
import { ErrorBoundary } from '../futon';
import { LoadErrorAlert } from '../relay/LoadErrorAlert';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import type { RecordingServiceGuideQuery } from './__generated__/RecordingServiceGuideQuery.graphql';
import { ProgramDetail } from './ProgramDetail';
import { ServiceGuideRows } from './ServiceGuideRows';

// guideChannels は、番組表に関わるデータの種類。変わったら、読み直す。
const guideChannels: readonly ChangeChannel[] = ['EPG'];

// marginMs は、録画の前後に足して出す時間。
const marginMs = 12 * 3_600_000;

// GuideRecording は、番組表で帯を付ける録画。eventId は、手動の録画など、番組に結び付かないときは null。
export type GuideRecording = { startAt: string; endAt: string; eventId: number | null };

// RecordingServiceGuide は、録画の再生の画面の右のカラムの枠に置く、録画した局の、放送当時の番組表 (設計書 7.5)。
// 録画の放送時間の前後 12 時間を、時刻の順に縦に並べ、録画の番組に帯を付ける。押すと、番組表と同じく番組の詳細を開く。
// 過去の番組表は変わらないので、時刻での読み直しはしない。読み込みの間も映像を先に出す。
// 読み込めなくても映像を消さないよう、失敗は枠の中に示す (#2814)。
export function RecordingServiceGuide({
  serviceId,
  recording,
  height,
}: {
  serviceId: string;
  recording: GuideRecording;
  // height は、一覧の高さ。CSS の長さで渡す。
  height: string | number;
}) {
  // opened は、詳細を開いている番組の ID。
  // 詳細は一覧の読み込みを待つ境界の外に置く (ライブ視聴の番組表と同じ)。
  const [opened, setOpened] = useState<string | undefined>(undefined);
  // 別の録画に替わったら、読み込みの失敗を消し、一覧を作り直して、録画の番組までスクロールし直す。
  // 録画中に終わりが延びても作り直さないよう、終わりの時刻は含めない。
  const guideKey = `${serviceId}:${recording.startAt}`;

  return (
    <>
      <ErrorBoundary
        resetKey={guideKey}
        fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}
      >
        <Suspense
          fallback={
            <Center h={height}>
              <Loader size="sm" />
            </Center>
          }
        >
          <ServiceGuide
            key={guideKey}
            serviceId={serviceId}
            recording={recording}
            height={height}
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
  recording,
  height,
  onSelect,
}: {
  serviceId: string;
  recording: GuideRecording;
  height: string | number;
  // onSelect は、番組を押したときに、その番組の ID で呼ぶ。
  onSelect: (programId: string) => void;
}) {
  const { t } = useTranslation();
  const changes = useDataChanges(guideChannels);
  const data = useLazyLoadQuery<RecordingServiceGuideQuery>(
    graphql`
      query RecordingServiceGuideQuery($from: Time!, $to: Time!, $services: [ID!]) {
        guide(from: $from, to: $to, services: $services) {
          programs {
            eventId
            startAt
            endAt
            endUndecided
            ...ServiceGuideRows_programs
          }
        }
      }
    `,
    {
      from: new Date(Date.parse(recording.startAt) - marginMs).toISOString(),
      to: new Date(Date.parse(recording.endAt) + marginMs).toISOString(),
      services: [serviceId],
    },
    { fetchKey: changes, fetchPolicy: 'store-and-network' },
  );
  const programs = data.guide[0]?.programs ?? [];
  // 録画の番組の index は、描くたびに 1 度だけ求める。
  const recorded = recordedProgramIndex(programs, recording);

  return (
    <ServiceGuideRows
      programs={programs}
      marked={(index) => index === recorded}
      onSelect={onSelect}
      height={height}
      empty={t('player.guide.empty')}
    />
  );
}

type RecordedCandidate = {
  readonly eventId: number;
  readonly startAt: string;
  readonly endAt: string;
  readonly endUndecided: boolean;
};

// recordedProgramIndex は、時刻の順に並べた programs のうち、録画の番組の index を返す。なければ -1。
// 放送時間が録画と重なる番組だけを候補にする。終わりが未定の番組は、endAt が始まりとほぼ同じなので (LiveServiceGuide の isAiring と同じく)、
// 次の番組が始まるまでを放送時間とする。次の番組がなければ、録画の終わりまでとする。
// eventId があれば、同じ eventId の最初の候補。
// eventId がないとき (時刻予約の録画など) と、同じ eventId の候補がないとき (eventId の付け替えや番組表の欠け) は、
// 重なりが最も長い候補で、同じ長さなら先のもの。
export function recordedProgramIndex(
  programs: readonly RecordedCandidate[],
  recording: GuideRecording,
): number {
  const start = Date.parse(recording.startAt);
  const end = Date.parse(recording.endAt);
  const overlap = (index: number) => {
    const program = programs[index]!;
    const programEnd = program.endUndecided
      ? Date.parse(programs[index + 1]?.startAt ?? recording.endAt)
      : Date.parse(program.endAt);

    return Math.min(end, programEnd) - Math.max(start, Date.parse(program.startAt));
  };

  if (recording.eventId !== null) {
    const matched = programs.findIndex(
      (program, index) => program.eventId === recording.eventId && overlap(index) > 0,
    );
    if (matched !== -1) {
      return matched;
    }
  }

  let best = -1;
  let longest = 0;
  programs.forEach((_, index) => {
    const length = overlap(index);
    if (length > longest) {
      best = index;
      longest = length;
    }
  });

  return best;
}
