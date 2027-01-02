import { Anchor, Box, Button, Group, Stack, Text } from '@mantine/core';
import { useState, type ReactElement } from 'react';
import { useTranslation } from 'react-i18next';

import { HighlightedText, toHalfWidth, type HighlightKeyword } from '../futon';

// CaptionLine は、字幕の文で探したときに当たった字幕の 1 行。
export type CaptionLine = {
  key: string;
  // position は、行の先頭に出す、字幕の位置。録画では再生の位置、タイムシフトでは放送の時刻。
  position: string;
  text: string;
  // before と after は、前後の字幕の文。一覧だけで何の話題かを示すときに渡す (#3277)。
  before?: string;
  after?: string;
  // auto は、自動生成した字幕かどうか。
  auto: boolean;
  // link は、その場面から再生する画面へのリンクを描く。
  link: (props: object) => ReactElement;
};

// collapsedMatches は、たたんでいる間に出す、当たった字幕の数。
const collapsedMatches = 3;
// matchLimit は、サーバーが録画か番組ごとに返す当たった字幕の数の上限 (backend の recordingCaptionMatchLimit と captionMatchLimit)。
// 上限まで返ってきたら、もっと当たっているかもしれないので、先頭の分だけを出していることを示す (#2547)。
const matchLimit = 20;

// CaptionLines は、当たった字幕の文と位置を並べる (#2215)。押すと、その場面から再生する。録画の検索と、タイムシフトの検索と、
// 字幕キーワードの場面の一覧 (#3277) で使う。limited は、先頭の分だけを出しているかもしれないかどうか。
export function CaptionLines({
  lines,
  keywords,
  limited = lines.length >= matchLimit,
}: {
  lines: readonly CaptionLine[];
  keywords: readonly HighlightKeyword[];
  limited?: boolean;
}) {
  const { t } = useTranslation();
  const [expanded, setExpanded] = useState(false);
  if (lines.length === 0) {
    return null;
  }
  const shown = expanded ? lines : lines.slice(0, collapsedMatches);
  const hidden = lines.length - shown.length;

  return (
    <Stack gap={4} mt={6} px={4}>
      {shown.map((line) => {
        const text = toHalfWidth(line.text);

        return (
          <Anchor
            key={line.key}
            renderRoot={line.link}
            underline="never"
            c="inherit"
            w="100%"
            aria-label={t('recordings.captionMatchPlay', { position: line.position, text })}
          >
            <Group gap={6} wrap="nowrap" align="flex-start">
              {/* 押すとその位置から再生すると分かるよう、位置をリンクの色で出す。 */}
              <Text
                size="xs"
                c="var(--mantine-color-anchor)"
                ta="right"
                miw="4.5em"
                style={{ flexShrink: 0, fontVariantNumeric: 'tabular-nums' }}
              >
                {line.position}
              </Text>
              {/* 狭い画面で文が細切れにならないよう、文に 8 文字分の幅が取れなければ、「自動生成」を文の下に回す。 */}
              <Group gap={6} style={{ rowGap: 0 }} align="flex-start" flex={1} miw={0}>
                <Box flex="1 1 8em" miw={0}>
                  <ContextText text={line.before} />
                  <Text size="xs" lineClamp={2} style={{ whiteSpace: 'pre-line' }}>
                    <HighlightedText text={text} keywords={keywords} />
                  </Text>
                  <ContextText text={line.after} />
                </Box>
                {/* 自動生成した字幕には誤りが混ざるので、放送の字幕と見分けられるようにする。 */}
                {line.auto && (
                  <Text size="xs" c="dimmed" ml="auto">
                    {t('recordings.captionSourceAuto')}
                  </Text>
                )}
              </Group>
            </Group>
          </Anchor>
        );
      })}
      {lines.length > collapsedMatches && (
        <Group>
          <Button size="compact-xs" variant="subtle" onClick={() => setExpanded(!expanded)}>
            {expanded
              ? t('recordings.captionMatchesLess')
              : t('recordings.captionMatchesMore', { count: hidden })}
          </Button>
        </Group>
      )}
      {expanded && limited && (
        <Text size="xs" c="dimmed">
          {t('recordings.captionMatchesLimit', { count: matchLimit })}
        </Text>
      )}
    </Stack>
  );
}

// ContextText は、前後の字幕の文を 1 行で出す。当たった字幕より目立たないよう、補足の文字の色にする。
function ContextText({ text }: { text: string | undefined }) {
  if (text === undefined || text === '') {
    return null;
  }

  return (
    <Text size="xs" c="dimmed" truncate="end">
      {toHalfWidth(text).replaceAll('\n', ' ')}
    </Text>
  );
}
