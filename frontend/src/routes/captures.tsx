import {
  Alert,
  Anchor,
  Button,
  Card,
  Group,
  Image,
  SimpleGrid,
  Stack,
  Text,
  TextInput,
  Menu,
} from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { Camera, Copy, Download, Search, SearchX, Trash2 } from 'lucide-react';
import { Suspense, useDeferredValue, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useMutation, useRelayEnvironment } from 'react-relay';

import {
  EmptyState,
  ErrorBoundary,
  PageLoader,
  parseUrlText,
  ProgramTitle,
  toHalfWidth,
  useDocumentTitle,
  useEntryState,
  useUrlText,
  zonedFormat,
  LoadMore,
  MoreMenu,
  useConfirm,
  PageTitle,
} from '../futon';
import { playFromStart } from '../captures/playFrom';
import { LoadErrorAlert } from '../relay/LoadErrorAlert';
import { useLazyLoadQuery } from '../relay/useLazyLoadQuery';
import { useCaptureFileNameTemplate } from '../yunomi/captureFileNameTemplate';
import { captureFileName, copyBlob, saveBlob } from '../yunomi/capture';
import type {
  capturesListQuery,
  capturesListQuery$data,
} from './__generated__/capturesListQuery.graphql';
import type { capturesDeleteMutation } from './__generated__/capturesDeleteMutation.graphql';

type CapturesSearch = {
  // q は、番組名、サービス名、撮ったときの字幕の文から探す語。戻ったときや開き直したときに保つよう、URL に持つ (#2146)。
  q?: string;
};

export const Route = createFileRoute('/captures')({
  validateSearch: (search: Record<string, unknown>): CapturesSearch => {
    const q = parseUrlText(search['q']);

    return q === undefined ? {} : { q };
  },
  component: CapturesPage,
});

const timeFormat = zonedFormat({
  year: 'numeric',
  month: 'numeric',
  day: 'numeric',
  weekday: 'short',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
});

// pageSize は、1 回に読み込むキャプチャの数。
const pageSize = 30;

const query = graphql`
  query capturesListQuery($first: Int!, $after: String, $keyword: String) {
    capturesAvailable
    captures(first: $first, after: $after, keyword: $keyword) {
      edges {
        node {
          id
          imageUrl
          serviceName
          programName
          recordingId
          position
          libraryFile {
            library
            path
            current
          }
          broadcastAt
        }
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
`;

type Capture = capturesListQuery$data['captures']['edges'][number]['node'];

// CapturesPage は、サーバーに残したキャプチャの一覧 (#457、#908、設計書 7.5)。撮ったユーザーのものだけを出す。
// 番組名、サービス名、字幕で探し、保存、コピー、削除と、録画で撮ったものは撮った場面からの再生ができる。
function CapturesPage() {
  const { t } = useTranslation();
  useDocumentTitle([t('captures.title')]);
  const navigate = Route.useNavigate();
  // keyword は、探す語の入力。打つたびに、履歴を積まずにクエリを置き換える。
  const [keyword, changeKeyword] = useUrlText(
    Route.useSearch({ select: (search) => search.q }),
    (q) => void navigate({ replace: true, search: q === undefined ? {} : { q } }),
  );
  // 打っている間は、前の結果を出したまま探す。
  const deferred = useDeferredValue(keyword.trim());

  return (
    <Stack gap="sm">
      <PageTitle>{t('captures.title')}</PageTitle>
      <TextInput
        leftSection={<Search size={16} aria-hidden />}
        aria-label={t('captures.search')}
        placeholder={t('captures.search')}
        value={keyword}
        onChange={(event) => changeKeyword(event.currentTarget.value)}
      />
      <ErrorBoundary
        resetKey={deferred}
        fallback={(error, retry) => (
          <LoadErrorAlert error={error} retry={retry} message={t('captures.loadError')} />
        )}
      >
        <Suspense fallback={<PageLoader />}>
          <CaptureList keyword={deferred} />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

function CaptureList({ keyword }: { keyword: string }) {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  // deletions は、消した回数。消したら、最初のページから読み直す。
  const [deletions, setDeletions] = useEntryState('deletions', 0);
  const variables = { first: pageSize, after: null, keyword: keyword === '' ? null : keyword };
  const data = useLazyLoadQuery<capturesListQuery>(query, variables, {
    fetchKey: deletions,
    fetchPolicy: 'store-and-network',
  });
  // more は、続きの読み込みで足したキャプチャと、その次のカーソル。key は、読み込んだときの探す言葉と消した回数と、
  // 最初のページの終わりのカーソル。探す言葉を変えるか消して、最初のページを読み直したら、続きは破棄する。
  // ほかの画面から戻ったときも同じ所まで出すよう、履歴の項目に残す。その間にキャプチャが増えて最初のページが
  // 変わったら、最初のページからこぼれたキャプチャがどちらにも出なくなるので、続きは破棄する (#2146)。
  const key = `${deletions}:${keyword}:${data.captures.pageInfo.endCursor ?? ''}`;
  const [loaded, setMore] = useEntryState<{
    key: string;
    captures: Capture[];
    next: string | null;
  } | null>('more', null);
  const more = loaded?.key === key ? loaded : null;
  const [loading, setLoading] = useState(false);
  // failedKey は、続きの読み込みに失敗したときの key。探す言葉を変えるなどして key が変わったら、
  // 前の失敗を出し続けないよう破棄する。
  const [failedKey, setFailedKey] = useState<string | null>(null);
  if (failedKey !== null && failedKey !== key) {
    setFailedKey(null);
  }
  // removed は、消したキャプチャ。読み直すまでの間も、一覧から外す。
  const [removed, setRemoved] = useState<ReadonlySet<string>>(new Set());
  const captures = [
    ...data.captures.edges.map((edge) => edge.node),
    ...(more?.captures ?? []),
  ].filter((capture) => !removed.has(capture.id));
  const next =
    more !== null
      ? more.next
      : data.captures.pageInfo.hasNextPage
        ? (data.captures.pageInfo.endCursor ?? null)
        : null;

  const loadMore = async () => {
    setLoading(true);
    setFailedKey(null);
    try {
      const page = await fetchQuery<capturesListQuery>(environment, query, {
        ...variables,
        after: next,
      }).toPromise();
      if (page !== undefined) {
        setMore({
          key,
          captures: [...(more?.captures ?? []), ...page.captures.edges.map((edge) => edge.node)],
          next: page.captures.pageInfo.hasNextPage
            ? (page.captures.pageInfo.endCursor ?? null)
            : null,
        });
      }
    } catch {
      setFailedKey(key);
    } finally {
      setLoading(false);
    }
  };

  return (
    <Stack gap="sm">
      {!data.capturesAvailable && <Alert color="amber">{t('captures.unavailable')}</Alert>}
      {captures.length === 0 &&
        (keyword === '' ? (
          <EmptyState icon={Camera} title={t('captures.empty')} hint={t('captures.emptyHint')} />
        ) : (
          <EmptyState
            icon={SearchX}
            title={t('captures.noMatch')}
            hint={t('captures.noMatchHint')}
          />
        ))}
      <SimpleGrid cols={{ base: 1, sm: 2, lg: 3 }}>
        {captures.map((capture) => (
          <CaptureCard
            key={capture.id}
            capture={capture}
            onDeleted={() => {
              setRemoved((current) => new Set(current).add(capture.id));
              setDeletions((n) => n + 1);
            }}
          />
        ))}
      </SimpleGrid>
      {failedKey === key && (
        <Alert color="red" role="alert">
          {t('captures.loadError')}
        </Alert>
      )}
      <LoadMore hasMore={next !== null} loading={loading} onLoad={() => void loadMore()} />
    </Stack>
  );
}

// fetchImage は、キャプチャの画像を読む。サーバーに残した画像には、撮ったときに番組情報を書き込んである (#458)。
async function fetchImage(url: string): Promise<Blob> {
  const response = await fetch(url, { credentials: 'same-origin' });
  if (!response.ok) {
    throw new Error(`failed to fetch the capture: ${response.status}`);
  }

  return response.blob();
}

function CaptureCard({ capture, onDeleted }: { capture: Capture; onDeleted: () => void }) {
  const { t } = useTranslation();
  const [template] = useCaptureFileNameTemplate();
  const [message, setMessage] = useState<string | null>(null);
  const [remove, deleting] = useMutation<capturesDeleteMutation>(graphql`
    mutation capturesDeleteMutation($id: ID!) {
      deleteCapture(id: $id)
    }
  `);
  const time = Date.parse(capture.broadcastAt);

  const save = async () => {
    setMessage(null);
    try {
      saveBlob(
        await fetchImage(capture.imageUrl),
        captureFileName(time, capture.serviceName, capture.programName ?? null, template),
      );
    } catch {
      setMessage(t('captures.actionError'));
    }
  };
  const copy = async () => {
    try {
      await copyBlob(await fetchImage(capture.imageUrl));
      setMessage(t('player.copied'));
    } catch {
      setMessage(t('player.captureError'));
    }
  };
  const del = () =>
    remove({
      variables: { id: capture.id },
      onCompleted: (_, errors) => {
        if (errors != null && errors.length > 0) {
          setMessage(t('captures.deleteError'));

          return;
        }
        onDeleted();
      },
      onError: () => setMessage(t('captures.deleteError')),
    });
  const { confirm, modal } = useConfirm();
  const requestDelete = () =>
    confirm({
      title: t('captures.deleteTitle'),
      message: t('captures.deleteConfirm', {
        name: toHalfWidth(capture.programName ?? capture.serviceName),
      }),
      confirmLabel: t('captures.delete'),
      onConfirm: del,
    });

  return (
    <Card withBorder padding="sm">
      {modal}
      <Card.Section>
        <Image
          src={capture.imageUrl}
          alt={toHalfWidth(capture.programName ?? capture.serviceName)}
          fit="contain"
          loading="lazy"
          // 読み込む前から高さを取り、下の内容が動かないようにする。
          style={{ aspectRatio: '16 / 9' }}
        />
      </Card.Section>
      <Stack gap={4} mt="xs" flex={1}>
        <Group justify="space-between" wrap="nowrap" align="flex-start" gap="xs">
          <Stack gap={4} miw={0}>
            {capture.programName != null && <ProgramTitle name={capture.programName} />}
            <Text size="xs" c="dimmed">
              {toHalfWidth(capture.serviceName)} · {timeFormat.format(time)}
            </Text>
          </Stack>
          <MoreMenu name={capture.programName ?? capture.serviceName} loading={deleting}>
            <Menu.Item
              color="red"
              leftSection={<Trash2 size={16} aria-hidden />}
              onClick={requestDelete}
            >
              {t('captures.delete')}
            </Menu.Item>
          </MoreMenu>
        </Group>
        {/* 番組名の行数で位置が変わらないよう、ボタンはカードの下端にそろえる。 */}
        <Group gap="xs" mt="auto" pt={4}>
          <Button
            leftSection={<Download size={12} aria-hidden />}
            size="compact-sm"
            variant="default"
            onClick={() => void save()}
          >
            {t('captures.save')}
          </Button>
          <Button
            leftSection={<Copy size={12} aria-hidden />}
            size="compact-sm"
            variant="default"
            onClick={() => void copy()}
          >
            {t('captures.copy')}
          </Button>
          {capture.recordingId != null && (
            <RecordingLink recordingId={capture.recordingId} position={capture.position ?? null} />
          )}
          {/* ライブラリのファイルで撮ったものは、ファイルが今も同じときだけ、撮った場面から再生する (#2931)。 */}
          {capture.libraryFile?.current === true && capture.position != null && (
            <Anchor
              size="sm"
              renderRoot={(props) => (
                <Link
                  {...props}
                  to="/play/library"
                  search={{
                    library: capture.libraryFile!.library,
                    path: capture.libraryFile!.path,
                    t: playFromStart(capture.position!),
                  }}
                />
              )}
            >
              {t('captures.playFrom')}
            </Anchor>
          )}
        </Group>
        {message !== null && (
          <Text size="xs" c="dimmed" role="status">
            {message}
          </Text>
        )}
      </Stack>
    </Card>
  );
}

// RecordingLink は、キャプチャを撮った録画へのリンク。撮った位置が分かれば、その少し前から再生する。分からなければ、録画の詳細を開く。
function RecordingLink({
  recordingId,
  position,
}: {
  recordingId: string;
  position: number | null;
}) {
  const { t } = useTranslation();

  return (
    <Anchor
      size="sm"
      renderRoot={(props) =>
        position === null ? (
          <Link {...props} to="/recordings/$recordingId" params={{ recordingId }} />
        ) : (
          <Link
            {...props}
            to="/play/recording/$recordingId"
            params={{ recordingId }}
            search={{ t: playFromStart(position) }}
          />
        )
      }
    >
      {position === null ? t('captures.openRecording') : t('captures.playFrom')}
    </Anchor>
  );
}
