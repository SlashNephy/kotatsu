import {
  ActionIcon,
  Anchor,
  Divider,
  Loader,
  Popover,
  Text,
  TextInput,
  Tooltip,
} from '@mantine/core';
import { Link, useNavigate } from '@tanstack/react-router';
import { Search } from 'lucide-react';
import { Suspense, useDeferredValue, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';

import { ErrorBoundary, useComposing } from '../futon';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import type { HeaderSearchQuery } from './__generated__/HeaderSearchQuery.graphql';
import { startSearchState } from './searchParams';
import { maxSiteSearchQuery } from './siteSearch';
import { SiteSearchResults } from './SiteSearchResults';

// debounceMs は、入力が止まってから探すまでの時間。打つたびに問い合わせないようにする。
const debounceMs = 300;
// previewSize は、ポップオーバーに出す、種類ごとの件数。
const previewSize = 3;

// HeaderSearch は、ヘッダーに出す検索の入力欄 (#1627、設計書 10.3)。
// 場所を取らないよう虫眼鏡のアイコンにし、押すと入力欄をポップオーバーで出す。打つと、番組、録画、ライブラリ、予約、ルールを同じ語で探し、
// 種類ごとに数件をポップオーバーに出す。Enter で、すべての結果を出す検索の結果の画面 (/find) へ移る。
// 何も打たずに Enter を押したら、条件を入れずに番組検索の画面を開く。
// 通知のベル (NotificationBell) と同じく、名前はツールチップと読み上げで補う。
export function HeaderSearch() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [opened, setOpened] = useState(false);
  const [text, setText] = useState('');
  // query は、入力が止まってから探す語。日本語入力で変換している途中の文字では探さない。
  const [query, setQuery] = useState('');
  const composing = useComposing();
  useEffect(() => {
    if (composing) {
      return undefined;
    }
    const timer = setTimeout(() => setQuery(text.trim()), debounceMs);

    return () => clearTimeout(timer);
  }, [text, composing]);
  // 探している間は、前の語の結果を出したままにする。
  const deferred = useDeferredValue(query);

  const close = () => {
    setOpened(false);
    setText('');
    setQuery('');
  };

  const submit = () => {
    const keyword = text.trim();
    close();
    if (keyword === '') {
      // 何も打たなければ、これまでと同じく、条件を入れずに番組検索の画面を開く。
      void navigate({ to: '/search', state: startSearchState(), search: {} });

      return;
    }
    void navigate({ to: '/find', state: startSearchState(), search: { q: keyword } });
  };

  return (
    <Popover
      opened={opened}
      onChange={(value) => (value ? setOpened(true) : close())}
      position="bottom-end"
      width="min(480px, calc(100vw - 32px))"
      shadow="md"
      withinPortal
      trapFocus
    >
      <Tooltip label={t('search.site.title')} disabled={opened}>
        <Popover.Target>
          <ActionIcon
            variant="subtle"
            color="gray"
            size="lg"
            aria-label={t('search.site.title')}
            onClick={() => (opened ? close() : setOpened(true))}
          >
            <Search size={20} aria-hidden />
          </ActionIcon>
        </Popover.Target>
      </Tooltip>
      <Popover.Dropdown p="xs">
        <form
          role="search"
          onSubmit={(event) => {
            event.preventDefault();
            submit();
          }}
        >
          <TextInput
            value={text}
            onChange={(event) => setText(event.currentTarget.value)}
            placeholder={t('search.headerPlaceholder')}
            aria-label={t('search.headerLabel')}
            leftSection={<Search size={16} aria-hidden />}
            rightSection={
              deferred !== query || (query !== text.trim() && !composing) ? (
                <Loader size={14} aria-label={t('search.statusSearching')} />
              ) : null
            }
            maxLength={maxSiteSearchQuery}
            data-autofocus
          />
        </form>
        {deferred !== '' && (
          <div
            style={{
              maxHeight: 'min(60vh, 480px)',
              overflowY: 'auto',
              overscrollBehavior: 'contain',
              marginTop: 'var(--mantine-spacing-xs)',
              opacity: deferred === query ? 1 : 0.6,
            }}
          >
            {/* 語を変えたら、前の語の失敗を解き、新しい語で探し直す。 */}
            <ErrorBoundary
              resetKey={deferred}
              fallback={() => (
                <Text size="sm" c="dimmed" px="xs" py="sm">
                  {t('search.loadError')}
                </Text>
              )}
            >
              <Suspense
                fallback={
                  <Text size="sm" c="dimmed" px="xs" py="sm">
                    {t('search.statusSearching')}
                  </Text>
                }
              >
                <Preview query={deferred} onNavigate={close} />
              </Suspense>
            </ErrorBoundary>
            <Divider my="xs" />
            <Anchor
              size="sm"
              px="xs"
              renderRoot={(props) => (
                <Link
                  {...props}
                  to="/find"
                  state={startSearchState()}
                  search={{ q: deferred }}
                  onClick={close}
                />
              )}
            >
              {t('search.site.showAll', { query: deferred })}
            </Anchor>
          </div>
        )}
      </Popover.Dropdown>
    </Popover>
  );
}

function Preview({ query, onNavigate }: { query: string; onNavigate: () => void }) {
  const data = useLazyLoadQuery<HeaderSearchQuery>(
    graphql`
      query HeaderSearchQuery($query: String!, $first: Int!) {
        siteSearch(query: $query) {
          ...SiteSearchResults_search @arguments(first: $first)
        }
        libraries {
          kind
        }
      }
    `,
    { query, first: previewSize },
    // 同じ語で探し直したときは、前の結果を出したまま再取得する。
    { fetchPolicy: 'store-and-network' },
  );

  return (
    <SiteSearchResults
      search={data.siteSearch}
      libraries={data.libraries}
      first={previewSize}
      compact
      onNavigate={onNavigate}
    />
  );
}
