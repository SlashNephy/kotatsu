import { Alert, Box, Group, Paper, Stack, Text } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { Captions } from 'lucide-react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';

import { useDataChanges } from '../changes/DataChanges';
import { EmptyState, LoadMore, ProgramTitle, useEntryState, zonedFormat } from '../futon';
import rowLink from '../futon/rowLink.module.css';
import { ServiceLabel } from '../guide/ServiceLabel';
import { CaptionLines } from '../recordings/CaptionLines';
import { captionStartSeconds } from '../recordings/captionMatches';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import { PromoteButton } from '../timeshift/PromoteButton';
import { formatDuration } from '../yunomi/position';
import type { SceneListQuery, SceneListQuery$data } from './__generated__/SceneListQuery.graphql';
import { groupScenes, scenesLimited, type SceneGroup } from './sceneGroups';

const startFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
const endFormat = zonedFormat({ hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
const captionFormat = zonedFormat({
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
});

// pageSize は、1 回に読み込む場面の数。
const pageSize = 50;

const query = graphql`
  query SceneListQuery($first: Int!, $after: String, $keywordId: ID) {
    captionScenes(first: $first, after: $after, keywordId: $keywordId) {
      edges {
        node {
          id
          source
          from
          text
          textBefore
          textAfter
          expiresAt
          keyword {
            id
            text
            regexp
            caseSensitive
          }
          recording {
            id
            name
            startAt
            endAt
            recordedFrom
            gaps {
              from
              to
              removedSeconds
            }
            service {
              id
              name
              logoUrl
            }
          }
          timeshiftProgram {
            name
            startAt
            endAt
            promoting
            service {
              id
              name
              logoUrl
            }
          }
        }
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
`;

type Scene = SceneListQuery$data['captionScenes']['edges'][number]['node'];

// SceneList は、字幕キーワードに一致した場面を、番組ごとにまとめて、放送の新しい順に並べる (設計書 6.6、#3277)。
// keywordId を渡すと、その字幕キーワードの場面だけを出す。canPromote は、番組を録画に残せるユーザーかどうか。
export function SceneList({
  keywordId,
  canPromote,
}: {
  keywordId: string | undefined;
  canPromote: boolean;
}) {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  // 字幕キーワードを変えるか消すと、場面も変わるので読み直す。
  const changes = useDataChanges(['VIEWER_SETTINGS']);
  const variables = { first: pageSize, after: null, keywordId: keywordId ?? null };
  const data = useLazyLoadQuery<SceneListQuery>(query, variables, {
    fetchKey: changes,
    fetchPolicy: 'store-and-network',
  });
  // more は、続きの読み込みで足した場面と、その次のカーソル。最初のページを読み直して終わりが変わったら破棄する (キャプチャの一覧と同じ)。
  const key = `${changes}:${keywordId ?? ''}:${data.captionScenes.pageInfo.endCursor ?? ''}`;
  const [loaded, setMore] = useEntryState<{
    key: string;
    scenes: Scene[];
    next: string | null;
  } | null>('more', null);
  const more = loaded?.key === key ? loaded : null;
  const [loading, setLoading] = useState(false);
  // failedKey は、続きの読み込みに失敗したときの key。絞り込みを変えるなどして key が変わったら、前の失敗を出し続けないよう破棄する。
  const [failedKey, setFailedKey] = useState<string | null>(null);
  if (failedKey !== null && failedKey !== key) {
    setFailedKey(null);
  }
  const scenes = [...data.captionScenes.edges.map((edge) => edge.node), ...(more?.scenes ?? [])];
  const next =
    more !== null
      ? more.next
      : data.captionScenes.pageInfo.hasNextPage
        ? (data.captionScenes.pageInfo.endCursor ?? null)
        : null;
  const loadMore = async () => {
    setLoading(true);
    setFailedKey(null);
    try {
      const page = await fetchQuery<SceneListQuery>(environment, query, {
        ...variables,
        after: next,
      }).toPromise();
      if (page !== undefined) {
        setMore({
          key,
          scenes: [...(more?.scenes ?? []), ...page.captionScenes.edges.map((edge) => edge.node)],
          next: page.captionScenes.pageInfo.hasNextPage
            ? (page.captionScenes.pageInfo.endCursor ?? null)
            : null,
        });
      }
    } catch {
      setFailedKey(key);
    } finally {
      setLoading(false);
    }
  };
  if (scenes.length === 0) {
    return (
      <EmptyState
        icon={Captions}
        title={t('captionKeywords.noScenes')}
        hint={t('captionKeywords.noScenesHint')}
      />
    );
  }

  return (
    <Stack gap="sm">
      {groupScenes(scenes).map((group) => (
        <SceneCard key={group.key} group={group} canPromote={canPromote} />
      ))}
      {failedKey === key && (
        <Alert color="red" role="alert">
          {t('captionKeywords.scenesError')}
        </Alert>
      )}
      <LoadMore hasMore={next !== null} loading={loading} onLoad={() => void loadMore()} />
    </Stack>
  );
}

// SceneCard は、1 つの番組の場面。番組名を押すと、録画はその詳細を、タイムシフトはその番組の再生を開く。
function SceneCard({ group, canPromote }: { group: SceneGroup<Scene>; canPromote: boolean }) {
  const { t } = useTranslation();
  const { scenes } = group;
  const [{ recording, timeshiftProgram }] = scenes;
  const program = recording ?? timeshiftProgram;
  if (program == null) {
    return null;
  }
  const title =
    program.name === '' ? t('timeshift.untitled') : <ProgramTitle name={program.name} />;
  // いちばん先に消える場面の日時。番組の初めの場面から順に消える。
  const expiresAt = scenes.reduce<string | null>(
    (first, { expiresAt: at }) =>
      at != null && (first === null || Date.parse(at) < Date.parse(first)) ? at : first,
    null,
  );

  return (
    <Paper withBorder p="sm" className={rowLink.row}>
      <Stack gap={2}>
        <Group justify="space-between" wrap="nowrap" align="flex-start" gap="xs">
          <Stack gap={2} miw={0} flex={1}>
            <Group gap="xs" wrap="wrap">
              <Text size="sm" fw={700}>
                <ServiceLabel name={program.service.name} logoUrl={program.service.logoUrl} />
              </Text>
              <Text size="sm" c="dimmed">
                {t('range', {
                  from: startFormat.format(Date.parse(program.startAt)),
                  to:
                    program.endAt == null
                      ? t('timeshift.onAir')
                      : endFormat.format(Date.parse(program.endAt)),
                })}
              </Text>
            </Group>
            <Text fw={700}>
              {recording != null ? (
                <Link
                  to="/recordings/$recordingId"
                  params={{ recordingId: recording.id }}
                  className={rowLink.link}
                >
                  {title}
                </Link>
              ) : (
                <Link
                  to="/play/timeshift/$serviceId"
                  params={{ serviceId: program.service.id }}
                  search={{ program: program.startAt }}
                  className={rowLink.link}
                >
                  {title}
                </Link>
              )}
            </Text>
            {expiresAt !== null && (
              <Text size="xs" c="dimmed">
                {t('captionKeywords.expiresAt', { at: startFormat.format(Date.parse(expiresAt)) })}
              </Text>
            )}
          </Stack>
          {canPromote && timeshiftProgram != null && (
            <Box className={rowLink.control} style={{ flexShrink: 0 }}>
              <PromoteButton
                serviceId={timeshiftProgram.service.id}
                name={timeshiftProgram.name}
                startAt={timeshiftProgram.startAt}
                onAir={timeshiftProgram.endAt == null}
                promoting={timeshiftProgram.promoting}
              />
            </Box>
          )}
        </Group>
        {/* 番組のリンクを行いっぱいに広げるので、字幕のリンクは手前に置く。 */}
        <Box className={rowLink.control}>
          <CaptionLines
            keywords={[...new Map(scenes.map(({ keyword }) => [keyword.id, keyword])).values()]}
            limited={scenesLimited(scenes)}
            lines={scenes.map((scene) => sceneLine(scene))}
          />
        </Box>
      </Stack>
    </Paper>
  );
}

// sceneLine は、場面を、字幕の 1 行にする。位置は、録画では再生の位置、タイムシフトでは放送の時刻にする (字幕の文の検索と同じ)。
function sceneLine(scene: Scene) {
  const { id, source, from, text, textBefore, textAfter, recording, timeshiftProgram } = scene;
  const line = { key: id, text, before: textBefore, after: textAfter, auto: source === 'AUTO' };
  if (recording != null) {
    const seconds = captionStartSeconds(recording.recordedFrom, recording.gaps, from);

    return {
      ...line,
      position: formatDuration(seconds),
      link: (props: object) => (
        <Link
          {...props}
          to="/play/recording/$recordingId"
          params={{ recordingId: recording.id }}
          search={{ t: seconds }}
        />
      ),
    };
  }

  return {
    ...line,
    position: captionFormat.format(Date.parse(from)),
    link: (props: object) => (
      <Link
        {...props}
        to="/play/timeshift/$serviceId"
        params={{ serviceId: timeshiftProgram!.service.id }}
        search={{
          program: timeshiftProgram!.startAt,
          // t は番組の始まりからの放送の秒なので、途切れた分は詰めない。
          t: captionStartSeconds(timeshiftProgram!.startAt, [], from),
        }}
      />
    ),
  };
}
