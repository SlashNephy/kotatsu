import { ScrollArea, Stack, Text, UnstyledButton, Group } from '@mantine/core';
import { CircleDot, CalendarX2 } from 'lucide-react';
import { useEffect, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useFragment } from 'react-relay';

import { ProgramTitle, toHalfWidth, zonedFormat, EmptyState } from '../futon';
import type { ServiceGuideRows_programs$key } from './__generated__/ServiceGuideRows_programs.graphql';
import { genreBackground, useGuideAppearance } from './appearance';

const timeFormat = zonedFormat({
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// ServiceGuideRows は、1 つのサービスの番組を、時刻の順に縦に並べた行。ライブ視聴と録画の再生の、右のカラムの番組表に使う (設計書 7.5)。
// marked が真の行には、左端の帯を付けて太字にする。最初に描いたとき、帯の付いた最初の行までスクロールする。
export function ServiceGuideRows({
  programs: key,
  marked,
  onSelect,
  height,
  empty,
}: {
  programs: ServiceGuideRows_programs$key;
  // marked は、index 番目の番組に帯を付けるかを返す。
  marked: (index: number) => boolean;
  // onSelect は、番組を押したときに、その番組の ID で呼ぶ。
  onSelect: (programId: string) => void;
  // height は、一覧の高さ。CSS の長さで渡す。
  height: string | number;
  // empty は、番組が 0 件のときに出す文言。
  empty: string;
}) {
  const { t } = useTranslation();
  const [appearance] = useGuideAppearance();
  const programs = useFragment(
    graphql`
      fragment ServiceGuideRows_programs on Program @relay(plural: true) {
        id
        name
        description
        startAt
        endAt
        endUndecided
        recorded
        genres {
          lv1
          lv2
        }
      }
    `,
    key,
  );
  // markedRow は、帯の付いた最初の行。scrolled は、スクロールしたかどうか。
  // 読み直しのたびに動かすと、見ている位置が飛ぶので、最初に描いたときの一度だけにする。
  const markedRow = useRef<HTMLButtonElement>(null);
  const viewport = useRef<HTMLDivElement>(null);
  const scrolled = useRef(false);
  // 最初の描画で帯の付いた行がなければ、その行が初めて現れたときに一度だけスクロールする。
  // scrollIntoView は祖先のスクロールも動かし、ページが映像から離れるので、枠のビューポートの scrollTop だけを設定する。
  useEffect(() => {
    const row = markedRow.current;
    const frame = viewport.current;
    if (scrolled.current || row === null || frame === null) {
      return;
    }
    scrolled.current = true;
    frame.scrollTop = row.offsetTop - (frame.clientHeight - row.offsetHeight) / 2;
  });

  const firstMarked = programs.findIndex((_, index) => marked(index));

  return (
    <ScrollArea h={height} type="auto" viewportRef={viewport}>
      {programs.length === 0 ? (
        <EmptyState icon={CalendarX2} title={empty} noHint="no-action" />
      ) : (
        <Stack gap={0}>
          {programs.map((program, index) => {
            const isMarked = marked(index);

            return (
              <UnstyledButton
                key={program.id}
                ref={index === firstMarked ? markedRow : undefined}
                px="sm"
                py={6}
                aria-current={isMarked ? 'true' : undefined}
                onClick={() => onSelect(program.id)}
                style={{
                  display: 'block',
                  width: '100%',
                  background: genreBackground(appearance, program.genres[0]),
                  borderBottom: '1px solid var(--mantine-color-default-border)',
                  // marked の番組は左端の帯で示す。
                  borderInlineStart: `4px solid ${isMarked ? 'var(--mantine-color-red-6)' : 'transparent'}`,
                }}
              >
                {/* 番組名の始まる位置がそろうよう、時刻の幅を決めておく。 */}
                <Group gap={6} wrap="nowrap" align="flex-start">
                  <Text
                    size="sm"
                    fw={isMarked ? 700 : undefined}
                    flex="none"
                    miw="7em"
                    style={{ fontVariantNumeric: 'tabular-nums' }}
                  >
                    {t('range', {
                      from: timeFormat.format(Date.parse(program.startAt)),
                      to: program.endUndecided
                        ? t('live.overlay.endUndecided')
                        : timeFormat.format(Date.parse(program.endAt)),
                    })}
                  </Text>
                  <Text size="sm" fw={isMarked ? 700 : undefined} miw={0}>
                    {program.recorded && (
                      <CircleDot
                        size={11}
                        role="img"
                        aria-label={t('guide.recorded')}
                        style={{
                          marginRight: 2,
                          verticalAlign: '-1px',
                          color: 'var(--mantine-color-red-7)',
                        }}
                      />
                    )}
                    <ProgramTitle name={program.name} />
                  </Text>
                </Group>
                {program.description !== '' && (
                  <Text size="xs" c="dimmed" lineClamp={3}>
                    {toHalfWidth(program.description)}
                  </Text>
                )}
              </UnstyledButton>
            );
          })}
        </Stack>
      )}
    </ScrollArea>
  );
}
