import { Box, Center, Paper, SegmentedControl, Stack, Text } from '@mantine/core';
import {
  CalendarDays,
  Captions,
  Gamepad2,
  Info,
  MessageSquareText,
  type LucideIcon,
} from 'lucide-react';
import { type ReactNode } from 'react';

import { useWatchPanelTab } from './watchPanelTab';

// WatchPanelTab は、右のカラムの枠で切り替える内容の 1 つ。
export type WatchPanelTab = {
  value: string;
  label: string;
  // header は、内容の上に付けるもの (字幕の種類の切り替え)。
  header?: ReactNode;
  content: ReactNode;
  // footer は、枠の下端に付けるもの (ライブ視聴の実況の投稿の欄)。
  footer?: ReactNode;
};

// tabOrder は、枠の見出しの並び。ライブ視聴と録画の再生で同じ並びにする。ここにない内容は、後ろに渡された順で並べる。
const tabOrder = ['guide', 'captions', 'jikkyo', 'remote', 'info'];

// tabIcons は、見出しの先頭に付けるアイコン。何の内容か、文字を読まずに見分けられるようにする。
const tabIcons: Readonly<Record<string, LucideIcon>> = {
  guide: CalendarDays,
  captions: Captions,
  jikkyo: MessageSquareText,
  remote: Gamepad2,
  info: Info,
};

const rank = (tab: WatchPanelTab) => {
  const index = tabOrder.indexOf(tab.value);

  return index === -1 ? tabOrder.length : index;
};

// WatchPanel は、視聴の画面の右のカラムに置く枠 (設計書 7.4)。番組表、字幕の履歴、実況のコメントの一覧、リモコン、再生の情報を、見出しで切り替えて出す。
// 選んだ見出しは端末に保存し、ライブ視聴と録画の再生で共通にする。選ぶまでは並びの先頭を出す。
// 選んだ内容がない間 (実況を切ったとき、その画面にない内容など) は先頭を出し、内容が戻ったら、選んだ内容に戻る。
export function WatchPanel({
  tabs: given,
  label,
}: {
  tabs: readonly WatchPanelTab[];
  label: string;
}) {
  const tabs = [...given].sort((a, b) => rank(a) - rank(b));
  // picked は、利用者が選んだ内容。選ぶまでは並びの先頭に従う。後から先頭に入った内容にも移れるようにする。
  // 先頭に戻っている間も書き換えないので、選んだ内容がなくなっても、選択は解けない。
  const [picked, setPicked] = useWatchPanelTab();
  const current = tabs.find((tab) => tab.value === picked) ?? tabs[0];
  if (current === undefined) {
    return null;
  }

  return (
    // 広い画面では親 (WatchLayout の枠) が映像の高さを持つので、枠を伸ばし、内容に残りの高さを渡す。
    <Paper
      withBorder
      radius="md"
      flex={1}
      mih={0}
      display="flex"
      style={{ flexDirection: 'column' }}
    >
      <Stack gap={0} flex={1} mih={0}>
        <Box px="sm" py="xs">
          {tabs.length > 1 ? (
            <SegmentedControl
              size="xs"
              value={current.value}
              onChange={setPicked}
              aria-label={label}
              data={tabs.map((tab) => {
                const Icon = tabIcons[tab.value];

                return {
                  value: tab.value,
                  label:
                    Icon === undefined ? (
                      tab.label
                    ) : (
                      <Center style={{ gap: 4 }}>
                        <Icon size={14} aria-hidden />
                        <span>{tab.label}</span>
                      </Center>
                    ),
                };
              })}
            />
          ) : (
            <Text size="sm" fw={700}>
              {current.label}
            </Text>
          )}
        </Box>
        {current.header !== undefined && (
          <Box
            px="sm"
            pb="xs"
            style={{ borderBottom: '1px solid var(--mantine-color-default-border)' }}
          >
            {current.header}
          </Box>
        )}
        <Box flex={1} mih={0}>
          {current.content}
        </Box>
        {current.footer !== undefined && (
          <Box p="xs" style={{ borderTop: '1px solid var(--mantine-color-default-border)' }}>
            {current.footer}
          </Box>
        )}
      </Stack>
    </Paper>
  );
}
