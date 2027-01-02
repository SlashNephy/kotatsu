import {
  ActionIcon,
  Alert,
  Checkbox,
  Box,
  Button,
  Card,
  Drawer,
  Group,
  Indicator,
  Modal,
  MultiSelect,
  ScrollArea,
  SimpleGrid,
  Stack,
  Text,
  TextInput,
  Tooltip,
  UnstyledButton,
  Badge,
  CloseButton,
  Code,
} from '@mantine/core';
import {
  CalendarDays,
  Clapperboard,
  Captions,
  Info,
  ListChecks,
  ListFilter,
  Search,
  SearchX,
  Shapes,
  Tag,
  Trash2,
  Tv,
} from 'lucide-react';
import { createFileRoute } from '@tanstack/react-router';
import {
  Suspense,
  useDeferredValue,
  useEffect,
  useEffectEvent,
  useState,
  type FormEvent,
} from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useMutation, useRelayEnvironment } from 'react-relay';
import { notifications } from '@mantine/notifications';
import { WatchedToggle } from '../../recordings/WatchedToggle';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';
import { LoadErrorAlert } from '../../relay/LoadErrorAlert';

import { useDataChanges } from '../../changes/DataChanges';
import type { ChangeChannel } from '../../changes/dataChanges';
import {
  EmptyState,
  ErrorBoundary,
  PageLoader,
  toHalfWidth,
  useDocumentTitle,
  useEntryState,
  zonedFormat,
  type HighlightKeyword,
  LoadMore,
  StartLoading,
  PageTitle,
} from '../../futon';
import { genreKey } from '../../guide/genres';
import { CaptionMatchList } from '../../recordings/CaptionMatchList';
import {
  activeFilterCount,
  captionKeyword,
  formFromSearch,
  parseRecordingListSearch,
  recordingFilter,
  recordingGenres,
  recordingKeyword,
  recordingKeywordFields,
  searchFromForm,
  type RecordingFilterForm,
  type RecordingListSearch,
} from '../../recordings/listSearch';
import cardClasses from '../../recordings/RecordingCard.module.css';
import { RecordingCard } from '../../recordings/RecordingCard';
import { recordingStates, stateKey } from '../../recordings/states';
import { graphQLErrorDetails } from '../../relay/environment';
import type {
  recordingsListQuery,
  recordingsListQuery$data,
  recordingsListQuery$variables,
} from './__generated__/recordingsListQuery.graphql';
import type { recordingsDeleteMutation } from './__generated__/recordingsDeleteMutation.graphql';
import type { recordingsTagsQuery } from './__generated__/recordingsTagsQuery.graphql';
import { renderServiceOption, serviceGroups } from '../../guide/serviceOption';
import { KeywordRows } from '../../conditions/ConditionsFields';
import { nameHighlights } from '../../conditions/form';

export const Route = createFileRoute('/recordings/')({
  // 絞り込みは、詳細から戻ったときや開き直したときに保つよう、URL に持つ (#468、#2146)。
  validateSearch: parseRecordingListSearch,
  component: RecordingsPage,
});

// pageSize は、1 回に取る録画の数。
const pageSize = 48;

const query = graphql`
  query recordingsListQuery($first: Int!, $after: String, $filter: RecordingFilter) {
    recordings(first: $first, after: $after, filter: $filter) {
      edges {
        node {
          id
          name
          startAt
          endAt
          state
          protected
          drops
          errors
          scrambled
          scrambleWarning
          replacedProgramName
          cmDetectionNote
          cmVideoMissingSeconds
          recordedFrom
          recordedUntil
          gaps {
            from
            to
          }
          watchPositionMs
          watched
          thumbnailUrl
          previewUrl
          watchFrame {
            url
            x
            y
            width
            height
            sheetWidth
            sheetHeight
          }
          service {
            name
            logoUrl
          }
          tags {
            id
            name
          }
        }
        captionMatches {
          source
          from
          text
        }
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
`;

// Edge は、一覧の録画と、字幕の文で探したときに当たった字幕 (#2215)。
type Edge = recordingsListQuery$data['recordings']['edges'][number];

// deleteTargetFormat は、まとめて消す確認に並べる録画の放送日時の書式 (#2569)。
const deleteTargetFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
type Filter = NonNullable<recordingsListQuery$variables['filter']>;

// update は、URL のクエリを変える。履歴を積まず、置き換える。
type Update = (search: RecordingListSearch) => void;

// RecordingsPage は、サムネイル付きの録画のグリッドの画面 (設計書 10.3)。タグと条件で絞り込める。
// 録画をすぐに見つけられるよう、絞り込みのフォームは既定で畳み、見出しの右のボタンで開く。
// 広い画面では一覧の上のカードに、狭い画面では下から出るシートに出す。
function RecordingsPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('recordings.title')]);
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  // 絞り込みは、URL のクエリから決める。最初は絞り込まない。
  const filter: Filter = recordingFilter(search);
  const update: Update = (next) => void navigate({ replace: true, search: next });
  // sheetOpened は狭い画面のシート、cardOpened は広い画面のカードを開いているかどうか。
  // カードは一覧を下に押すので、録画の詳細から戻ったときも開いたままにする。
  const [sheetOpened, setSheetOpened] = useState(false);
  const [cardOpened, setCardOpened] = useEntryState('filters', false);
  // 閉じていても絞り込み中だと分かるよう、ボタンに、使っている条件の数を出す。
  const activeFilters = activeFilterCount(filter);
  const filtersLabel =
    activeFilters === 0
      ? t('recordings.filters')
      : t('recordings.filtersActive', { count: activeFilters });

  return (
    <Stack gap="sm">
      <Group justify="space-between">
        <PageTitle>{t('recordings.title')}</PageTitle>
        <Indicator label={activeFilters} size={16} disabled={activeFilters === 0} hiddenFrom="sm">
          <ActionIcon
            variant="default"
            size="lg"
            aria-label={filtersLabel}
            onClick={() => setSheetOpened(true)}
          >
            <ListFilter size={18} aria-hidden />
          </ActionIcon>
        </Indicator>
        <Button
          visibleFrom="sm"
          variant={cardOpened ? 'light' : 'default'}
          leftSection={<ListFilter size={16} aria-hidden />}
          rightSection={
            activeFilters > 0 && (
              <Badge size="sm" circle>
                {activeFilters}
              </Badge>
            )
          }
          aria-label={filtersLabel}
          aria-expanded={cardOpened}
          onClick={() => setCardOpened(!cardOpened)}
        >
          {t('recordings.filters')}
        </Button>
      </Group>
      <ErrorBoundary fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}>
        <Suspense fallback={<PageLoader />}>
          <StartLoading>
            <FirstRecordings filter={filter} />
          </StartLoading>
          <Recordings
            search={search}
            filter={filter}
            onUpdate={update}
            cardOpened={cardOpened}
            sheetOpened={sheetOpened}
            onSheetClose={() => setSheetOpened(false)}
          />
          {/* フォームだけを先に出さないよう、一覧も待つ。 */}
          <ErrorBoundary fallback={() => null}>
            <FirstRecordings filter={filter} />
          </ErrorBoundary>
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

// useFirstPage は、一覧の最初のページを読む。録画を始めた、終えた、消したなど、録画が変わったら読み直す (#868)。
function useFirstPage(filter: Filter, changes: number) {
  return useLazyLoadQuery<recordingsListQuery>(
    query,
    { first: pageSize, after: null, filter },
    { fetchKey: changes, fetchPolicy: 'store-and-network' },
  );
}

// FirstRecordings は、開いたときの一覧を、絞り込みのフォームのデータと同時に読み始め、両方がそろうまで画面を待たせる。
// 一覧をフォームの後に読むと、読み込みのスピナーが 2 度出る。何も描かず、一覧は RecordingGrid が同じ読み込みを使って出す。
// 読めなかったことも、RecordingGrid が示す。
function FirstRecordings({ filter }: { filter: Filter }) {
  // 絞り込みを変えた後や、録画が変わった後は、RecordingGrid だけが読み直す。
  const [first] = useState(filter);
  const [changes] = useState(useDataChanges(recordingChannels));
  useFirstPage(first, changes);

  return null;
}

// Recordings は、絞り込みのフォーム。結果は、絞り込みを決めてから RecordingGrid で読む。
// 入力中の値は、広い画面のカードと狭い画面のシートで共有し、畳んでも残す。
function Recordings({
  search,
  filter,
  onUpdate,
  cardOpened,
  sheetOpened,
  onSheetClose,
}: {
  search: RecordingListSearch;
  filter: Filter;
  onUpdate: Update;
  cardOpened: boolean;
  sheetOpened: boolean;
  onSheetClose: () => void;
}) {
  const { t } = useTranslation();
  // タグごとの録画の数も、録画が変わったら読み直す (#868)。
  const changes = useDataChanges(recordingChannels);
  const tags = useLazyLoadQuery<recordingsTagsQuery>(
    graphql`
      query recordingsTagsQuery($ruleId: ID!, $withRule: Boolean!) {
        viewer {
          role
        }
        ruleFilter: node(id: $ruleId) @include(if: $withRule) {
          __typename
          ... on Rule {
            name
          }
        }
        tags {
          id
          name
          recordings
        }
        # 上流から消えたサービスの録画も残るので、絞り込みの選択肢には、消えたサービスもマークを付けて出す (#1973)。
        services(includeGone: true) {
          id
          name
          logoUrl
          gone
          channelType {
            displayName
          }
        }
      }
    `,
    { ruleId: filter.ruleId ?? '', withRule: filter.ruleId != null },
    { fetchKey: changes, fetchPolicy: 'store-and-network' },
  );
  const ruleName = tags.ruleFilter?.__typename === 'Rule' ? tags.ruleFilter.name : null;
  // version を変えると、一覧を読み直す。まとめて消した後に使う (#471)。
  const [version, setVersion] = useState(0);
  // deleted は、まとめて消した結果。読み直しても消えないよう、一覧の外に持つ。
  const [deleted, setDeleted] = useState<{ processed: number; skipped: number } | null>(null);
  // form は、絞り込みのフォームの入力。決めるまでは、URL を変えない。
  const [form, setForm] = useState<RecordingFilterForm>(() => formFromSearch(search));
  const patch = (changes: Partial<RecordingFilterForm>) =>
    setForm((current) => ({ ...current, ...changes }));
  // 上のメニューから開き直したときなど、フォームの外で URL の絞り込みが変わったら、入力をそれに合わせる。
  // ルールはフォームの外なので、それだけが変わったときは、決める前の入力を残す。
  const searchKey = JSON.stringify(formFromSearch(search));
  const [syncedKey, setSyncedKey] = useState(searchKey);
  if (searchKey !== syncedKey) {
    setSyncedKey(searchKey);
    setForm(formFromSearch(search));
  }
  const { keywords, keywordMatch, excludeKeywords, captionKeywords, captionKeywordMatch } = form;
  const { tags: tagIds, states, services, genres } = form;
  const { from, to } = form;

  // grid は、一覧に出す絞り込み。変えて読み直す間は、読み込み中に戻さず、前の一覧を出したままにする。
  const target = { filter, search, version };
  const grid = useDeferredValue(target);
  // gridKey は、一覧を読み直す条件。条件を変えたら、一覧のエラーの表示を消して読み直す。
  const keyOf = (value: typeof target) => `${JSON.stringify(value.filter)}:${value.version}`;
  const gridKey = keyOf(grid);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    onUpdate(searchFromForm(form, search));
    onSheetClose();
  };

  // keywordFields は、キーワードの欄 (#966)。番組の検索と同じ入力で、録画は詳細では探さないので、番組名と概要だけを選べる。
  const keywordFields = (
    <SimpleGrid cols={{ base: 1, sm: 2 }}>
      {/* 欄の少ない除外のキーワードは、含めるキーワードの下に置き、右のカラムを空けない。 */}
      <Stack>
        <KeywordRows
          label={t('recordings.keywords')}
          description={
            keywordMatch === 'ANY'
              ? t('recordings.keywordsAnyDescription')
              : t('recordings.keywordsDescription')
          }
          match={keywordMatch}
          onMatchChange={(value) => patch({ keywordMatch: value })}
          icon={<Search size={16} aria-hidden />}
          rows={keywords}
          onChange={(rows) => patch({ keywords: rows })}
          fields={recordingKeywordFields}
          newRow={recordingKeyword}
        />
        <KeywordRows
          label={t('recordings.excludeKeywords')}
          description={t('recordings.excludeKeywordsDescription')}
          icon={<SearchX size={16} aria-hidden />}
          rows={excludeKeywords}
          onChange={(rows) => patch({ excludeKeywords: rows })}
          fields={recordingKeywordFields}
          newRow={recordingKeyword}
        />
      </Stack>
      {/* 字幕の文で探す欄 (#2215)。放送の字幕と自動生成の字幕から探す。字幕には照合する項目がない。 */}
      <KeywordRows
        label={t('recordings.captionKeywords')}
        description={
          captionKeywordMatch === 'ANY'
            ? t('recordings.captionKeywordsAnyDescription')
            : t('recordings.captionKeywordsDescription')
        }
        match={captionKeywordMatch}
        onMatchChange={(value) => patch({ captionKeywordMatch: value })}
        icon={<Captions size={16} aria-hidden />}
        rows={captionKeywords}
        onChange={(rows) => patch({ captionKeywords: rows })}
        fields={[]}
        newRow={captionKeyword}
      />
    </SimpleGrid>
  );

  // fields は、絞り込みの欄。横に並べるときだけ、欄の幅を伸び縮みさせる。
  const fields = (inline: boolean) => {
    const style = inline ? { flex: '1 1 200px' } : undefined;
    return (
      <>
        <MultiSelect
          label={t('recordings.tags')}
          leftSection={<Tag size={16} aria-hidden />}
          data={tags.tags.map((tag) => ({
            value: tag.id,
            label: `${tag.name}（${tag.recordings}）`,
          }))}
          value={tagIds}
          onChange={(value) => patch({ tags: value })}
          searchable
          clearable
          style={style}
        />
        <MultiSelect
          label={t('recordings.states')}
          leftSection={<Info size={16} aria-hidden />}
          data={recordingStates.map((state) => ({ value: state, label: t(stateKey(state)) }))}
          value={states}
          onChange={(value) => patch({ states: value })}
          clearable
          style={style}
        />
        <MultiSelect
          label={t('recordings.services')}
          leftSection={<Tv size={16} aria-hidden />}
          data={serviceGroups(tags.services, (service) =>
            service.gone ? t('rules.goneService', { name: service.name }) : service.name,
          )}
          renderOption={renderServiceOption(tags.services)}
          value={services}
          onChange={(value) => patch({ services: value })}
          searchable
          clearable
          style={style}
        />
        <MultiSelect
          label={t('recordings.genres')}
          leftSection={<Shapes size={16} aria-hidden />}
          data={recordingGenres.map((lv1) => ({ value: String(lv1), label: t(genreKey(lv1)) }))}
          value={genres}
          onChange={(value) => patch({ genres: value })}
          clearable
          style={style}
        />
        <TextInput
          type="date"
          label={t('recordings.from')}
          leftSection={<CalendarDays size={16} aria-hidden />}
          value={from}
          onChange={(e) => patch({ from: e.currentTarget.value })}
          style={style}
        />
        <TextInput
          type="date"
          label={t('recordings.to')}
          leftSection={<CalendarDays size={16} aria-hidden />}
          value={to}
          onChange={(e) => patch({ to: e.currentTarget.value })}
          style={style}
        />
        <Button type="submit">{t('recordings.filter')}</Button>
      </>
    );
  };

  return (
    <Stack>
      {cardOpened && (
        <Card withBorder component="form" onSubmit={submit} visibleFrom="sm">
          <Stack>
            {keywordFields}
            <Group align="flex-end" wrap="wrap">
              {fields(true)}
            </Group>
          </Stack>
        </Card>
      )}
      <Drawer
        opened={sheetOpened}
        onClose={onSheetClose}
        position="bottom"
        title={t('recordings.filters')}
        styles={{
          // 下から出るので、見出しはステータスバーに届かない (futon/global.css)。
          root: { '--drawer-safe-area-top': '0px' },
          // シートの高さは内容に合わせ、一覧が後ろに見えるようにする。
          content: {
            height: 'auto',
            maxHeight: '85dvh',
            borderRadius: 'var(--mantine-radius-md) var(--mantine-radius-md) 0 0',
          },
        }}
      >
        <Stack component="form" onSubmit={submit}>
          {keywordFields}
          {fields(false)}
        </Stack>
      </Drawer>
      {/* ルールの画面から来たときは、どのルールで絞っているかを出し、外せるようにする (#468)。 */}
      {filter.ruleId != null && (
        <Group>
          {/* 予約の一覧と同じ見た目にする。Pill の消すボタンは、キーボードと読み上げから隠れるので使わない。 */}
          <Badge
            size="lg"
            variant="light"
            color="gray"
            tt="none"
            rightSection={
              <CloseButton
                size="xs"
                aria-label={t('recordings.ruleFilterClear')}
                onClick={() => onUpdate({ ...search, rule: undefined })}
              />
            }
          >
            {t('recordings.ruleFilter', { name: ruleName ?? t('recordings.deletedRule') })}
          </Badge>
        </Group>
      )}
      {deleted !== null && (
        <Alert color="teal" role="status" withCloseButton onClose={() => setDeleted(null)}>
          {deleted.skipped === 0
            ? t('recordings.bulkDeleted', { count: deleted.processed })
            : t('recordings.bulkDeletedSkipped', {
                count: deleted.processed,
                skipped: deleted.skipped,
              })}
        </Alert>
      )}
      {/* 読めない正規表現などで一覧を読めなくても、フォームを残して条件を直せるよう、一覧だけを ErrorBoundary で包む (#2391)。 */}
      <ErrorBoundary
        resetKey={gridKey}
        fallback={(error, retry) => (
          <RecordingGridError error={error} retry={retry} filter={grid.filter} />
        )}
      >
        <Suspense fallback={<PageLoader />}>
          <RecordingGrid
            key={gridKey}
            filter={grid.filter}
            stale={gridKey !== keyOf(target)}
            listSearch={grid.search}
            canEdit={tags.viewer.role !== 'VIEWER'}
            onDelete={() => setDeleted(null)}
            onDeleted={(result) => {
              setDeleted(result);
              setVersion((n) => n + 1);
            }}
          />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

// RecordingGridError は、一覧を読めなかったときの表示。サーバーが検索の条件を拒んだときは、条件を直すよう促す (#2391)。
function RecordingGridError({
  error,
  retry,
  filter,
}: {
  error: Error;
  retry: () => void;
  filter: Filter;
}) {
  const { t } = useTranslation();
  const { code, invalidKeywords } = graphQLErrorDetails(error);
  // 条件の誤りは読み直しても通らないので、再試行を置かずに条件を直すよう示す (#2555)。
  if (code === 'BAD_USER_INPUT') {
    return (
      <Alert color="amber" role="alert">
        <Text size="sm">{t('recordings.badFilter')}</Text>
        {/* 絞り込みの欄は畳んでいることがあるので、どの語が誤っているかと理由を、ここに出す。 */}
        {invalidKeywords.map(({ list, index, reason }) => (
          // 語は空白のない長い正規表現のことがあるので、どこでも折り返す。
          <Text key={`${list}:${index}`} size="sm" style={{ overflowWrap: 'anywhere' }}>
            <Code>{filter[list]?.[index]?.text ?? ''}</Code> {t('recordings.badKeyword')}{' '}
            <Code>{reason}</Code>
          </Text>
        ))}
      </Alert>
    );
  }

  return <LoadErrorAlert error={error} retry={retry} message={t('recordings.error')} />;
}

// recordingChannels は、録画の一覧に関わるデータの種類。
const recordingChannels: readonly ChangeChannel[] = ['RECORDINGS'];

// RecordingGrid は、絞り込んだ録画のグリッド。続きは、同じ絞り込みで、カーソルから読む。
function RecordingGrid({
  filter,
  stale,
  listSearch,
  canEdit,
  onDelete,
  onDeleted,
}: {
  filter: Filter;
  // stale は、絞り込みを変えて、次の一覧を読んでいる間かどうか。
  stale: boolean;
  listSearch: RecordingListSearch;
  canEdit: boolean;
  // onDelete は、まとめての削除を送ることを通知する。前に消した結果を消すのに使う。
  onDelete: () => void;
  onDeleted: (result: { processed: number; skipped: number }) => void;
}) {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  // selecting は、まとめて消す録画を選んでいるかどうか。selected は、選んだ録画の ID (#471)。
  const [selecting, setSelecting] = useState(false);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [confirming, setConfirming] = useState(false);
  const [deleteMany, deleting] = useMutation<recordingsDeleteMutation>(graphql`
    mutation recordingsDeleteMutation($ids: [ID!]!) {
      deleteRecordings(ids: $ids) {
        processed
        skipped
      }
    }
  `);
  const toggle = (id: string) =>
    setSelected((current) => {
      const next = new Set(current);
      if (!next.delete(id)) {
        next.add(id);
      }

      return next;
    });
  const remove = (ids: string[]) => {
    setError(null);
    onDelete();
    deleteMany({
      variables: { ids },
      onCompleted: (response, errors) => {
        setConfirming(false);
        if (errors != null && errors.length > 0) {
          setError('delete');

          return;
        }
        // 消した録画を含む続きは、録画の変更の通知を待たずに破棄する。
        setMore(null);
        onDeleted(response.deleteRecordings);
      },
      onError: () => {
        setConfirming(false);
        setError('delete');
      },
    });
  };
  const changes = useDataChanges(recordingChannels);
  const data = useFirstPage(filter, changes);
  // more は、続きの読み込みで足した録画と、その次のカーソル。changes は、読み込んだときの録画の変更の回数。
  // 録画が変わって最初のページを読み直したら、続きは破棄して、最初のページから出し直す。
  // 続きを残すと、録画が増えて最初のページからこぼれた録画が、どちらにも出なくなる (#868)。
  // ほかの画面から戻ったときも同じ所まで出すよう、履歴の項目に残す (#2146)。key は、読み込んだときの
  // 絞り込みと、最初のページの終わりのカーソル。違う一覧の続きや、最初のページが変わった後の続きは使わない。
  const key = `${JSON.stringify(filter)}:${data.recordings.pageInfo.endCursor ?? ''}`;
  const [loaded, setMore] = useEntryState<{
    key: string;
    changes: number;
    recordings: Edge[];
    next: string | null;
  } | null>('more', null);
  const more = loaded?.key === key && loaded.changes === changes ? loaded : null;
  // changeWatched は、続きの読み込みで足した録画の視聴済みを直す。
  // 続きの録画は、Relay のストアではなく読み込んだときの値を出しているためである。
  const changeWatched = (id: string, watched: boolean) =>
    setMore((current) =>
      current === null
        ? null
        : {
            ...current,
            recordings: current.recordings.map((edge) =>
              edge.node.id === id ? { ...edge, node: { ...edge.node, watched } } : edge,
            ),
          },
    );
  // opened は、この一覧から最後に開いた録画 (#2538)。詳細から戻ったら、その録画のリンクにフォーカスを戻す。
  // ブラウザの「戻る」でも詳細の「戻る」でも、この項目へ履歴で戻るので、項目に残す。
  const [opened, setOpened] = useEntryState<string | null>('opened', null);
  const restoreFocus = useEffectEvent(() => {
    if (opened === null) {
      return undefined;
    }
    const target = opened;
    // 描き終えてから移す。待つ間に利用者がほかの所へフォーカスを移していたら、移さない。
    // 一度戻したら忘れる。後でほかの画面からこの項目へ戻ったときや、一覧を描き直したときに、フォーカスを奪わないためである。
    const frame = requestAnimationFrame(() => {
      setOpened(null);
      if (document.activeElement !== document.body && document.activeElement !== null) {
        return;
      }
      const card = [...document.querySelectorAll<HTMLElement>('[data-recording-id]')].find(
        (element) => element.dataset['recordingId'] === target,
      );
      if (card !== undefined) {
        card.focus({ preventScroll: true });

        return;
      }
      // 録画が消えたか、条件が変わって一覧に出ていなければ、一覧の見出しへ移す。
      const heading = document.querySelector<HTMLElement>('main h2');
      if (heading !== null) {
        heading.tabIndex = -1;
        heading.focus({ preventScroll: true });
      }
    });

    return () => cancelAnimationFrame(frame);
  });
  useEffect(() => restoreFocus(), []);
  const [loading, setLoading] = useState(false);
  // error は、最後に失敗した操作。続きの読み込みか、まとめての削除。
  const [error, setError] = useState<'load' | 'delete' | null>(null);
  // highlights と captionHighlights は、recordings より先に作る。recordings を作った後に置くと、React Compiler が
  // selected に依存する計算とまとめてメモ化し、録画を選ぶたびに作り直すので、すべてのカードを描き直すことになる。
  const highlights = nameHighlights(filter.keywords);
  // 当たった字幕の文に、探したキーワードのマークを付ける。
  const captionHighlights = (filter.captionKeywords ?? []).map((keyword) => ({
    text: keyword.text,
    regexp: keyword.regexp === true,
    caseSensitive: keyword.caseSensitive === true,
  }));
  const recordings = [...data.recordings.edges, ...(more?.recordings ?? [])];
  // まとめて消すのは、選んだ録画のうち、いま一覧に出しているものだけにする。
  // 録画が変わって読み直すと、続きの録画は一覧から消えるが、選んだまま残る。それを件数に数えたり、消したりしない (#2527)。
  // 予約の一覧 (#2339) と同じく、一覧から消えても選んだことは残し、一覧に戻ればまた選んだ状態で出す。
  const targets = recordings.map(({ node }) => node.id).filter((id) => selected.has(id));
  // targetRecordings は、確認に並べる、消す録画 (#2569)。
  const targetRecordings = recordings
    .map(({ node }) => node)
    .filter((recording) => selected.has(recording.id));
  const next =
    more !== null
      ? more.next
      : data.recordings.pageInfo.hasNextPage
        ? (data.recordings.pageInfo.endCursor ?? null)
        : null;

  const loadMore = async () => {
    setLoading(true);
    setError(null);
    try {
      const page = await fetchQuery<recordingsListQuery>(environment, query, {
        first: pageSize,
        after: next,
        filter,
      }).toPromise();
      if (page !== undefined) {
        // 読み込む間に切り替えた視聴済みを戻さないよう、押したときの続きではなく、今の続きに足す。
        // 読み込む間に続きを破棄していたら、間の録画が抜けるので足さない。
        setMore((current) => {
          const shown = current?.key === key && current.changes === changes ? current : null;
          if (shown?.next !== more?.next) {
            return current;
          }

          return {
            key,
            changes,
            recordings: [...(shown?.recordings ?? []), ...page.recordings.edges],
            next: page.recordings.pageInfo.hasNextPage
              ? (page.recordings.pageInfo.endCursor ?? null)
              : null,
          };
        });
      }
    } catch {
      setError('load');
    }
    // finally に書くと、React Compiler がこのコンポーネントの最適化を諦め、録画を選ぶたびにすべてのカードを描き直す。
    setLoading(false);
  };

  return (
    <Stack>
      {/* 録画がまだないときと、絞り込んで 0 件になったときで、次にすることが違うので、見出しと手がかりを分ける。 */}
      {recordings.length === 0 &&
        (Object.keys(filter).length === 0 ? (
          <EmptyState
            icon={Clapperboard}
            title={t('recordings.empty')}
            // 視聴者ロールのユーザーは予約もルールも作れないので、作成を勧めない (#2546)。
            hint={t(canEdit ? 'recordings.emptyHint' : 'recordings.emptyHintViewer')}
          />
        ) : (
          <EmptyState
            icon={SearchX}
            title={t('recordings.noMatch')}
            hint={t('recordings.noMatchHint')}
          />
        ))}
      {/* 視聴者ロールでなければ、録画を選んでまとめて消せる。保護した録画と録画中の録画は選べない (#471)。 */}
      {canEdit && recordings.length > 0 && (
        <Group gap="xs">
          <Button
            size="xs"
            variant={selecting ? 'light' : 'default'}
            leftSection={<ListChecks size={14} aria-hidden />}
            onClick={() => {
              setSelecting(!selecting);
              setSelected(new Set());
            }}
          >
            {t(selecting ? 'recordings.selectDone' : 'recordings.select')}
          </Button>
          {selecting && (
            <Button
              size="xs"
              color="red"
              variant="light"
              leftSection={<Trash2 size={14} aria-hidden />}
              disabled={targets.length === 0}
              onClick={() => setConfirming(true)}
            >
              {t('recordings.deleteSelected', { count: targets.length })}
            </Button>
          )}
        </Group>
      )}
      {recordings.length > 0 && (
        <SimpleGrid
          cols={{ base: 2, sm: 3, lg: 4 }}
          spacing="sm"
          // カードの行をグリッドの行に合わせるので、行の間は空けず、カードの下に余白を付ける。
          verticalSpacing={0}
          mb="calc(-1 * var(--mantine-spacing-sm))"
          aria-busy={stale}
          opacity={stale ? 0.6 : 1}
        >
          {recordings.map((edge) => (
            <RecordingItem
              key={edge.node.id}
              edge={edge}
              highlights={highlights}
              captionHighlights={captionHighlights}
              listSearch={listSearch}
              selecting={selecting}
              checked={selected.has(edge.node.id)}
              onOpen={setOpened}
              onToggle={toggle}
              onWatchedChange={changeWatched}
            />
          ))}
        </SimpleGrid>
      )}
      <Modal
        opened={confirming}
        onClose={() => setConfirming(false)}
        title={t('recordings.deleteSelectedTitle')}
      >
        <Stack>
          <Text size="sm">{t('recordings.deleteSelectedConfirm', { count: targets.length })}</Text>
          {/* 何を消すかを、確定する前に読めるようにする (#2569)。多いときは、この一覧だけをスクロールし、
              説明と削除のボタンは常に見えるようにする。 */}
          <ScrollArea.Autosize mah={240} type="auto">
            <Stack gap={6} component="ul" m={0} p={0} style={{ listStyle: 'none' }}>
              {targetRecordings.map((recording) => (
                <Box component="li" key={recording.id}>
                  <Text size="sm" lineClamp={2}>
                    {toHalfWidth(recording.name)}
                  </Text>
                  <Text size="xs" c="dimmed">
                    {[
                      deleteTargetFormat.format(Date.parse(recording.startAt)),
                      recording.service?.name,
                    ]
                      .filter((part) => part != null && part !== '')
                      .join(' ・ ')}
                  </Text>
                </Box>
              ))}
            </Stack>
          </ScrollArea.Autosize>
          <Group justify="flex-end">
            <Button
              variant="default"
              // 初めのフォーカスは、消すほうではなく、やめるほうに置く。
              data-autofocus
              onClick={() => setConfirming(false)}
            >
              {t('recordings.cancel')}
            </Button>
            <Button
              color="red"
              loading={deleting}
              disabled={targets.length === 0}
              onClick={() => remove(targets)}
            >
              {t('recordings.delete')}
            </Button>
          </Group>
        </Stack>
      </Modal>
      {/* 読み込んだ続きを、録画が変わったか最初のページが変わって戻せなかったときは、そのことを伝える (#2538)。 */}
      {loaded !== null &&
        more === null &&
        next !== null &&
        loaded.key.startsWith(`${JSON.stringify(filter)}:`) && (
          <Text size="sm" c="dimmed" role="status">
            {t('recordings.moreDiscarded')}
          </Text>
        )}
      {error !== null && (
        <Alert color="red" role="alert">
          {t(error === 'delete' ? 'recordings.deleteError' : 'recordings.error')}
        </Alert>
      )}
      <LoadMore hasMore={next !== null} loading={loading} onLoad={() => void loadMore()} />
    </Stack>
  );
}

// RecordingItem は、一覧の録画 1 件。カードに、視聴済みのボタンか、選択のマークを重ねる。
// 1 枚選ぶたびにすべてのカードを描き直さないよう、選んだ録画の集合ではなく、この録画を選んだかどうかだけを受け取る。
// onOpen などの関数も、録画ごとに作ると描き直しになるので、録画の ID を渡して呼ぶ、共通の関数を受け取る。
function RecordingItem({
  edge: { node: recording, captionMatches },
  highlights,
  captionHighlights,
  listSearch,
  selecting,
  checked,
  onOpen,
  onToggle,
  onWatchedChange,
}: {
  edge: Edge;
  highlights: readonly HighlightKeyword[];
  captionHighlights: readonly HighlightKeyword[];
  listSearch: RecordingListSearch;
  selecting: boolean;
  checked: boolean;
  onOpen: (id: string) => void;
  onToggle: (id: string) => void;
  onWatchedChange: (id: string, watched: boolean) => void;
}) {
  const { t } = useTranslation();
  const locked = recording.protected || recording.state === 'RECORDING';

  return (
    <Box pos="relative" mb="sm" className={cardClasses.cell} data-watched-card>
      {/* 選んでいる間は、カードのリンクにキーボードでも移れないようにし、選ぶ操作だけを受ける。 */}
      <Box inert={selecting} className={cardClasses.cell}>
        <RecordingCard
          recording={recording}
          aligned
          highlights={highlights}
          listSearch={listSearch}
          onOpen={() => onOpen(recording.id)}
        />
        <CaptionMatchList
          recordingId={recording.id}
          recordedFrom={recording.recordedFrom}
          gaps={recording.gaps}
          matches={captionMatches}
          keywords={captionHighlights}
          listSearch={listSearch}
        />
      </Box>
      {/* 視聴済みは、カードの右上のボタンで切り替える (#2183)。視聴者ロールのユーザーも使える。選んでいる間は出さない。 */}
      {!selecting && (
        <WatchedToggle
          recording={recording}
          onChanged={(watched) => onWatchedChange(recording.id, watched)}
          onError={() =>
            notifications.show({
              message: t('recordings.actionError'),
              color: 'red',
              role: 'alert',
            })
          }
        />
      )}
      {selecting && (
        <SelectionOverlay
          label={toHalfWidth(recording.name)}
          checked={checked}
          disabledReason={
            locked
              ? t(recording.protected ? 'recordings.selectProtected' : 'recordings.selectRecording')
              : null
          }
          onToggle={() => onToggle(recording.id)}
        />
      )}
    </Box>
  );
}

// SelectionOverlay は、録画を選ぶときに、カードの上に重ねる選択のマーク。カードを押しても、詳細へ移らずに選ぶ。
// 選べない録画は、理由を出して押せないようにする (#471)。
function SelectionOverlay({
  label,
  checked,
  disabledReason,
  onToggle,
}: {
  label: string;
  checked: boolean;
  disabledReason: string | null;
  onToggle: () => void;
}) {
  const disabled = disabledReason !== null;

  return (
    <Tooltip label={disabledReason} disabled={!disabled} withinPortal>
      <UnstyledButton
        pos="absolute"
        inset={0}
        role="checkbox"
        aria-checked={checked}
        aria-label={label}
        aria-disabled={disabled}
        onClick={disabled ? undefined : onToggle}
        style={{
          borderRadius: 'var(--mantine-radius-default)',
          cursor: disabled ? 'not-allowed' : 'pointer',
          background: disabled
            ? 'color-mix(in srgb, var(--mantine-color-body) 60%, transparent)'
            : checked
              ? 'color-mix(in srgb, var(--mantine-primary-color-filled) 18%, transparent)'
              : undefined,
          outline: checked ? '2px solid var(--mantine-primary-color-filled)' : undefined,
        }}
      >
        {/* ボタンの中に入力欄を入れないよう、見た目だけのマークにする。 */}
        <Checkbox.Indicator
          checked={checked}
          disabled={disabled}
          aria-hidden
          pos="absolute"
          top={8}
          left={8}
        />
      </UnstyledButton>
    </Tooltip>
  );
}
