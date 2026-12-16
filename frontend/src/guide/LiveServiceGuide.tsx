import { Center, Loader, ScrollArea, Stack, Text, UnstyledButton } from '@mantine/core';
import { startTransition, Suspense, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';

import { useDataChanges } from '../changes/DataChanges';
import type { ChangeChannel } from '../changes/dataChanges';
import {
  ErrorBoundary,
  nextWakeAt,
  ProgramTitle,
  toHalfWidth,
  useWakeAt,
  zonedFormat,
} from '../futon';
import { LoadErrorAlert } from '../relay/LoadErrorAlert';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import type { LiveServiceGuideQuery } from './__generated__/LiveServiceGuideQuery.graphql';
import { genreBackground, useGuideAppearance } from './appearance';
import { ProgramDetail } from './ProgramDetail';

const timeFormat = zonedFormat({
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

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

// LiveServiceGuide は、ライブ視聴の画面の右のカラムの枠に置く、見ているサービスの番組表 (設計書 7.4)。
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
          <ServiceGuide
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
  const [appearance] = useGuideAppearance();
  const data = useLazyLoadQuery<LiveServiceGuideQuery>(
    graphql`
      query LiveServiceGuideQuery($from: Time!, $to: Time!, $services: [ID!]) {
        guide(from: $from, to: $to, services: $services) {
          programs {
            id
            name
            description
            startAt
            endAt
            endUndecided
            genres {
              lv1
              lv2
            }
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
    <ScrollArea h={height} type="auto">
      {programs.length === 0 ? (
        <Text size="sm" c="dimmed" p="sm">
          {t('live.guide.empty')}
        </Text>
      ) : (
        <Stack gap={0}>
          {programs.map((program, index) => {
            const airing = isAiring(programs, index, range.now);

            return (
              <UnstyledButton
                key={program.id}
                px="sm"
                py={6}
                aria-current={airing ? 'true' : undefined}
                onClick={() => onSelect(program.id)}
                style={{
                  display: 'block',
                  width: '100%',
                  background: genreBackground(appearance, program.genres[0]),
                  borderBottom: '1px solid var(--mantine-color-default-border)',
                  // 放送中の番組は左端の帯で示す。
                  borderInlineStart: `4px solid ${airing ? 'var(--mantine-color-red-6)' : 'transparent'}`,
                }}
              >
                <Text size="sm" fw={airing ? 700 : 500}>
                  <Text component="span" inherit ff="monospace" mr={6}>
                    {t('range', {
                      from: timeFormat.format(Date.parse(program.startAt)),
                      to: program.endUndecided
                        ? t('live.overlay.endUndecided')
                        : timeFormat.format(Date.parse(program.endAt)),
                    })}
                  </Text>
                  <ProgramTitle name={program.name} />
                </Text>
                {program.description !== '' && (
                  <Text size="xs" c="dimmed" lineClamp={3}>
                    {toHalfWidth(program.description)}
                  </Text>
                )}
              </UnstyledButton>
            );
          })}
        </Stack>
      )}
    </ScrollArea>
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
