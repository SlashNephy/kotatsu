import { Anchor, AspectRatio, Badge, Box, Group, Stack, Text, UnstyledButton } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import {
  Bell,
  BellRing,
  CalendarClock,
  Film,
  ListFilter,
  SearchX,
  Tv,
  type LucideIcon,
} from 'lucide-react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useFragment } from 'react-relay';

import { nameHighlights } from '../conditions/form';
import { EmptyState, HighlightedText, ProgramTitle, zonedFormat } from '../futon';
import { broadcastDay, dateOf } from '../guide/layout';
import { ServiceLabel } from '../guide/ServiceLabel';
import { RecordingThumbnail } from '../recordings/RecordingThumbnail';
import { stateColor, stateKey } from '../recordings/states';
import type { SiteSearchResults_search$key } from './__generated__/SiteSearchResults_search.graphql';
import classes from './SiteSearchResults.module.css';
import { siteSearchKeywords } from './siteSearch';
import { startSearchState } from './searchParams';

const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

const timeFormat = zonedFormat({ hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });

// keywordBadges は、ルールの行に出す、条件のキーワードの数。多いと行からあふれるので、残りは数で示す。
const keywordBadges = 3;

const fragment = graphql`
  fragment SiteSearchResults_search on SiteSearch
  @argumentDefinitions(first: { type: "Int!", defaultValue: 5 }) {
    query
    recordings(first: $first) {
      edges {
        node {
          id
          name
          startAt
          state
          thumbnailUrl
          service {
            name
            logoUrl
          }
        }
      }
      pageInfo {
        hasNextPage
      }
    }
    rules(first: $first) {
      nodes {
        id
        name
        enabled
        upcomingReservationCount
        conditions {
          keywords {
            text
          }
        }
      }
      totalCount
    }
    watchRules(first: $first) {
      nodes {
        id
        name
        enabled
        conditions {
          keywords {
            text
          }
        }
      }
      totalCount
    }
    reservations(first: $first) {
      nodes {
        id
        name
        startAt
        endAt
        enabled
        assignment {
          state
        }
        service {
          name
          logoUrl
          channelType {
            type
          }
        }
      }
      totalCount
    }
    watchReservations(first: $first) {
      nodes {
        program {
          id
          name
          startAt
          endAt
          service {
            name
            logoUrl
          }
        }
      }
      totalCount
    }
    programs(first: $first) {
      edges {
        node {
          id
          name
          startAt
          endAt
          watchReserved
          reservation {
            id
          }
          service {
            name
            logoUrl
          }
        }
      }
      pageInfo {
        hasNextPage
      }
    }
  }
`;

type Props = {
  search: SiteSearchResults_search$key;
  // compact は、ヘッダーのポップオーバーに出すかどうか。ポップオーバーでは、見出しとサムネイルを小さくし、件数を出さない。
  compact?: boolean;
  // onNavigate は、結果やリンクを押して、ほかの画面へ移るときに呼ぶ。ポップオーバーを閉じるのに使う。
  onNavigate?: () => void;
};

// LinkProps は、Mantine の renderRoot がリンクに渡す属性。
type LinkProps = Record<string, unknown>;

type Section = {
  key: string;
  title: string;
  icon: LucideIcon;
  count: number;
  // more は、count より多く一致したかどうか。番組と録画は数を数えないので、続きがあるかで示す。
  more: boolean;
  // all は、その種類の一覧で同じ語を絞り込んで開くリンク。一覧が語で絞り込めない種類では null。
  all: ((props: LinkProps) => ReactNode) | null;
  rows: ReactNode[];
};

// SiteSearchResults は、ヘッダーの検索の結果 (設計書 10.3)。録画、録画のルール、視聴ルール、録画予約、視聴予約、番組の順に、
// 種類ごとにアイコンと見出しを付けて並べる。ヘッダーのポップオーバーと、検索の結果の画面 (/find) で使う。
// 番組と視聴予約は、検索の結果の画面で番組の詳細を開く。録画予約は、ホームと同じく番組表でその番組を開く。
// 名前の中の探した語にはマークを付け、サービスはほかの画面と同じくロゴを添え、録画は左にサムネイルを出す。
export function SiteSearchResults({ search, compact = false, onNavigate }: Props) {
  const { t } = useTranslation();
  const data = useFragment(fragment, search);
  const q = data.query;
  const keywords = siteSearchKeywords(q);
  const highlights = nameHighlights(keywords);
  const programDetail = (programId: string) => ({ q, program: programId });
  const broadcast = (
    start: string,
    end: string | null,
    service: { readonly name: string; readonly logoUrl: string | null | undefined },
  ) => <Broadcast start={start} end={end} service={service} compact={compact} />;

  const allSections: Section[] = [
    {
      key: 'recordings',
      title: t('search.site.recordings'),
      icon: Film,
      count: data.recordings.edges.length,
      more: data.recordings.pageInfo.hasNextPage,
      all: (props) => (
        <Link {...props} to="/recordings" search={{ keywords }} onClick={onNavigate} />
      ),
      rows: data.recordings.edges.map(({ node }) => (
        <Row
          key={node.id}
          link={(props) => (
            <Link
              {...props}
              to="/recordings/$recordingId"
              params={{ recordingId: node.id }}
              onClick={onNavigate}
            />
          )}
          leading={
            <AspectRatio ratio={16 / 9} w={compact ? 64 : 96} className={classes.thumbnail}>
              <RecordingThumbnail url={node.thumbnailUrl} />
            </AspectRatio>
          }
          title={<ProgramTitle name={node.name} highlights={highlights} />}
          meta={broadcast(node.startAt, null, node.service)}
          badges={
            node.state === 'COMPLETED' ? null : (
              <Badge size="xs" variant="light" color={stateColor(node.state)}>
                {t(stateKey(node.state))}
              </Badge>
            )
          }
        />
      )),
    },
    {
      key: 'rules',
      title: t('search.site.rules'),
      icon: ListFilter,
      count: data.rules.totalCount,
      more: false,
      all: (props) => <Link {...props} to="/rules" search={{ q }} onClick={onNavigate} />,
      rows: data.rules.nodes.map((rule) => (
        <Row
          key={rule.id}
          link={(props) => (
            <Link
              {...props}
              to="/rules/$ruleId"
              params={{ ruleId: rule.id }}
              onClick={onNavigate}
            />
          )}
          title={<HighlightedText text={rule.name} keywords={highlights} />}
          meta={
            <RuleMeta
              keywords={rule.conditions.keywords.map((keyword) => keyword.text)}
              note={t('rules.upcomingReservations', { count: rule.upcomingReservationCount })}
            />
          }
          badges={rule.enabled ? null : <DisabledBadge />}
          dimmed={!rule.enabled}
        />
      )),
    },
    {
      key: 'watchRules',
      title: t('search.site.watchRules'),
      icon: BellRing,
      count: data.watchRules.totalCount,
      more: false,
      all: null,
      rows: data.watchRules.nodes.map((rule) => (
        <Row
          key={rule.id}
          link={(props) => (
            <Link
              {...props}
              to="/rules/watch/$watchRuleId"
              params={{ watchRuleId: rule.id }}
              onClick={onNavigate}
            />
          )}
          title={<HighlightedText text={rule.name} keywords={highlights} />}
          meta={<RuleMeta keywords={rule.conditions.keywords.map((keyword) => keyword.text)} />}
          badges={rule.enabled ? null : <DisabledBadge />}
          dimmed={!rule.enabled}
        />
      )),
    },
    {
      key: 'reservations',
      title: t('search.site.reservations'),
      icon: CalendarClock,
      count: data.reservations.totalCount,
      more: false,
      all: null,
      rows: data.reservations.nodes.map((node) => (
        <Row
          key={node.id}
          link={(props) => (
            <Link
              {...props}
              to="/guide"
              search={{
                date: dateOf(broadcastDay(Date.parse(node.startAt)).from),
                type: node.service.channelType.type,
                reservation: node.id,
              }}
              onClick={onNavigate}
            />
          )}
          title={<ProgramTitle name={node.name} highlights={highlights} />}
          meta={broadcast(node.startAt, node.endAt, node.service)}
          badges={
            !node.enabled ? (
              <DisabledBadge />
            ) : node.assignment.state === 'CONFLICT' || node.assignment.state === 'PARTIAL' ? (
              // 録画が欠ける見込みの予約だけ、ホームと同じく琥珀色で示す。
              <Badge size="xs" variant="light" color="amber">
                {t(`reservations.state.${node.assignment.state}`)}
              </Badge>
            ) : null
          }
          dimmed={!node.enabled}
        />
      )),
    },
    {
      key: 'watchReservations',
      title: t('search.site.watchReservations'),
      icon: Bell,
      count: data.watchReservations.totalCount,
      more: false,
      all: null,
      rows: data.watchReservations.nodes.map(({ program }) => (
        <Row
          key={program.id}
          link={(props) => (
            <Link {...props} to="/find" search={programDetail(program.id)} onClick={onNavigate} />
          )}
          title={<ProgramTitle name={program.name} highlights={highlights} />}
          meta={broadcast(program.startAt, program.endAt, program.service)}
          badges={null}
        />
      )),
    },
    {
      key: 'programs',
      title: t('search.site.programs'),
      icon: Tv,
      count: data.programs.edges.length,
      more: data.programs.pageInfo.hasNextPage,
      all: (props) => (
        <Link
          {...props}
          to="/search"
          state={startSearchState()}
          search={{ conditions: { keywords } }}
          onClick={onNavigate}
        />
      ),
      rows: data.programs.edges.map(({ node }) => (
        <Row
          key={node.id}
          link={(props) => (
            <Link {...props} to="/find" search={programDetail(node.id)} onClick={onNavigate} />
          )}
          title={<ProgramTitle name={node.name} highlights={highlights} />}
          meta={broadcast(node.startAt, node.endAt, node.service)}
          badges={
            node.reservation == null && !node.watchReserved ? null : (
              <>
                {node.reservation != null && (
                  <Badge size="xs" variant="light" color="mikan">
                    {t('search.site.reserved')}
                  </Badge>
                )}
                {node.watchReserved && (
                  <Badge size="xs" variant="light" color="gray">
                    {t('search.site.watchReserved')}
                  </Badge>
                )}
              </>
            )
          }
        />
      )),
    },
  ];
  const sections = allSections.filter((section) => section.rows.length > 0);

  if (sections.length === 0) {
    return compact ? (
      <Text size="sm" c="dimmed" px="xs" py="sm">
        {t('search.site.empty')}
      </Text>
    ) : (
      <EmptyState icon={SearchX} title={t('search.site.empty')} />
    );
  }

  return (
    <Stack gap={compact ? 'xs' : 'xl'}>
      {sections.map((section) => (
        <section key={section.key} aria-label={section.title}>
          <Group
            justify="space-between"
            wrap="nowrap"
            px={compact ? 'xs' : 0}
            mb={compact ? 2 : 'xs'}
            className={compact ? undefined : classes.heading}
          >
            <Group gap={6} wrap="nowrap">
              <section.icon
                size={compact ? 14 : 18}
                aria-hidden
                color="var(--mantine-color-dimmed)"
              />
              <Text size={compact ? 'xs' : 'md'} fw={700} c={compact ? 'dimmed' : undefined}>
                {section.title}
              </Text>
              {!compact && (
                <Badge variant="light" color="gray" size="sm">
                  {section.more
                    ? // 続きがあるので、少なくとも 1 件多い。
                      t('search.site.countMore', { count: section.count + 1 })
                    : t('search.site.count', { count: section.count })}
                </Badge>
              )}
            </Group>
            {section.all !== null &&
              (section.more || section.count > section.rows.length || !compact) && (
                <Anchor size="xs" renderRoot={section.all}>
                  {t('search.site.all')}
                </Anchor>
              )}
          </Group>
          <Stack gap={compact ? 0 : 2}>{section.rows}</Stack>
        </section>
      ))}
    </Stack>
  );
}

type RowProps = {
  // link は、行を押したときに移る先のリンクを、行の属性 (クラスなど) を付けて描く。
  link: (props: LinkProps) => ReactNode;
  // leading は、行の左に出すもの (録画のサムネイル)。
  leading?: ReactNode;
  title: ReactNode;
  meta: ReactNode;
  // badges は、行の右に出す状態のマーク。
  badges: ReactNode;
  // dimmed は、無効なルールや予約のように、薄く出すかどうか。
  dimmed?: boolean;
};

function Row({ link, leading, title, meta, badges, dimmed = false }: RowProps) {
  return (
    <UnstyledButton className={classes.row} renderRoot={link} data-dimmed={dimmed || undefined}>
      <Group gap="sm" wrap="nowrap">
        {leading}
        <Box miw={0} style={{ flex: 1 }}>
          <Text size="sm" fw={500} truncate>
            {title}
          </Text>
          <Box className={classes.meta}>{meta}</Box>
        </Box>
        {badges !== null && (
          <Group gap={4} wrap="nowrap" style={{ flexShrink: 0 }}>
            {badges}
          </Group>
        )}
      </Group>
    </UnstyledButton>
  );
}

// Broadcast は、放送の日時とサービスの行。サービスは、ほかの画面と同じくロゴを添える。end が null なら、開始の日時だけを出す。
function Broadcast({
  start,
  end,
  service,
  compact,
}: {
  start: string;
  end: string | null;
  service: { readonly name: string; readonly logoUrl: string | null | undefined };
  compact: boolean;
}) {
  return (
    <Text size="xs" c="dimmed" truncate>
      {dateTimeFormat.format(Date.parse(start))}
      {end !== null && `〜${timeFormat.format(Date.parse(end))}`}
      <span className={classes.separator} aria-hidden>
        ·
      </span>
      <ServiceLabel
        name={service.name}
        logoUrl={service.logoUrl}
        logoHeight={compact ? '1.3em' : '1.5em'}
      />
    </Text>
  );
}

// RuleMeta は、ルールの条件のキーワードと、添える文 (これからの予約の数) の行。
function RuleMeta({ keywords, note }: { keywords: readonly string[]; note?: string }) {
  const shown = keywords.slice(0, keywordBadges);
  const rest = keywords.length - shown.length;

  return (
    <Group gap={4} wrap="nowrap" style={{ overflow: 'hidden' }}>
      {shown.map((keyword, index) => (
        <Badge key={index} size="xs" variant="outline" color="gray" tt="none" maw="12em">
          {keyword}
        </Badge>
      ))}
      {rest > 0 && (
        <Text size="xs" c="dimmed">
          +{rest}
        </Text>
      )}
      {note !== undefined && (
        <Text size="xs" c="dimmed" truncate>
          {note}
        </Text>
      )}
    </Group>
  );
}

function DisabledBadge() {
  const { t } = useTranslation();

  return (
    <Badge size="xs" variant="light" color="gray">
      {t('search.site.disabled')}
    </Badge>
  );
}
