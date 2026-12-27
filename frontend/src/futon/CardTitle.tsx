import { Group, Title } from '@mantine/core';
import type { LucideIcon } from 'lucide-react';
import type { ReactNode } from 'react';

type Props = {
  icon: LucideIcon;
  className?: string | undefined;
  // nowrap は、狭い画面でも見出しを途中で改行しないとき。
  nowrap?: boolean;
  children: ReactNode;
};

// CardTitle は、カードの見出し。並んだカードから何のカードか目で追えるよう、文言の前にアイコンを付ける。
export function CardTitle({ icon: Icon, className, nowrap = false, children }: Props) {
  return (
    <Title
      order={3}
      size="h5"
      className={className}
      style={nowrap ? { whiteSpace: 'nowrap' } : undefined}
    >
      <Group component="span" gap={6} wrap="nowrap">
        <Icon size={16} aria-hidden style={{ flexShrink: 0 }} />
        <span>{children}</span>
      </Group>
    </Title>
  );
}
