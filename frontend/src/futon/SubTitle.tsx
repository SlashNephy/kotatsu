import { Title } from '@mantine/core';
import type { ReactNode } from 'react';

// SubTitle は、カードの中を分ける小見出し。カードの見出し (CardTitle) より小さくし、アイコンは付けない。
export function SubTitle({ children }: { children: ReactNode }) {
  return (
    <Title order={4} size="h6">
      {children}
    </Title>
  );
}
