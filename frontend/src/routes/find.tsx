import { Stack, Text, TextInput, Title } from '@mantine/core';
import { createFileRoute, useLocation } from '@tanstack/react-router';
import { Search } from 'lucide-react';
import { Suspense, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';

import { ErrorBoundary, PageLoader, useDocumentTitle } from '../futon';
import { ProgramDetail } from '../guide/ProgramDetail';
import { LoadErrorAlert } from '../relay/LoadErrorAlert';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import { startSearchState } from '../search/searchParams';
import { maxSiteSearchQuery, parseFindSearch } from '../search/siteSearch';
import { SiteSearchResults } from '../search/SiteSearchResults';
import type { findSiteSearchQuery } from './__generated__/findSiteSearchQuery.graphql';

export const Route = createFileRoute('/find')({
  validateSearch: parseFindSearch,
  component: FindPage,
});

// pageSize は、種類ごとに出す件数。
const pageSize = 10;

// FindPage は、ヘッダーの検索の結果の画面 (設計書 10.3)。番組、録画、ライブラリ、予約、ルールを、同じ語でまとめて探した結果を出す。
// 番組の詳細は、この画面の上に開く。
function FindPage() {
  const { t } = useTranslation();
  const navigate = Route.useNavigate();
  const { q, program } = Route.useSearch();
  const query = q?.trim() ?? '';
  // searchedAt は、最後に探し始めた時刻。同じ語で探し直したときも再取得するよう、fetchKey に使う。
  // 番組の詳細を開閉する遷移は時刻を持たないので、前の時刻を残し、再取得しない。
  // location は useSearch より先に変わるので、語が揃うまで待つ。待たないと、前の語でも再取得する。
  const start = useLocation({
    select: ({ search, state }) =>
      parseFindSearch(search).q === q ? state.searchStart : undefined,
  });
  const [searchedAt, setSearchedAt] = useState(start);
  if (start !== undefined && start !== searchedAt) {
    setSearchedAt(start);
  }
  useDocumentTitle(query === '' ? [t('search.site.title')] : [query, t('search.site.title')]);

  return (
    <Stack gap="md">
      <Title order={2}>{t('search.site.title')}</Title>
      {/* 語を変えたら、新しい語で探し直す。key で、URL の語が変わったときに入力を始め直す。 */}
      <FindInput
        key={query}
        initial={query}
        onSubmit={(next) =>
          void navigate({
            search: next === '' ? {} : { q: next },
            state: startSearchState(),
            // 同じ語で探し直したときは、「戻る」で同じ結果に戻らないよう、履歴に積まない。
            replace: next === query,
          })
        }
      />
      {query === '' ? (
        <Text size="sm" c="dimmed">
          {t('search.site.noQuery')}
        </Text>
      ) : (
        // 語を変えたときと、同じ語で探し直したときは、前の失敗を解いて読み直す。
        <ErrorBoundary
          resetKey={`${searchedAt ?? 0} ${query}`}
          fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}
        >
          <Suspense fallback={<PageLoader />}>
            <Results query={query} searchedAt={searchedAt} />
          </Suspense>
        </ErrorBoundary>
      )}
      <ProgramDetail
        programId={program}
        onClose={() => void navigate({ search: (prev) => ({ ...prev, program: undefined }) })}
      />
    </Stack>
  );
}

function FindInput({ initial, onSubmit }: { initial: string; onSubmit: (query: string) => void }) {
  const { t } = useTranslation();
  const [text, setText] = useState(initial);

  return (
    <form
      role="search"
      onSubmit={(event) => {
        event.preventDefault();
        onSubmit(text.trim());
      }}
    >
      <TextInput
        value={text}
        onChange={(event) => setText(event.currentTarget.value)}
        aria-label={t('search.headerLabel')}
        placeholder={t('search.headerPlaceholder')}
        leftSection={<Search size={16} aria-hidden />}
        maxLength={maxSiteSearchQuery}
        maw={480}
      />
    </form>
  );
}

function Results({ query, searchedAt }: { query: string; searchedAt: number | undefined }) {
  const data = useLazyLoadQuery<findSiteSearchQuery>(
    graphql`
      query findSiteSearchQuery($query: String!, $first: Int!) {
        siteSearch(query: $query) {
          ...SiteSearchResults_search @arguments(first: $first)
        }
        libraries {
          kind
        }
      }
    `,
    { query, first: pageSize },
    { fetchKey: searchedAt ?? 0, fetchPolicy: 'store-and-network' },
  );

  return <SiteSearchResults search={data.siteSearch} libraries={data.libraries} first={pageSize} />;
}
