import { Alert, Group, Loader, Text } from '@mantine/core';
import { Link } from '@tanstack/react-router';
import { FolderOpen } from 'lucide-react';
import { Suspense, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';

import { nameHighlights } from '../conditions/form';
import { ErrorBoundary, HighlightedText } from '../futon';
import { LoadErrorAlert } from '../relay/LoadErrorAlert';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import type { SiteSearchLibraryFilesQuery } from './__generated__/SiteSearchLibraryFilesQuery.graphql';
import { siteSearchKeywords } from './siteSearch';
import { Row, SectionView, type Section } from './SiteSearchSection';

type Props = {
  query: string;
  // first は、出す件数。
  first: number;
  compact: boolean;
  onNavigate?: (() => void) | undefined;
  // empty は、ライブラリにも一致するものがないときに出すもの。ほかの種類の結果があれば null。
  empty: ReactNode;
};

// SiteSearchLibraryFiles は、ヘッダーの検索の結果のうち、ライブラリのファイル (#2802)。
// ライブラリをたどるか Google Drive に問い合わせるので、ほかの種類と分けて読み、探している間と失敗したときは、この種類の所にだけ示す。
export function SiteSearchLibraryFiles(props: Props) {
  const { t } = useTranslation();
  const { query, compact } = props;
  const placeholder = { ...emptySection, title: t('search.site.libraryFiles') };

  return (
    <ErrorBoundary
      resetKey={query}
      fallback={(error, retry) => (
        <SectionView section={placeholder} compact={compact}>
          {compact ? (
            <Text role="alert" size="sm" c="dimmed" px="xs">
              {t('search.loadError')}
            </Text>
          ) : (
            <LoadErrorAlert error={error} retry={retry} />
          )}
        </SectionView>
      )}
    >
      {/* 語を変えたら、key で読み込み中の表示に戻す。戻さないと、ライブラリを探し終えるまで、ほかの種類の新しい結果も出ない。 */}
      <Suspense
        key={query}
        fallback={
          <SectionView section={placeholder} compact={compact}>
            <Group gap="xs" px={compact ? 'xs' : 0}>
              <Loader size={14} aria-hidden />
              <Text size="sm" c="dimmed">
                {t('search.site.searchingLibraries')}
              </Text>
            </Group>
          </SectionView>
        }
      >
        <Files {...props} />
      </Suspense>
    </ErrorBoundary>
  );
}

const emptySection: Omit<Section, 'title'> = {
  key: 'libraryFiles',
  icon: FolderOpen,
  count: null,
  more: false,
  // ライブラリの画面は 1 つのライブラリの中を探すので、すべてのライブラリの結果を開くリンクはない。
  all: null,
  rows: [],
};

function Files({ query, first, compact, onNavigate, empty }: Props) {
  const { t } = useTranslation();
  const data = useLazyLoadQuery<SiteSearchLibraryFilesQuery>(
    graphql`
      query SiteSearchLibraryFilesQuery($query: String!, $first: Int!) {
        siteSearch(query: $query) {
          libraryFiles(first: $first) {
            hits {
              library {
                name
              }
              entry {
                name
                path
              }
              folderNames
            }
            hasMore
            incompleteLibraries
          }
        }
      }
    `,
    { query, first },
    // ほかの種類と違い、同じ語で探し直しても再取得しない。tenban は検索の結果をキャッシュせず、
    // 探すたびにライブラリをたどるか Google Drive に問い合わせるためである。
    { fetchPolicy: 'store-or-network' },
  );
  const { hits, hasMore, incompleteLibraries } = data.siteSearch.libraryFiles;
  if (hits.length === 0 && incompleteLibraries.length === 0) {
    return empty;
  }
  const highlights = nameHighlights(siteSearchKeywords(query));
  const section: Section = {
    ...emptySection,
    title: t('search.site.libraryFiles'),
    count: hits.length,
    more: hasMore,
    rows: hits.map(({ library, entry, folderNames }) => (
      <Row
        key={`${library.name}/${entry.path}`}
        link={(props) => (
          <Link
            {...props}
            to="/play/library"
            search={{ library: library.name, path: entry.path }}
            onClick={onNavigate}
          />
        )}
        title={<HighlightedText text={entry.name} keywords={highlights} />}
        meta={
          // 同じ名前のファイルを見分けられるよう、あるフォルダを添える。
          <Text size="xs" c="dimmed" truncate>
            {[library.name, ...folderNames].join(' / ')}
          </Text>
        }
        badges={null}
      />
    )),
  };

  return (
    <SectionView section={section} compact={compact}>
      {incompleteLibraries.length > 0 && (
        <Incomplete names={incompleteLibraries} compact={compact} />
      )}
    </SectionView>
  );
}

// Incomplete は、最後まで探せなかったライブラリの名前を示す。
function Incomplete({ names, compact }: { names: readonly string[]; compact: boolean }) {
  const { t } = useTranslation();
  const text = t('search.site.incompleteLibraries', { libraries: names.join('、') });

  return compact ? (
    <Text size="xs" c="dimmed" px="xs">
      {text}
    </Text>
  ) : (
    <Alert color="amber" variant="light" mt="xs">
      {text}
    </Alert>
  );
}
