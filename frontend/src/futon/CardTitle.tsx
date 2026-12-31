import { Group, Title, type TitleProps } from '@mantine/core';
import type { LucideIcon } from 'lucide-react';

type Props = Omit<TitleProps, 'order' | 'size' | 'style'> & {
  // icon は、文言の前に付けるアイコン。作品のカードのように、作品名などを見出しにするカードだけ、null にして省く。
  icon: LucideIcon | null;
  // nowrap は、狭い画面でも見出しを途中で改行しないとき。
  nowrap?: boolean;
};

// CardTitle は、カードの見出し。並んだカードから何のカードか目で追えるよう、文言の前にアイコンを付ける。
export function CardTitle({ icon: Icon, nowrap = false, children, ...props }: Props) {
  return (
    <Title {...props} style={nowrap ? { whiteSpace: 'nowrap' } : undefined} order={3} size="h5">
      {Icon === null ? (
        children
      ) : (
        <Group component="span" gap={6} wrap="nowrap">
          <Icon size={16} aria-hidden style={{ flexShrink: 0 }} />
          <span>{children}</span>
        </Group>
      )}
    </Title>
  );
}
