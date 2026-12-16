import { Anchor, Badge, Box, Group, Stack, Text, UnstyledButton } from '@mantine/core';
import type { LucideIcon } from 'lucide-react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

import classes from './SiteSearchResults.module.css';

// LinkProps は、Mantine の renderRoot がリンクに渡す属性。
type LinkProps = Record<string, unknown>;

// Section は、ヘッダーの検索の結果の、1 つの種類。
export type Section = {
  key: string;
  title: string;
  icon: LucideIcon;
  // count は、出す件数。null なら、まだ分からないので出さない。
  count: number | null;
  // more は、count より多く一致したかどうか。番組、録画、ライブラリのファイルは数を数えないので、続きがあるかで示す。
  more: boolean;
  // all は、その種類の一覧で同じ語を絞り込んで開くリンク。一覧が語で絞り込めない種類では null。
  all: ((props: LinkProps) => ReactNode) | null;
  rows: ReactNode[];
};

// SectionView は、1 つの種類の結果を、アイコンと見出しを付けて並べる。children は、結果の下に添えるもの。
export function SectionView({
  section,
  compact,
  children,
}: {
  section: Section;
  compact: boolean;
  children?: ReactNode;
}) {
  const { t } = useTranslation();

  return (
    <section aria-label={section.title}>
      <Group
        justify="space-between"
        wrap="nowrap"
        px={compact ? 'xs' : 0}
        mb={compact ? 2 : 'xs'}
        className={compact ? undefined : classes.heading}
      >
        <Group gap={6} wrap="nowrap">
          <section.icon size={compact ? 14 : 18} aria-hidden color="var(--mantine-color-dimmed)" />
          <Text size={compact ? 'xs' : 'md'} fw={700} c={compact ? 'dimmed' : undefined}>
            {section.title}
          </Text>
          {!compact && section.count !== null && (
            <Badge variant="light" color="gray" size="sm">
              {section.more
                ? // 続きがあるので、少なくとも 1 件多い。
                  t('search.site.countMore', { count: section.count + 1 })
                : t('search.site.count', { count: section.count })}
            </Badge>
          )}
        </Group>
        {section.all !== null &&
          (section.more || (section.count ?? 0) > section.rows.length || !compact) && (
            <Anchor size="xs" renderRoot={section.all}>
              {t('search.site.all')}
            </Anchor>
          )}
      </Group>
      <Stack gap={compact ? 0 : 2}>{section.rows}</Stack>
      {children}
    </section>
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

// Row は、結果の 1 行。
export function Row({ link, leading, title, meta, badges, dimmed = false }: RowProps) {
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
