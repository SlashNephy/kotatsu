import { Alert, Box, Button, Card, Group, Paper, Select, Stack, Text } from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { Captions, CaptionsOff, History, Tv } from 'lucide-react';
import { Suspense, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql } from 'react-relay';

import type { KeywordMatch, KeywordRow } from '../../conditions/form';
import { KeywordRows } from '../../conditions/ConditionsFields';
import {
  EmptyState,
  ErrorBoundary,
  PageBreadcrumbs,
  PageLoader,
  PageTitle,
  ProgramTitle,
  useDocumentTitle,
  zonedFormat,
} from '../../futon';
import rowLink from '../../futon/rowLink.module.css';
import { ServiceLabel } from '../../guide/ServiceLabel';
import { renderServiceOption } from '../../guide/serviceOption';
import { CaptionLines } from '../../recordings/CaptionLines';
import { captionStartSeconds } from '../../recordings/captionMatches';
import { captionKeyword } from '../../recordings/listSearch';
import { graphQLErrorDetails } from '../../relay/environment';
import { LoadErrorAlert } from '../../relay/LoadErrorAlert';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';
import { parseCaptionSearch, type CaptionSearch } from '../../timeshift/captionSearch';
import type { timeshiftCaptionServicesQuery } from './__generated__/timeshiftCaptionServicesQuery.graphql';
import type { timeshiftCaptionSearchQuery } from './__generated__/timeshiftCaptionSearchQuery.graphql';

export const Route = createFileRoute('/timeshift/')({
  validateSearch: parseCaptionSearch,
  component: TimeshiftSearchPage,
});

const startFormat = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
const endFormat = zonedFormat({ hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
// captionFormat は、当たった字幕の放送の時刻の書式。番組の途中の場面を見分けるため、秒まで出す。
const captionFormat = zonedFormat({
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
});

// TimeshiftSearchPage は、タイムシフトのバッファの番組を、放送の字幕の文で探す画面 (設計書 5.7、#3277)。
// どの放送局で流れたか分からなくても探せるよう、タイムシフトで録っているすべての放送局から探す。
function TimeshiftSearchPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('timeshift.searchTitle')]);

  return (
    <Stack gap="sm">
      <PageBreadcrumbs
        items={[
          { label: t('nav.live'), renderRoot: (props) => <Link {...props} to="/live" /> },
          { label: t('timeshift.searchTitle') },
        ]}
      />
      <PageTitle>{t('timeshift.searchTitle')}</PageTitle>
      <ErrorBoundary fallback={(error, retry) => <LoadErrorAlert error={error} retry={retry} />}>
        <Suspense fallback={<PageLoader />}>
          <CaptionSearchForm />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

// formRows は、クエリのキーワードを、入力の行にする。なければ、空の行を 1 つ開けておく。
function formRows(search: CaptionSearch): KeywordRow[] {
  return search.keywords?.map((keyword) => ({ ...keyword, fields: [] })) ?? [captionKeyword()];
}

// CaptionSearchForm は、検索の条件のフォームと、決めた条件での結果。
function CaptionSearchForm() {
  const { t } = useTranslation();
  const requested = Route.useSearch();
  const navigate = Route.useNavigate();
  const { timeshiftServices: services } = useLazyLoadQuery<timeshiftCaptionServicesQuery>(
    graphql`
      query timeshiftCaptionServicesQuery {
        timeshiftServices {
          id
          name
          logoUrl
        }
      }
    `,
    {},
    { fetchPolicy: 'store-and-network' },
  );
  // recorded は、タイムシフトで録っている放送局の ID だけを返す。ブックマークなどで開いた後に録らなくなった放送局で絞り込むと、
  // 選択欄には「すべての放送局」と出るのに、何も当たらない。
  const recorded = (id: string | null | undefined) =>
    services.some((candidate) => candidate.id === id) ? id : undefined;
  const search = parseCaptionSearch({ ...requested, service: recorded(requested.service) });
  // 入力は、決めるまで URL に書かない。「戻る」などで URL の条件が変わったら、入力をそれに合わせる。
  const [rows, setRows] = useState(() => formRows(search));
  const [match, setMatch] = useState<KeywordMatch>(search.match ?? 'ALL');
  const [service, setService] = useState<string | null>(search.service ?? null);
  const searchKey = JSON.stringify(search);
  const [syncedKey, setSyncedKey] = useState(searchKey);
  if (searchKey !== syncedKey) {
    setSyncedKey(searchKey);
    setRows(formRows(search));
    setMatch(search.match ?? 'ALL');
    setService(search.service ?? null);
  }
  // version は、同じ条件で検索し直した回数。バッファは刻々と変わるので、同じ条件でも読み直す。
  const [version, setVersion] = useState(0);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    const next = parseCaptionSearch({ keywords: rows, match, service: recorded(service) });
    if (JSON.stringify(next) === searchKey) {
      setVersion(version + 1);

      return;
    }
    // 条件が変わると URL から読み直すので、version は変えない。変えると、URL が変わる前に、前の条件でも探してしまう。
    void navigate({ search: next });
  };
  if (services.length === 0) {
    return (
      <EmptyState
        icon={History}
        title={t('timeshift.searchDisabled')}
        hint={t('timeshift.searchDisabledHint')}
      />
    );
  }

  return (
    <Stack>
      <Card withBorder component="form" role="search" onSubmit={submit}>
        <Stack>
          <KeywordRows
            label={t('timeshift.searchKeywords')}
            description={
              match === 'ANY'
                ? t('timeshift.searchKeywordsAnyDescription')
                : t('timeshift.searchKeywordsDescription')
            }
            match={match}
            onMatchChange={setMatch}
            icon={<Captions size={16} aria-hidden />}
            rows={rows}
            onChange={setRows}
            fields={[]}
            newRow={captionKeyword}
          />
          <Group align="flex-end">
            <Select
              label={t('timeshift.searchService')}
              placeholder={t('timeshift.searchAllServices')}
              leftSection={<Tv size={16} aria-hidden />}
              data={services.map(({ id, name }) => ({ value: id, label: name }))}
              renderOption={renderServiceOption(services)}
              value={service}
              onChange={setService}
              clearable
              flex="1 1 200px"
            />
            <Button type="submit">{t('timeshift.searchSubmit')}</Button>
          </Group>
        </Stack>
      </Card>
      {search.keywords !== undefined && (
        <ErrorBoundary
          resetKey={`${version} ${searchKey}`}
          fallback={(error, retry) => <SearchError error={error} retry={retry} />}
        >
          <Suspense fallback={<PageLoader />}>
            <Results search={search} keywords={search.keywords} version={version} />
          </Suspense>
        </ErrorBoundary>
      )}
    </Stack>
  );
}

// SearchError は、検索に失敗したことを示す。条件の誤りは読み直しても通らないので、再試行を置かずに条件を直すよう示す。
function SearchError({ error, retry }: { error: Error; retry: () => void }) {
  const { t } = useTranslation();
  if (graphQLErrorDetails(error).code === 'BAD_USER_INPUT') {
    return (
      <Alert color="amber" role="alert">
        {t('timeshift.searchBadKeywords')}
      </Alert>
    );
  }

  return <LoadErrorAlert error={error} retry={retry} message={t('timeshift.searchError')} />;
}

function Results({
  search,
  keywords,
  version,
}: {
  search: CaptionSearch;
  keywords: NonNullable<CaptionSearch['keywords']>;
  version: number;
}) {
  const { t } = useTranslation();
  const {
    timeshiftCaptionSearch: { results, truncated },
  } = useLazyLoadQuery<timeshiftCaptionSearchQuery>(
    graphql`
      query timeshiftCaptionSearchQuery(
        $keywords: [CaptionKeywordInput!]!
        $keywordMatch: KeywordMatch!
        $serviceId: ID
      ) {
        timeshiftCaptionSearch(
          keywords: $keywords
          keywordMatch: $keywordMatch
          serviceId: $serviceId
        ) {
          truncated
          results {
            program {
              name
              startAt
              endAt
              service {
                id
                name
                logoUrl
              }
            }
            matches {
              from
              text
            }
          }
        }
      }
    `,
    { keywords, keywordMatch: search.match ?? 'ALL', serviceId: search.service ?? null },
    { fetchKey: version, fetchPolicy: 'network-only' },
  );
  if (results.length === 0) {
    return (
      <EmptyState
        icon={CaptionsOff}
        title={t('timeshift.searchEmpty')}
        hint={t('timeshift.searchEmptyHint')}
      />
    );
  }

  return (
    <Stack gap="sm">
      {truncated && (
        <Alert color="gray">{t('timeshift.searchTruncated', { count: results.length })}</Alert>
      )}
      {results.map(({ program, matches }) => (
        <Paper
          key={`${program.service.id}:${program.startAt}`}
          withBorder
          p="sm"
          className={rowLink.row}
        >
          <Stack gap={2}>
            <Group gap="xs" wrap="wrap">
              <Text size="sm" fw={700}>
                <ServiceLabel name={program.service.name} logoUrl={program.service.logoUrl} />
              </Text>
              <Text size="sm" c="dimmed">
                {t('range', {
                  from: startFormat.format(Date.parse(program.startAt)),
                  to:
                    program.endAt == null
                      ? t('timeshift.onAir')
                      : endFormat.format(Date.parse(program.endAt)),
                })}
              </Text>
            </Group>
            <Text fw={700}>
              <Link
                to="/play/timeshift/$serviceId"
                params={{ serviceId: program.service.id }}
                search={{ program: program.startAt }}
                className={rowLink.link}
              >
                {program.name === '' ? (
                  t('timeshift.untitled')
                ) : (
                  <ProgramTitle name={program.name} />
                )}
              </Link>
            </Text>
            {/* 番組のリンクを行いっぱいに広げるので、字幕のリンクは手前に置く。 */}
            <Box className={rowLink.control}>
              <CaptionLines
                keywords={keywords}
                lines={matches.map((match, index) => ({
                  // 同じ時刻に始まる字幕が並ぶことがある。
                  key: `${match.from}:${index}`,
                  position: captionFormat.format(Date.parse(match.from)),
                  text: match.text,
                  auto: false,
                  link: (props) => (
                    <Link
                      {...props}
                      to="/play/timeshift/$serviceId"
                      params={{ serviceId: program.service.id }}
                      search={{
                        program: program.startAt,
                        // t は番組の始まりからの放送の秒なので、途切れた分は詰めない。
                        t: captionStartSeconds(program.startAt, [], match.from),
                      }}
                    />
                  ),
                }))}
              />
            </Box>
          </Stack>
        </Paper>
      ))}
    </Stack>
  );
}
