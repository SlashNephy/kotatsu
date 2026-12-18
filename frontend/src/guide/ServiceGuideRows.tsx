import { ScrollArea, Stack, Text, UnstyledButton } from '@mantine/core';
import { CircleDot } from 'lucide-react';
import { useEffect, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useFragment } from 'react-relay';

import { ProgramTitle, toHalfWidth, zonedFormat } from '../futon';
import type { ServiceGuideRows_programs$key } from './__generated__/ServiceGuideRows_programs.graphql';
import { genreBackground, useGuideAppearance } from './appearance';

const timeFormat = zonedFormat({
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// ServiceGuideRows は、1 つのサービスの番組を、時刻の順に縦に並べた行。ライブ視聴と録画の再生の、右のカラムの番組表に使う (設計書 7.4)。
// marked が真の行には、左端の帯と太字の印を付ける。最初に描いたとき、印の付いた最初の行までスクロールする。
export function ServiceGuideRows({
  programs: key,
  marked,
  onSelect,
  height,
  empty,
}: {
  programs: ServiceGuideRows_programs$key;
  // marked は、index 番目の番組に印を付けるかを返す。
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
  // markedRow は、印の付いた最初の行。scrolled は、スクロールしたかどうか。
  // 読み直しのたびに動かすと、見ている位置が飛ぶので、最初に描いたときの一度だけにする。
  const markedRow = useRef<HTMLButtonElement>(null);
  const scrolled = useRef(false);
  useEffect(() => {
    if (scrolled.current || markedRow.current === null) {
      return;
    }
    scrolled.current = true;
    markedRow.current.scrollIntoView({ block: 'center' });
  });

  const firstMarked = programs.findIndex((_, index) => marked(index));

  return (
    <ScrollArea h={height} type="auto">
      {programs.length === 0 ? (
        <Text size="sm" c="dimmed" p="sm">
          {empty}
        </Text>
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
                  // 印の付いた番組は左端の帯で示す。
                  borderInlineStart: `4px solid ${isMarked ? 'var(--mantine-color-red-6)' : 'transparent'}`,
                }}
              >
                <Text size="sm" fw={isMarked ? 700 : 500}>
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
                  <Text component="span" inherit ff="monospace" mr={6}>
                    {t('range', {
                      from: timeFormat.format(Date.parse(program.startAt)),
                      to: program.endUndecided
                        ? t('live.overlay.endUndecided')
                        : timeFormat.format(Date.parse(program.endAt)),
                    })}
                  </Text>
                  <ProgramTitle name={program.name} />
                </Text>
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
