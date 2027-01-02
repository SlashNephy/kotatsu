import { Alert, Badge, Card, Group, Loader, Stack, Text } from '@mantine/core';
import { SearchX, ListVideo } from 'lucide-react';
import { useEffect, useRef, useState, useInsertionEffect } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, graphql, useRelayEnvironment } from 'react-relay';

import type {
  RulePreviewQuery,
  RulePreviewQuery$data,
  RulePreviewQuery$variables,
} from './__generated__/RulePreviewQuery.graphql';
import { useDataChanges } from '../changes/DataChanges';
import type { ChangeChannel } from '../changes/dataChanges';
import { ProgramList } from '../conditions/ProgramList';
import { EmptyState, splitProgramMarks, toHalfWidth, CardTitle } from '../futon';
import { ProgramDetail } from '../guide/ProgramDetail';
import { graphQLErrorDetails, type InvalidKeyword } from '../relay/environment';
import { zonedFormat } from '../futon';

type Props = {
  input: RulePreviewQuery$variables['input'];
  // enabled は、プレビューを取るかどうか。条件がなければ、すべての番組に一致してしまうので取らない。
  enabled: boolean;
  // onPrograms は、プレビューに出した番組を受け取る。ファイル名のテンプレートを当てはめる番組の候補に使う。
  onPrograms?: (programs: { id: string; name: string }[]) => void;
  // onRejected は、tenban が条件を拒んだときに、送った入力と、キーワードの行の誤りを受け取る。条件の欄の、誤った行の下に理由を出すのに使う。
  onRejected?: (rejected: RejectedInput) => void;
};

// RejectedInput は、tenban が拒んだ入力 (inputKey の戻り値) と、キーワードの行の誤り。
export type RejectedInput = { key: string; keywords: InvalidKeyword[] };

// inputKey は、プレビューの入力を比較するための文字列。入力を変えた後に、前の入力の誤りを出さないために使う。
export function inputKey(input: Props['input']): string {
  return JSON.stringify(input);
}

const query = graphql`
  query RulePreviewQuery($input: RuleInput!) {
    # 照合を重くする書き方 (#904)。警告にとどめ、保存は止めない。
    ruleWarnings(input: $input) {
      kind
      exclude
      index
    }
    previewRule(input: $input, first: 30) {
      edges {
        node {
          id
          name
          startAt
          service {
            name
            logoUrl
          }
        }
      }
      pageInfo {
        hasNextPage
      }
    }
  }
`;

const programTime = zonedFormat({
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

// previewChannels は、プレビューに関わるデータの種類。
const previewChannels: readonly ChangeChannel[] = ['EPG'];

// debounceMs は、入力が止まってからプレビューを取るまでの時間。打つたびに問い合わせないようにする。
const debounceMs = 400;

type Preview = RulePreviewQuery$data['previewRule'];
type Warning = RulePreviewQuery$data['ruleWarnings'][number];
// Warnings は、警告と、警告を求めた入力。警告はキーワードを位置で指すので、求めた入力から文字列を取り出す。
// 入力を変えた後の入力から引くと、キーワードを消したときに、別のキーワードを指してしまう。
type Warnings = { items: readonly Warning[]; input: Props['input'] };

// RulePreview は、編集中のルールに一致するこれからの番組を、その場で示す (設計書 4.3)。
export function RulePreview({ input, enabled, onPrograms, onRejected }: Props) {
  const { t } = useTranslation();
  const environment = useRelayEnvironment();
  const [preview, setPreview] = useState<Preview | null>(null);
  // previewKey は、出している一致する番組を求めた入力 (key)。前の入力の結果だと示すのに使う (#2554)。
  const [previewKey, setPreviewKey] = useState<string | null>(null);
  const [warnings, setWarnings] = useState<Warnings | null>(null);
  const [loading, setLoading] = useState(false);
  // errorKey は、求められなかった入力 (key)。失敗を出すのは、今の入力の失敗のときだけにする (#2554)。
  const [errorKey, setErrorKey] = useState<string | null>(null);
  // badInput は、その失敗が、tenban が条件を拒んだものかどうか。待っても通らないので、条件の確認を促す。
  const [badInput, setBadInput] = useState(false);
  const [selected, setSelected] = useState<string | undefined>(undefined);
  // 渡されるたびに作り直される関数で再取得しないよう、ref で持つ。
  const onProgramsRef = useRef(onPrograms);
  const onRejectedRef = useRef(onRejected);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    onProgramsRef.current = onPrograms;
    onRejectedRef.current = onRejected;
  });
  // 入力の内容が変わったときと、番組表が変わったときだけ再取得する。
  const key = inputKey(input);
  // 番組表が変わったら、一致する番組を再取得する (#867)。
  const epgChanges = useDataChanges(previewChannels);

  // 条件を消したら、描く間に、読み込み中とエラーの表示も消す。読み込み中の応答は、effect の cleanup で破棄している (#2626)。
  const [wasEnabled, setWasEnabled] = useState(enabled);
  if (wasEnabled !== enabled) {
    setWasEnabled(enabled);
    if (!enabled) {
      setPreview(null);
      setPreviewKey(null);
      setWarnings(null);
      setLoading(false);
      setErrorKey(null);
    }
  }
  useEffect(() => {
    if (!enabled) {
      onProgramsRef.current?.([]);

      return;
    }
    let cancelled = false;
    const timer = setTimeout(() => {
      setLoading(true);
      setErrorKey(null);
      // key から戻した入力で取る。effect は、入力そのものではなく key と番組表の変化を見る。
      const variables = { input: JSON.parse(key) as Props['input'] };
      fetchQuery<RulePreviewQuery>(environment, query, variables, { fetchPolicy: 'network-only' })
        .toPromise()
        .then(
          (data) => {
            if (!cancelled && data !== undefined) {
              setPreview(data.previewRule);
              setPreviewKey(key);
              setWarnings({ items: data.ruleWarnings, input: variables.input });
              onProgramsRef.current?.(
                // 同じ番組名のエピソードを見分けられるよう、放送の日時も添える。選択肢の文字はマークを描けないので、
                // 囲み文字を外し、全角の英数字は半角にする。
                data.previewRule.edges.map(({ node }) => ({
                  id: node.id,
                  name: `${programTime.format(Date.parse(node.startAt))} ${toHalfWidth(splitProgramMarks(node.name).name)}`,
                })),
              );
            }
          },
          (error: unknown) => {
            if (!cancelled) {
              const { code, invalidKeywords } = graphQLErrorDetails(error);
              onRejectedRef.current?.({ key, keywords: invalidKeywords });
              setBadInput(code === 'BAD_USER_INPUT');
              setErrorKey(key);
              setWarnings(null);
            }
          },
        )
        .finally(() => {
          if (!cancelled) {
            setLoading(false);
          }
        });
    }, debounceMs);

    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [key, enabled, environment, epgChanges]);

  return (
    <Card withBorder>
      <Stack gap="xs">
        <Group justify="space-between">
          <CardTitle icon={ListVideo}>{t('rules.preview.title')}</CardTitle>
          {loading && <Loader size="xs" />}
        </Group>
        {!enabled && (
          <Text size="sm" c="dimmed">
            {t('rules.preview.noConditions')}
          </Text>
        )}
        {errorKey === key && (
          <Alert color="amber" role="alert">
            {t(badInput ? 'rules.preview.badInput' : 'rules.preview.error')}
          </Alert>
        )}
        {enabled && warnings !== null && warnings.items.length > 0 && (
          <Alert color="amber" title={t('rules.preview.slowTitle')}>
            <Stack gap={4}>
              {warnings.items.map((warning) => (
                <Text key={`${warning.exclude}:${warning.index}`} size="sm">
                  {t(
                    warning.exclude
                      ? 'rules.preview.slowExcludeKeyword'
                      : 'rules.preview.slowKeyword',
                    {
                      text: keywordText(warnings.input, warning),
                    },
                  )}
                </Text>
              ))}
              <Text size="sm">{t('rules.preview.slowHint')}</Text>
            </Stack>
          </Alert>
        )}
        {/* 今の入力で求められず、前の入力の結果が残っているときは、前の入力の結果だと示す (#2554)。 */}
        {enabled &&
          errorKey === key &&
          preview !== null &&
          previewKey !== key &&
          preview.edges.length > 0 && (
            <Text size="sm" c="dimmed">
              {t('rules.preview.staleResults')}
            </Text>
          )}
        {/* 0 件の表示は今の入力の結果で、今の入力の読み直しが失敗していないときだけ出す。 */}
        {enabled &&
          preview !== null &&
          previewKey === key &&
          errorKey !== key &&
          preview.edges.length === 0 && (
            <EmptyState
              icon={SearchX}
              title={t('rules.preview.empty')}
              hint={t('rules.preview.emptyHint')}
            />
          )}
        {enabled && preview !== null && preview.edges.length > 0 && (
          <Stack gap={2} data-testid="rule-preview">
            <ProgramList programs={preview.edges.map(({ node }) => node)} onSelect={setSelected} />
            {preview.pageInfo.hasNextPage && (
              <Badge variant="light" color="gray">
                {t('rules.preview.more')}
              </Badge>
            )}
          </Stack>
        )}
      </Stack>
      <ProgramDetail programId={selected} onClose={() => setSelected(undefined)} />
    </Card>
  );
}

// keywordText は、警告が指すキーワードの文字列を、入力から引く。
function keywordText(input: Props['input'], warning: Warning): string {
  const keywords = warning.exclude ? input.conditions.excludeKeywords : input.conditions.keywords;

  return keywords?.[warning.index]?.text ?? '';
}
