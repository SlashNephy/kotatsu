import { Button, Group, Select, Stack, Text, Title } from '@mantine/core';
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router';
import { LayoutGrid } from 'lucide-react';
import { Suspense, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';

import { EmptyState, ErrorBoundary, PageLoader, useDocumentTitle } from '../../futon';
import { LoadErrorAlert } from '../../relay/LoadErrorAlert';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';
import { LiveTile } from '../../yunomi/LiveTile';
import { columnsFor, noTiles, parseServices, tilesFor } from '../../yunomi/multiView';
import type { multiServicesQuery } from './__generated__/multiServicesQuery.graphql';
import classes from './multi.module.css';

// MultiSearch は、並べた画面の URL の値。services は、並べるサービスの ID をカンマでつないだもの。active は、アクティブな枚の位置。
type MultiSearch = { services?: string; active?: number };

export const Route = createFileRoute('/live/multi')({
  // 並べた映像を、画面の幅いっぱいに出す。
  staticData: { fluid: true },
  validateSearch: (search: Record<string, unknown>): MultiSearch => {
    const services = typeof search.services === 'string' ? search.services : undefined;
    const active = Number(search.active);

    return {
      ...(services === undefined || services === '' ? {} : { services }),
      ...(Number.isInteger(active) && active >= 0 ? { active } : {}),
    };
  },
  component: MultiPage,
});

const servicesQuery = graphql`
  query multiServicesQuery {
    services {
      id
      name
    }
  }
`;

// MultiPage は、複数のライブ視聴を 1 つの画面に並べて見る画面 (#2925、設計書 7.5)。並べる数は決めず、枚数に合わせて格子のカラムの数を決める。
// 音、キーの操作、OS のメディア操作は、アクティブな 1 枚だけが受け持ち、字幕、実況のコメント、データ放送は、どの枚にも出す。
// 並べたサービスとアクティブな枚は URL に持ち、ブックマークや共有で同じ並びを開ける。
function MultiPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('live.multi.title')]);

  return (
    <Stack gap="sm">
      <Group justify="space-between">
        <Title order={2}>{t('live.multi.title')}</Title>
        <Button component={Link} to="/live" variant="default" size="xs">
          {t('live.multi.back')}
        </Button>
      </Group>
      <ErrorBoundary fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}>
        <Suspense fallback={<PageLoader />}>
          <Multi />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

function Multi() {
  const { t } = useTranslation();
  const navigate = useNavigate({ from: '/live/multi' });
  const search = Route.useSearch();
  const services = parseServices(search.services);
  const active = Math.min(search.active ?? 0, Math.max(services.length - 1, 0));
  const data = useLazyLoadQuery<multiServicesQuery>(servicesQuery, {});
  const [adding, setAdding] = useState<string | null>(null);
  // tiles は、枚ごとの React の key を持つ。前の枚を外しても、後ろの枚を作り直さず (配信とチューナーをつなぎ直さず) 残し、
  // 局を替えた枚も外枠を残すため、位置や局の ID でなく、前の並びとの違いから決める。
  const [tiles, setTiles] = useState(() => tilesFor(noTiles, services));
  if (tiles.services.join() !== services.join()) {
    setTiles(tilesFor(tiles, services));
  }

  // update は、並べるサービスとアクティブな枚を URL に書く。履歴は積まず、戻るで前の画面へ戻れるようにする。
  const update = (next: string[], nextActive: number) =>
    void navigate({
      search: { ...(next.length === 0 ? {} : { services: next.join(',') }), active: nextActive },
      replace: true,
    });

  return (
    <Stack gap="sm">
      <Group gap="xs" align="flex-end">
        <Select
          size="xs"
          w={240}
          label={t('live.multi.add')}
          placeholder={t('live.multi.addPlaceholder')}
          searchable
          data={data.services.map((service) => ({ value: service.id, label: service.name }))}
          value={adding}
          onChange={setAdding}
        />
        <Button
          size="xs"
          disabled={adding === null}
          onClick={() => {
            if (adding !== null) {
              // 足した枚をアクティブにする。足してすぐに音を聞けるようにするためである。
              update([...services, adding], services.length);
              setAdding(null);
            }
          }}
        >
          {t('live.multi.addButton')}
        </Button>
      </Group>
      {services.length === 0 ? (
        <EmptyState
          icon={LayoutGrid}
          title={t('live.multi.empty')}
          hint={t('live.multi.emptyHint')}
        />
      ) : (
        <>
          <Text size="xs" c="dimmed">
            {t('live.multi.help')}
          </Text>
          <div
            className={classes.grid}
            style={{ ['--multi-columns' as string]: String(columnsFor(services.length)) }}
          >
            {services.map((serviceId, index) => (
              <LiveTile
                key={tiles.keys[index]}
                serviceId={serviceId}
                active={index === active}
                onActivate={() => {
                  if (index !== active) {
                    update(services, index);
                  }
                }}
                onTune={(next) => update(services.with(index, next), index)}
                onRemove={() => {
                  const next = services.filter((_, position) => position !== index);
                  // アクティブな枚は、外した枚より後ろなら 1 つ前に詰め、外した枚なら同じ位置 (後ろの枚) にする。
                  update(
                    next,
                    Math.max(0, index < active ? active - 1 : Math.min(active, next.length - 1)),
                  );
                }}
              />
            ))}
          </div>
        </>
      )}
    </Stack>
  );
}
