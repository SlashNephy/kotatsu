import { Select, Stack, Tabs } from '@mantine/core';
import { createFileRoute } from '@tanstack/react-router';
import { Captions, Clapperboard, ListFilter } from 'lucide-react';
import { Suspense, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';

import { KeywordList } from '../captionKeywords/KeywordList';
import { SceneList } from '../captionKeywords/SceneList';
import { useDataChanges } from '../changes/DataChanges';
import { ErrorBoundary, PageLoader, PageTitle, useDocumentTitle } from '../futon';
import { LoadErrorAlert } from '../relay/LoadErrorAlert';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import type { captionKeywordsPageQuery } from './__generated__/captionKeywordsPageQuery.graphql';

type CaptionKeywordsSearch = {
  // keyword は、場面を絞り込む字幕キーワードの ID。語は本人にしか見せないので、URL には載せない。
  keyword?: string;
  // manage は、字幕キーワードを管理するタブを開いているかどうか。
  manage?: true;
};

export const Route = createFileRoute('/caption-keywords')({
  validateSearch: (search: Record<string, unknown>): CaptionKeywordsSearch => {
    if (search['manage'] === true) {
      return { manage: true };
    }
    const keyword = search['keyword'];

    return typeof keyword === 'string' && keyword !== '' ? { keyword } : {};
  },
  component: CaptionKeywordsPage,
});

// CaptionKeywordsPage は、登録した語が字幕に出た場面の一覧と、語の登録 (設計書 6.6、#3277)。本人のものだけを出す。
function CaptionKeywordsPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('captionKeywords.title')]);

  return (
    <Stack gap="sm">
      <PageTitle>{t('captionKeywords.title')}</PageTitle>
      <ErrorBoundary fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}>
        <Suspense fallback={<PageLoader />}>
          <CaptionKeywords />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

function CaptionKeywords() {
  const { t } = useTranslation();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  // ほかの端末で字幕キーワードを変えたら、ユーザーの設定の変更として通知されるので、読み直す。
  const changes = useDataChanges(['VIEWER_SETTINGS']);
  // version は、この画面で登録、編集、削除した回数。通知の接続が切れていても、結果が一覧に出るようにする。
  const [version, setVersion] = useState(0);
  const data = useLazyLoadQuery<captionKeywordsPageQuery>(
    graphql`
      query captionKeywordsPageQuery {
        viewer {
          role
        }
        services {
          id
          name
          logoUrl
          serviceId
          channelType {
            displayName
          }
        }
        captionKeywords {
          id
          text
          regexp
          caseSensitive
          services {
            id
            name
            logoUrl
            serviceId
            gone
            channelType {
              displayName
            }
          }
        }
      }
    `,
    {},
    { fetchKey: `${changes}:${version}`, fetchPolicy: 'store-and-network' },
  );
  const keywords = data.captionKeywords;
  const list = (
    <KeywordList
      keywords={keywords}
      services={data.services}
      onChanged={() => setVersion((current) => current + 1)}
    />
  );
  // まだ 1 つも登録していなければ、場面はないので、登録だけを出す。
  if (keywords.length === 0) {
    return list;
  }
  // 消した字幕キーワードで絞り込んだ URL を開いたら、すべての場面を出す。
  const selected = keywords.find((keyword) => keyword.id === search.keyword)?.id;
  const tab = search.manage === true ? 'keywords' : 'scenes';

  return (
    <Stack gap="sm">
      <Tabs
        value={tab}
        onChange={(value) =>
          void navigate({ search: value === 'keywords' ? { manage: true } : {} })
        }
      >
        <Tabs.List>
          <Tabs.Tab value="scenes" leftSection={<Clapperboard size={16} aria-hidden />}>
            {t('captionKeywords.scenesTab')}
          </Tabs.Tab>
          <Tabs.Tab value="keywords" leftSection={<Captions size={16} aria-hidden />}>
            {t('captionKeywords.keywordsTab')}
          </Tabs.Tab>
        </Tabs.List>
      </Tabs>
      {tab === 'keywords' ? (
        list
      ) : (
        <>
          {keywords.length > 1 && (
            <Select
              aria-label={t('captionKeywords.filter')}
              placeholder={t('captionKeywords.allKeywords')}
              leftSection={<ListFilter size={16} aria-hidden />}
              data={keywords.map(({ id, text }) => ({ value: id, label: text }))}
              value={selected ?? null}
              onChange={(value) =>
                void navigate({ replace: true, search: value === null ? {} : { keyword: value } })
              }
              clearable
              searchable
              maw={320}
            />
          )}
          <ErrorBoundary
            resetKey={selected ?? ''}
            fallback={(error, retry) => (
              <LoadErrorAlert
                error={error}
                retry={retry}
                message={t('captionKeywords.scenesError')}
              />
            )}
          >
            <Suspense fallback={<PageLoader />}>
              <SceneList keywordId={selected} canPromote={data.viewer.role !== 'VIEWER'} />
            </Suspense>
          </ErrorBoundary>
        </>
      )}
    </Stack>
  );
}
