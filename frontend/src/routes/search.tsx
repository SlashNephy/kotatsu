import {
  Alert,
  Button,
  Card,
  Group,
  Loader,
  Stack,
  Switch,
  Text,
  Title,
  VisuallyHidden,
} from '@mantine/core';
import { createFileRoute, useLocation, useRouter } from '@tanstack/react-router';
import { History, ListPlus, SearchX } from 'lucide-react';
import { Suspense, useEffect, useEffectEvent, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';
import { DraftNumberInput } from '../futon/DraftNumberInput';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';

import { ConditionsFields } from '../conditions/ConditionsFields';
import {
  hasConditions,
  keywordErrorsOf,
  toConditionsInput,
  type ConditionsForm,
  nameHighlights,
} from '../conditions/form';
import { conditionsSearch } from '../conditions/urlSearch';
import {
  archiveParam,
  defaultArchiveDays,
  formFromSearch,
  parseProgramSearch,
  type ProgramSearchSearch,
} from '../search/searchParams';
import { ProgramList } from '../conditions/ProgramList';
import {
  EmptyState,
  ErrorBoundary,
  PageLoader,
  useComposing,
  useDocumentTitle,
  useEntryState,
} from '../futon';
import { ProgramDetail } from '../guide/ProgramDetail';
import { graphQLErrorDetails, type InvalidKeyword } from '../relay/environment';
import { LoadErrorAlert } from '../relay/LoadErrorAlert';
import type {
  searchProgramsQuery,
  searchProgramsQuery$data,
} from './__generated__/searchProgramsQuery.graphql';
import type { searchViewerQuery } from './__generated__/searchViewerQuery.graphql';
import classes from './search.module.css';

export const Route = createFileRoute('/search')({
  validateSearch: parseProgramSearch,
  component: SearchPage,
});

const day = 24 * 60 * 60_000;
// pageSize は、1 回に取る件数。
const pageSize = 50;
// debounceMs は、入力が止まってから検索するまでの時間。打つたびに問い合わせないようにする。
const debounceMs = 400;

const query = graphql`
  query searchProgramsQuery(
    $conditions: ProgramConditionsInput!
    $archive: ArchiveRangeInput
    $first: Int!
    $after: String
  ) {
    searchPrograms(conditions: $conditions, archive: $archive, first: $first, after: $after) {
      edges {
        node {
          id
          name
          startAt
          archived
          service {
            name
            logoUrl
          }
        }
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
`;

type Result = searchProgramsQuery$data['searchPrograms']['edges'][number]['node'];

// Page は、表示している検索の結果。続きは、同じ条件と、その条件で得たカーソルで読む。
type Page = {
  // key は、検索した条件と過去の放送の日数。
  key: string;
  variables: searchProgramsQuery['variables'];
  results: Result[];
  // next は、続きのカーソル。続きがなければ null。
  next: string | null;
};

// searchKey は、検索の条件と過去の放送の日数を、検索し直すかを決める文字列にする。条件の内容が変わったときだけ変わる。
function searchKey(conditions: ConditionsForm, includeArchive: boolean, archiveDays: number) {
  return JSON.stringify({
    conditions: toConditionsInput(conditions),
    archiveDays: includeArchive ? archiveParam(archiveDays) : null,
  });
}

// SearchPage は、番組を検索する画面 (設計書 10.3)。過去の放送も検索でき、検索の条件からルールを作れる。
// 条件の入力欄は、ルールの画面と同じものを使い、左に条件、右に結果を並べる。
function SearchPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('search.title')]);

  return (
    <Stack gap="sm" className={classes.page}>
      <Title order={2}>{t('search.title')}</Title>
      <ErrorBoundary fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}>
        <Suspense fallback={<PageLoader />}>
          <Search />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

function Search() {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  const navigate = Route.useNavigate();
  const urlSearch = Route.useSearch();
  const viewer = useLazyLoadQuery<searchViewerQuery>(
    graphql`
      query searchViewerQuery {
        viewer {
          role
        }
        channelTypes {
          type
          displayName
          hasServices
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
      }
    `,
    {},
  );
  // 条件は、URL のクエリから始める。打っている途中の行も残すよう、入力は手元に持ち、入力が止まったら URL を置き換える。
  const [conditions, setConditions] = useState<ConditionsForm>(() =>
    formFromSearch(urlSearch.conditions),
  );
  const [includeArchive, setIncludeArchive] = useState(urlSearch.archive !== undefined);
  const [archiveDays, setArchiveDays] = useState(urlSearch.archive ?? defaultArchiveDays);
  // formSearch は、いまの入力を、URL のクエリに載せる形にしたもの。
  const formConditions = conditionsSearch(conditions);
  const formSearch: ProgramSearchSearch = {
    ...(Object.keys(formConditions).length > 0 ? { conditions: formConditions } : {}),
    ...(includeArchive ? { archive: archiveParam(archiveDays) } : {}),
  };
  const formKey = JSON.stringify(formSearch);
  const urlKey = JSON.stringify({ conditions: urlSearch.conditions, archive: urlSearch.archive });
  // page は、ほかの画面から戻ったときも、読んだ続きまで同じ結果を出すよう、履歴の項目に残す (#2146)。
  const [page, setPage] = useEntryState<Page | null>('page', null);
  // loading は、読み込み中の操作。新しい検索と、続きの読み込みで、表示を分ける。
  const [loading, setLoading] = useState<'search' | 'more' | null>(null);
  // error は、失敗した読み込みの条件 (key) と種類。失敗を出すのは、今の条件の失敗のときだけにする。
  // 打ち直した後や、前の条件に戻した後に、前の条件の失敗を今の条件の失敗として出さないためである (#2554)。
  // badInput は、条件の誤り (正規表現の誤りなど) かどうか。条件の誤りは、同じ条件で送り直しても通らないので、再試行を置かない (#2555)。
  const [error, setError] = useState<{
    key: string;
    kind: 'search' | 'more';
    badInput: boolean;
    // invalidKeywords は、tenban が返した、誤っているキーワードの行 (#2545)。
    invalidKeywords: InvalidKeyword[];
    cause: Error;
  } | null>(null);
  // request は、最後に始めた読み込みの番号。古い読み込みの応答は破棄する。
  const request = useRef(0);
  const enabled = hasConditions(conditions);
  // 日本語入力で変換している途中の文字では、検索も URL の置き換えもしない。確定してから、入力が止まるのを待って検索する (#2564)。
  const composing = useComposing();
  // scheduledKey は、入力が止まるのを待って検索した条件。変換を終えても条件が変わっていなければ、検索し直さない。
  // 検索し直すと、読み込んだ続きが消えてしまう。
  const scheduledKey = useRef<string | null>(null);
  // 条件の内容が変わったときだけ検索し直す。
  const key = searchKey(conditions, includeArchive, archiveDays);
  // restoredKey は、開いたときや戻ったときに、履歴の項目に残した結果の条件。今の条件と同じなら、検索を飛ばし、
  // 残した結果とスクロールの位置をそのまま出す。条件を変えたら、もう使わない。
  const restoredKey = useRef(page !== null && page.key === key ? key : null);
  // ヘッダーの検索 (#1627) や番組の詳細から探し直したときなど、この画面の外から移ってきたら、入力を URL の条件で始め直す。
  // 同じ条件で探し直したときも始め直すよう、条件ではなく履歴の項目が変わったかで決める。
  // この画面が入力から書き換えた項目では、入力を残す。URL を書き換える間に打った語を、書き換える前の条件に戻さない。
  // ただし、「戻る」と「進む」で移った項目では、この画面が書き換えた項目でも、その項目の URL の条件で始め直す (#2342)。
  const entry = useLocation({ select: (location) => location.state.__TSR_key });
  const ownEntry = useLocation({ select: (location) => location.state.searchSync === true });
  // 履歴の項目の key と同じ時に変わるよう、条件も location から読む (Route.useSearch は、key より後に変わる)。
  const entrySearch = useLocation({ select: (location) => location.search });
  // load は、variables で検索し、previous の後ろに足す。新しい検索では、previous を空にする。
  // 失敗したときは、表示している結果とカーソルの組を変えないので、続きを別の条件で読むことはない。
  const load = async (
    pageKey: string,
    variables: searchProgramsQuery['variables'],
    previous: Result[],
    kind: 'search' | 'more',
  ) => {
    const id = ++request.current;
    setLoading(kind);
    setError(null);
    try {
      const data = await fetchQuery<searchProgramsQuery>(environment, query, variables, {
        fetchPolicy: 'network-only',
      }).toPromise();
      if (id !== request.current) {
        return;
      }
      const result = data?.searchPrograms;
      if (result === undefined) {
        throw new Error('no data');
      }
      setPage({
        key: pageKey,
        variables,
        results: [...previous, ...result.edges.map((edge) => edge.node)],
        next: result.pageInfo.hasNextPage ? (result.pageInfo.endCursor ?? null) : null,
      });
    } catch (caught) {
      if (id === request.current) {
        const details = graphQLErrorDetails(caught);
        setError({
          key: pageKey,
          kind,
          badInput: details.code === 'BAD_USER_INPUT',
          invalidKeywords: details.invalidKeywords,
          cause: caught instanceof Error ? caught : new Error(String(caught)),
        });
      }
    } finally {
      if (id === request.current) {
        setLoading(null);
      }
    }
  };

  // searchNow は、いまの条件で、新しく検索する。失敗の後の「再試行」からも、同じ条件で 1 回送り直すのに使う (#2555)。
  const searchNow = () => {
    const now = Date.now();
    void load(
      key,
      {
        conditions: toConditionsInput(conditions),
        archive: includeArchive
          ? {
              from: new Date(now - archiveParam(archiveDays) * day).toISOString(),
              to: new Date(now).toISOString(),
            }
          : null,
        first: pageSize,
        after: null,
      },
      [],
      'search',
    );
  };

  // search は、いまの条件で、新しく検索する。過去の放送の期間は、検索するときの時刻から決める。
  const search = useEffectEvent(() => {
    // 入力が止まるのを待つ間に、同じ条件の結果を残した項目へ戻ったら、残した結果をそのまま出す。
    if (restoredKey.current === key) {
      return;
    }
    searchNow();
  });

  // traversed は、「戻る」や「進む」で最後に移った先の、履歴の項目の key。
  // 履歴が移動を通知するのは、画面が新しい項目を描くより前なので、restart はこの値で移り方を見分けられる。
  const router = useRouter();
  const traversed = useRef<string | undefined>(undefined);
  useEffect(
    () =>
      router.history.subscribe(({ location, action }) => {
        if (action.type !== 'PUSH' && action.type !== 'REPLACE') {
          traversed.current = location.state.__TSR_key;
        }
      }),
    [router],
  );
  const restart = useEffectEvent(() => {
    const traversal = traversed.current !== undefined && traversed.current === entry;
    if (!ownEntry || traversal) {
      const next = parseProgramSearch(entrySearch);
      const nextConditions = formFromSearch(next.conditions);
      const nextKey = searchKey(
        nextConditions,
        next.archive !== undefined,
        next.archive ?? defaultArchiveDays,
      );
      if (traversal) {
        // 戻る前に始めた読み込みの応答は、戻った項目に出さず破棄する。
        request.current++;
        // 戻る前に検索した条件をもう一度入力したときも、検索し直す。
        scheduledKey.current = null;
        setLoading(null);
        setError(null);
        if (page !== null && page.key === nextKey) {
          // 戻った項目に、同じ条件の結果が残っていれば、検索し直さず、読んだ続きまでそのまま出す (#2146)。
          // 入力し直して同じ条件に戻ったときも、読んだ続きを残す。
          restoredKey.current = nextKey;
          scheduledKey.current = nextKey;
        } else if (nextKey === key && hasConditions(nextConditions)) {
          // 条件が変わらないと、条件を見て検索する effect は走らないので、ここで検索し直す。
          scheduledKey.current = nextKey;
          search();
        }
      }
      setConditions(nextConditions);
      setIncludeArchive(next.archive !== undefined);
      setArchiveDays(next.archive ?? defaultArchiveDays);
    }
  });
  const firstEntry = useRef(entry);
  useEffect(() => {
    // 開いたときは、入力を URL から作ったので、始め直さない。
    if (entry !== firstEntry.current) {
      firstEntry.current = undefined;
      restart();
    }
  }, [entry]);

  // clearResults は、条件を消したときに、読み込み中の検索を破棄し、結果と読み込み中と失敗の表示を消す。
  // effect の依存に入れずに最新の set を呼ぶ (#2626)。
  const clearResults = useEffectEvent(() => {
    request.current++;
    scheduledKey.current = null;
    setPage(null);
    setLoading(null);
    setError(null);
  });

  // 条件を変えたら、入力が止まるのを待ってから検索する。条件を消したら、結果と読み込み中の表示を消す。
  useEffect(() => {
    if (!enabled || restoredKey.current !== key) {
      restoredKey.current = null;
    }
    if (restoredKey.current === key) {
      return;
    }
    if (!enabled) {
      // oxlint-disable-next-line react/set-state-in-effect -- 待っている検索のタイマーと読み込みを止めるのと一緒に、表示を消すため (#2626)
      clearResults();

      return;
    }
    if (composing || scheduledKey.current === key) {
      return;
    }
    const timer = setTimeout(() => {
      scheduledKey.current = key;
      search();
    }, debounceMs);

    return () => clearTimeout(timer);
  }, [key, enabled, composing]);

  // syncUrl は、いまの入力で URL のクエリを置き換える。履歴は積まない。開いている番組の詳細は残す。
  const syncUrl = useEffectEvent(() => {
    if (formKey !== urlKey) {
      void navigate({
        replace: true,
        search: (prev) => ({
          ...formSearch,
          ...(prev.program === undefined ? {} : { program: prev.program }),
        }),
        state: { searchSync: true },
      });
    }
  });
  // 打つたびに URL を置き換えないよう、入力が止まるのを待つ。
  useEffect(() => {
    if (composing) {
      return;
    }
    const timer = setTimeout(syncUrl, debounceMs);

    return () => clearTimeout(timer);
  }, [formKey, composing]);

  // createRule は、いまの条件を引き継いで、ルールの作成画面を開く。ルールの名前は、最初のキーワードにしておく。
  const createRule = () =>
    void navigate({
      to: '/rules/$ruleId',
      params: { ruleId: 'new' },
      state: { ruleConditions: conditions },
    });
  const canCreateRule = viewer.viewer.role !== 'VIEWER';

  // stale は、出している結果が今の条件ではなく前の条件のものかどうか (#2554)。新しい検索の途中と、失敗した後に起きる。
  const stale = page !== null && page.key !== key;
  // currentError は、今の条件の読み込みが失敗したかどうか。
  const currentError = error !== null && error.key === key;
  // keywordErrors は、今の条件の失敗が誤った行を示すときの、行ごとの誤り。
  // 条件を修正して key が変われば、古い誤りは出さない (#2545)。
  const keywordErrors =
    currentError && error.badInput ? keywordErrorsOf(conditions, error.invalidKeywords) : undefined;
  return (
    // 広い画面では、画面の高さに収め、条件と結果をそれぞれのカラムの中でスクロールする。
    <div className={classes.layout}>
      <div className={classes.pane}>
        <Stack>
          <ConditionsFields
            value={conditions}
            onChange={(patch) => setConditions((prev) => ({ ...prev, ...patch }))}
            channelTypes={viewer.channelTypes}
            services={viewer.services}
            keywordErrors={keywordErrors}
          />
          <Card withBorder>
            <Group gap="sm" wrap="wrap">
              <Switch
                label={t('search.includeArchive')}
                checked={includeArchive}
                onChange={(e) => setIncludeArchive(e.currentTarget.checked)}
              />
              {includeArchive && (
                <DraftNumberInput
                  aria-label={t('search.archiveDays')}
                  size="xs"
                  w={150}
                  leftSection={<History size={14} aria-hidden />}
                  value={archiveDays}
                  onChange={(value) => setArchiveDays(value ?? defaultArchiveDays)}
                  min={1}
                  max={3650}
                  allowDecimal={false}
                  prefix={t('search.archiveDaysPrefix')}
                  suffix={t('search.archiveDaysSuffix')}
                />
              )}
            </Group>
          </Card>
        </Stack>
      </div>
      {/* 結果は、見出しの行を留め、その下の一覧だけをスクロールする。 */}
      <div className={classes.resultsPane}>
        <Card withBorder className={classes.results}>
          {/* 狭い画面や、文字の間隔と大きさを広げた画面では、ボタンを次の行へ送り、ボタンの文字を切らない (#2541)。
              見出しは途中で改行しない。 */}
          <Group justify="space-between" wrap="wrap" gap="xs" mb="xs">
            <Group gap="xs" wrap="nowrap">
              <Title order={3} size="h5" style={{ whiteSpace: 'nowrap' }}>
                {t('search.results')}
              </Title>
              {loading === 'search' && <Loader size="xs" />}
            </Group>
            {/* 検索しているか、何件見つかったかを、スクリーンリーダーに短く伝える (#2570)。
                一覧そのものは読み上げない。入力の途中で何度も読まないよう、検索を終えたときの件数だけを出す。
                失敗したときは、前の検索の件数を出さない (失敗は role="alert" で伝える)。 */}
            {/* role="status" は読み込み中の表示に使っているので、ここは aria-live で伝える。 */}
            <VisuallyHidden aria-live="polite" aria-atomic="true">
              {!enabled || ((currentError || stale) && loading === null)
                ? ''
                : loading === 'search'
                  ? t('search.statusSearching')
                  : page === null
                    ? ''
                    : page.next === null
                      ? t('search.statusCount', { count: page.results.length })
                      : t('search.statusCountMore', { count: page.results.length })}
            </VisuallyHidden>
            {canCreateRule && (
              <Button
                size="xs"
                variant="default"
                leftSection={<ListPlus size={16} aria-hidden />}
                // 1 行に収まらないときは、ボタンの文字を折り返す。高さは文字に合わせる。
                h="auto"
                mih={30}
                py={4}
                styles={{ label: { whiteSpace: 'normal', height: 'auto', lineHeight: 1.3 } }}
                disabled={!enabled}
                onClick={createRule}
              >
                {t('search.createRule')}
              </Button>
            )}
          </Group>
          {/* 広い画面では、結果をこの中でスクロールするので、戻ったときに、この中の位置も戻す (#2146)。 */}
          <Stack
            gap="xs"
            className={classes.resultsBody}
            data-scroll-restoration-id="search-results"
          >
            {!enabled && (
              <Text size="sm" c="dimmed">
                {t('search.noConditions')}
              </Text>
            )}
            {currentError &&
              // 条件の誤りは、条件を直すよう示す。通信やサーバーの失敗は、同じ条件で読み直す「再試行」を置く (#2555)。
              // 続きの読み込みの失敗は、「さらに読み込む」を押せば同じカーソルから読み直すので、再試行を置かない。
              (error.badInput ? (
                <Alert color="red" role="alert">
                  {t('search.error')}
                </Alert>
              ) : (
                <LoadErrorAlert
                  error={error.cause}
                  retry={error.kind === 'more' ? undefined : searchNow}
                  message={t('search.loadError')}
                />
              ))}
            {/* 今の条件の検索が失敗して、前の条件の結果が残っているときは、前の条件の結果だと示す (#2554)。 */}
            {enabled &&
              stale &&
              currentError &&
              error.kind === 'search' &&
              page.results.length > 0 && (
                <Text size="sm" c="dimmed">
                  {t('search.staleResults')}
                </Text>
              )}
            {/* 0 件の表示は、今の条件の結果のときだけ出す。前の条件の 0 件を、今の条件の結果と取り違えないようにする。 */}
            {enabled &&
              page !== null &&
              !stale &&
              !currentError &&
              page.results.length === 0 &&
              page.next === null && (
                <EmptyState icon={SearchX} title={t('search.empty')} hint={t('search.emptyHint')} />
              )}
            {enabled && page !== null && page.results.length > 0 && (
              <ProgramList
                programs={page.results}
                // 詳細は、入力の途中でも、いまの条件と一緒に URL に載せる。戻ったときに、詳細を開く前の条件に戻す。
                onSelect={(program) =>
                  void navigate({ search: { ...formSearch, program }, state: { searchSync: true } })
                }
                // マークは、結果を読んだときの条件で付ける。打っている途中の条件では付けない。
                highlights={nameHighlights(page.variables.conditions.keywords)}
              />
            )}
            {/* 前の条件の結果の続きは読まない。読むと、今の条件の失敗が消え、前の条件の結果が今の条件の結果に見える (#2554)。 */}
            {enabled && !stale && page?.next != null && (
              <Button
                variant="default"
                loading={loading === 'more'}
                // 新しい検索の最中は、前の検索の続きを読まない。
                disabled={loading === 'search'}
                onClick={() =>
                  void load(page.key, { ...page.variables, after: page.next }, page.results, 'more')
                }
              >
                {t('search.more')}
              </Button>
            )}
          </Stack>
        </Card>
      </div>
      <ProgramDetail
        programId={urlSearch.program}
        onClose={() =>
          void navigate({
            search: (prev) => ({ ...prev, program: undefined }),
            state: { searchSync: true },
          })
        }
      />
    </div>
  );
}
