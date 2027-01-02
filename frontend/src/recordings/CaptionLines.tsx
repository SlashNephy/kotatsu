import { Anchor, Button, Group, Stack, Text } from '@mantine/core';
import { useState, type ReactElement } from 'react';
import { useTranslation } from 'react-i18next';

import { HighlightedText, toHalfWidth, type HighlightKeyword } from '../futon';

// CaptionLine は、字幕の文で探したときに当たった字幕の 1 行。
export type CaptionLine = {
  key: string;
  // position は、行の先頭に出す、字幕の位置。録画では再生の位置、タイムシフトでは放送の時刻。
  position: string;
  text: string;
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

// CaptionLines は、当たった字幕の文と位置を並べる (#2215)。押すと、その場面から再生する。録画の検索とタイムシフトの検索 (#3277) で使う。
export function CaptionLines({
  lines,
  keywords,
}: {
  lines: readonly CaptionLine[];
  keywords: readonly HighlightKeyword[];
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
                <Text size="xs" lineClamp={2} flex="1 1 8em" style={{ whiteSpace: 'pre-line' }}>
                  <HighlightedText text={text} keywords={keywords} />
                </Text>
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
      {expanded && lines.length >= matchLimit && (
        <Text size="xs" c="dimmed">
          {t('recordings.captionMatchesLimit', { count: matchLimit })}
        </Text>
      )}
    </Stack>
  );
}
