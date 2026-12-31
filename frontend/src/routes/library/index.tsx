import {
  Alert,
  Anchor,
  Breadcrumbs,
  Button,
  Card,
  CloseButton,
  Group,
  Stack,
  Table,
  Text,
  TextInput,
} from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { Cloud, FileVideo, Folder, FolderOpen, HardDrive, Search } from 'lucide-react';
import { Suspense, useRef, useState, type FormEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';

import {
  EmptyState,
  ErrorBoundary,
  PageLoader,
  formatBytes,
  useDocumentTitle,
  zonedFormat,
  DataTable,
  PageTitle,
} from '../../futon';
import rowLink from '../../futon/rowLink.module.css';
import { graphQLErrorDetails } from '../../relay/environment';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';
import { LoadErrorAlert } from '../../relay/LoadErrorAlert';
import {
  breadcrumbs,
  parentPath,
  parseLibrarySearch,
  type LibrarySearch,
} from '../../library/library';
import type { libraryListQuery } from './__generated__/libraryListQuery.graphql';
import type { libraryDirectoryQuery } from './__generated__/libraryDirectoryQuery.graphql';
import type { librarySearchQuery } from './__generated__/librarySearchQuery.graphql';

export const Route = createFileRoute('/library/')({
  validateSearch: parseLibrarySearch,
  component: LibraryPage,
});

const modifiedFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// LibraryPage は、録画として登録していない TS を、ライブラリのフォルダをたどって選ぶファイラー (設計書 5.8、#1734)。
// ライブラリを選んでいなければ、ライブラリの一覧を出す。ファイルを選ぶと、再生の画面へ移る。
function LibraryPage() {
  const { t } = useTranslation();
  const { library, path = '', q } = Route.useSearch();
  useDocumentTitle([t('library.title')]);

  return (
    <Stack gap="md">
      <PageTitle>{t('library.title')}</PageTitle>
      <ErrorBoundary
        resetKey={`${library ?? ''}:${path}:${q ?? ''}`}
        fallback={(error, retry) => {
          const code = graphQLErrorDetails(error).code;
          // 見つからない場所と、場所や検索の語の誤りは、読み直しても通らないので、再試行を置かない (#2555)。
          if (code === 'NOT_FOUND' || code === 'BAD_USER_INPUT') {
            return (
              <Alert color="amber" role="alert">
                {code === 'NOT_FOUND' ? t('library.notFound') : t('library.badRequest')}
              </Alert>
            );
          }

          return (
            <LoadErrorAlert
              error={error}
              retry={retry}
              message={code === 'CONFLICT' ? t('library.busy') : t('library.error')}
            />
          );
        }}
      >
        <Suspense fallback={<PageLoader />}>
          {library === undefined ? (
            <LibraryList />
          ) : (
            <Directory library={library} path={path} q={q} />
          )}
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

// FolderLink は、ファイラーで、ライブラリ library のディレクトリ path (根元は空) を開くリンク。library がなければ、ライブラリの一覧を開く。
// className は、一覧の行全体を押せるようにするときに渡す。
function FolderLink({
  library,
  path,
  className,
  children,
}: {
  library: string | undefined;
  path: string;
  className?: string;
  children: ReactNode;
}) {
  const search: LibrarySearch =
    library === undefined ? {} : { library, ...(path === '' ? {} : { path }) };

  return (
    <Anchor
      size="sm"
      className={className}
      style={{ wordBreak: 'break-all' }}
      renderRoot={(props) => <Link {...props} to="/library" search={search} />}
    >
      {children}
    </Anchor>
  );
}

// useLibraryKindLabel は、ライブラリの種類から、表示名を返す関数を返す。
function useLibraryKindLabel() {
  const { t } = useTranslation();

  return (kind: string) => {
    switch (kind) {
      case 'POOL':
        return t('library.kind.pool');
      case 'GOOGLE_DRIVE':
        return t('library.kind.googleDrive');
      default:
        return t('library.kind.folder');
    }
  };
}

// LibraryList は、ライブラリの一覧。
function LibraryList() {
  const { t } = useTranslation();
  const { libraries } = useLazyLoadQuery<libraryListQuery>(
    graphql`
      query libraryListQuery {
        libraries {
          name
          kind
        }
      }
    `,
    {},
  );
  const kindLabel = useLibraryKindLabel();
  if (libraries.length === 0) {
    return <EmptyState icon={HardDrive} title={t('library.empty')} hint={t('library.emptyHint')} />;
  }

  return (
    <Stack gap="xs">
      {libraries.map((library) => (
        <Card
          key={library.name}
          withBorder
          padding="sm"
          renderRoot={(props) => (
            <Link {...props} to="/library" search={{ library: library.name }} />
          )}
        >
          <Group gap="sm" wrap="nowrap">
            {library.kind === 'GOOGLE_DRIVE' ? (
              <Cloud size={18} aria-hidden style={{ flexShrink: 0 }} />
            ) : (
              <HardDrive size={18} aria-hidden style={{ flexShrink: 0 }} />
            )}
            <Stack gap={0} miw={0}>
              <Text fw={700} style={{ wordBreak: 'break-all' }}>
                {library.name}
              </Text>
              <Text size="xs" c="dimmed">
                {kindLabel(library.kind)}
              </Text>
            </Stack>
          </Group>
        </Card>
      ))}
    </Stack>
  );
}

// Directory は、ライブラリ library のディレクトリ path の内容。ディレクトリと、再生できるファイルだけを出す。
function Directory({ library, path, q }: { library: string; path: string; q: string | undefined }) {
  const { t } = useTranslation();
  const { libraryDirectory: directory } = useLazyLoadQuery<libraryDirectoryQuery>(
    graphql`
      query libraryDirectoryQuery($library: String!, $path: String!) {
        libraryDirectory(library: $library, path: $path) {
          path
          names
          entries {
            name
            path
            directory
            size
            modifiedAt
          }
        }
      }
    `,
    { library, path },
    { fetchPolicy: 'store-and-network' },
  );
  const crumbs = breadcrumbs(library, directory.path, directory.names);

  return (
    <Stack gap="sm">
      <Breadcrumbs separatorMargin={4}>
        <FolderLink library={undefined} path="">
          {t('library.all')}
        </FolderLink>
        {crumbs.map((crumb, i) =>
          i === crumbs.length - 1 ? (
            <Text key={crumb.path} size="sm" fw={700}>
              {crumb.name}
            </Text>
          ) : (
            <FolderLink key={crumb.path} library={library} path={crumb.path}>
              {crumb.name}
            </FolderLink>
          ),
        )}
      </Breadcrumbs>
      {/* 検索語を key に含めると、検索するたびに入力を作り直し、フォーカスが外れる (#2549)。 */}
      <SearchBox
        key={`${library}:${directory.path}`}
        library={library}
        path={directory.path}
        q={q}
      />
      {q !== undefined ? (
        <Suspense fallback={<PageLoader />}>
          <SearchResults library={library} path={directory.path} q={q} />
        </Suspense>
      ) : directory.entries.length === 0 ? (
        <EmptyState
          icon={FolderOpen}
          title={t('library.emptyDirectory')}
          hint={t('library.emptyDirectoryHint')}
        />
      ) : (
        <Table.ScrollContainer minWidth={0}>
          <DataTable highlightOnHover verticalSpacing="xs">
            <Table.Thead>
              <Table.Tr>
                <Table.Th>{t('library.name')}</Table.Th>
                <Table.Th ta="right" visibleFrom="xs">
                  {t('library.size')}
                </Table.Th>
                <Table.Th visibleFrom="sm">{t('library.modifiedAt')}</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {directory.path !== '' && (
                <Table.Tr className={rowLink.row}>
                  <Table.Td colSpan={3}>
                    <FolderLink
                      library={library}
                      path={parentPath(directory.path)}
                      className={rowLink.link}
                    >
                      {t('library.up')}
                    </FolderLink>
                  </Table.Td>
                </Table.Tr>
              )}
              {directory.entries.map((entry) => (
                <Table.Tr key={entry.path} className={rowLink.row}>
                  <Table.Td>
                    <Group gap={6} wrap="nowrap">
                      {entry.directory ? (
                        <Folder size={16} aria-hidden />
                      ) : (
                        <FileVideo size={16} aria-hidden />
                      )}
                      {entry.directory ? (
                        <FolderLink library={library} path={entry.path} className={rowLink.link}>
                          {entry.name}
                        </FolderLink>
                      ) : (
                        <Anchor
                          size="sm"
                          className={rowLink.link}
                          style={{ wordBreak: 'break-all' }}
                          renderRoot={(props) => (
                            <Link
                              {...props}
                              to="/play/library"
                              search={{ library, path: entry.path }}
                            />
                          )}
                        >
                          {entry.name}
                        </Anchor>
                      )}
                    </Group>
                    {/* 狭い画面では、大きさと日時を名前の下に出す。 */}
                    {!entry.directory && (
                      <Text size="xs" c="dimmed" hiddenFrom="sm">
                        {formatBytes(Number(entry.size))} ·{' '}
                        {modifiedFormat.format(new Date(entry.modifiedAt))}
                      </Text>
                    )}
                  </Table.Td>
                  <Table.Td ta="right" visibleFrom="xs" style={{ whiteSpace: 'nowrap' }}>
                    {entry.directory ? '' : formatBytes(Number(entry.size))}
                  </Table.Td>
                  <Table.Td visibleFrom="sm" style={{ whiteSpace: 'nowrap' }}>
                    {modifiedFormat.format(new Date(entry.modifiedAt))}
                  </Table.Td>
                </Table.Tr>
              ))}
            </Table.Tbody>
          </DataTable>
        </Table.ScrollContainer>
      )}
    </Stack>
  );
}

// SearchBox は、今のディレクトリの下を、名前で探す欄 (#1902)。探す語は URL のクエリ (q) に置き、戻ると前の結果に戻れるようにする。
function SearchBox({ library, path, q }: { library: string; path: string; q: string | undefined }) {
  const { t } = useTranslation();
  const navigate = Route.useNavigate();
  const [text, setText] = useState(q ?? '');
  // 戻る・進むで URL の検索語が変わったら、入力もそれに合わせる。
  const [shownQ, setShownQ] = useState(q);
  if (q !== shownQ) {
    setShownQ(q);
    setText(q ?? '');
  }
  const input = useRef<HTMLInputElement | null>(null);
  const go = (next: string | undefined) => {
    const search: LibrarySearch = {
      library,
      ...(path === '' ? {} : { path }),
      ...(next === undefined ? {} : { q: next }),
    };
    void navigate({ to: '/library', search });
  };

  return (
    <form
      role="search"
      onSubmit={(event: FormEvent) => {
        event.preventDefault();
        const trimmed = text.trim();
        go(trimmed === '' ? undefined : trimmed);
      }}
    >
      <Group gap="xs" wrap="nowrap">
        <TextInput
          size="sm"
          style={{ flex: 1 }}
          leftSection={<Search size={14} aria-hidden />}
          placeholder={t('library.search.placeholder')}
          ref={input}
          aria-label={t('library.search.label')}
          value={text}
          maxLength={100}
          onChange={(event) => setText(event.currentTarget.value)}
          rightSection={
            q !== undefined && (
              <CloseButton
                size="sm"
                aria-label={t('library.search.clear')}
                onClick={() => {
                  go(undefined);
                  // 押した × は消えるので、フォーカスを検索の入力へ移す (#2549)。
                  input.current?.focus();
                }}
              />
            )
          }
        />
        <Button type="submit" size="sm" variant="default">
          {t('library.search.submit')}
        </Button>
      </Group>
    </form>
  );
}

// SearchResults は、ディレクトリ path の下で、名前に q を含む再生できるファイル (#1902)。
function SearchResults({ library, path, q }: { library: string; path: string; q: string }) {
  const { t } = useTranslation();
  const { librarySearch: result } = useLazyLoadQuery<librarySearchQuery>(
    graphql`
      query librarySearchQuery($library: String!, $path: String!, $query: String!) {
        librarySearch(library: $library, path: $path, query: $query) {
          truncated
          hits {
            folderNames
            entry {
              name
              path
              size
              modifiedAt
            }
          }
        }
      }
    `,
    { library, path, query: q },
    { fetchPolicy: 'store-and-network' },
  );
  if (result.hits.length === 0) {
    return (
      <EmptyState
        icon={Search}
        title={t('library.search.empty', { query: q })}
        hint={t('library.search.emptyHint')}
      />
    );
  }

  return (
    <Stack gap="xs">
      <Text size="sm" c="dimmed">
        {t('library.search.count', { query: q, count: result.hits.length })}
      </Text>
      {result.truncated && (
        <Alert color="amber" variant="light">
          {t('library.search.truncated')}
        </Alert>
      )}
      <Table.ScrollContainer minWidth={0}>
        <DataTable highlightOnHover verticalSpacing="xs">
          <Table.Thead>
            <Table.Tr>
              <Table.Th>{t('library.name')}</Table.Th>
              <Table.Th ta="right" visibleFrom="xs">
                {t('library.size')}
              </Table.Th>
              <Table.Th visibleFrom="sm">{t('library.modifiedAt')}</Table.Th>
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {result.hits.map(({ entry, folderNames }) => (
              <Table.Tr key={entry.path} className={rowLink.row}>
                <Table.Td>
                  <Group gap={6} wrap="nowrap">
                    <FileVideo size={16} aria-hidden />
                    <Anchor
                      size="sm"
                      className={rowLink.link}
                      style={{ wordBreak: 'break-all' }}
                      renderRoot={(props) => (
                        <Link
                          {...props}
                          to="/play/library"
                          search={{ library, path: entry.path }}
                        />
                      )}
                    >
                      {entry.name}
                    </Anchor>
                  </Group>
                  {/* 同じ名前のファイルを見分けられるよう、あるフォルダを添える。 */}
                  <Text size="xs" c="dimmed" style={{ wordBreak: 'break-all' }}>
                    {[library, ...folderNames].join(' / ')}
                  </Text>
                </Table.Td>
                <Table.Td ta="right" visibleFrom="xs" style={{ whiteSpace: 'nowrap' }}>
                  {formatBytes(Number(entry.size))}
                </Table.Td>
                <Table.Td visibleFrom="sm" style={{ whiteSpace: 'nowrap' }}>
                  {modifiedFormat.format(new Date(entry.modifiedAt))}
                </Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </DataTable>
      </Table.ScrollContainer>
    </Stack>
  );
}
