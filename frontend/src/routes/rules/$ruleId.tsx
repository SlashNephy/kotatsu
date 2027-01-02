import { Stack } from '@mantine/core';
import { createFileRoute, Link, useLocation } from '@tanstack/react-router';
import { Suspense, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useFragment } from 'react-relay';
import { useLazyLoadQuery } from '../../relay/useLazyLoadQuery';

import { useDataChanges } from '../../changes/DataChanges';
import type { ChangeChannel } from '../../changes/dataChanges';
import {
  ErrorBoundary,
  PageLoader,
  useDocumentTitle,
  PageBreadcrumbs,
  PageTitle,
} from '../../futon';
import { graphQLErrorDetails } from '../../relay/environment';
import type { ConditionsForm } from '../../conditions/form';
import { withSelectedServices } from '../../conditions/goneServices';
import { emptyRuleForm, fromRule, type RuleForm } from '../../rules/form';
import { RuleEditor, ruleEditorRuleFragment } from '../../rules/RuleEditor';
import type { RuleEditor_rule$key } from '../../rules/__generated__/RuleEditor_rule.graphql';
import type { RuleIdQuery } from './__generated__/RuleIdQuery.graphql';
import { readableParams } from '../../futon/readableId';
import { LoadErrorAlert } from '../../relay/LoadErrorAlert';

declare module '@tanstack/react-router' {
  interface HistoryState {
    // ruleConditions は、新しいルールの条件の初期値。番組の検索から、条件を引き継いでルールを作るときに渡す。
    ruleConditions?: ConditionsForm;
  }
}

export const Route = createFileRoute('/rules/$ruleId')({
  // URL には素の ID を出し、画面には GraphQL の ID を渡す (#1346)。
  params: readableParams('ruleId', 'Rule'),
  component: RulePage,
});

// RuleNotFoundError は、URL のルールが見つからないことを表す。通信の失敗とは分けて示す。
class RuleNotFoundError extends Error {
  constructor() {
    super('rule not found');
    this.name = 'RuleNotFoundError';
  }
}

// newRuleId は、新しいルールを作るときの、URL のルールの ID。
const newRuleId = 'new';

// RulePage は、ルールを作るか編集する画面 (設計書 10.3)。
function RulePage() {
  const { t } = useTranslation();
  const { ruleId } = Route.useParams();
  // 一覧から開いたときは、同じ絞り込みの一覧に戻る (#2146)。
  const listSearch = useLocation({ select: (location) => location.state.rulesSearch });

  return (
    <Stack gap="sm">
      <PageBreadcrumbs
        items={[
          {
            label: t('nav.rules'),
            renderRoot: (props) => <Link {...props} to="/rules" search={listSearch ?? {}} />,
          },
          { label: ruleId === newRuleId ? t('rules.createTitle') : t('rules.editTitle') },
        ]}
      />
      <PageTitle>{ruleId === newRuleId ? t('rules.createTitle') : t('rules.editTitle')}</PageTitle>
      {/* 同じルートのまま別のルールへ移ったときは、前のルールのエラーを残さず読み直す (#1453)。 */}
      <ErrorBoundary
        resetKey={ruleId}
        fallback={(error, retry) => (
          <LoadErrorAlert
            error={error}
            retry={retry}
            reason={
              error instanceof RuleNotFoundError || graphQLErrorDetails(error).code === 'NOT_FOUND'
                ? t('rules.notFound')
                : undefined
            }
          />
        )}
      >
        <Suspense fallback={<PageLoader />}>
          <Rule key={ruleId} ruleId={ruleId} />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

// ruleChannels は、ルールの詳細に関わるデータの種類。
const ruleChannels: readonly ChangeChannel[] = ['RULES'];

function Rule({ ruleId }: { ruleId: string }) {
  const { t } = useTranslation();
  const isNew = ruleId === newRuleId;
  // ほかの端末でルールが変わったら、読み直す (#867)。入力を触っていれば、RuleEditor は入れ直さない。
  const changes = useDataChanges(ruleChannels);
  const data = useLazyLoadQuery<RuleIdQuery>(
    graphql`
      query RuleIdQuery($id: ID!, $skip: Boolean!) {
        viewer {
          role
        }
        # 無効にした種別も、ルールが選んでいれば名前で出せるよう読む。選択肢には、選んでいるときだけ出す。
        channelTypes(includeDisabled: true) {
          type
          displayName
          hasServices
          enabled
        }
        storagePoolNames
        ruleGroups {
          id
          name
        }
        systemSettings {
          recordingDefaults {
            poolId
          }
          ruleDefaults {
            avoidDuplicates
            duplicateWindowDays
            followEventRelay
            bundleSameEpisodes
          }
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
        node(id: $id) @skip(if: $skip) {
          __typename
          ... on Rule {
            id
            ...RuleEditor_rule @alias(as: "rule")
          }
        }
      }
    `,
    // 新しいルールでは node を引かないので、ID は何でもよい。
    { id: isNew ? '' : ruleId, skip: isNew },
    // ストアにある値ですぐに描き、裏で読み直す。読み直した値は、RuleEditor が入力を触っていなければ入れ直す (#533)。
    { fetchKey: changes, fetchPolicy: 'store-and-network' },
  );
  const node = data.node;
  const current = useFragment<RuleEditor_rule$key>(
    ruleEditorRuleFragment,
    node?.__typename === 'Rule' ? node.rule : null,
  );
  // 開いた後にルールが消えても、入力した内容を残せるよう、最後に読めたルールを持つ (#3298)。
  const [opened, setOpened] = useState(current);
  if (current != null && current !== opened) {
    setOpened(current);
  }
  const readOnly = data.viewer.role === 'VIEWER';
  // 開いた直後は、前に読んだ値で描く。その間に読み直してルールがなければ、開く前に消えていたので、見つからないことを出す。
  const [changesAtOpen] = useState(changes);
  const deleted =
    !isNew && current == null && opened != null && changes !== changesAtOpen && !readOnly;
  const rule = deleted ? opened : current;
  const ruleConditions = useLocation({ select: (location) => location.state.ruleConditions });
  useDocumentTitle([isNew ? t('rules.createTitle') : (rule?.name ?? null)]);
  if (!isNew && node?.__typename !== 'Rule' && !deleted) {
    throw new RuleNotFoundError();
  }

  return (
    <RuleEditor
      ruleId={node?.__typename === 'Rule' ? node.id : undefined}
      deleted={deleted}
      initial={
        rule != null
          ? fromRule(rule)
          : newRuleForm(ruleConditions, data.systemSettings.ruleDefaults)
      }
      channelTypes={data.channelTypes}
      services={withSelectedServices(data.services, rule?.conditions)}
      pools={data.storagePoolNames}
      defaultPoolId={data.systemSettings.recordingDefaults.poolId ?? null}
      groups={data.ruleGroups}
      readOnly={readOnly}
      stalled={
        rule?.enabled === true && rule.activity?.state === 'STALLED'
          ? {
              missedCount: rule.activity.missedCount,
              ruleKeyword: rule.activity.lastRecorded.ruleKeyword,
            }
          : undefined
      }
      authorship={
        rule != null
          ? {
              createdAt: rule.createdAt,
              createdBy: rule.createdBy,
              updatedAt: rule.updatedAt,
              updatedBy: rule.updatedBy,
            }
          : undefined
      }
    />
  );
}

// newRuleForm は、新しいルールの入力の初期値。全体の設定の、ルールを作るときの既定値から始める (#470)。
// 条件を引き継いだときは、最初のキーワードをルールの名前にしておく。
function newRuleForm(
  conditions: ConditionsForm | undefined,
  defaults: {
    readonly avoidDuplicates: boolean;
    readonly duplicateWindowDays?: number | null;
    readonly followEventRelay: boolean;
    readonly bundleSameEpisodes: boolean;
  },
): RuleForm {
  const form = emptyRuleForm(conditions);
  const keyword = form.keywords.find((row) => row.text.trim() !== '');

  return {
    ...form,
    name: keyword?.text.trim() ?? '',
    avoidDuplicates: defaults.avoidDuplicates,
    duplicateWindowDays: defaults.duplicateWindowDays ?? null,
    followEventRelay: defaults.followEventRelay,
    bundleSameEpisodes: defaults.bundleSameEpisodes,
  };
}
