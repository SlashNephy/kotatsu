import { Card, Stack } from '@mantine/core';
import type { LucideIcon } from 'lucide-react';
import type { ReactNode } from 'react';

import { CardTitle } from '../futon';

type Props = {
  icon: LucideIcon;
  title: string;
  children: ReactNode;
};

// Section は、管理者向けの画面の、見出しの付いたまとまり。
export function Section({ icon, title, children }: Props) {
  return (
    <Card withBorder>
      <Stack gap="xs">
        <CardTitle icon={icon}>{title}</CardTitle>
        {children}
      </Stack>
    </Card>
  );
}
