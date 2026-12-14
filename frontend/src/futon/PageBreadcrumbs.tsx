import { Anchor, Box, Breadcrumbs, Text, type BoxProps } from '@mantine/core';
import { ChevronRight } from 'lucide-react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

// Crumb は、パンくずの 1 つ。renderRoot があれば、そこへ移るリンクにする (Anchor の renderRoot と同じ形)。
// 今いる画面は renderRoot を渡さず、押せない文字にする。
export type Crumb = {
  label: ReactNode;
  renderRoot?: (props: Record<string, unknown>) => ReactNode;
};

// PageBreadcrumbs は、画面の上端に置くパンくず (設計書 10.3)。親の画面へは名前の文字を押したときだけ移る。
// 行の幅いっぱいをリンクにすると、行の空いた所を押しても戻ってしまうので、リンクは文字の幅にとどめる。
export function PageBreadcrumbs({ items, ...props }: { items: readonly Crumb[] } & BoxProps) {
  const { t } = useTranslation();

  return (
    <Box component="nav" aria-label={t('breadcrumbs.label')} {...props}>
      <Breadcrumbs separator={<ChevronRight size={14} aria-hidden />} separatorMargin={4}>
        {items.map((item, index) =>
          item.renderRoot === undefined ? (
            <Text key={index} size="sm" c="dimmed" aria-current="page">
              {item.label}
            </Text>
          ) : (
            <Anchor key={index} size="sm" renderRoot={item.renderRoot}>
              {item.label}
            </Anchor>
          ),
        )}
      </Breadcrumbs>
    </Box>
  );
}
