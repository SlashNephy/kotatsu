import { Alert, Anchor, Badge, Group, Stack, Text, Menu } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { ListChecks, RefreshCw, ExternalLink } from 'lucide-react';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useMutation } from 'react-relay';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';

import { destinationNames, type AnimeRecordDestinationName } from '../animeRecords/destinations';
import { useAnimeWishlistImportOnOpen } from '../anime/useAnimeWishlistImportOnOpen';
import { useDataChanges } from '../changes/DataChanges';
import { EmptyState, zonedFormat, MoreMenu, clearActionNotice, notifyActionDone } from '../futon';
import { AnimeCandidateCard } from './AnimeCandidateCard';
import type { AnimeWishlistListCreateRuleMutation } from './__generated__/AnimeWishlistListCreateRuleMutation.graphql';
import type { AnimeWishlistListQuery } from './__generated__/AnimeWishlistListQuery.graphql';
import type { AnimeWishlistListRefreshMutation } from './__generated__/AnimeWishlistListRefreshMutation.graphql';
import type { AnimeWishlistListReserveMutation } from './__generated__/AnimeWishlistListReserveMutation.graphql';
import { useWorkNotice } from './workNotice';

const dateTimeFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// refreshDelayMs は、取り込み直しを頼んでから、一覧を読み直すまでの時間。取り込みはジョブで行うので、終わるのを待たない。
const refreshDelayMs = 3_000;

// AnimeWishlistList は、ログイン中のユーザーが Annict と AniList で「見たい」「見てる」にした作品の、
// これからの放送の候補 (設計書 3.8、10.3、#928)。候補を出すだけで、ルールは、予約できるユーザーが押したときだけ作る。
// 視聴者ロールのユーザーは、自分の候補を見られるが、ルールも予約も作れない (設計書 9.7)。
export function AnimeWishlistList() {
  const { t } = useTranslation();
  // 予約やルールが変わったとき (作ったルールの照合で予約ができたときを含む) と、見たいリストを取り込み終えたときに、読み直す。
  const changes = useDataChanges(['RESERVATIONS', 'RULES', 'ANIME_WISHLIST']);
  const [fetchKey, setFetchKey] = useState(0);
  const data = useLazyLoadQuery<AnimeWishlistListQuery>(
    graphql`
      query AnimeWishlistListQuery {
        viewer {
          role
        }
        animeWishlist {
          enabled
          imports {
            destination
            importedAt
            error
            entryCount
          }
          works {
            tid
            title
            reservedBroadcasts
            covered
            sources {
              destination
              workId
              status
              url
            }
            broadcasts {
              preferred
              program {
                id
                name
                startAt
                endAt
                service {
                  name
                  logoUrl
                  channelType {
                    type
                  }
                }
              }
            }
          }
        }
      }
    `,
    {},
    { fetchKey: `${changes}:${fetchKey}`, fetchPolicy: 'store-and-network' },
  );
  const [createRule, creatingRule] = useMutation<AnimeWishlistListCreateRuleMutation>(graphql`
    mutation AnimeWishlistListCreateRuleMutation($tid: Int!) {
      createAnimeWishlistRule(tid: $tid) {
        id
        name
      }
    }
  `);
  const [reserve, reserving] = useMutation<AnimeWishlistListReserveMutation>(graphql`
    mutation AnimeWishlistListReserveMutation($program: ID!) {
      createProgramReservation(input: { program: $program }) {
        id
      }
    }
  `);
  const [refresh, refreshing] = useMutation<AnimeWishlistListRefreshMutation>(graphql`
    mutation AnimeWishlistListRefreshMutation {
      refreshAnimeWishlist
    }
  `);
  const notice = useWorkNotice();
  const [refreshed, setRefreshed] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  // 取り込み直しを頼んだら、少し待ってから読み直す。
  useEffect(() => {
    if (!refreshed) {
      return undefined;
    }
    const timer = setTimeout(() => setFetchKey((key) => key + 1), refreshDelayMs);

    return () => clearTimeout(timer);
  }, [refreshed]);

  const wishlist = data.animeWishlist;
  useAnimeWishlistImportOnOpen(wishlist.enabled && wishlist.imports.length > 0);
  const canEdit = data.viewer.role !== 'VIEWER';

  if (!wishlist.enabled) {
    return (
      <EmptyState icon={ListChecks} title={t('reservations.wishlist.disabled')} noHint="in-title" />
    );
  }
  if (wishlist.imports.length === 0) {
    return (
      <EmptyState
        icon={ListChecks}
        title={t('reservations.wishlist.notConnected')}
        hint={
          <Anchor component={Link} to="/settings/account" size="sm">
            {t('reservations.wishlist.connect')}
          </Anchor>
        }
      />
    );
  }

  const onCreateRule = (tid: number) => {
    clearActionNotice();
    setBusy(`rule:${tid}`);
    createRule({
      variables: { tid },
      onCompleted: (response, errors) => {
        setBusy(null);
        if (errors != null && errors.length > 0) {
          notice.failed('rule');

          return;
        }
        notice.ruleCreated(response.createAnimeWishlistRule);
        // ルールの照合で予約ができた放送は、一覧から外れるので読み直す。
        setFetchKey((key) => key + 1);
      },
      onError: () => {
        setBusy(null);
        notice.failed('rule');
      },
    });
  };
  const onReserve = (programId: string) => {
    clearActionNotice();
    setBusy(programId);
    reserve({
      variables: { program: programId },
      onCompleted: (_, errors) => {
        setBusy(null);
        if (errors != null && errors.length > 0) {
          notice.failed('reserve');

          return;
        }
        // 予約した放送は、一覧から外れるので読み直す。
        setFetchKey((key) => key + 1);
      },
      onError: () => {
        setBusy(null);
        notice.failed('reserve');
      },
    });
  };
  const onRefresh = () => {
    clearActionNotice();
    setRefreshed(false);
    refresh({
      variables: {},
      onCompleted: (_, errors) => {
        if (errors != null && errors.length > 0) {
          notice.failed('refresh');

          return;
        }
        setRefreshed(true);
        notifyActionDone(t('reservations.wishlist.refreshStarted'));
      },
      onError: () => notice.failed('refresh'),
    });
  };
  const pending = creatingRule || reserving;

  return (
    <Stack gap="xs">
      <Text size="xs" c="dimmed">
        {t('reservations.wishlist.description')}
      </Text>
      <Group gap="xs" justify="space-between" wrap="nowrap" align="flex-start">
        <Stack gap={0}>
          {wishlist.imports.map((imported) => {
            const name =
              destinationNames[imported.destination.toLowerCase() as AnimeRecordDestinationName];

            return (
              <Text
                key={imported.destination}
                size="xs"
                c={imported.error == null ? 'dimmed' : 'red'}
              >
                {imported.error != null
                  ? t('reservations.wishlist.importFailed', {
                      destination: name,
                      reason: imported.error,
                    })
                  : imported.importedAt == null
                    ? t('reservations.wishlist.importPending', { destination: name })
                    : t('reservations.wishlist.imported', {
                        destination: name,
                        count: imported.entryCount,
                        date: dateTimeFormat.format(Date.parse(imported.importedAt)),
                      })}
              </Text>
            );
          })}
        </Stack>
        <MoreMenu name={t('reservations.wishlist.tab')} loading={refreshing}>
          <Menu.Item leftSection={<RefreshCw size={16} aria-hidden />} onClick={onRefresh}>
            {t('reservations.wishlist.refresh')}
          </Menu.Item>
        </MoreMenu>
      </Group>
      {!canEdit && (
        <Alert color="gray" role="note">
          {t('reservations.wishlist.viewerNote')}
        </Alert>
      )}
      {wishlist.works.length === 0 ? (
        <EmptyState
          icon={ListChecks}
          title={t('reservations.wishlist.empty')}
          hint={t('reservations.wishlist.emptyHint')}
        />
      ) : (
        wishlist.works.map((work) => (
          <AnimeCandidateCard
            key={work.tid}
            work={work}
            canEdit={canEdit}
            busy={busy}
            pending={pending}
            onCreateRule={onCreateRule}
            onReserve={onReserve}
          >
            <Group gap={4}>
              {work.sources.map((source) => (
                <Badge
                  key={`${source.destination}:${source.workId}`}
                  component="a"
                  href={source.url}
                  target="_blank"
                  rel="noreferrer"
                  variant="light"
                  size="sm"
                  tt="none"
                  rightSection={<ExternalLink size={10} aria-hidden />}
                  style={{ cursor: 'pointer' }}
                >
                  {t('reservations.wishlist.source', {
                    destination:
                      destinationNames[
                        source.destination.toLowerCase() as AnimeRecordDestinationName
                      ],
                    status:
                      source.status === 'WATCHING'
                        ? t('reservations.wishlist.status.WATCHING')
                        : t('reservations.wishlist.status.WANNA_WATCH'),
                  })}
                </Badge>
              ))}
            </Group>
          </AnimeCandidateCard>
        ))
      )}
    </Stack>
  );
}
