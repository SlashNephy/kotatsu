import { Card, Text } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { useTranslation } from 'react-i18next';

import { ProgramTitle } from '../futon';
import { ServiceLabel } from './ServiceLabel';
import { zonedFormat } from '../futon';

const timeFormat = zonedFormat({
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

type Props = {
  serviceId: string;
  serviceName: string;
  serviceLogoUrl: string | null;
  // program は、放送中の番組。番組がなければ null。
  program: { name: string; startAt: string; endAt: string; endUndecided: boolean } | null;
  // force は、実況の勢い (1 分あたりのコメントの数。#490)。出さないか、分からなければ null。
  force?: number | null;
};

// NowPlayingCard は、サービスと放送中の番組のカード。押すと、そのサービスのライブ視聴を開く。ホームとライブ視聴の一覧で使う。
export function NowPlayingCard({
  serviceId,
  serviceName,
  serviceLogoUrl,
  program,
  force = null,
}: Props) {
  const { t } = useTranslation();

  return (
    // 包む要素 (ライブ視聴の一覧では、ピン留めのボタンを重ねる枠) があっても、グリッドの行の高さまで伸ばす (#896)。
    <Card
      withBorder
      padding="xs"
      h="100%"
      renderRoot={(props) => <Link {...props} to="/play/live/$serviceId" params={{ serviceId }} />}
    >
      {/* 右上に重ねるお気に入りのボタン (32px) と、局名が重ならないよう、右を空ける (#2543)。 */}
      <Text size="xs" c="dimmed" style={{ paddingRight: 30 }}>
        <ServiceLabel name={serviceName} logoUrl={serviceLogoUrl} />
      </Text>
      {/* 番組名は 2 行まで出すので、1 行の番組名でも 2 行分の高さを取り、カードの高さを揃える (#896)。 */}
      <Text size="sm" lineClamp={2} mih="2lh" mt="xs" c={program === null ? 'dimmed' : undefined}>
        {program === null ? t('live.noProgram') : <ProgramTitle name={program.name} />}
      </Text>
      {/* 番組名が 1 行のカードでも、放送時間をカードの下端に揃える。 */}
      {program !== null && (
        <Text size="xs" c="dimmed" mt="auto" pt={4}>
          {t('range', {
            from: timeFormat.format(Date.parse(program.startAt)),
            to: program.endUndecided
              ? t('live.overlay.endUndecided')
              : timeFormat.format(Date.parse(program.endAt)),
          })}
          {/* 終わりが未定の番組は、終わりが始まりとほぼ同じ時刻なので、長さを書かない。 */}
          {!program.endUndecided && (
            <>
              {' '}
              {t('home.duration', {
                minutes: Math.round(
                  (Date.parse(program.endAt) - Date.parse(program.startAt)) / 60_000,
                ),
              })}
            </>
          )}
          {force !== null && <> · {t('jikkyo.force', { count: force })}</>}
        </Text>
      )}
    </Card>
  );
}
