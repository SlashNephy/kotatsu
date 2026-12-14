import { Alert, Anchor, Stack, Title } from '@mantine/core';
import { createFileRoute, Link } from '@tanstack/react-router';
import { Suspense } from 'react';
import { useTranslation } from 'react-i18next';
import { graphql, useFragment } from 'react-relay';
import { useLazyLoadQuery } from '../../../relay/useLazyLoadQuery';

import { useDataChanges } from '../../../changes/DataChanges';
import { ErrorBoundary, PageLoader, useDocumentTitle, PageBreadcrumbs } from '../../../futon';
import { graphQLErrorDetails, isUnauthenticated } from '../../../relay/environment';
import { WatchRuleEditor, watchRuleEditorFragment } from '../../../watch/WatchRuleEditor';
import type { WatchRuleEditor_watchRule$key } from '../../../watch/__generated__/WatchRuleEditor_watchRule.graphql';
import { emptyWatchRuleForm, fromWatchRule } from '../../../watch/watchRuleForm';
import type { WatchRuleIdQuery } from './__generated__/WatchRuleIdQuery.graphql';
import { readableParams } from '../../../futon/readableId';
import { withSelectedServices } from '../../../conditions/goneServices';

export const Route = createFileRoute('/rules/watch/$watchRuleId')({
  // URL には素の ID を出し、画面には GraphQL の ID を渡す (#1346)。
  params: readableParams('watchRuleId', 'WatchRule'),
  component: WatchRulePage,
});

// WatchRuleNotFoundError は、URL の視聴ルールが見つからないことを表す。通信の失敗とは分けて示す。
class WatchRuleNotFoundError extends Error {
  constructor() {
    super('watch rule not found');
    this.name = 'WatchRuleNotFoundError';
  }
}

// newWatchRuleId は、新しい視聴ルールを作るときの、URL の視聴ルールの ID。
const newWatchRuleId = 'new';

// WatchRulePage は、視聴ルールを作るか編集する画面 (設計書 4.8、10.3)。
function WatchRulePage() {
  const { t } = useTranslation();
  const { watchRuleId } = Route.useParams();

  return (
    <Stack gap="sm">
      <PageBreadcrumbs
        items={[
          {
            label: t('nav.rules'),
            renderRoot: (props) => <Link {...props} to="/rules" search={{ watch: true }} />,
          },
          {
            label:
              watchRuleId === newWatchRuleId
                ? t('watchRules.createTitle')
                : t('watchRules.editTitle'),
          },
        ]}
      />
      <Title order={2}>
        {watchRuleId === newWatchRuleId ? t('watchRules.createTitle') : t('watchRules.editTitle')}
      </Title>
      {/* 同じルートのまま別の視聴ルールへ移ったときは、前の視聴ルールのエラーを残さず読み直す (#1453)。 */}
      <ErrorBoundary
        resetKey={watchRuleId}
        fallback={(error) =>
          isUnauthenticated(error) ? (
            <Alert color="amber">
              <Anchor component={Link} to="/login">
                {t('guide.signedOut')}
              </Anchor>
            </Alert>
          ) : (
            <Alert color="amber">
              {error instanceof WatchRuleNotFoundError ||
              graphQLErrorDetails(error).code === 'NOT_FOUND'
                ? t('watchRules.notFound')
                : t('viewer.error')}
            </Alert>
          )
        }
      >
        <Suspense fallback={<PageLoader />}>
          <WatchRule key={watchRuleId} watchRuleId={watchRuleId} />
        </Suspense>
      </ErrorBoundary>
    </Stack>
  );
}

function WatchRule({ watchRuleId }: { watchRuleId: string }) {
  const { t } = useTranslation();
  const isNew = watchRuleId === newWatchRuleId;
  // ほかの端末で視聴ルールが変わったら、読み直す。入力を触っていれば、WatchRuleEditor は入れ直さない。
  const changes = useDataChanges(['VIEWER_SETTINGS']);
  const data = useLazyLoadQuery<WatchRuleIdQuery>(
    graphql`
      query WatchRuleIdQuery($id: ID!, $skip: Boolean!) {
        # 無効にした種別も、ルールが選んでいれば名前で出せるよう読む。選択肢には、選んでいるときだけ出す。
        channelTypes(includeDisabled: true) {
          type
          displayName
          hasServices
          enabled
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
          ... on WatchRule {
            id
            ...WatchRuleEditor_watchRule @alias(as: "watchRule")
          }
        }
      }
    `,
    // 新しい視聴ルールでは node を引かないので、ID は何でもよい。
    { id: isNew ? '' : watchRuleId, skip: isNew },
    { fetchKey: changes, fetchPolicy: 'store-and-network' },
  );
  const node = data.node;
  const watchRule = useFragment<WatchRuleEditor_watchRule$key>(
    watchRuleEditorFragment,
    node?.__typename === 'WatchRule' ? node.watchRule : null,
  );
  useDocumentTitle([isNew ? t('watchRules.createTitle') : (watchRule?.name ?? null)]);
  if (!isNew && node?.__typename !== 'WatchRule') {
    throw new WatchRuleNotFoundError();
  }

  return (
    <WatchRuleEditor
      watchRuleId={node?.__typename === 'WatchRule' ? node.id : undefined}
      initial={watchRule != null ? fromWatchRule(watchRule) : emptyWatchRuleForm()}
      channelTypes={data.channelTypes}
      services={withSelectedServices(data.services, watchRule?.conditions)}
    />
  );
}
