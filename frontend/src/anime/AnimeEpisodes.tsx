import { ExternalLink } from 'lucide-react';
import { Group, Stack, Text, Menu } from '@mantine/core';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';

import { ProgramMark, MoreMenu } from '../futon';
import type { RecordAnimeEpisodesInput } from './__generated__/RecordAnimeButtonMutation.graphql';
import { AnimeFollowingViewings } from './AnimeFollowingViewings';
import { RecordAnimeButton } from './RecordAnimeButton';

// AnimeWorkItem は、TID に対応する作品のページ。
export type AnimeWorkItem = {
  readonly annictUrl: string | null | undefined;
  readonly anilistUrl: string | null | undefined;
  readonly malUrl: string | null | undefined;
};

// AnimeEpisodeItem は、番組や録画に結びついたエピソード (設計書 3.8)。
export type AnimeEpisodeItem = {
  readonly syobocalTid: number | null | undefined;
  readonly syobocalUrl: string | null | undefined;
  readonly countStart: number | null | undefined;
  readonly countEnd: number | null | undefined;
  readonly subtitle: string | null | undefined;
  readonly first: boolean;
  readonly last: boolean;
  readonly rerun: boolean;
  readonly works: readonly AnimeWorkItem[];
};

// episodeLabel は、話数を「第5話」や「第1〜2話」の形にする。話数がなければ null を返す。
export function episodeLabel(
  t: TFunction,
  countStart: number | null | undefined,
  countEnd: number | null | undefined,
): string | null {
  if (countStart == null) {
    return null;
  }
  if (countEnd == null || countEnd === countStart) {
    return t('anime.episode', { number: countStart });
  }

  return t('anime.episodeRange', { from: countStart, to: countEnd });
}

// episodeLinks は、エピソードのリンクを、Annict、AniList、MyAnimeList、しょぼいカレンダーの順に、重ねずに並べる。
export function episodeLinks(
  t: TFunction,
  episode: AnimeEpisodeItem,
): { label: string; href: string }[] {
  const result: { label: string; href: string }[] = [];
  const add = (label: string, href: string | null | undefined) => {
    if (href != null && !result.some((link) => link.href === href)) {
      result.push({ label, href });
    }
  };
  for (const work of episode.works) {
    add(t('anime.annict'), work.annictUrl);
    add(t('anime.anilist'), work.anilistUrl);
    add(t('anime.myAnimeList'), work.malUrl);
  }
  add(t('anime.syobocal'), episode.syobocalUrl);

  return result;
}

// AnimeEpisodes は、番組と録画の詳細に、結びついたエピソードの話数とサブタイトル、作品のページへのリンクを出す (設計書 3.8)。
// 2 話連続の放送のように、1 つの番組が複数のエピソードに結びつけば、1 話ずつ並べる。結びついたエピソードがなければ、何も出さない。
// record を渡せば、結びついたエピソードを、連携した記録先に手で記録するボタンを置く (#1232)。作品に結びついたエピソードがなければ置かない。
// 作品のページへのリンクは、エピソードごとに並べず、右上のメニューにまとめる。
export function AnimeEpisodes({
  episodes,
  record,
}: {
  episodes: readonly AnimeEpisodeItem[];
  record?: RecordAnimeEpisodesInput;
}) {
  const { t } = useTranslation();
  if (episodes.length === 0) {
    return null;
  }
  const recordable =
    record !== undefined && episodes.some((episode) => episode.syobocalUrl != null);
  // 2 話連続の放送は、同じ作品のエピソードが並ぶので、作品ごとに 1 つ出す。
  const tids = [...new Set(episodes.flatMap((episode) => episode.syobocalTid ?? []))];
  // 2 話連続の放送は、同じ作品のページを指すので、重ねずに 1 つずつ出す。
  const links = episodes
    .flatMap((episode) => episodeLinks(t, episode))
    .filter((link, index, all) => all.findIndex((other) => other.href === link.href) === index);

  return (
    <Stack gap="xs" data-testid="anime-episodes">
      <Group justify="space-between" align="flex-start" wrap="nowrap" gap="xs">
        <Stack gap={2} miw={0}>
          {episodes.map((episode) => {
            const label = episodeLabel(t, episode.countStart, episode.countEnd);

            return (
              // エピソードは ID を持たないので、作品と話数とサブタイトルで見分ける。
              <Group
                key={`${episode.syobocalUrl}/${episode.countStart}/${episode.countEnd}/${episode.subtitle}`}
                gap="xs"
                wrap="wrap"
              >
                {label !== null && (
                  <Text size="sm" fw={700}>
                    {label}
                  </Text>
                )}
                {episode.subtitle != null && <Text size="sm">{`「${episode.subtitle}」`}</Text>}
                {episode.first && <ProgramMark>{t('anime.first')}</ProgramMark>}
                {episode.last && <ProgramMark>{t('anime.last')}</ProgramMark>}
                {episode.rerun && <ProgramMark>{t('anime.rerun')}</ProgramMark>}
              </Group>
            );
          })}
        </Stack>
        {/* 作品のページへのリンクは、めったに使わないので、メニューにまとめる。 */}
        {links.length > 0 && (
          <MoreMenu name={t('anime.work')}>
            {links.map((link) => (
              <Menu.Item
                key={link.href}
                component="a"
                href={link.href}
                target="_blank"
                rel="noopener noreferrer"
                leftSection={<ExternalLink size={16} aria-hidden />}
              >
                {link.label}
              </Menu.Item>
            ))}
          </MoreMenu>
        )}
      </Group>
      {recordable && (
        <Group gap="xs">
          <RecordAnimeButton input={record} label={t('anime.record.button')} />
        </Group>
      )}
      {tids.map((tid) => (
        <AnimeFollowingViewings key={tid} tid={tid} />
      ))}
    </Stack>
  );
}
