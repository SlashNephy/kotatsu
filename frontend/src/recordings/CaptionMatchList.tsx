import { Anchor, Button, Group, Stack, Text } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import { HighlightedText, toHalfWidth, type HighlightKeyword } from '../futon';
import { formatDuration, type Gap } from '../yunomi/position';
import { captionStartSeconds } from './captionMatches';
import type { RecordingListSearch } from './listSearch';

// CaptionMatch は、字幕の文で探したときに当たった字幕の 1 つ (tenban の RecordingCaptionMatch)。
export type CaptionMatch = {
  readonly source: string;
  readonly from: string;
  readonly text: string;
};

// collapsedMatches は、たたんでいる間に出す、当たった字幕の数。
const collapsedMatches = 3;
// matchLimit は、サーバーが録画ごとに返す当たった字幕の数の上限 (backend の recordingCaptionMatchLimit)。
// 上限まで返ってきたら、もっと当たっているかもしれないので、先頭の分だけを出していることを示す (#2547)。
const matchLimit = 20;

// CaptionMatchList は、録画の検索で当たった字幕の文と位置を並べる (#2215)。押すと、その場面から再生する。
// 録画のカードは全体が詳細へのリンクなので、リンクが入れ子にならないよう、カードの外に置く。
export function CaptionMatchList({
  recordingId,
  recordedFrom,
  gaps,
  matches,
  keywords,
  listSearch,
}: {
  recordingId: string;
  recordedFrom: string;
  gaps: readonly Gap[];
  matches: readonly CaptionMatch[];
  keywords: readonly HighlightKeyword[];
  listSearch: RecordingListSearch;
}) {
  const { t } = useTranslation();
  const [expanded, setExpanded] = useState(false);
  if (matches.length === 0) {
    return null;
  }
  const shown = expanded ? matches : matches.slice(0, collapsedMatches);
  const hidden = matches.length - shown.length;

  return (
    <Stack gap={4} mt={6} px={4}>
      {shown.map((match) => {
        const seconds = captionStartSeconds(recordedFrom, gaps, match.from);
        const text = toHalfWidth(match.text);
        const position = formatDuration(seconds);

        return (
          <Anchor
            key={`${match.source}:${match.from}`}
            renderRoot={(props) => (
              <Link
                {...props}
                to="/play/recording/$recordingId"
                params={{ recordingId }}
                search={{ t: seconds }}
                // 再生の画面の「戻る」でも、同じ絞り込みの一覧に戻す (#2146)。
                state={{ recordingsSearch: listSearch }}
              />
            )}
            underline="never"
            c="inherit"
            w="100%"
            aria-label={t('recordings.captionMatchPlay', { position, text })}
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
                {position}
              </Text>
              {/* 狭い画面で文が細切れにならないよう、文に 8 文字分の幅が取れなければ、「自動生成」を文の下に回す。 */}
              <Group gap={6} style={{ rowGap: 0 }} align="flex-start" flex={1} miw={0}>
                <Text size="xs" lineClamp={2} flex="1 1 8em" style={{ whiteSpace: 'pre-line' }}>
                  <HighlightedText text={text} keywords={keywords} />
                </Text>
                {/* 自動生成した字幕には誤りが混ざるので、放送の字幕と見分けられるようにする。 */}
                {match.source === 'AUTO' && (
                  <Text size="xs" c="dimmed" ml="auto">
                    {t('recordings.captionSourceAuto')}
                  </Text>
                )}
              </Group>
            </Group>
          </Anchor>
        );
      })}
      {matches.length > collapsedMatches && (
        <Group>
          <Button size="compact-xs" variant="subtle" onClick={() => setExpanded(!expanded)}>
            {expanded
              ? t('recordings.captionMatchesLess')
              : t('recordings.captionMatchesMore', { count: hidden })}
          </Button>
        </Group>
      )}
      {expanded && matches.length >= matchLimit && (
        <Text size="xs" c="dimmed">
          {t('recordings.captionMatchesLimit', { count: matchLimit })}
        </Text>
      )}
    </Stack>
  );
}
