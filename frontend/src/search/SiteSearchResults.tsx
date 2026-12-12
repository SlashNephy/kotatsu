import { Anchor, Badge, Group, Stack, Text, UnstyledButton } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { SearchX } from 'lucide-react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useFragment } from 'react-relay';

import { EmptyState, ProgramTitle, toHalfWidth, zonedFormat } from '../futon';
import { broadcastDay, dateOf } from '../guide/layout';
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

const fragment = graphql`
  fragment SiteSearchResults_search on SiteSearch
  @argumentDefinitions(first: { type: "Int!", defaultValue: 5 }) {
    query
    programs(first: $first) {
      edges {
        node {
          id
          name
          startAt
          service {
            name
          }
        }
      }
      pageInfo {
        hasNextPage
      }
    }
    recordings(first: $first) {
      edges {
        node {
          id
          name
          startAt
          service {
            name
          }
        }
      }
      pageInfo {
        hasNextPage
      }
    }
    reservations(first: $first) {
      nodes {
        id
        name
        startAt
        service {
          name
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
          service {
            name
          }
        }
      }
      totalCount
    }
    rules(first: $first) {
      nodes {
        id
        name
        enabled
      }
      totalCount
    }
    watchRules(first: $first) {
      nodes {
        id
        name
        enabled
      }
      totalCount
    }
  }
`;

type Props = {
  search: SiteSearchResults_search$key;
  // compact は、ヘッダーのポップオーバーに出すかどうか。ポップオーバーでは、見出しを小さくし、件数を出さない。
  compact?: boolean;
  // onNavigate は、結果やリンクを押して、ほかの画面へ移るときに呼ぶ。ポップオーバーを閉じるのに使う。
  onNavigate?: () => void;
};

// SiteSearchResults は、ヘッダーの検索の結果 (設計書 10.3)。番組、録画、録画予約、視聴予約、録画のルール、視聴ルールの順に、
// 種類ごとに見出しを付けて並べる。ヘッダーのポップオーバーと、検索の結果の画面 (/find) で使う。
// 番組と視聴予約は、検索の結果の画面で番組の詳細を開く。録画予約は、ホームと同じく番組表でその番組を開く。
export function SiteSearchResults({ search, compact = false, onNavigate }: Props) {
  const { t } = useTranslation();
  const data = useFragment(fragment, search);
  const q = data.query;
  const keywords = siteSearchKeywords(q);
  const programDetail = (programId: string) => ({ q, program: programId });

  const sections = [
    {
      key: 'programs',
      title: t('search.site.programs'),
      count: data.programs.edges.length,
      more: data.programs.pageInfo.hasNextPage,
      all: (props: LinkProps) => (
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
          title={<ProgramTitle name={node.name} />}
          meta={meta(dateTimeFormat.format(Date.parse(node.startAt)), node.service.name)}
        />
      )),
    },
    {
      key: 'recordings',
      title: t('search.site.recordings'),
      count: data.recordings.edges.length,
      more: data.recordings.pageInfo.hasNextPage,
      all: (props: LinkProps) => (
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
          title={<ProgramTitle name={node.name} />}
          meta={meta(dateTimeFormat.format(Date.parse(node.startAt)), node.service.name)}
        />
      )),
    },
    {
      key: 'reservations',
      title: t('search.site.reservations'),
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
          title={<ProgramTitle name={node.name} />}
          meta={meta(dateTimeFormat.format(Date.parse(node.startAt)), node.service.name)}
        />
      )),
    },
    {
      key: 'watchReservations',
      title: t('search.site.watchReservations'),
      count: data.watchReservations.totalCount,
      more: false,
      all: null,
      rows: data.watchReservations.nodes.map(({ program }) => (
        <Row
          key={program.id}
          link={(props) => (
            <Link {...props} to="/find" search={programDetail(program.id)} onClick={onNavigate} />
          )}
          title={<ProgramTitle name={program.name} />}
          meta={meta(dateTimeFormat.format(Date.parse(program.startAt)), program.service.name)}
        />
      )),
    },
    {
      key: 'rules',
      title: t('search.site.rules'),
      count: data.rules.totalCount,
      more: false,
      all: (props: LinkProps) => (
        <Link {...props} to="/rules" search={{ q }} onClick={onNavigate} />
      ),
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
          title={rule.name}
          meta={rule.enabled ? null : t('search.site.disabled')}
        />
      )),
    },
    {
      key: 'watchRules',
      title: t('search.site.watchRules'),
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
          title={rule.name}
          meta={rule.enabled ? null : t('search.site.disabled')}
        />
      )),
    },
  ].filter((section) => section.rows.length > 0);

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
    <Stack gap={compact ? 'xs' : 'lg'}>
      {sections.map((section) => (
        <section key={section.key} aria-label={section.title}>
          <Group justify="space-between" wrap="nowrap" px={compact ? 'xs' : 0} mb={4}>
            <Text size={compact ? 'xs' : 'sm'} fw={700} c={compact ? 'dimmed' : undefined}>
              {section.title}
              {!compact && (
                <Badge ml="xs" variant="light" color="gray" size="sm">
                  {section.more
                    ? // 続きがあるので、少なくとも 1 件多い。
                      t('search.site.countMore', { count: section.count + 1 })
                    : t('search.site.count', { count: section.count })}
                </Badge>
              )}
            </Text>
            {section.all !== null &&
              (section.more || section.count > section.rows.length || !compact) && (
                <Anchor size="xs" renderRoot={section.all}>
                  {t('search.site.all')}
                </Anchor>
              )}
          </Group>
          <Stack gap={0}>{section.rows}</Stack>
        </section>
      ))}
    </Stack>
  );
}

function meta(...parts: string[]): string {
  return parts.map(toHalfWidth).join(' · ');
}

// LinkProps は、Mantine の renderRoot がリンクに渡す属性。
type LinkProps = Record<string, unknown>;

type RowProps = {
  // link は、行を押したときに移る先のリンクを、行の属性 (クラスなど) を付けて描く。
  link: (props: LinkProps) => ReactNode;
  title: ReactNode;
  meta: string | null;
};

function Row({ link, title, meta: description }: RowProps) {
  return (
    <UnstyledButton className={classes.row} renderRoot={link}>
      <Text size="sm" truncate>
        {title}
      </Text>
      {description !== null && (
        <Text size="xs" c="dimmed" truncate>
          {description}
        </Text>
      )}
    </UnstyledButton>
  );
}
