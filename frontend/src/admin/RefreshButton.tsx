import { Alert, Button, Group, Stack } from '@mantine/core';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQuery, useRelayEnvironment, type GraphQLTaggedNode } from 'react-relay';
import type { OperationType, VariablesOf } from 'relay-runtime';

type RefreshState = 'idle' | 'refreshing' | 'failed';

// useRefresh は、画面のクエリ query をサーバーから読み直す関数と、読み直しの様子を返す (#2555)。
// 読み直した値はストアに入り、同じクエリを store-and-network で読んでいる画面が描き直す。失敗したら、ストアの値 (前に読んだ値) を残す。
export function useRefresh<TQuery extends OperationType>(
  query: GraphQLTaggedNode,
  variables: VariablesOf<TQuery>,
): { refresh: () => void; state: RefreshState } {
  const environment = useRelayEnvironment();
  const [state, setState] = useState<RefreshState>('idle');
  const refresh = () => {
    setState('refreshing');
    fetchQuery<TQuery>(environment, query, variables, { fetchPolicy: 'network-only' }).subscribe({
      complete: () => setState('idle'),
      error: () => setState('failed'),
    });
  };

  return { refresh, state };
}

// RefreshButton は、管理の画面の「読み直す」。読み直している間はボタンを読み込み中にし、失敗したら、ボタンの近くに、
// 表示しているのが前に読んだ値だと示す (#2555)。
export function RefreshButton({ refresh, state }: { refresh: () => void; state: RefreshState }) {
  const { t } = useTranslation();

  return (
    <Stack gap="xs" align="flex-end">
      <Group justify="flex-end">
        <Button
          size="compact-sm"
          variant="default"
          loading={state === 'refreshing'}
          aria-busy={state === 'refreshing'}
          onClick={refresh}
        >
          {t('admin.system.refresh')}
        </Button>
      </Group>
      {state === 'failed' && (
        <Alert color="amber" role="alert" py="xs" w="100%">
          {t('admin.system.refreshFailed')}
        </Alert>
      )}
    </Stack>
  );
}
