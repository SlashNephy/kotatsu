import { Card, Center, Stack, Text } from '@mantine/core';
import type { ReactNode } from 'react';

import { useDocumentTitle, PageTitle } from '../futon';

type Props = {
  title: string;
  description?: string;
  children: ReactNode;
};

// AuthCard は、セットアップとログインの画面の枠。
export function AuthCard({ title, description, children }: Props) {
  useDocumentTitle([title]);

  return (
    <Center py="xl">
      <Card withBorder w="100%" maw={440} padding="lg">
        <Stack>
          <PageTitle ta="center">{title}</PageTitle>
          {description !== undefined && (
            <Text size="sm" c="dimmed">
              {description}
            </Text>
          )}
          {children}
        </Stack>
      </Card>
    </Center>
  );
}
