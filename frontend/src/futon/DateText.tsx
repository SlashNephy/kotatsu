import { Text } from '@mantine/core';
import type { ReactNode } from 'react';

// DateText は、一覧の行に出す放送の日時。日時の長さが違っても後ろの局名の始まる位置がそろうよう、幅を決めておく。
// range は、終わりの時刻も出すかどうか。
export function DateText({ range = false, children }: { range?: boolean; children: ReactNode }) {
  return (
    <Text
      size="xs"
      c="dimmed"
      flex="none"
      miw={range ? '14.5em' : '9em'}
      style={{ fontVariantNumeric: 'tabular-nums' }}
    >
      {children}
    </Text>
  );
}
